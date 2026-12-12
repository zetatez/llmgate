// Package store 提供 SQLite 数据访问层：database/sql + 原生 SQL，无 ORM。
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound 表示按主键操作的记录不存在（供 handler 映射为 404）。
var ErrNotFound = errors.New("record not found")

// Open 打开（或创建）SQLite 数据库，并设置 WAL 等连接级参数。
// 会自动创建数据库所在的父目录。
func Open(path string) (*sql.DB, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create db dir %q: %w", dir, err)
		}
	}
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// WAL 模式下读可并发、写仍由 SQLite 自身串行化。保留多个连接，让管理端查询
	// 与网关请求的读操作不必排队在同一条连接上（写冲突由 busy_timeout 兜底）。
	//
	// 例外：:memory: 数据库的每个连接都是独立实例，必须固定单连接，
	// 否则建表/查询会落到不同连接而报 "no such table"。
	if isMemoryDB(path) {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	} else {
		db.SetMaxOpenConns(8)
		db.SetMaxIdleConns(8)
	}
	db.SetConnMaxLifetime(time.Hour)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	return db, nil
}

// isMemoryDB 判断是否是 SQLite 内存数据库（每条连接独立，需固定单连接）。
func isMemoryDB(path string) bool {
	return path == ":memory:" || strings.Contains(path, "mode=memory")
}
