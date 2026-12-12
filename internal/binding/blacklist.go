package binding

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

type BlacklistEntry struct {
	NetworkID  string            `json:"network_id"`
	PlayerName string            `json:"player_name"`
	PlayerUUID string            `json:"player_uuid,omitempty"`
	Reason     string            `json:"reason,omitempty"`
	Operator   *adapter.Identity `json:"operator,omitempty"`
	CreatedAt  time.Time         `json:"created_at"`
}

func (s *Service) isBlacklisted(ctx context.Context, q storage.Querier, network, name, uuid string) (bool, string, error) {
	var reason string
	err := q.QueryRowContext(ctx, "SELECT reason FROM blacklist WHERE network_id=? AND player_name=?", network, name).Scan(&reason)
	if err == nil {
		return true, reason, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, "", err
	}
	uuid = strings.ToLower(strings.TrimSpace(uuid))
	if uuid != "" {
		err = q.QueryRowContext(ctx, "SELECT reason FROM blacklist WHERE network_id=? AND player_uuid=?", network, uuid).Scan(&reason)
		if err == nil {
			return true, reason, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return false, "", err
		}
	}
	return false, "", nil
}

func (s *Service) AddBlacklist(ctx context.Context, entry BlacklistEntry) (BlacklistEntry, error) {
	if !utf8.ValidString(entry.PlayerName) || strings.TrimSpace(entry.PlayerName) != entry.PlayerName || entry.PlayerName == "" || utf8.RuneCountInString(entry.PlayerName) > 64 || strings.ContainsFunc(entry.PlayerName, unicode.IsControl) {
		return BlacklistEntry{}, fault.New("INVALID_PLAYER", "玩家名为空、过长或含控制字符")
	}
	if entry.NetworkID == "" {
		return BlacklistEntry{}, fault.New("INVALID_INPUT", "缺少目标群组或网络 ID")
	}
	entry.PlayerUUID = strings.ToLower(strings.TrimSpace(entry.PlayerUUID))
	if entry.PlayerUUID != "" && !uuidPattern.MatchString(entry.PlayerUUID) {
		return BlacklistEntry{}, fault.New("INVALID_PLAYER", "玩家 UUID 格式无效")
	}
	if utf8.RuneCountInString(entry.Reason) > 200 || strings.ContainsFunc(entry.Reason, unicode.IsControl) {
		return BlacklistEntry{}, fault.New("INVALID_INPUT", "封禁原因过长或含控制字符")
	}
	var op adapter.Identity
	if entry.Operator != nil {
		op = *entry.Operator
		if err := op.Validate(); err != nil {
			return BlacklistEntry{}, fault.New("INVALID_INPUT", "操作者身份无效")
		}
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}

	err := s.db.Transaction(ctx, func(tx storage.Querier) error {
		if _, err := storage.LockRevision(ctx, tx); err != nil {
			return err
		}
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM blacklist WHERE network_id=? AND player_name=?", entry.NetworkID, entry.PlayerName).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			_, err := tx.ExecContext(ctx, "UPDATE blacklist SET player_uuid=?,reason=?,platform=?,scope=?,user_id=?,created_at=? WHERE network_id=? AND player_name=?",
				entry.PlayerUUID, entry.Reason, op.Platform, op.Scope, op.ID, entry.CreatedAt.UnixMilli(), entry.NetworkID, entry.PlayerName)
			return err
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO blacklist(network_id,player_name,player_uuid,reason,platform,scope,user_id,created_at) VALUES(?,?,?,?,?,?,?,?)",
			entry.NetworkID, entry.PlayerName, entry.PlayerUUID, entry.Reason, op.Platform, op.Scope, op.ID, entry.CreatedAt.UnixMilli())
		return err
	})
	return entry, err
}

func (s *Service) RemoveBlacklist(ctx context.Context, network, name string) error {
	if network == "" || name == "" {
		return fault.New("INVALID_INPUT", "参数无效")
	}
	return s.db.Transaction(ctx, func(tx storage.Querier) error {
		if _, err := storage.LockRevision(ctx, tx); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, "DELETE FROM blacklist WHERE network_id=? AND player_name=?", network, name)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return fault.New("NOT_FOUND", "黑名单中不存在该玩家")
		}
		return err
	})
}

func (s *Service) ListBlacklist(ctx context.Context, network string, limit, offset int) ([]BlacklistEntry, error) {
	if limit < 1 || limit > 1000 || offset < 0 {
		return nil, fault.New("INVALID_INPUT", "分页参数无效")
	}
	rows, err := s.db.QueryContext(ctx, "SELECT network_id,player_name,player_uuid,reason,platform,scope,user_id,created_at FROM blacklist WHERE network_id=? ORDER BY created_at DESC, player_name LIMIT ? OFFSET ?", network, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []BlacklistEntry{}
	for rows.Next() {
		var entry BlacklistEntry
		var op adapter.Identity
		var created int64
		if err := rows.Scan(&entry.NetworkID, &entry.PlayerName, &entry.PlayerUUID, &entry.Reason, &op.Platform, &op.Scope, &op.ID, &created); err != nil {
			return nil, err
		}
		if op.Platform != "" {
			entry.Operator = &op
		}
		entry.CreatedAt = time.UnixMilli(created).UTC()
		items = append(items, entry)
	}
	return items, rows.Err()
}
