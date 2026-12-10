package database

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// AdminSessions stores only hashes of random session tokens. The singleton
// credential record is a salted verifier used solely to detect config changes.
type AdminSessions struct {
	db         *sql.DB
	roMu       sync.RWMutex
	ro         *sql.DB
	generation [32]byte
}

func (s *AdminSessions) SetReadDB(db *sql.DB) {
	s.roMu.Lock()
	s.ro = db
	s.roMu.Unlock()
}

func (s *AdminSessions) readDB() *sql.DB {
	s.roMu.RLock()
	ro := s.ro
	s.roMu.RUnlock()
	if ro != nil {
		return ro
	}
	return s.db
}

func OpenAdminSessions(db *sql.DB, password string) (*AdminSessions, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS admin_session_config (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			verifier BLOB NOT NULL,
			generation BLOB NOT NULL UNIQUE CHECK (length(generation) = 32)
		);
		CREATE TABLE IF NOT EXISTS admin_sessions (
			token_hash BLOB PRIMARY KEY NOT NULL CHECK (length(token_hash) = 32),
			generation BLOB NOT NULL REFERENCES admin_session_config(generation) ON DELETE CASCADE ON UPDATE CASCADE,
			expires_at INTEGER NOT NULL
		) WITHOUT ROWID;
		CREATE INDEX IF NOT EXISTS admin_session_expiry ON admin_sessions (expires_at, token_hash);
	`); err != nil {
		return nil, err
	}
	s := &AdminSessions{db: db}
	if password == "" {
		if _, err := tx.Exec("DELETE FROM admin_session_config"); err != nil {
			return nil, err
		}
		return s, tx.Commit()
	}
	var verifier, generation []byte
	err = tx.QueryRow("SELECT verifier, generation FROM admin_session_config WHERE id = 1").Scan(&verifier, &generation)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	// Hash to a fixed length before bcrypt so the existing password config
	// keeps its full length and is not constrained by bcrypt's 72-byte input.
	passwordHash := sha256.Sum256([]byte(password))
	if err == nil && len(generation) == len(s.generation) && bcrypt.CompareHashAndPassword(verifier, passwordHash[:]) == nil {
		copy(s.generation[:], generation)
	} else {
		next, err := bcrypt.GenerateFromPassword(passwordHash[:], 12)
		if err != nil {
			return nil, err
		}
		if _, err := rand.Read(s.generation[:]); err != nil {
			return nil, err
		}
		if _, err := tx.Exec("DELETE FROM admin_session_config"); err != nil {
			return nil, err
		}
		if _, err := tx.Exec("INSERT INTO admin_session_config (id, verifier, generation) VALUES (1, ?, ?)", next, s.generation[:]); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec("DELETE FROM admin_sessions WHERE expires_at <= ?", time.Now().UnixNano()); err != nil {
		return nil, err
	}
	return s, tx.Commit()
}

func (s *AdminSessions) Store(ctx context.Context, token [32]byte, previous *[32]byte, now, expires time.Time, limit int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM admin_sessions WHERE expires_at <= ?", now.UnixNano()); err != nil {
		return err
	}
	if previous != nil {
		if _, err := tx.ExecContext(ctx, "DELETE FROM admin_sessions WHERE generation = ? AND token_hash = ?", s.generation[:], previous[:]); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM admin_sessions WHERE token_hash IN (
		SELECT token_hash FROM admin_sessions WHERE generation = ?
		ORDER BY expires_at DESC, token_hash LIMIT -1 OFFSET ?)`, s.generation[:], limit-1); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO admin_sessions (token_hash, generation, expires_at) VALUES (?, ?, ?)", token[:], s.generation[:], expires.UnixNano()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *AdminSessions) Valid(ctx context.Context, token [32]byte, now time.Time) (bool, error) {
	var found int
	err := s.readDB().QueryRowContext(ctx, "SELECT 1 FROM admin_sessions WHERE generation = ? AND token_hash = ? AND expires_at > ?",
		s.generation[:], token[:], now.UnixNano()).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *AdminSessions) Revoke(ctx context.Context, token [32]byte) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM admin_sessions WHERE generation = ? AND token_hash = ?", s.generation[:], token[:])
	return err
}
