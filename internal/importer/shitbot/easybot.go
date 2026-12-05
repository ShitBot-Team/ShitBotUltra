package shitbot

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	bridge "github.com/ShitBot-Team/ShitBotUltra/api/bridge/v1"
	"github.com/ShitBot-Team/ShitBotUltra/internal/binding"
	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

var (
	easybotSafeIdent  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	easybotQQNumeric  = regexp.MustCompile(`^[1-9][0-9]{4,19}$`)
)

func quoteIdent(name string) (string, error) {
	if !easybotSafeIdent.MatchString(name) {
		return "", errors.New("源表或字段标识包含非法字符")
	}
	return `"` + name + `"`, nil
}

func findTableCaseInsensitive(ctx context.Context, db *sql.DB, target string) (string, bool, error) {
	rows, err := db.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type='table' ORDER BY name LIMIT 256")
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return "", false, err
		}
		if strings.EqualFold(name, target) {
			return name, true, nil
		}
	}
	return "", false, rows.Err()
}

func actualTableColumns(ctx context.Context, db *sql.DB, table string) (map[string]string, error) {
	quoted, err := quoteIdent(table)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, "PRAGMA table_info("+quoted+")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]string{}
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var def sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &def, &pk); err != nil {
			return nil, err
		}
		cols[strings.ToLower(name)] = name
	}
	return cols, rows.Err()
}

func findEasyBotJoinTable(ctx context.Context, db *sql.DB, playerTbl, socialTbl string) (joinTbl, playerFKCol, socialFKCol string, found bool, err error) {
	rows, err := db.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type='table' ORDER BY name LIMIT 128")
	if err != nil {
		return "", "", "", false, err
	}
	var tables []string
	for rows.Next() {
		var name string
		if scanErr := rows.Scan(&name); scanErr != nil {
			rows.Close()
			return "", "", "", false, scanErr
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", "", "", false, err
	}
	rows.Close()

	for _, tbl := range tables {
		if strings.EqualFold(tbl, playerTbl) || strings.EqualFold(tbl, socialTbl) || strings.HasPrefix(tbl, "sqlite_") || strings.HasPrefix(tbl, "__EF") {
			continue
		}
		if !easybotSafeIdent.MatchString(tbl) {
			continue
		}
		cols, colErr := actualTableColumns(ctx, db, tbl)
		if colErr != nil {
			continue
		}
		socialCol := cols["socialaccountsid"]
		if socialCol == "" {
			socialCol = cols["socialaccountid"]
		}
		playerCol := cols["usersid"]
		if playerCol == "" {
			playerCol = cols["playersid"]
		}
		if playerCol == "" {
			playerCol = cols["playerid"]
		}
		if socialCol != "" && playerCol != "" {
			return tbl, playerCol, socialCol, true, nil
		}
	}
	return "", "", "", false, nil
}

func readEasyBotSource(ctx context.Context, db *sql.DB, source Source) ([]Row, error) {
	playerTbl, hasPlayer, err := findTableCaseInsensitive(ctx, db, "Player")
	if err != nil {
		return nil, err
	}
	socialTbl, hasSocial, err := findTableCaseInsensitive(ctx, db, "SocialAccount")
	if err != nil {
		return nil, err
	}
	if !hasPlayer || !hasSocial {
		return nil, errors.New("无法识别导入源 schema（仅支持 ShitBot schema 7 或 EasyBot SQLite 一致性副本）")
	}

	pCols, err := actualTableColumns(ctx, db, playerTbl)
	if err != nil {
		return nil, err
	}
	sCols, err := actualTableColumns(ctx, db, socialTbl)
	if err != nil {
		return nil, err
	}
	pIDCol := pCols["id"]
	pNameCol := pCols["name"]
	pUUIDCol := pCols["uuid"]
	pCreatedCol := pCols["createdtime"]
	pUpdatedCol := pCols["lastupdatedtime"]
	sIDCol := sCols["id"]
	sPlatCol := sCols["platform"]
	sUIDCol := sCols["uuid"]
	if pIDCol == "" || pNameCol == "" || pCreatedCol == "" || pUpdatedCol == "" || sIDCol == "" || sPlatCol == "" || sUIDCol == "" {
		return nil, errors.New("EasyBot Player 或 SocialAccount 表缺少必要列")
	}

	qPlayerTbl, err := quoteIdent(playerTbl)
	if err != nil {
		return nil, err
	}
	qSocialTbl, err := quoteIdent(socialTbl)
	if err != nil {
		return nil, err
	}
	uuidExpr := "''"
	if pUUIDCol != "" {
		qUUID, qErr := quoteIdent(pUUIDCol)
		if qErr != nil {
			return nil, qErr
		}
		uuidExpr = "COALESCE(p." + qUUID + ",'')"
	}

	qpID, _ := quoteIdent(pIDCol)
	qpName, _ := quoteIdent(pNameCol)
	qpCreated, _ := quoteIdent(pCreatedCol)
	qpUpdated, _ := quoteIdent(pUpdatedCol)
	qsID, _ := quoteIdent(sIDCol)
	qsPlat, _ := quoteIdent(sPlatCol)
	qsUID, _ := quoteIdent(sUIDCol)

	var query string
	if joinTbl, jPlayerCol, jSocialCol, ok, jErr := findEasyBotJoinTable(ctx, db, playerTbl, socialTbl); jErr != nil {
		return nil, jErr
	} else if ok {
		qJoinTbl, _ := quoteIdent(joinTbl)
		qjPlayer, _ := quoteIdent(jPlayerCol)
		qjSocial, _ := quoteIdent(jSocialCol)
		query = fmt.Sprintf(
			`SELECT p.%s, p.%s, %s, p.%s, p.%s, COALESCE(s.%s,''), COALESCE(s.%s,'')
			 FROM %s p
			 LEFT JOIN %s j ON j.%s = p.%s
			 LEFT JOIN %s s ON s.%s = j.%s
			 ORDER BY p.%s, s.%s LIMIT ?`,
			qpID, qpName, uuidExpr, qpCreated, qpUpdated, qsPlat, qsUID,
			qPlayerTbl, qJoinTbl, qjPlayer, qpID, qSocialTbl, qsID, qjSocial, qpID, qsID,
		)
	} else if fkCol := pCols["socialaccountid"]; fkCol != "" {
		qFK, err := quoteIdent(fkCol)
		if err != nil {
			return nil, err
		}
		query = fmt.Sprintf(
			`SELECT p.%s, p.%s, %s, p.%s, p.%s, COALESCE(s.%s,''), COALESCE(s.%s,'')
			 FROM %s p
			 LEFT JOIN %s s ON s.%s = p.%s
			 ORDER BY p.%s LIMIT ?`,
			qpID, qpName, uuidExpr, qpCreated, qpUpdated, qsPlat, qsUID,
			qPlayerTbl, qSocialTbl, qsID, qFK, qpID,
		)
	} else {
		query = fmt.Sprintf(
			`SELECT p.%s, p.%s, %s, p.%s, p.%s, '', '' FROM %s p ORDER BY p.%s LIMIT ?`,
			qpID, qpName, uuidExpr, qpCreated, qpUpdated, qPlayerTbl, qpID,
		)
	}

	rows, err := db.QueryContext(ctx, query, maxRows+1)
	if err != nil {
		return nil, errors.New("读取 EasyBot 数据表失败：" + err.Error())
	}
	defer rows.Close()

	nowUpper := time.Now().Add(24 * time.Hour)
	result := []Row{}
	seq := 0
	for rows.Next() {
		seq++
		var id int64
		var name, uuid, platform, socialUID string
		var createdRaw, updatedRaw any
		if err := rows.Scan(&id, &name, &uuid, &createdRaw, &updatedRaw, &platform, &socialUID); err != nil {
			return nil, errors.New("EasyBot 记录字段无效")
		}
		created, cOK := parseEasyBotTimestamp(createdRaw)
		updated, uOK := parseEasyBotTimestamp(updatedRaw)

		r := Row{
			ID:      fmt.Sprintf("%s:eb-%d-%d", source.ID, id, seq),
			Sources: []string{source.ID},
			Status:  "add",
			Record: binding.Record{
				NetworkID: source.NetworkID,
				Player: bridge.Player{
					Name:         name,
					UUID:         strings.ToLower(uuid),
					IdentityMode: source.IdentityMode,
				},
				CreatedAt: created,
				UpdatedAt: updated,
			},
		}

		uid := strings.TrimSpace(socialUID)
		if uid != "" {
			owner, reason := mapEasyBotSocial(platform, uid)
			if owner != nil {
				r.Record.Owner = owner
			} else if reason != "" {
				r.Status = "conflict"
				r.Reason = reason
			}
		}

		if err := binding.ValidatePlayer(r.Record.Player); err != nil {
			r.Status = "conflict"
			r.Reason = err.Error()
		} else if !cOK || !uOK || created.UnixMilli() < 0 || updated.Before(created) || updated.After(nowUpper) {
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

func mapEasyBotSocial(platform, uid string) (*adapter.Identity, string) {
	norm := strings.ToLower(strings.TrimSpace(platform))
	switch norm {
	case "", "qq", "onebot", "onebot11", "onebot.v11", "napcat", "lagrange", "llonebot", "milky", "icqq", "mirai":
		if !easybotQQNumeric.MatchString(uid) {
			return nil, "QQ 数字身份无效"
		}
		return &adapter.Identity{Platform: "qq.numeric", Scope: "global", ID: uid}, ""
	default:
		return nil, fmt.Sprintf("平台身份 %q (%s) 需要应用作用域隔离，不能自动归并，请人工处理或排除", platform, uid)
	}
}

func parseEasyBotTimestamp(raw any) (time.Time, bool) {
	switch v := raw.(type) {
	case time.Time:
		if v.IsZero() {
			return time.Time{}, false
		}
		return v.UTC(), true
	case int64:
		if v <= 0 {
			return time.Time{}, false
		}
		return time.UnixMilli(normalizeMillis(v)).UTC(), true
	case float64:
		if v <= 0 {
			return time.Time{}, false
		}
		return time.UnixMilli(normalizeMillis(int64(v))).UTC(), true
	case []byte:
		return parseEasyBotTimeString(string(v))
	case string:
		return parseEasyBotTimeString(v)
	default:
		return time.Time{}, false
	}
}

func parseEasyBotTimeString(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "0001-") {
		return time.Time{}, false
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n <= 0 {
			return time.Time{}, false
		}
		return time.UnixMilli(normalizeMillis(n)).UTC(), true
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			if t.Year() <= 1 {
				return time.Time{}, false
			}
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}
