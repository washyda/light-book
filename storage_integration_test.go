package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"light-book/internal/catalog"
	"light-book/internal/database"
	"light-book/internal/reader"
)

func TestSharedSQLitePersistsCatalogAndReaderData(t *testing.T) {
	const user = "reader-one"
	const pass = "sqlite-reader-test-password"
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "lightbook.db")
	open := func() (*sql.DB, *catalog.Store, *reader.Store) {
		t.Helper()
		db, err := database.Open(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		c, err := catalog.Open(db)
		if err != nil {
			t.Fatal(err)
		}
		r, err := reader.Open(db)
		if err != nil {
			t.Fatal(err)
		}
		return db, c, r
	}
	db, c, r := open()
	raw := json.RawMessage(`{"bookSourceName":"本地书源","bookSourceUrl":"https://books.example.org","ruleSearch":{"bookList":"css:.book","largeInteger":9007199254740993}}`)
	source, err := c.Save("", raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetEnabled(source.ID, false); err != nil {
		t.Fatal(err)
	}
	account, err := r.CreateAccount(user, "测试读者", pass)
	if err != nil {
		t.Fatal(err)
	}
	item, err := r.AddBookContext(ctx, user, reader.Book{
		Title: "导入测试", Author: "作者", Format: "TXT",
		Chapters: []reader.Chapter{{Title: "第一章", Text: "第一章的内容"}, {Title: "第二章", Text: "第二章的内容"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	progress := reader.Progress{Chapter: 1, Position: .625}
	if _, err := r.SaveProgress(user, item.ID, progress); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(dbPath)
	if err != nil || !bytes.HasPrefix(data, []byte("SQLite format 3\x00")) {
		t.Fatalf("expected a SQLite database on disk, read %d bytes, error %v", len(data), err)
	}
	_, c, r = open()
	gotSource, savedRaw, err := c.Get(source.ID)
	if err != nil || gotSource.Name != source.Name || gotSource.Origin != "local" || gotSource.Enabled ||
		!bytes.Contains(savedRaw, []byte(`"largeInteger":9007199254740993`)) {
		t.Fatalf("unexpected saved source: %+v, %s, %v", gotSource, savedRaw, err)
	}
	active, token, _, err := r.LoginReplacing(t.Context(), user, pass, "")
	if err != nil || active.ID != account.ID || active.DisplayName != account.DisplayName {
		t.Fatalf("unexpected saved reader: %+v, %v", active, err)
	}
	if authenticated, err := r.Authenticate(ctx, token); err != nil || authenticated.ID != account.ID {
		t.Fatal("reader authentication did not persist")
	}
	if shelf, err := r.ListShelf(ctx, user); err != nil || len(shelf) != 1 || shelf[0].ID != item.ID || shelf[0].Progress != progress {
		t.Fatalf("unexpected saved shelf: %+v, %v", shelf, err)
	}
	stored, titles, err := r.GetBookDetails(ctx, user, item.ID)
	if err != nil || stored.Progress != progress || stored.ReadAt == nil || stored.Title != item.Title ||
		len(titles) != 2 || titles[1] != "第二章" {
		t.Fatalf("unexpected saved book: %+v, %+v, %v", stored, titles, err)
	}
	if _, _, chapter, err := r.GetChapterVersioned(ctx, user, item.ID, 1); err != nil || chapter.Title != "第二章" || chapter.Text != "第二章的内容" {
		t.Fatalf("unexpected saved chapter: %+v, %v", chapter, err)
	}
}
