// Package database opens the shared SQLite store used by LightBook.
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

func fileDSN(path string) (string, error) {
	name, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("解析 SQLite 路径: %w", err)
	}
	name = filepath.ToSlash(name)
	if !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	return (&url.URL{Scheme: "file", Path: name}).String(), nil
}

// Open opens a SQLite store without CGO. An empty path uses an isolated in-memory store.
// The caller owns the returned pool and closes it after the stores stop using it.
func Open(path string) (*sql.DB, error) {
	query := url.Values{}
	query.Add("_pragma", "busy_timeout(5000)")
	query.Add("_pragma", "foreign_keys(1)")
	query.Add("_pragma", "synchronous(FULL)")
	query.Add("_pragma", "temp_store(MEMORY)")
	dsn := "file::memory:"
	if path != "" && path != ":memory:" {
		name, err := filepath.Abs(path)
		if err != nil {
			return nil, fmt.Errorf("解析 SQLite 路径: %w", err)
		}
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return nil, fmt.Errorf("创建 SQLite 目录: %w", err)
		}
		// New database files hold account hashes and private book data.
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			if err := f.Close(); err != nil {
				return nil, fmt.Errorf("创建 SQLite 文件: %w", err)
			}
		} else if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("创建 SQLite 文件: %w", err)
		}
		dsn, err = fileDSN(name)
		if err != nil {
			return nil, err
		}
		query.Add("_pragma", "journal_mode(WAL)")
		query.Set("mode", "rw")
	} else {
		query.Set("mode", "memory")
	}
	db, err := sql.Open("sqlite", dsn+"?"+query.Encode())
	if err != nil {
		return nil, fmt.Errorf("打开 SQLite: %w", err)
	}
	// Keep transactions on a single connection so request writers queue inside
	// database/sql rather than competing for SQLite's single writer slot.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("连接 SQLite: %w", err)
	}
	return db, nil
}

// OpenReadOnly opens a concurrent read-only SQLite pool for an existing file-backed database.
func OpenReadOnly(path string) (*sql.DB, error) {
	if path == "" || path == ":memory:" {
		return nil, errors.New("只读 SQLite 连接仅支持文件路径")
	}
	dsn, err := fileDSN(path)
	if err != nil {
		return nil, err
	}
	query := url.Values{}
	query.Add("_pragma", "busy_timeout(5000)")
	query.Add("_pragma", "query_only(1)")
	query.Add("_pragma", "temp_store(MEMORY)")
	query.Set("mode", "ro")
	db, err := sql.Open("sqlite", dsn+"?"+query.Encode())
	if err != nil {
		return nil, fmt.Errorf("打开只读 SQLite: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("连接只读 SQLite: %w", err)
	}
	return db, nil
}
