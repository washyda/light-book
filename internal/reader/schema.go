package reader

import (
	"database/sql"
	"fmt"
	"time"
)

func initializeReader(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(readerSchema); err != nil {
		return fmt.Errorf("初始化读者数据库: %w", err)
	}
	var hasSourceRevision int
	if err := tx.QueryRow(`SELECT count(*) FROM pragma_table_info('reader_books') WHERE name = 'source_revision'`).Scan(&hasSourceRevision); err != nil {
		return fmt.Errorf("检查书架数据库结构: %w", err)
	}
	if hasSourceRevision == 0 {
		if _, err := tx.Exec(`ALTER TABLE reader_books ADD COLUMN source_revision INTEGER NOT NULL DEFAULT 0 CHECK (source_revision >= 0)`); err != nil {
			return fmt.Errorf("升级书架数据库结构: %w", err)
		}
	}
	var hasImportedBytes int
	if err := tx.QueryRow(`SELECT count(*) FROM pragma_table_info('reader_books') WHERE name = 'imported_bytes'`).Scan(&hasImportedBytes); err != nil {
		return fmt.Errorf("检查导入配额数据库结构: %w", err)
	}
	if hasImportedBytes == 0 {
		if _, err := tx.Exec(`ALTER TABLE reader_books ADD COLUMN imported_bytes INTEGER NOT NULL DEFAULT 0 CHECK (imported_bytes >= 0);
			UPDATE reader_books AS b SET imported_bytes = length(CAST(b.title AS BLOB)) + length(CAST(b.author AS BLOB)) + coalesce((
				SELECT sum(length(CAST(c.title AS BLOB)) + length(CAST(c.content AS BLOB)))
				FROM reader_chapters AS c WHERE c.user_id = b.user_id AND c.book_id = b.id
			), 0) WHERE b.format IN ('TXT', 'EPUB')`); err != nil {
			return fmt.Errorf("升级导入配额数据库结构: %w", err)
		}
	}
	var hasCoverURL int
	if err := tx.QueryRow(`SELECT count(*) FROM pragma_table_info('reader_books') WHERE name = 'cover_url'`).Scan(&hasCoverURL); err != nil {
		return fmt.Errorf("检查封面数据库结构: %w", err)
	}
	if hasCoverURL == 0 {
		if _, err := tx.Exec(`ALTER TABLE reader_books ADD COLUMN cover_url TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("升级封面数据库结构: %w", err)
		}
	}
	if _, err := tx.Exec("DELETE FROM reader_sessions WHERE expires_at <= ?", time.Now().UnixNano()); err != nil {
		return fmt.Errorf("清理过期读者会话: %w", err)
	}
	return tx.Commit()
}

const readerSchema = `
CREATE TABLE IF NOT EXISTS reader_accounts (
	id TEXT PRIMARY KEY NOT NULL,
	username TEXT NOT NULL UNIQUE,
	display_name TEXT NOT NULL,
	enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)),
	created_at TEXT NOT NULL,
	password_hash BLOB NOT NULL
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS reader_sessions (
	token_hash BLOB PRIMARY KEY NOT NULL CHECK (length(token_hash) = 32),
	user_id TEXT NOT NULL REFERENCES reader_accounts(id) ON DELETE CASCADE,
	expires_at INTEGER NOT NULL
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS reader_session_account ON reader_sessions (user_id, expires_at DESC, token_hash);
CREATE INDEX IF NOT EXISTS reader_session_expiry ON reader_sessions (expires_at);
CREATE TABLE IF NOT EXISTS reader_books (
	user_id TEXT NOT NULL REFERENCES reader_accounts(id) ON DELETE CASCADE,
	id TEXT NOT NULL,
	title TEXT NOT NULL,
	author TEXT NOT NULL,
	format TEXT NOT NULL,
	chapter_count INTEGER NOT NULL CHECK (chapter_count > 0),
	progress_chapter INTEGER NOT NULL CHECK (progress_chapter >= 0 AND progress_chapter < chapter_count),
	progress_position REAL NOT NULL CHECK (progress_position BETWEEN 0 AND 1),
	added_at TEXT NOT NULL,
	read_at TEXT,
	source_id TEXT NOT NULL,
	source_revision INTEGER NOT NULL DEFAULT 0 CHECK (source_revision >= 0),
	cover_url TEXT NOT NULL DEFAULT '',
	imported_bytes INTEGER NOT NULL DEFAULT 0 CHECK (imported_bytes >= 0),
	PRIMARY KEY (user_id, id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS reader_books_recent
	ON reader_books (user_id, COALESCE(read_at, added_at) DESC, id);
CREATE TABLE IF NOT EXISTS reader_chapters (
	user_id TEXT NOT NULL,
	book_id TEXT NOT NULL,
	chapter_index INTEGER NOT NULL CHECK (chapter_index >= 0),
	title TEXT NOT NULL,
	content TEXT NOT NULL,
	url TEXT NOT NULL,
	PRIMARY KEY (user_id, book_id, chapter_index),
	FOREIGN KEY (user_id, book_id) REFERENCES reader_books(user_id, id) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS reader_book_sources (
	user_id TEXT NOT NULL,
	book_id TEXT NOT NULL,
	source_id TEXT NOT NULL,
	book_url TEXT NOT NULL,
	PRIMARY KEY (user_id, book_id, source_id),
	FOREIGN KEY (user_id, book_id) REFERENCES reader_books(user_id, id) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS reader_book_sources_lookup
	ON reader_book_sources (user_id, source_id, book_url);
`
