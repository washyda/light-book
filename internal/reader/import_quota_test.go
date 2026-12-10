package reader

import (
	"context"
	"errors"
	"testing"

	"light-book/internal/database"
)

func TestImportedBookByteQuotaAndRelease(t *testing.T) {
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	user, err := store.CreateAccount("imports", "Imports", "reader-password")
	if err != nil {
		t.Fatal(err)
	}
	book := Book{Title: "一页", Format: "TXT", Chapters: []Chapter{{Title: "正文", Text: "在这里读书"}}}
	ctx := context.Background()
	item, err := store.AddBookContext(ctx, user.Username, book)
	if err != nil {
		t.Fatal(err)
	}
	var stored int
	if err := db.QueryRow(`SELECT imported_bytes FROM reader_books WHERE user_id = ? AND id = ?`, user.ID, item.ID).Scan(&stored); err != nil ||
		stored != len(book.Title)+len(book.Chapters[0].Title)+len(book.Chapters[0].Text) {
		t.Fatalf("stored byte count %d, error %v", stored, err)
	}
	if _, err := db.Exec(`UPDATE reader_books SET imported_bytes = ? WHERE user_id = ?`, maxImportedBytesPerAccount, user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddBookContext(ctx, user.Username, book); !errors.Is(err, ErrStorageQuota) {
		t.Fatalf("book over available byte quota not refused: %v", err)
	}
	if err := store.RemoveBook(user.Username, item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddBookContext(ctx, user.Username, book); err != nil {
		t.Fatalf("deleted book did not free the logical quota: %v", err)
	}
}
