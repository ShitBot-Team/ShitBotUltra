package shitbot

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/internal/binding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
)

func equivalent(a, b binding.Record) bool {
	if a.NetworkID != b.NetworkID || a.Player != b.Player {
		return false
	}
	if a.Owner == nil || b.Owner == nil {
		return a.Owner == nil && b.Owner == nil
	}
	return *a.Owner == *b.Owner
}

// Preview inspects uploaded SQLite import sources and computes conflicts against existing bindings.
func (s *Service) Preview(ctx context.Context, request Request) (Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for id, p := range s.previews {
		if now.After(p.report.ExpiresAt) {
			delete(s.previews, id)
		}
	}
	if len(s.previews) >= 16 {
		return Report{}, fault.New("BUSY", "待执行预览过多")
	}
	if len(request.Sources) == 0 || len(request.Sources) > 8 || len(request.Exclude) > maxRows {
		return Report{}, fault.New("INVALID_INPUT", "一次导入需要 1 至 8 个源文件")
	}
	if request.IncludeInventories && request.TargetServerID != "" && !validLocalID.MatchString(request.TargetServerID) {
		return Report{}, fault.New("INVALID_INPUT", "目标服务器 ID 格式无效")
	}
	p := preview{
		report: Report{ID: securefs.ID(), ExpiresAt: now.Add(15 * time.Minute), Rows: []Row{}, Errors: []string{}},
		hashes: map[string]string{},
	}
	if err := s.loadPreviewSources(ctx, request, &p); err != nil {
		return Report{}, err
	}
	err := s.db.Transaction(ctx, func(tx storage.Querier) error {
		var err error
		p.report.Revision, err = storage.Revision(ctx, tx)
		if err != nil {
			return err
		}
		return s.evaluatePreviewRows(ctx, tx, &p)
	})
	if err != nil {
		return Report{}, err
	}
	for _, r := range p.report.Rows {
		switch r.Status {
		case "add":
			p.report.Added++
		case "duplicate":
			p.report.Duplicates++
		case "conflict":
			p.report.Conflicts++
		case "excluded":
			p.report.Excluded++
		}
	}
	p.report.Ready = p.report.Conflicts == 0 && len(p.report.Errors) == 0
	data, _ := json.Marshal(struct {
		Request Request
		Hashes  map[string]string
	}{request, p.hashes})
	sum := sha256.Sum256(data)
	p.digest = hex.EncodeToString(sum[:])
	s.previews[p.report.ID] = p
	return p.report, nil
}

func (s *Service) loadPreviewSources(ctx context.Context, request Request, p *preview) error {
	exclude := make(map[string]bool, len(request.Exclude))
	for _, id := range request.Exclude {
		exclude[id] = true
	}
	_, networks := s.policy()
	for _, source := range request.Sources {
		if mode, ok := networks[source.NetworkID]; !ok || mode != source.IdentityMode {
			return fault.New("INVALID_INPUT", "导入范围或身份模式与目标网络不一致")
		}
		if _, exists := p.hashes[source.ID]; exists {
			return fault.New("INVALID_INPUT", "重复的导入源")
		}
		path, err := s.sourcePath(source.ID)
		if err != nil {
			return err
		}
		hash, err := hashFile(path)
		if err != nil {
			return fault.New("INVALID_SOURCE", "导入源不可读取")
		}
		p.hashes[source.ID] = hash
		rows, err := readSource(ctx, path, source)
		if err != nil {
			p.report.Errors = append(p.report.Errors, source.ID+": "+err.Error())
			continue
		}
		for i := range rows {
			if exclude[rows[i].ID] {
				rows[i].Status = "excluded"
				rows[i].Reason = "用户排除"
				delete(exclude, rows[i].ID)
			}
		}
		p.report.Rows = append(p.report.Rows, rows...)
		if len(p.report.Rows) > maxRows {
			return fault.New("CAPACITY_EXCEEDED", "合并后的记录数超过 20000")
		}
		if request.IncludeStats || request.IncludeInventories {
			st, inv, warns, extErr := readExtended(ctx, path, source, request.TargetServerID, request.IncludeStats, request.IncludeInventories)
			if extErr != nil {
				p.report.Errors = append(p.report.Errors, source.ID+": "+extErr.Error())
				continue
			}
			p.stats = append(p.stats, st...)
			p.inventories = append(p.inventories, inv...)
			p.report.Warnings = append(p.report.Warnings, warns...)
		}
	}
	p.report.StatsCount = len(p.stats)
	p.report.InventoriesCount = len(p.inventories)
	if len(exclude) > 0 {
		return fault.New("INVALID_INPUT", "排除列表包含未知记录，请重新预览")
	}
	return nil
}

func (s *Service) evaluatePreviewRows(ctx context.Context, tx storage.Querier, p *preview) error {
	maxPlayers, _ := s.policy()
	names := map[string]int{}
	foldedNames := map[string]int{}
	uuids := map[string]int{}
	counts := map[string]int{}
	for i := range p.report.Rows {
		r := &p.report.Rows[i]
		if r.Status != "add" {
			continue
		}
		record := r.Record
		key := record.NetworkID + "\x1f" + record.Player.Name
		if old, ok := names[key]; ok {
			previous := &p.report.Rows[old]
			if equivalent(previous.Record, record) && previous.Status != "conflict" {
				r.Status = "duplicate"
				previous.Sources = append(previous.Sources, r.Sources...)
			} else {
				r.Status = "conflict"
				r.Reason = "多个来源对同一玩家的身份或绑定不一致"
				previous.Status = "conflict"
				previous.Reason = r.Reason
			}
			continue
		}
		names[key] = i
		foldedKey := record.NetworkID + "\x1f" + strings.ToLower(record.Player.Name)
		if old, exists := foldedNames[foldedKey]; exists && p.report.Rows[old].Record.Player.Name != record.Player.Name {
			r.Status = "conflict"
			r.Reason = "多个来源的玩家名仅大小写不同，请明确排除或映射"
			p.report.Rows[old].Status = "conflict"
			p.report.Rows[old].Reason = r.Reason
			continue
		}
		foldedNames[foldedKey] = i
		if record.Player.UUID != "" {
			uuidKey := record.NetworkID + "\x1f" + record.Player.UUID
			if old, ok := uuids[uuidKey]; ok {
				r.Status = "conflict"
				r.Reason = "同一 UUID 对应不同玩家名"
				p.report.Rows[old].Status = "conflict"
				p.report.Rows[old].Reason = r.Reason
				continue
			}
			uuids[uuidKey] = i
		}
		existing, err := binding.Find(ctx, tx, record.NetworkID, record.Player.Name)
		if err == nil {
			if equivalent(existing, record) {
				r.Status = "duplicate"
			} else {
				r.Status = "conflict"
				r.Reason = "目标库已有不同身份、绑定或无账号白名单"
			}
			continue
		}
		if !fault.Is(err, "NOT_FOUND") {
			return err
		}
		// Names remain case-sensitive. Ambiguous legacy case mappings require
		// an explicit exclusion instead of silently creating another account.
		var ambiguous int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM bindings WHERE network_id=? AND (LOWER(player_name)=LOWER(?) OR (player_uuid<>'' AND player_uuid=?))", record.NetworkID, record.Player.Name, record.Player.UUID).Scan(&ambiguous); err != nil {
			return err
		}
		if ambiguous > 0 {
			r.Status = "conflict"
			r.Reason = "目标库存在大小写或 UUID 身份歧义"
			continue
		}
		if record.Owner != nil {
			ownerKey := record.NetworkID + "\x1f" + record.Owner.Key()
			count, ok := counts[ownerKey]
			if !ok {
				if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM bindings WHERE network_id=? AND platform=? AND scope=? AND user_id=?", record.NetworkID, record.Owner.Platform, record.Owner.Scope, record.Owner.ID).Scan(&count); err != nil {
					return err
				}
			}
			count++
			counts[ownerKey] = count
			if count > maxPlayers {
				r.Status = "conflict"
				r.Reason = "合并后超过账号绑定上限"
			}
		}
	}
	return nil
}

// Commit validates source integrity and revision, backs up the target database, and applies a ready preview.
func (s *Service) Commit(ctx context.Context, id string) (Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A repeated execute request returns its durable report, even after restart.
	var saved []byte
	err := s.db.QueryRowContext(ctx, "SELECT report FROM import_jobs WHERE id=?", id).Scan(&saved)
	if err == nil {
		var report Report
		err = json.Unmarshal(saved, &report)
		return report, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Report{}, err
	}
	p, ok := s.previews[id]
	if !ok || time.Now().After(p.report.ExpiresAt) {
		return Report{}, fault.New("PREVIEW_EXPIRED", "预览已过期，请重新生成")
	}
	if !p.report.Ready {
		return Report{}, fault.New("IMPORT_CONFLICT", "请排除或处理冲突后重新预览")
	}
	for source, hash := range p.hashes {
		path, _ := s.sourcePath(source)
		current, err := hashFile(path)
		if err != nil || current != hash {
			return Report{}, fault.New("REVISION_CONFLICT", "源文件已变化，请重新预览")
		}
	}
	revision, err := storage.Revision(ctx, s.db)
	if err != nil {
		return Report{}, err
	}
	if revision != p.report.Revision {
		return Report{}, fault.New("REVISION_CONFLICT", "目标绑定已变化，请重新预览")
	}
	backupPath, err := s.db.Snapshot(ctx, filepath.Join(s.dir, "backups"), "before-import-"+id+"-"+securefs.ID())
	if err != nil {
		return Report{}, err
	}
	p.report.Backup = filepath.Base(backupPath)
	now := time.Now().UTC()
	p.report.CommittedAt = &now
	maxPlayers, _ := s.policy()
	err = s.db.Transaction(ctx, func(tx storage.Querier) error {
		revision, err := storage.LockRevision(ctx, tx)
		if err != nil {
			return err
		}
		if revision != p.report.Revision {
			return fault.New("REVISION_CONFLICT", "目标绑定已变化，请重新预览")
		}
		for _, row := range p.report.Rows {
			if row.Status == "add" {
				if err := binding.Insert(ctx, tx, row.Record, maxPlayers); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "DELETE FROM bind_codes WHERE network_id=? AND player_name=?", row.Record.NetworkID, row.Record.Player.Name); err != nil {
					return err
				}
			}
		}
		if err := migrateExtendedData(ctx, tx, id, &p); err != nil {
			return err
		}
		if p.report.Added > 0 {
			if err := storage.BumpRevision(ctx, tx); err != nil {
				return err
			}
		}
		data, err := json.Marshal(p.report)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO import_jobs(id,digest,report,created_at) VALUES(?,?,?,?)", id, p.digest, data, now.UnixMilli())
		return err
	})
	if err != nil {
		return Report{}, err
	}
	delete(s.previews, id)
	return p.report, nil
}

func migrateExtendedData(ctx context.Context, tx storage.Querier, id string, p *preview) error {
	migratedStats := 0
	statsSQL := storage.SQLInsertIgnore(
		tx.Dialect(),
		"player_stats",
		[]string{"network_id", "player_name", "player_uuid", "identity_mode", "total_seconds", "session_started_at", "last_seen_at", "node_id", "boot_id"},
		[]string{"network_id", "player_name"},
	)
	for _, st := range p.stats {
		res, err := tx.ExecContext(ctx, statsSQL,
			st.NetworkID, st.PlayerName, st.PlayerUUID, st.IdentityMode, st.TotalSeconds, nil, st.LastSeenAt, "import", id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			migratedStats++
		}
	}
	migratedInv := 0
	invSQL := storage.SQLInsertIgnore(
		tx.Dialect(),
		"inventory_snapshots",
		[]string{"network_id", "server_id", "player_name", "player_uuid", "identity_mode", "captured_at", "format_version", "payload"},
		[]string{"network_id", "server_id", "player_name"},
	)
	for _, inv := range p.inventories {
		res, err := tx.ExecContext(ctx, invSQL,
			inv.NetworkID, inv.ServerID, inv.PlayerName, inv.PlayerUUID, inv.IdentityMode, inv.CapturedAt, 1, inv.Payload)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			migratedInv++
		}
	}
	p.report.StatsCount = migratedStats
	p.report.InventoriesCount = migratedInv
	return nil
}

// Restore only removes rows introduced by this job which still match their
// recorded identity and timestamps. Any subsequent edit aborts the whole undo.
func (s *Service) Restore(ctx context.Context, id string) (Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT report FROM import_jobs WHERE id=?", id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return Report{}, fault.New("NOT_FOUND", "导入任务不存在")
	}
	if err != nil {
		return Report{}, err
	}
	var report Report
	if err := json.Unmarshal(data, &report); err != nil {
		return Report{}, err
	}
	if report.RestoredAt != nil {
		return report, nil
	}
	backupPath, err := s.db.Snapshot(ctx, filepath.Join(s.dir, "backups"), "before-restore-"+id+"-"+securefs.ID())
	if err != nil {
		return Report{}, err
	}
	now := time.Now().UTC()
	report.RestoredAt = &now
	report.RestoreBackup = filepath.Base(backupPath)
	err = s.db.Transaction(ctx, func(tx storage.Querier) error {
		if _, err := storage.LockRevision(ctx, tx); err != nil {
			return err
		}
		changed := false
		for _, row := range report.Rows {
			if row.Status != "add" {
				continue
			}
			current, err := binding.Find(ctx, tx, row.Record.NetworkID, row.Record.Player.Name)
			if fault.Is(err, "NOT_FOUND") {
				continue
			}
			if err != nil {
				return err
			}
			if !equivalent(current, row.Record) || !current.CreatedAt.Equal(row.Record.CreatedAt) || !current.UpdatedAt.Equal(row.Record.UpdatedAt) {
				return fault.New("REVISION_CONFLICT", "导入记录已被后续业务修改，整批恢复已取消")
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM bindings WHERE network_id=? AND player_name=?", current.NetworkID, current.Player.Name); err != nil {
				return err
			}
			changed = true
		}
		if changed {
			if err := storage.BumpRevision(ctx, tx); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM player_stats WHERE node_id='import' AND boot_id=? AND session_started_at IS NULL", id); err != nil {
			return err
		}
		data, err := json.Marshal(report)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE import_jobs SET report=? WHERE id=?", data, id)
		return err
	})
	if err != nil {
		return Report{}, err
	}
	return report, nil
}

// Report returns the preview or committed report for the given import job ID.
func (s *Service) Report(ctx context.Context, id string) (Report, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.previews[id]; ok {
		return p.report, nil
	}
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT report FROM import_jobs WHERE id=?", id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return Report{}, fault.New("NOT_FOUND", "导入报告不存在")
	}
	if err != nil {
		return Report{}, err
	}
	var report Report
	err = json.Unmarshal(data, &report)
	return report, err
}

// Sources lists all uploaded SQLite import files in the workspace.
func (s *Service) Sources() ([]Upload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(filepath.Join(s.dir, "imports"))
	if err != nil {
		return nil, err
	}
	result := []Upload{}
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".sqlite")
		if !sourceID.MatchString(id) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		path, _ := s.sourcePath(id)
		hash, err := hashFile(path)
		if err != nil {
			return nil, err
		}
		result = append(result, Upload{ID: id, SHA256: hash, Size: info.Size()})
	}
	slices.SortFunc(result, func(a, b Upload) int { return strings.Compare(a.ID, b.ID) })
	return result, nil
}
