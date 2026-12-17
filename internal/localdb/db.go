// Package localdb 管理 Deck 固定的 SQLite 数据库 ~/.desk/deck.db。
//
// 打开协议只接受 Deck 自己初始化的数据库：缺失时在同目录临时文件初始化并
// 排他发布；已有文件先只读检查文件头、quick_check、应用标识、版本与表结构，
// 合法空库在有界写事务中初始化，非法文件保持原样不重建。
package localdb

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	_ "modernc.org/sqlite"
)

// 数据库打开或识别失败分类。
var (
	ErrDir       = errors.New("数据库路径是目录")
	ErrSymlink   = errors.New("数据库路径是软链")
	ErrEmpty     = errors.New("数据库文件为空")
	ErrNotSQLite = errors.New("文件不是 SQLite 数据库")
	ErrCorrupt   = errors.New("数据库已损坏")
	ErrForeign   = errors.New("无法识别的非 Deck 数据库")
	ErrVersion   = errors.New("数据库版本不受支持")
	ErrReadOnly  = errors.New("数据库不可写")
	ErrLocked    = errors.New("数据库被锁定")
)

const (
	dbFileMode = 0o600
	dbDirMode  = 0o700
	// busyTimeoutMS 刻意保持较短，锁定失败交给上层数据库降级路径处理。
	busyTimeoutMS = 500
)

var sqliteHeader = []byte("SQLite format 3\x00")

// DB 是打开的受管数据库；底层 *sql.DB 不向外暴露。
type DB struct {
	db   *sql.DB
	path string
}

// Path 返回受管数据库在指定配置目录中的固定位置。
func Path(dir string) string { return filepath.Join(dir, "deck.db") }

// Close 关闭数据库连接；可重复调用。
func (d *DB) Close() error {
	if d == nil || d.db == nil {
		return nil
	}
	err := d.db.Close()
	d.db = nil
	return err
}

type dbState int

const (
	stateEmpty dbState = iota
	stateReady
)

type queryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Open 打开或初始化 dir/deck.db。拒绝目录、软链、零字节、损坏、
// 无法识别的非空库与过高版本，拒绝时不修改已有文件。
func Open(ctx context.Context, dir string) (*DB, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("数据库目录为空")
	}
	path := Path(dir)
	for attempt := 0; attempt < 5; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			if err := createInitial(ctx, dir, path); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("检查数据库 %s: %w", path, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: %s", ErrSymlink, path)
		}
		if info.IsDir() {
			return nil, fmt.Errorf("%w: %s", ErrDir, path)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%w: %s 不是普通文件", ErrNotSQLite, path)
		}
		if info.Size() == 0 {
			return nil, fmt.Errorf("%w: %s", ErrEmpty, path)
		}
		state, err := inspectReadOnly(ctx, path)
		if err != nil {
			return nil, err
		}
		switch state {
		case stateEmpty:
			if err := initializeExisting(ctx, path); err != nil {
				return nil, err
			}
			continue
		case stateReady:
			return openManaged(ctx, path)
		}
	}
	return nil, fmt.Errorf("数据库初始化竞争未能收敛: %s", path)
}

func buildDSN(path, mode string) string {
	// 通过 net/url 编码路径，确保空格、中文、?、# 等字符仍指向同一文件。
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	u.RawQuery = fmt.Sprintf("mode=%s&_pragma=busy_timeout(%d)", mode, busyTimeoutMS)
	return u.String()
}

func openSQLite(ctx context.Context, path, mode string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("解析数据库路径 %s: %w", path, err)
	}
	db, err := sql.Open("sqlite", buildDSN(abs, mode))
	if err != nil {
		return nil, fmt.Errorf("打开数据库 %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, classifyDBError(path, err)
	}
	return db, nil
}

func classifyDBError(path string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	for _, known := range []error{ErrLocked, ErrReadOnly, ErrCorrupt, ErrForeign, ErrVersion, ErrNotSQLite, ErrEmpty, ErrDir, ErrSymlink} {
		if errors.Is(err, known) {
			return err
		}
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "locked") || strings.Contains(msg, "busy"):
		return fmt.Errorf("%w: %s: %v", ErrLocked, path, err)
	case strings.Contains(msg, "readonly") || strings.Contains(msg, "read-only") ||
		strings.Contains(msg, "read only") || strings.Contains(msg, "permission denied"):
		return fmt.Errorf("%w: %s: %v", ErrReadOnly, path, err)
	case strings.Contains(msg, "not a database") || strings.Contains(msg, "malformed") ||
		strings.Contains(msg, "corrupt"):
		return fmt.Errorf("%w: %s: %v", ErrCorrupt, path, err)
	default:
		return fmt.Errorf("数据库 %s: %w", path, err)
	}
}

func checkHeader(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if isReadOnlyError(err) {
			return fmt.Errorf("%w: %s: %v", ErrReadOnly, path, err)
		}
		return fmt.Errorf("打开数据库 %s: %w", path, err)
	}
	defer f.Close()
	head := make([]byte, len(sqliteHeader))
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("读取数据库 %s: %w", path, err)
	}
	if n != len(sqliteHeader) || !bytes.Equal(head, sqliteHeader) {
		return fmt.Errorf("%w: %s", ErrNotSQLite, path)
	}
	return nil
}

func quickCheck(ctx context.Context, db queryer, path string) error {
	rows, err := db.QueryContext(ctx, "PRAGMA quick_check")
	if err != nil {
		return classifyDBError(path, err)
	}
	defer rows.Close()
	count := 0
	bad := ""
	for rows.Next() {
		var msg string
		if err := rows.Scan(&msg); err != nil {
			return classifyDBError(path, err)
		}
		count++
		if msg != "ok" && bad == "" {
			bad = msg
		}
	}
	if err := rows.Err(); err != nil {
		return classifyDBError(path, err)
	}
	if count == 0 {
		return fmt.Errorf("%w: %s: quick_check 无结果", ErrCorrupt, path)
	}
	if bad != "" {
		return fmt.Errorf("%w: %s: %s", ErrCorrupt, path, bad)
	}
	return nil
}

func inspectReadOnly(ctx context.Context, path string) (dbState, error) {
	if err := checkHeader(path); err != nil {
		return 0, err
	}
	db, err := openSQLite(ctx, path, "ro")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	// 另一连接可能正在初始化空库。用同一快照读取文件标识、版本和表结构，
	// 避免把提交前的空库标识与提交后的 Deck 表混在一起。
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return 0, classifyDBError(path, err)
	}
	defer tx.Rollback()
	if err := quickCheck(ctx, tx, path); err != nil {
		return 0, err
	}
	return classify(ctx, tx, path)
}

func userObjects(ctx context.Context, q queryer) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT type, name FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var typ, name string
		if err := rows.Scan(&typ, &name); err != nil {
			return nil, err
		}
		out = append(out, typ+":"+name)
	}
	return out, rows.Err()
}

func classify(ctx context.Context, q queryer, path string) (dbState, error) {
	var app, version int
	if err := q.QueryRowContext(ctx, "PRAGMA application_id").Scan(&app); err != nil {
		return 0, classifyDBError(path, err)
	}
	if err := q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, classifyDBError(path, err)
	}
	objects, err := userObjects(ctx, q)
	if err != nil {
		return 0, classifyDBError(path, err)
	}
	switch {
	case app == 0 && version == 0:
		if len(objects) != 0 {
			return 0, fmt.Errorf("%w: %s 含有其他应用的表或对象", ErrForeign, path)
		}
		return stateEmpty, nil
	case app == appID:
		if version > schemaVersion {
			return 0, fmt.Errorf("%w: %s 版本 %d 高于支持的 %d", ErrVersion, path, version, schemaVersion)
		}
		if version != schemaVersion {
			return 0, fmt.Errorf("%w: %s 版本 %d 无法识别", ErrForeign, path, version)
		}
		if err := validateSchema(ctx, q, path, objects); err != nil {
			return 0, err
		}
		return stateReady, nil
	default:
		return 0, fmt.Errorf("%w: %s (application_id=0x%x)", ErrForeign, path, app)
	}
}

func validateSchema(ctx context.Context, q queryer, path string, objects []string) error {
	want := make([]string, 0, len(schemaTables))
	for _, table := range schemaTables {
		want = append(want, "table:"+table.name)
	}
	slices.Sort(want)
	if !slices.Equal(objects, want) {
		return fmt.Errorf("%w: %s 表结构不匹配", ErrForeign, path)
	}
	for _, table := range schemaTables {
		rows, err := q.QueryContext(ctx, "PRAGMA table_info("+table.name+")")
		if err != nil {
			return classifyDBError(path, err)
		}
		var got []schemaColumn
		for rows.Next() {
			var cid, notNull, pk int
			var name, typ string
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
				rows.Close()
				return classifyDBError(path, err)
			}
			got = append(got, schemaColumn{name: name, typ: typ, notNull: notNull == 1, pk: pk})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return classifyDBError(path, err)
		}
		rows.Close()
		if len(got) != len(table.columns) {
			return fmt.Errorf("%w: %s 表 %s 列数不匹配", ErrForeign, path, table.name)
		}
		for i := range table.columns {
			if !sameColumn(got[i], table.columns[i]) {
				return fmt.Errorf("%w: %s 表 %s 列 %s 不匹配", ErrForeign, path, table.name, table.columns[i].name)
			}
		}
	}
	return nil
}

func applySchema(ctx context.Context, q queryer, path string) error {
	if _, err := q.ExecContext(ctx, fmt.Sprintf("PRAGMA application_id = %d", appID)); err != nil {
		return classifyDBError(path, err)
	}
	if _, err := q.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
		return classifyDBError(path, err)
	}
	for _, stmt := range schemaStatements {
		if _, err := q.ExecContext(ctx, stmt); err != nil {
			return classifyDBError(path, err)
		}
	}
	return nil
}

func createSchema(ctx context.Context, db *sql.DB, path string) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return classifyDBError(path, err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return classifyDBError(path, err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()
	if err := applySchema(ctx, conn, path); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return classifyDBError(path, err)
	}
	committed = true
	return nil
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// createInitial 在目标缺失时于同目录临时文件初始化，同步关闭后排他发布。
// 竞争失败（目标已被其他进程发布）返回 nil，由 Open 重新检查胜出文件。
func createInitial(ctx context.Context, dir, path string) error {
	if err := os.MkdirAll(dir, dbDirMode); err != nil {
		if isReadOnlyError(err) {
			return fmt.Errorf("%w: 目录 %s 不可写: %v", ErrReadOnly, dir, err)
		}
		return fmt.Errorf("创建数据库目录 %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".deck.db-*.tmp")
	if err != nil {
		if isReadOnlyError(err) {
			return fmt.Errorf("%w: 目录 %s 不可写: %v", ErrReadOnly, dir, err)
		}
		return fmt.Errorf("创建数据库临时文件: %w", err)
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("关闭数据库临时文件: %w", err)
	}
	defer os.Remove(tmpName)
	defer os.Remove(tmpName + "-journal")

	db, err := openSQLite(ctx, tmpName, "rw")
	if err != nil {
		return fmt.Errorf("初始化临时数据库: %w", err)
	}
	initErr := createSchema(ctx, db, tmpName)
	closeErr := db.Close()
	if initErr != nil {
		return initErr
	}
	if closeErr != nil {
		return fmt.Errorf("关闭临时数据库: %w", closeErr)
	}
	f, err := os.OpenFile(tmpName, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("同步临时数据库: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("同步临时数据库: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("关闭临时数据库: %w", err)
	}
	if err := os.Link(tmpName, path); err != nil {
		if errors.Is(err, os.ErrExist) || errors.Is(err, syscall.EEXIST) {
			return nil
		}
		return fmt.Errorf("发布数据库 %s: %w", path, err)
	}
	syncDir(dir)
	return nil
}

func initializeExisting(ctx context.Context, path string) error {
	if err := checkFileWritable(path); err != nil {
		return err
	}
	if err := checkDirWritable(filepath.Dir(path)); err != nil {
		return err
	}
	db, err := openSQLite(ctx, path, "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	conn, err := db.Conn(ctx)
	if err != nil {
		return classifyDBError(path, err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return classifyDBError(path, err)
	}
	done := false
	defer func() {
		if !done {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()
	state, err := classify(ctx, conn, path)
	if err != nil {
		return err
	}
	if state == stateEmpty {
		if err := applySchema(ctx, conn, path); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
			return classifyDBError(path, err)
		}
		done = true
		return nil
	}
	// 另一连接已完成初始化：回滚事务，不改动任何内容。
	if _, err := conn.ExecContext(ctx, "ROLLBACK"); err != nil {
		return classifyDBError(path, err)
	}
	done = true
	return nil
}

func openManaged(ctx context.Context, path string) (*DB, error) {
	if err := checkFileWritable(path); err != nil {
		return nil, err
	}
	if err := checkDirWritable(filepath.Dir(path)); err != nil {
		return nil, err
	}
	db, err := openSQLite(ctx, path, "rw")
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, classifyDBError(path, err)
	}
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		conn.Close()
		db.Close()
		return nil, classifyDBError(path, err)
	}
	if _, err := conn.ExecContext(ctx, "ROLLBACK"); err != nil {
		conn.Close()
		db.Close()
		return nil, classifyDBError(path, err)
	}
	conn.Close()
	return &DB{db: db, path: path}, nil
}

func isReadOnlyError(err error) bool {
	return os.IsPermission(err) || errors.Is(err, syscall.EROFS) ||
		errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM)
}

func checkFileWritable(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		if isReadOnlyError(err) {
			return fmt.Errorf("%w: %s: %v", ErrReadOnly, path, err)
		}
		return fmt.Errorf("打开数据库 %s 写入: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("关闭数据库 %s: %w", path, err)
	}
	return nil
}

// checkDirWritable 通过在同目录创建并删除临时文件验证有效写权限：
// SQLite 回滚日志需要父目录可写，仅 BEGIN IMMEDIATE 不写页时无法发现 0500 目录。
func checkDirWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".deck.db-check-*.tmp")
	if err != nil {
		if isReadOnlyError(err) {
			return fmt.Errorf("%w: 目录 %s 不可写: %v", ErrReadOnly, dir, err)
		}
		return fmt.Errorf("检查数据库目录 %s 可写性: %w", dir, err)
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		os.Remove(name)
		return fmt.Errorf("关闭数据库目录检测文件: %w", err)
	}
	if err := os.Remove(name); err != nil {
		return fmt.Errorf("清理数据库目录检测文件: %w", err)
	}
	return nil
}
