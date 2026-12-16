package probe

import (
	crand "crypto/rand"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	// pure-Go SQLite 驱动（MyGo 默认关闭 cgo），匿名导入注册 database/sql。
	_ "modernc.org/sqlite"
)

// SQLite 检查失败分类。
var (
	ErrSQLiteMissing   = errors.New("文件不存在")
	ErrSQLiteEmpty     = errors.New("空文件：请另选新路径，避免误初始化空文档")
	ErrSQLiteNotDB     = errors.New("不是有效的 SQLite 数据库")
	ErrSQLiteCorrupt   = errors.New("数据库损坏")
	ErrSQLiteReadOnly  = errors.New("数据库不可写")
	ErrSQLiteDir       = errors.New("目标是目录")
	ErrSQLiteSymlink   = errors.New("目标不是软链")
	ErrSQLiteNotAbs    = errors.New("路径必须是本地绝对路径")
	ErrSQLiteCreate    = errors.New("创建数据库失败")
	ErrSQLiteDirUnwrit = errors.New("目录不可写")
)

// sqliteHeader 是 SQLite 文件的 16 字节魔数。
var sqliteHeader = []byte("SQLite format 3\x00")

// CheckSQLite 检查本地 SQLite 数据库路径的可用性。
//
// 只接收本地绝对文件路径；拒绝目录与软链。已有文件先用只读模式检查文件头
// 和 PRAGMA quick_check，确认有效再以可写模式在事务中试建随机探测表并回滚。
// 仅 create=true 且文件不存在时在可写目录独占创建，初始化合法空库后关闭
// 重开验证。损坏文件不截断、不重建；已存在的零字节文件报 ErrSQLiteEmpty。
func CheckSQLite(ctx context.Context, path string, create bool) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%w: %s", ErrSQLiteNotAbs, path)
	}
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if !create {
				return fmt.Errorf("%w: %s", ErrSQLiteMissing, path)
			}
			return createSQLite(ctx, path)
		}
		return fmt.Errorf("检查 %s: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s", ErrSQLiteSymlink, path)
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %s", ErrSQLiteDir, path)
	}
	if info.Size() == 0 {
		return fmt.Errorf("%w: %s", ErrSQLiteEmpty, path)
	}
	return checkExisting(ctx, path, info)
}

// createSQLite 在可写目录独占创建新库，初始化合法空库后关闭重开验证。
func createSQLite(ctx context.Context, path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%w: %s 已存在", ErrSQLiteCreate, path)
		}
		return fmt.Errorf("%w（%s）: %w", ErrSQLiteDirUnwrit, filepath.Dir(path), err)
	}
	f.Close()
	// 让 SQLite 初始化库结构：Ping 不触发空文件初始化，须显式写入。
	db, err := openSQLite(ctx, path, "rw")
	if err != nil {
		os.Remove(path)
		return err
	}
	if _, err := db.ExecContext(ctx, "PRAGMA user_version = 0"); err != nil {
		db.Close()
		os.Remove(path)
		return fmt.Errorf("%w: %s: %v", ErrSQLiteCreate, path, err)
	}
	db.Close()
	// 关闭后重开验证。
	return checkExisting(ctx, path, nil)
}

// checkExisting 检查既有文件：文件头、quick_check 与可写性。不修改内容。
func checkExisting(ctx context.Context, path string, info os.FileInfo) error {
	// 文件头检查（不经过 SQLite，损坏也不触碰）。
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("打开 %s: %w", path, err)
	}
	head := make([]byte, len(sqliteHeader))
	n, _ := f.ReadAt(head, 0)
	f.Close()
	if n < len(sqliteHeader) || string(head) != string(sqliteHeader) {
		return fmt.Errorf("%w: %s", ErrSQLiteNotDB, path)
	}

	// 只读 quick_check。
	db, err := openSQLite(ctx, path, "ro")
	if err != nil {
		return err
	}
	var ok string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&ok); err != nil {
		db.Close()
		return fmt.Errorf("%w: %s: %v", ErrSQLiteCorrupt, path, err)
	}
	if ok != "ok" {
		db.Close()
		return fmt.Errorf("%w: %s: %s", ErrSQLiteCorrupt, path, ok)
	}
	db.Close()

	// 可写性：事务中试建随机探测表并回滚。
	db, err = openSQLite(ctx, path, "rw")
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrSQLiteReadOnly, path, err)
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrSQLiteReadOnly, path, err)
	}
	table := "deck_probe_" + randomSuffix()
	if _, err := tx.ExecContext(ctx, "CREATE TABLE "+table+" (x)"); err != nil {
		tx.Rollback()
		return fmt.Errorf("%w: %s: %v", ErrSQLiteReadOnly, path, err)
	}
	if err := tx.Rollback(); err != nil {
		return fmt.Errorf("%w: %s: 回滚失败: %v", ErrSQLiteReadOnly, path, err)
	}
	return nil
}

// openSQLite 以给定模式打开 SQLite 文件。
func openSQLite(ctx context.Context, path, mode string) (*sql.DB, error) {
	dsn := "file:" + path + "?mode=" + mode + "&_pragma=busy_timeout(3000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开 %s: %w", path, err)
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		// 区分只读文件系统等常见失败。
		msg := err.Error()
		if strings.Contains(msg, "readonly") || strings.Contains(msg, "read-only") {
			return nil, fmt.Errorf("%w: %s", ErrSQLiteReadOnly, path)
		}
		if strings.Contains(msg, "not a database") || strings.Contains(msg, "malformed") {
			return nil, fmt.Errorf("%w: %s", ErrSQLiteCorrupt, path)
		}
		return nil, fmt.Errorf("打开 %s: %w", path, err)
	}
	return db, nil
}

// randomSuffix 生成探测表名后缀。
func randomSuffix() string {
	var b [8]byte
	if _, err := os.ReadDir("/dev/urandom"); err == nil {
		// os.ReadDir 只是存在性探测；真正的随机数走 crypto。
	}
	cryptoRandom(b[:])
	return hexEncode(b[:])
}

// IsSQLiteMissing 报告 err 是否为文件不存在。
func IsSQLiteMissing(err error) bool { return errors.Is(err, ErrSQLiteMissing) }

// IsSQLiteEmpty 报告 err 是否为零字节既有文件。
func IsSQLiteEmpty(err error) bool { return errors.Is(err, ErrSQLiteEmpty) }

// cryptoRandom 填充随机字节。
func cryptoRandom(b []byte) {
	_, _ = crand.Read(b)
}

// hexEncode 编码为十六进制。
func hexEncode(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = digits[v>>4]
		out[i*2+1] = digits[v&0xf]
	}
	return string(out)
}
