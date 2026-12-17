package localdb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Prefs 是某个笔记库某一天在数据库中的偏好记录。
type Prefs struct {
	Folded   []string
	Expanded bool
	Ignored  bool
}

// Patch 只更新非 nil 字段，保留显式 false 与空列表。
type Patch struct {
	Folded   *[]string
	Expanded *bool
	Ignored  *bool
}

// ErrClosed 表示数据库连接已关闭或未打开。
var ErrClosed = errors.New("数据库已关闭")

func (d *DB) handle() (*sql.DB, error) {
	if d == nil || d.db == nil {
		return nil, ErrClosed
	}
	return d.db, nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func encodeFolded(folded []string) (string, error) {
	if folded == nil {
		folded = []string{}
	}
	raw, err := json.Marshal(folded)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

var ErrInvalidFolded = errors.New("折叠偏好记录损坏")

func decodeFolded(raw string) ([]string, error) {
	var folded []string
	if err := json.Unmarshal([]byte(raw), &folded); err != nil {
		return nil, fmt.Errorf("解析折叠偏好: %w", err)
	}
	if folded == nil {
		folded = []string{}
	}
	return folded, nil
}

// ReadPrefs 读取指定库摘要与日期的偏好；无记录时 ok 为 false。
func (d *DB) ReadPrefs(ctx context.Context, hash, day string) (Prefs, bool, error) {
	db, err := d.handle()
	if err != nil {
		return Prefs{}, false, err
	}
	var foldedJSON string
	var expanded, ignored int
	err = db.QueryRowContext(ctx,
		`SELECT folded_json, expanded, ignored FROM day_prefs WHERE vault_hash = ? AND day = ?`, hash, day).
		Scan(&foldedJSON, &expanded, &ignored)
	if errors.Is(err, sql.ErrNoRows) {
		return Prefs{}, false, nil
	}
	if err != nil {
		return Prefs{}, false, fmt.Errorf("读取偏好: %w", classifyDBError(d.path, err))
	}
	folded, err := decodeFolded(foldedJSON)
	if err != nil {
		return Prefs{Expanded: expanded != 0, Ignored: ignored != 0}, true, fmt.Errorf("%w: %w", ErrInvalidFolded, err)
	}
	return Prefs{Folded: folded, Expanded: expanded != 0, Ignored: ignored != 0}, true, nil
}

// PatchPrefs 原子地逐字段更新偏好；某字段为 nil 时保留数据库中的原值。
// 行不存在时以默认值补全未指定字段。
func (d *DB) PatchPrefs(ctx context.Context, hash, day string, p Patch) error {
	db, err := d.handle()
	if err != nil {
		return err
	}
	if p.Folded == nil && p.Expanded == nil && p.Ignored == nil {
		return nil
	}
	insertFolded, setFolded := "[]", false
	if p.Folded != nil {
		encoded, err := encodeFolded(*p.Folded)
		if err != nil {
			return fmt.Errorf("保存偏好: %w", err)
		}
		insertFolded, setFolded = encoded, true
	}
	insertExpanded, setExpanded := 0, false
	if p.Expanded != nil {
		insertExpanded, setExpanded = boolInt(*p.Expanded), true
	}
	insertIgnored, setIgnored := 0, false
	if p.Ignored != nil {
		insertIgnored, setIgnored = boolInt(*p.Ignored), true
	}
	_, err = db.ExecContext(ctx, `
INSERT INTO day_prefs(vault_hash, day, folded_json, expanded, ignored)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT(vault_hash, day) DO UPDATE SET
  folded_json = CASE WHEN ? THEN excluded.folded_json ELSE day_prefs.folded_json END,
  expanded = CASE WHEN ? THEN excluded.expanded ELSE day_prefs.expanded END,
  ignored = CASE WHEN ? THEN excluded.ignored ELSE day_prefs.ignored END`,
		hash, day, insertFolded, insertExpanded, insertIgnored,
		boolInt(setFolded), boolInt(setExpanded), boolInt(setIgnored))
	if err != nil {
		return fmt.Errorf("保存偏好: %w", classifyDBError(d.path, err))
	}
	return nil
}

// ImportPrefs 仅在 (hash, day) 缺失时插入旧偏好，已有新记录保持不变。
func (d *DB) ImportPrefs(ctx context.Context, hash, day string, p Prefs) error {
	db, err := d.handle()
	if err != nil {
		return err
	}
	folded, err := encodeFolded(p.Folded)
	if err != nil {
		return fmt.Errorf("导入偏好: %w", err)
	}
	_, err = db.ExecContext(ctx, `
INSERT INTO day_prefs(vault_hash, day, folded_json, expanded, ignored)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT(vault_hash, day) DO NOTHING`,
		hash, day, folded, boolInt(p.Expanded), boolInt(p.Ignored))
	if err != nil {
		return fmt.Errorf("导入偏好: %w", classifyDBError(d.path, err))
	}
	return nil
}
