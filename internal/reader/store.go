// Package reader owns reader accounts and sessions, books and progress, and source-backed reading.
package reader

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

var (
	ErrUnauthorized    = errors.New("用户名或密码错误")
	ErrNotFound        = errors.New("未找到此记录")
	ErrExists          = errors.New("用户名已存在")
	ErrLimit           = errors.New("书架最多保存 500 本书")
	ErrInvalid         = errors.New("请求参数不正确")
	ErrVersionConflict = errors.New("这本书的来源已变更，请重新载入书籍")
)

type Account struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"createdAt"`
}

type Store struct {
	db        *sql.DB
	rdb       atomic.Pointer[sql.DB]
	dummyHash []byte
}

// SetReadDB configures an optional read-only SQLite pool for pure read queries.
// Passing nil falls back to the primary database handle.
func (s *Store) SetReadDB(db *sql.DB) {
	s.rdb.Store(db)
}

func (s *Store) readDB() *sql.DB {
	if db := s.rdb.Load(); db != nil {
		return db
	}
	return s.db
}

const sessionLength = 30 * 24 * time.Hour
const passwordCost = 12
const readerSessionsPerAccount = 24

// Open initializes the reader tables in a shared SQLite database.
func Open(db *sql.DB) (*Store, error) {
	dummy, err := bcrypt.GenerateFromPassword([]byte("dummy-account-constant"), passwordCost)
	if err != nil {
		return nil, err
	}
	if err := initializeReader(db); err != nil {
		return nil, err
	}
	return &Store{db: db, dummyHash: dummy}, nil
}

func randomID(size int) (string, error) {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

var usernamePattern = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{2,31}$")

// Fixed-width UTC keeps SQLite string ordering chronological, including dates
// exactly on a second boundary.
const timestampLayout = "2006-01-02T15:04:05.000000000Z"

func timestamp(t time.Time) string {
	return t.UTC().Format(timestampLayout)
}

func validatePassword(password string) error {
	if utf8.RuneCountInString(password) < 8 {
		return fmt.Errorf("%w：密码至少 8 个字符", ErrInvalid)
	}
	if len(password) > 72 {
		return fmt.Errorf("%w：密码不能超过 72 字节", ErrInvalid)
	}
	return nil
}

const accountColumns = "id, username, display_name, enabled, created_at, password_hash"

type rowScanner interface {
	Scan(...any) error
}

type rowQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func scanAccount(row rowScanner, withHash bool) (Account, []byte, error) {
	var a Account
	var created string
	var hash []byte
	values := []any{&a.ID, &a.Username, &a.DisplayName, &a.Enabled, &created}
	if withHash {
		values = append(values, &hash)
	}
	if err := row.Scan(values...); err != nil {
		return Account{}, nil, err
	}
	var err error
	a.CreatedAt, err = time.Parse(timestampLayout, created)
	return a, hash, err
}

func (s *Store) CreateAccount(username, displayName, password string) (Account, error) {
	return s.CreateAccountContext(context.Background(), username, displayName, password)
}

func (s *Store) CreateAccountContext(ctx context.Context, username, displayName, password string) (Account, error) {
	if err := ctx.Err(); err != nil {
		return Account{}, err
	}
	username = strings.ToLower(strings.TrimSpace(username))
	displayName = strings.TrimSpace(displayName)
	if !usernamePattern.MatchString(username) || len([]rune(displayName)) > 40 {
		return Account{}, fmt.Errorf("%w：用户名需要 3–32 个字母、数字或 ._-；显示名称最多 40 个字符", ErrInvalid)
	}
	if err := validatePassword(password); err != nil {
		return Account{}, err
	}
	if displayName == "" {
		displayName = username
	}
	id, err := randomID(16)
	if err != nil {
		return Account{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), passwordCost)
	if err != nil {
		return Account{}, err
	}
	a := Account{ID: id, Username: username, DisplayName: displayName, Enabled: true, CreatedAt: time.Now().UTC()}
	result, err := s.db.ExecContext(ctx, `INSERT INTO reader_accounts (`+accountColumns+`)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(username) DO NOTHING`,
		a.ID, a.Username, a.DisplayName, a.Enabled, timestamp(a.CreatedAt), hash)
	if err != nil {
		return Account{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return Account{}, err
	}
	if affected != 1 {
		return Account{}, ErrExists
	}
	return a, nil
}

func (s *Store) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := s.readDB().QueryContext(ctx, `SELECT id, username, display_name, enabled, created_at
		FROM reader_accounts ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		a, _, err := scanAccount(rows, false)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) UpdateAccount(username string, enabled *bool, password string) (Account, error) {
	return s.UpdateAccountContext(context.Background(), username, enabled, password)
}

func (s *Store) UpdateAccountContext(ctx context.Context, username string, enabled *bool, password string) (Account, error) {
	if err := ctx.Err(); err != nil {
		return Account{}, err
	}
	username = strings.ToLower(strings.TrimSpace(username))
	var hash []byte
	if password != "" {
		if err := validatePassword(password); err != nil {
			return Account{}, err
		}
		var err error
		hash, err = bcrypt.GenerateFromPassword([]byte(password), passwordCost)
		if err != nil {
			return Account{}, err
		}
	}
	if enabled == nil && hash == nil {
		return Account{}, ErrInvalid
	}
	var hashParam any
	if hash != nil {
		hashParam = hash
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback()
	a, _, err := scanAccount(tx.QueryRowContext(ctx, `UPDATE reader_accounts
		SET enabled = COALESCE(?, enabled), password_hash = COALESCE(?, password_hash)
		WHERE username = ? RETURNING id, username, display_name, enabled, created_at`,
		enabled, hashParam, username), false)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, err
	}
	if hash != nil || !a.Enabled {
		if _, err := tx.ExecContext(ctx, "DELETE FROM reader_sessions WHERE user_id = ?", a.ID); err != nil {
			return Account{}, err
		}
	}
	return a, tx.Commit()
}

func lookupAccount(ctx context.Context, db rowQueryer, username string) (Account, []byte, error) {
	return scanAccount(db.QueryRowContext(ctx, "SELECT "+accountColumns+" FROM reader_accounts WHERE username = ?", username), true)
}

// LoginReplacing rotates any previous cookie as part of the same transaction
// that verifies the account and saves the new session.
func (s *Store) LoginReplacing(ctx context.Context, username, password, previous string) (Account, string, time.Time, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if len(password) > 72 {
		return Account{}, "", time.Time{}, ErrUnauthorized
	}
	a, hash, err := lookupAccount(ctx, s.readDB(), username)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return Account{}, "", time.Time{}, err
		}
		hash = s.dummyHash
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil || err != nil || !a.Enabled {
		return Account{}, "", time.Time{}, ErrUnauthorized
	}
	token, err := randomID(32)
	if err != nil {
		return Account{}, "", time.Time{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, "", time.Time{}, err
	}
	defer tx.Rollback()
	current, currentHash, err := lookupAccount(ctx, tx, username)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Account{}, "", time.Time{}, err
	}
	if err != nil || !current.Enabled || !bytes.Equal(currentHash, hash) {
		return Account{}, "", time.Time{}, ErrUnauthorized
	}
	now := time.Now()
	expires := now.Add(sessionLength)
	if len(previous) == 64 {
		old := sha256.Sum256([]byte(previous))
		if _, err := tx.ExecContext(ctx, "DELETE FROM reader_sessions WHERE token_hash = ?", old[:]); err != nil {
			return Account{}, "", time.Time{}, err
		}
	}
	if err := saveReaderSession(ctx, tx, sha256.Sum256([]byte(token)), current.ID, now, expires); err != nil {
		return Account{}, "", time.Time{}, err
	}
	if err := tx.Commit(); err != nil {
		return Account{}, "", time.Time{}, err
	}
	return current, token, expires, nil
}

func saveReaderSession(ctx context.Context, tx *sql.Tx, tokenHash [32]byte, id string, now, expires time.Time) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM reader_sessions WHERE expires_at <= ?", now.UnixNano()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM reader_sessions WHERE token_hash IN (
		SELECT token_hash FROM reader_sessions WHERE user_id = ?
		ORDER BY expires_at DESC, token_hash LIMIT -1 OFFSET ?)`, id, readerSessionsPerAccount-1); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO reader_sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)", tokenHash[:], id, expires.UnixNano())
	return err
}

func (s *Store) Authenticate(ctx context.Context, token string) (Account, error) {
	if len(token) != 64 {
		return Account{}, ErrUnauthorized
	}
	hash := sha256.Sum256([]byte(token))
	a, _, err := scanAccount(s.readDB().QueryRowContext(ctx, `SELECT a.id, a.username, a.display_name, a.enabled, a.created_at
		FROM reader_sessions AS s JOIN reader_accounts AS a ON a.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ? AND a.enabled = 1`, hash[:], time.Now().UnixNano()), false)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrUnauthorized
	}
	return a, err
}

func (s *Store) Logout(ctx context.Context, token string) error {
	if len(token) != 64 {
		return nil
	}
	hash := sha256.Sum256([]byte(token))
	_, err := s.db.ExecContext(ctx, "DELETE FROM reader_sessions WHERE token_hash = ?", hash[:])
	return err
}

func enabledAccountID(ctx context.Context, db rowQueryer, username string) (string, error) {
	var id string
	err := db.QueryRowContext(ctx, "SELECT id FROM reader_accounts WHERE username = ? AND enabled = 1", username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrUnauthorized
	}
	return id, err
}
