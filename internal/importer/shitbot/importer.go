package shitbot

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/binding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/fault"
	"github.com/ShitBot-Team/ShitBotUltra/internal/securefs"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

const MaxSourceBytes = 64 << 20
const maxRows = 20000

type Database = storage.Database
type Source struct {
	ID           string `json:"id"`
	NetworkID    string `json:"network_id"`
	IdentityMode string `json:"identity_mode"`
}
type Request struct {
	Sources            []Source `json:"sources"`
	Exclude            []string `json:"exclude"`
	IncludeStats       bool     `json:"include_stats,omitempty"`
	IncludeInventories bool     `json:"include_inventories,omitempty"`
	TargetServerID     string   `json:"target_server_id,omitempty"`
}
type Upload struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}
type Row struct {
	ID      string         `json:"id"`
	Sources []string       `json:"sources"`
	Record  binding.Record `json:"record"`
	Status  string         `json:"status"`
	Reason  string         `json:"reason,omitempty"`
}
type Report struct {
	ID               string     `json:"id"`
	Revision         int64      `json:"revision"`
	ExpiresAt        time.Time  `json:"expires_at"`
	Rows             []Row      `json:"rows"`
	Errors           []string   `json:"errors"`
	Warnings         []string   `json:"warnings,omitempty"`
	Ready            bool       `json:"ready"`
	Added            int        `json:"added"`
	Duplicates       int        `json:"duplicates"`
	Conflicts        int        `json:"conflicts"`
	Excluded         int        `json:"excluded"`
	StatsCount       int        `json:"stats_count,omitempty"`
	InventoriesCount int        `json:"inventories_count,omitempty"`
	Backup           string     `json:"backup,omitempty"`
	CommittedAt      *time.Time `json:"committed_at,omitempty"`
	RestoredAt       *time.Time `json:"restored_at,omitempty"`
	RestoreBackup    string     `json:"restore_backup,omitempty"`
}

type preview struct {
	report      Report
	hashes      map[string]string
	digest      string
	stats       []importedStat
	inventories []importedInventory
}
type Service struct {
	db         Database
	dir        string
	policyMu   sync.RWMutex
	maxPlayers int
	networks   map[string]string
	mu         sync.Mutex
	previews   map[string]preview
}

func New(db Database, dir string, maxPlayers int, networks map[string]string) *Service {
	copied := make(map[string]string, len(networks))
	for k, v := range networks {
		copied[k] = v
	}
	return &Service{db: db, dir: dir, maxPlayers: maxPlayers, networks: copied, previews: map[string]preview{}}
}

// UpdatePolicy atomically replaces the binding quota and known network identity modes.
func (s *Service) UpdatePolicy(maxPlayers int, networks map[string]string) {
	copied := make(map[string]string, len(networks))
	for k, v := range networks {
		copied[k] = v
	}
	s.policyMu.Lock()
	s.maxPlayers = maxPlayers
	s.networks = copied
	s.policyMu.Unlock()
}

func (s *Service) policy() (int, map[string]string) {
	s.policyMu.RLock()
	maxPlayers := s.maxPlayers
	networks := s.networks
	s.policyMu.RUnlock()
	return maxPlayers, networks
}

var sourceID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func (s *Service) sourcePath(id string) (string, error) {
	if !sourceID.MatchString(id) {
		return "", fault.New("INVALID_INPUT", "导入文件标识无效")
	}
	return filepath.Join(s.dir, "imports", id+".sqlite"), nil
}

func (s *Service) Upload(ctx context.Context, reader io.Reader) (Upload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(filepath.Join(s.dir, "imports"))
	if err != nil {
		return Upload{}, err
	}
	var size int64
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			size += info.Size()
		}
	}
	if len(entries) >= 64 || size >= 512<<20 {
		return Upload{}, fault.New("CAPACITY_EXCEEDED", "导入暂存空间已满，请删除不再需要的源文件")
	}
	id := securefs.ID()
	path, _ := s.sourcePath(id)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return Upload{}, err
	}
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(path)
		}
	}()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(reader, MaxSourceBytes+1))
	if err != nil {
		return Upload{}, err
	}
	if err := ctx.Err(); err != nil {
		return Upload{}, err
	}
	if n < 100 || n > MaxSourceBytes || size+n > 512<<20 {
		return Upload{}, fault.New("INVALID_INPUT", "源文件过小、超过 64 MiB 或超出暂存总量限制")
	}
	if err := f.Sync(); err != nil {
		return Upload{}, err
	}
	if err := f.Close(); err != nil {
		return Upload{}, err
	}
	ok = true
	return Upload{ID: id, SHA256: hex.EncodeToString(hash.Sum(nil)), Size: n}, nil
}

func (s *Service) DeleteSource(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path, err := s.sourcePath(id)
	if err != nil {
		return err
	}
	err = os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return fault.New("NOT_FOUND", "导入文件不存在")
	}
	return err
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxSourceBytes {
		return "", errors.New("invalid import source")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, io.LimitReader(f, MaxSourceBytes+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func readSource(ctx context.Context, path string, source Source) ([]Row, error) {
	db, err := sql.Open("sqlite", sqlite.DSN(path)+"?mode=ro&immutable=1&_pragma=query_only(1)&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var integrity string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&integrity); err != nil || integrity != "ok" {
		return nil, errors.New("源数据库损坏或不是一致性副本")
	}
	hasShitBot, err := tableExists(ctx, db, "shitbot_schema")
	if err != nil {
		return nil, err
	}
	if !hasShitBot {
		return readEasyBotSource(ctx, db, source)
	}
	var version int
	if err := db.QueryRowContext(ctx, "SELECT version FROM shitbot_schema WHERE schema_key='main'").Scan(&version); err != nil {
		return nil, errors.New("无法识别 ShitBot schema")
	}
	if version != 7 {
		return nil, fmt.Errorf("暂不支持 ShitBot schema %d，仅接受 schema 7 的一致性副本", version)
	}
	rows, err := db.QueryContext(ctx, "SELECT id,player_name,COALESCE(player_uuid,''),COALESCE(qq_id,''),created_at,updated_at FROM shitbot_bindings ORDER BY id LIMIT ?", maxRows+1)
	if err != nil {
		return nil, errors.New("ShitBot 白名单表结构无效")
	}
	defer rows.Close()
	result := []Row{}
	for rows.Next() {
		var id int64
		var name, uuid, qq string
		var created, updated int64
		if err := rows.Scan(&id, &name, &uuid, &qq, &created, &updated); err != nil {
			return nil, errors.New("白名单记录字段无效")
		}
		r := Row{ID: source.ID + ":" + fmt.Sprint(id), Sources: []string{source.ID}, Status: "add", Record: binding.Record{NetworkID: source.NetworkID, Player: bridge.Player{Name: name, UUID: strings.ToLower(uuid), IdentityMode: source.IdentityMode}, CreatedAt: time.UnixMilli(created).UTC(), UpdatedAt: time.UnixMilli(updated).UTC()}}
		if qq != "" {
			r.Record.Owner = &adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: qq}
			if !regexp.MustCompile(`^[1-9][0-9]{4,19}$`).MatchString(qq) {
				r.Status = "conflict"
				r.Reason = "QQ 数字身份无效"
			}
		}
		if err := binding.ValidatePlayer(r.Record.Player); err != nil {
			r.Status = "conflict"
			r.Reason = err.Error()
		}
		if created < 0 || updated < created || updated > time.Now().Add(24*time.Hour).UnixMilli() {
			r.Status = "conflict"
			r.Reason = "源记录时间戳无效"
		}
		result = append(result, r)
		if len(result) > maxRows {
			return nil, errors.New("源文件超过 20000 条记录")
		}
	}
	return result, rows.Err()
}
