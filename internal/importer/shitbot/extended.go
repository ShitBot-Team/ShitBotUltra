package shitbot

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/binding"
	"github.com/ShitBot-Team/ShitBotUltra/internal/storage/sqlite"
)

const (
	maxCompressedInventory   = 512 << 10
	maxDecompressedInventory = 2 << 20
)

var validLocalID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

type importedStat struct {
	NetworkID    string
	PlayerName   string
	PlayerUUID   string
	IdentityMode string
	TotalSeconds int64
	LastSeenAt   int64
}

type importedInventory struct {
	NetworkID    string
	ServerID     string
	PlayerName   string
	PlayerUUID   string
	IdentityMode string
	CapturedAt   int64
	Payload      []byte
}

func tableExists(ctx context.Context, db *sql.DB, table string) (bool, error) {
	var count int
	err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&count)
	return count > 0, err
}

func tableColumns(ctx context.Context, db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var def sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &def, &pk); err != nil {
			return nil, err
		}
		cols[strings.ToLower(name)] = true
	}
	return cols, rows.Err()
}

func firstCol(cols map[string]bool, candidates ...string) string {
	for _, c := range candidates {
		if cols[c] {
			return c
		}
	}
	return ""
}

func normalizeMillis(ts int64) int64 {
	if ts <= 0 {
		return time.Now().UTC().UnixMilli()
	}
	if ts < 100_000_000_000 {
		return ts * 1000
	}
	return ts
}

func decodeInventoryBlob(format int, raw []byte) ([]byte, error) {
	if format < 1 || format > 3 {
		return nil, fmt.Errorf("不支持的背包编码版本 %d", format)
	}
	if len(raw) == 0 || len(raw) > maxCompressedInventory {
		return nil, errors.New("背包压缩数据为空或超过 512 KiB 上限")
	}
	trimmed := bytes.TrimSpace(raw)
	var data []byte
	switch {
	case len(trimmed) > 0 && trimmed[0] == '{':
		if len(trimmed) > maxDecompressedInventory {
			return nil, errors.New("背包 JSON 数据超过 2 MiB 上限")
		}
		data = trimmed
	case len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b:
		gz, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, errors.New("GZIP 背包数据损坏")
		}
		defer gz.Close()
		out, err := io.ReadAll(io.LimitReader(gz, maxDecompressedInventory+1))
		if err != nil || len(out) > maxDecompressedInventory {
			return nil, errors.New("解压后背包数据无效或超过 2 MiB 上限")
		}
		data = bytes.TrimSpace(out)
	case len(raw) >= 2 && raw[0] == 0x78:
		zr, err := zlib.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, errors.New("Zlib 背包数据损坏")
		}
		defer zr.Close()
		out, err := io.ReadAll(io.LimitReader(zr, maxDecompressedInventory+1))
		if err != nil || len(out) > maxDecompressedInventory {
			return nil, errors.New("解压后背包数据无效或超过 2 MiB 上限")
		}
		data = bytes.TrimSpace(out)
	default:
		return nil, errors.New("未知背包数据压缩格式")
	}

	if len(data) == 0 || !json.Valid(data) {
		return nil, errors.New("背包快照不是有效的 JSON")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		return nil, errors.New("背包快照必须为 JSON 对象")
	}
	return data, nil
}

func readExtended(ctx context.Context, path string, source Source, targetServerID string, includeStats, includeInv bool) ([]importedStat, []importedInventory, []string, error) {
	if !includeStats && !includeInv {
		return nil, nil, nil, nil
	}
	db, err := sql.Open("sqlite", sqlite.DSN(path)+"?mode=ro&immutable=1&_pragma=query_only(1)&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, nil, nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	var stats []importedStat
	var inventories []importedInventory
	var warnings []string

	if includeStats {
		exists, err := tableExists(ctx, db, "shitbot_player_stats")
		if err != nil {
			return nil, nil, nil, err
		}
		if !exists {
			warnings = append(warnings, source.ID+": 未找到 shitbot_player_stats 表，已跳过玩家时长迁移")
		} else {
			cols, err := tableColumns(ctx, db, "shitbot_player_stats")
			if err != nil {
				return nil, nil, nil, err
			}
			secCol := firstCol(cols, "total_seconds", "play_time_seconds", "online_seconds", "playtime")
			seenCol := firstCol(cols, "last_seen_at", "updated_at", "last_login_at")
			if !cols["player_name"] || secCol == "" {
				warnings = append(warnings, source.ID+": shitbot_player_stats 缺少必要列，已跳过")
			} else {
				uuidExpr := "''"
				if cols["player_uuid"] {
					uuidExpr = "COALESCE(player_uuid,'')"
				}
				seenExpr := "0"
				if seenCol != "" {
					seenExpr = fmt.Sprintf("COALESCE(%s,0)", seenCol)
				}
				q := fmt.Sprintf("SELECT player_name,%s,COALESCE(%s,0),%s FROM shitbot_player_stats LIMIT ?", uuidExpr, secCol, seenExpr)
				rows, err := db.QueryContext(ctx, q, maxRows+1)
				if err != nil {
					return nil, nil, nil, err
				}
				for rows.Next() {
					var name, uuid string
					var secs, seen int64
					if err := rows.Scan(&name, &uuid, &secs, &seen); err != nil {
						rows.Close()
						return nil, nil, nil, err
					}
					if len(stats) >= maxRows {
						rows.Close()
						return nil, nil, nil, errors.New("统计迁移记录超过 20000 条上限")
					}
					p := bridge.Player{Name: name, UUID: strings.ToLower(uuid), IdentityMode: source.IdentityMode}
					if binding.ValidatePlayer(p) != nil || secs < 0 {
						warnings = append(warnings, source.ID+": 跳过无效玩家时长记录 "+name)
						continue
					}
					stats = append(stats, importedStat{
						NetworkID:    source.NetworkID,
						PlayerName:   p.Name,
						PlayerUUID:   p.UUID,
						IdentityMode: p.IdentityMode,
						TotalSeconds: secs,
						LastSeenAt:   normalizeMillis(seen),
					})
				}
				if err := rows.Err(); err != nil {
					rows.Close()
					return nil, nil, nil, err
				}
				rows.Close()
			}
		}
	}

	if includeInv {
		exists, err := tableExists(ctx, db, "shitbot_inventory_snapshots")
		if err != nil {
			return nil, nil, nil, err
		}
		if !exists {
			warnings = append(warnings, source.ID+": 未找到 shitbot_inventory_snapshots 表，已跳过背包快照迁移")
		} else {
			cols, err := tableColumns(ctx, db, "shitbot_inventory_snapshots")
			if err != nil {
				return nil, nil, nil, err
			}
			fmtCol := firstCol(cols, "format_version", "codec", "version")
			blobCol := firstCol(cols, "payload", "data", "snapshot")
			atCol := firstCol(cols, "captured_at", "updated_at", "created_at")
			if !cols["player_name"] || blobCol == "" {
				warnings = append(warnings, source.ID+": shitbot_inventory_snapshots 缺少必要列，已跳过")
			} else {
				uuidExpr := "''"
				if cols["player_uuid"] {
					uuidExpr = "COALESCE(player_uuid,'')"
				}
				serverExpr := "''"
				if cols["server_id"] {
					serverExpr = "COALESCE(server_id,'')"
				}
				fmtExpr := "1"
				if fmtCol != "" {
					fmtExpr = fmt.Sprintf("COALESCE(%s,1)", fmtCol)
				}
				atExpr := "0"
				if atCol != "" {
					atExpr = fmt.Sprintf("COALESCE(%s,0)", atCol)
				}
				q := fmt.Sprintf("SELECT player_name,%s,%s,%s,%s,%s FROM shitbot_inventory_snapshots LIMIT ?", uuidExpr, serverExpr, fmtExpr, atExpr, blobCol)
				rows, err := db.QueryContext(ctx, q, maxRows+1)
				if err != nil {
					return nil, nil, nil, err
				}
				for rows.Next() {
					var name, uuid, rowServer string
					var format int
					var at int64
					var raw []byte
					if err := rows.Scan(&name, &uuid, &rowServer, &format, &at, &raw); err != nil {
						rows.Close()
						return nil, nil, nil, err
					}
					if len(inventories) >= maxRows {
						rows.Close()
						return nil, nil, nil, errors.New("背包快照迁移记录超过 20000 条上限")
					}
					srv := strings.TrimSpace(targetServerID)
					if srv == "" {
						srv = strings.TrimSpace(rowServer)
					}
					if !validLocalID.MatchString(srv) {
						warnings = append(warnings, source.ID+": 背包快照缺乏有效的目标服务器 ID，跳过 "+name)
						continue
					}
					p := bridge.Player{Name: name, UUID: strings.ToLower(uuid), IdentityMode: source.IdentityMode}
					if binding.ValidatePlayer(p) != nil {
						warnings = append(warnings, source.ID+": 跳过无效玩家身份的背包 "+name)
						continue
					}
					decoded, err := decodeInventoryBlob(format, raw)
					if err != nil {
						warnings = append(warnings, fmt.Sprintf("%s: 跳过玩家 %s 背包（%v）", source.ID, name, err))
						continue
					}
					inventories = append(inventories, importedInventory{
						NetworkID:    source.NetworkID,
						ServerID:     srv,
						PlayerName:   p.Name,
						PlayerUUID:   p.UUID,
						IdentityMode: p.IdentityMode,
						CapturedAt:   normalizeMillis(at),
						Payload:      slices.Clone(decoded),
					})
				}
				if err := rows.Err(); err != nil {
					rows.Close()
					return nil, nil, nil, err
				}
				rows.Close()
			}
		}
	}

	return stats, inventories, warnings, nil
}
