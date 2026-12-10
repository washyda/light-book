package reader

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"light-book/internal/database"
)

func TestReaderSessionBoundPreservesOtherAccounts(t *testing.T) {
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := initializeReader(db); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	now := time.Now()
	for _, id := range []string{"reader", "other"} {
		if _, err := tx.Exec("INSERT INTO reader_accounts VALUES (?, ?, ?, 1, ?, X'01')", id, id, id, timestamp(now)); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveReaderSession(ctx, tx, [32]byte{255}, "other", now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := saveReaderSession(ctx, tx, [32]byte{254}, "other", now, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	for i := range readerSessionsPerAccount + 1 {
		if err := saveReaderSession(ctx, tx, [32]byte{byte(i)}, "reader", now, now.Add(time.Duration(i+1)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	var count, evicted, other int
	first, expired, kept := [32]byte{}, [32]byte{254}, [32]byte{255}
	if err := tx.QueryRow("SELECT count(*), sum(token_hash IN (?, ?)), sum(token_hash = ?) FROM reader_sessions", first[:], expired[:], kept[:]).Scan(&count, &evicted, &other); err != nil {
		t.Fatal(err)
	}
	if count != readerSessionsPerAccount+1 || evicted != 0 || other != 1 {
		t.Fatal("session cap did not evict only the oldest session for this account and expired entries")
	}
}

func TestValidatePasswordLength(t *testing.T) {
	for _, tc := range []struct {
		name     string
		password string
		valid    bool
	}{
		{"seven ASCII characters", "1234567", false},
		{"eight ASCII characters", "quietone", true},
		{"seven Chinese characters", "微光留在纸页间", false},
		{"eight Chinese characters", "微光留在纸页之间", true},
		{"at bcrypt limit", strings.Repeat("中", 24), true},
		{"over bcrypt limit", strings.Repeat("中", 25), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validatePassword(tc.password)
			if tc.valid && err != nil || !tc.valid && !errors.Is(err, ErrInvalid) {
				t.Fatalf("valid=%t, error=%v", tc.valid, err)
			}
		})
	}
}

func TestSQLiteReaderPersistenceAndIsolation(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "lightbook.db")
	db, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	const password = "reader-passphrase"
	account, err := store.CreateAccount("  ALICE ", "爱丽丝", password)
	if err != nil || account.Username != "alice" || !account.Enabled {
		t.Fatalf("account = %+v, %v", account, err)
	}
	if _, err := store.CreateAccount("alice", "重复", password); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate account: %v", err)
	}
	other, err := store.CreateAccount("other", "", password)
	if err != nil || other.DisplayName != other.Username {
		t.Fatalf("other account = %+v, %v", other, err)
	}
	var hash []byte
	if err := db.QueryRow("SELECT password_hash FROM reader_accounts WHERE id = ?", account.ID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if cost, err := bcrypt.Cost(hash); err != nil || cost != passwordCost {
		t.Fatal("expected a bcrypt hash, not the original password")
	}

	b, err := store.AddBookContext(ctx, account.Username, Book{
		Title: "纸上灯火", Author: "作者", Format: "TXT",
		Chapters: []Chapter{{Title: "夜", Text: "光还在。"}, {Title: "日", Text: "天亮了。"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	online, err := store.AddBookContext(ctx, account.Username, Book{
		Title: "远方", Format: "在线", SourceID: "source-id",
		Chapters: []Chapter{{Title: "在线章节", URL: "https://books.example/1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveProgress(account.Username, b.ID, Progress{Chapter: b.Chapters, Position: 0}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid progress: %v", err)
	}
	progress := Progress{Chapter: 1, Position: 0.625}
	saved, err := store.SaveProgress(account.Username, b.ID, progress)
	if err != nil || saved.ReadAt == nil {
		t.Fatalf("saved = %+v, %v", saved, err)
	}
	a, token, expires, err := store.LoginReplacing(t.Context(), account.Username, password, "")
	if err != nil || a.ID != account.ID || token == "" || expires.IsZero() {
		t.Fatalf("retrieved account = %+v, %v", a, err)
	}
	if _, err := store.Authenticate(context.Background(), token); err != nil {
		t.Fatal("new session rejected")
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopenedDB, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopenedDB.Close() })
	reopened, err := Open(reopenedDB)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.Authenticate(ctx, token); err != nil || got.ID != account.ID {
		t.Fatalf("session lost across restart: %+v, %v", got, err)
	}
	if err := reopened.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Authenticate(ctx, token); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked session accepted: %v", err)
	}
	if a, _, _, err := reopened.LoginReplacing(t.Context(), account.Username, password, ""); err != nil || a.ID != account.ID {
		t.Fatalf("persisted account = %+v, %v", a, err)
	}
	accounts, err := reopened.ListAccounts(ctx)
	if err != nil || len(accounts) != 2 || !account.CreatedAt.Equal(accounts[0].CreatedAt) || accounts[0].ID != account.ID {
		t.Fatalf("persisted accounts = %+v, %v", accounts, err)
	}
	shelf, err := reopened.ListShelf(ctx, account.Username)
	if err != nil || len(shelf) != 2 || shelf[0].ID != b.ID || shelf[0].Progress != progress ||
		shelf[0].ReadAt == nil || !shelf[0].ReadAt.Equal(*saved.ReadAt) {
		t.Fatalf("persisted shelf = %+v, %v", shelf, err)
	}
	if shelf, err := reopened.ListShelf(ctx, other.Username); err != nil || len(shelf) != 0 {
		t.Fatalf("other user's shelf = %+v, %v", shelf, err)
	}
	if _, _, _, err := reopened.GetChapterVersioned(ctx, other.Username, b.ID, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user could see this book: %v", err)
	}
	if err := reopened.RemoveBook(other.Username, b.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user could delete this book: %v", err)
	}
	if _, titles, err := reopened.GetBookDetails(ctx, account.Username, b.ID); err != nil || !reflect.DeepEqual(titles, []string{"夜", "日"}) {
		t.Fatalf("titles = %#v, %v", titles, err)
	}
	if chapters, err := reopened.GetOfflineChapters(ctx, account.Username, b.ID, 1, 8); err != nil || !reflect.DeepEqual(chapters, []Chapter{{Title: "日", Text: "天亮了。"}}) {
		t.Fatalf("offline range = %+v, %v", chapters, err)
	}
	if source, _, ch, err := reopened.GetChapterVersioned(ctx, account.Username, online.ID, 0); err != nil || source != "source-id" || ch.URL != "https://books.example/1" {
		t.Fatalf("online chapter = %+v for %q, %v", ch, source, err)
	}
	if _, err := reopened.GetOfflineChapters(ctx, account.Username, online.ID, 0, 1); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("online book in offline batch endpoint: %v", err)
	}
	if err := reopened.RemoveBook(account.Username, b.ID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := reopenedDB.QueryRow("SELECT count(*) FROM reader_chapters WHERE user_id = ? AND book_id = ?", account.ID, b.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("chapters not removed together with the book: count=%d, %v", count, err)
	}
}

func TestSQLiteReaderDisableRevokesSessions(t *testing.T) {
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	const username, password = "reader", "reader-passphrase"
	if _, err := store.CreateAccount(username, "", password); err != nil {
		t.Fatal(err)
	}
	_, token, _, err := store.LoginReplacing(t.Context(), username, password, "")
	if err != nil {
		t.Fatal(err)
	}
	enabled := false
	if account, err := store.UpdateAccount(username, &enabled, ""); err != nil || account.Enabled {
		t.Fatalf("disable = %+v, %v", account, err)
	}
	if _, err := store.Authenticate(context.Background(), token); !errors.Is(err, ErrUnauthorized) {
		t.Fatal("disabled account retains access through its old session")
	}
	if _, err := store.ListShelf(context.Background(), username); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("disabled account read its shelf: %v", err)
	}
	const newPassword = "different-passphrase"
	if account, err := store.UpdateAccount(username, nil, newPassword); err != nil || account.Enabled {
		t.Fatalf("password-only reset = %+v, %v", account, err)
	}
	enabled = true
	if account, err := store.UpdateAccount(username, &enabled, ""); err != nil || !account.Enabled {
		t.Fatalf("re-enable = %+v, %v", account, err)
	}
	if _, _, _, err := store.LoginReplacing(t.Context(), username, password, ""); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("old password was not revoked: %v", err)
	}
	if _, _, _, err := store.LoginReplacing(t.Context(), username, newPassword, ""); err != nil {
		t.Fatal(err)
	}
}
