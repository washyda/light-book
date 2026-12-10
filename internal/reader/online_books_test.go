package reader

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"light-book/internal/catalog"
	"light-book/internal/database"
)

func TestAutomaticShelfAddChoosesMoreChaptersWithoutWaitingForSlowSource(t *testing.T) {
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sources, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	engine := NewEngine(sources)
	store, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := store.CreateAccount("shelf-auto", "", "shelf-auto-password")
	if err != nil {
		t.Fatal(err)
	}
	slow := addSearchSource(t, engine.catalog, "慢源", "slow-add.example", true)
	short := addSearchSource(t, engine.catalog, "短目录", "short-add.example", true)
	long := addSearchSource(t, engine.catalog, "长目录", "long-add.example", true)
	cancelled := make(chan struct{})
	var requests atomic.Int32
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		if req.URL.Hostname() == "slow-add.example" {
			<-req.Context().Done()
			close(cancelled)
			return nil, req.Context().Err()
		}
		n := 2
		if req.URL.Hostname() == "long-add.example" {
			n = 5
		}
		html := `<nav id="chapters">`
		for i := 1; i <= n; i++ {
			html += fmt.Sprintf(`<a href="/%d">第%d章</a>`, i, i)
		}
		return searchHTML(200, html+"</nav>", req), nil
	})
	ticket := func(source catalog.Source) string {
		return engine.ticket(ticketData{UID: reader.ID, Source: source.ID, URL: source.URL + "/book",
			Title: "星海", Author: "林岚", Expires: time.Now().Add(time.Minute).Unix()})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	item, created, err := engine.AddOnlineBookBest(ctx, store, reader.Username, reader.ID, ticket(slow), []string{ticket(short), ticket(long)})
	if err != nil || !created || item.SourceID != long.ID || item.Chapters != 5 {
		t.Fatalf("expected longest completed catalog, got %+v, %v, %v", item, created, err)
	}
	select {
	case <-cancelled:
	case <-ctx.Done():
		t.Fatal("slow source was not cancelled")
	}
	duplicate, created, err := engine.AddOnlineBookBest(ctx, store, reader.Username, reader.ID, ticket(short), nil)
	if err != nil || created || duplicate.ID != item.ID || requests.Load() != 3 {
		t.Fatalf("adding an existing book should reuse the local catalog, got %+v, %v, %v (%d requests)", duplicate, created, err, requests.Load())
	}
}

func TestSavedSourcesSwitchWithoutDuplicatingBook(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	sources, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	u, err := store.CreateAccount("shelf-reader", "", "shelf-password")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateAccount("other-reader", "", "other-password")
	if err != nil {
		t.Fatal(err)
	}
	a := addSearchSource(t, sources, "甲源", "alpha.example", true)
	b := addSearchSource(t, sources, "乙源", "beta.example", true)
	c := addSearchSource(t, sources, "坏源", "broken.example", true)
	d := addSearchSource(t, sources, "重名", "different.example", true)

	engine := NewEngine(sources)
	engine.client.Transport = fakeHTTP(func(req *http.Request) (*http.Response, error) {
		host, path := req.URL.Hostname(), req.URL.Path
		switch path {
		case "/search":
			author := "作者：林岚"
			if host == "different.example" {
				author = "王帆"
			}
			return searchHTML(200, searchRow("/book", "山间夜话", author, ""), req), nil
		case "/book":
			frontMatter := ""
			first, second := "第一章 夜雨", "第二章 渡河"
			if host != "alpha.example" {
				frontMatter = `<a href="/preface">序章</a>`
				first, second = "第1章：夜雨", "第２章 · 渡河"
			}
			h := fmt.Sprintf(`<nav id="chapters">%s<a href="/1">%s</a><a href="/2">%s</a></nav>`,
				frontMatter, first, second)
			return searchHTML(200, h, req), nil
		case "/preface", "/1", "/2":
			if host == "broken.example" {
				return searchHTML(503, "unavailable", req), nil
			}
			return searchHTML(200, `<main id="text">正文来源：`+host+`</main>`, req), nil
		default:
			return nil, fmt.Errorf("unexpected URL %s", req.URL)
		}
	})
	all, err := engine.SearchAll(ctx, u.ID, "山间夜话")
	if err != nil || len(all.Results) != 2 {
		t.Fatalf("search = %+v, %v", all, err)
	}
	tickets := map[string]string{}
	for _, result := range all.Results {
		for _, variant := range result.Variants {
			tickets[variant.SourceID] = variant.Ticket
		}
	}
	if len(tickets) != 4 {
		t.Fatalf("tickets for %d sources, want 4", len(tickets))
	}
	if _, _, err := engine.AddOnlineBook(ctx, store, other.Username, other.ID, tickets[a.ID], nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("another account could reuse a ticket: %v", err)
	}
	if _, _, err := engine.AddOnlineBook(ctx, store, u.Username, u.ID, tickets[a.ID], []string{tickets[d.ID]}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("same title with mismatched author accepted: %v", err)
	}
	saved, created, err := engine.AddOnlineBook(ctx, store, u.Username, u.ID, tickets[a.ID], []string{tickets[b.ID], tickets[c.ID]})
	if err != nil || !created || saved.SourceID != a.ID || saved.SourceRevision != 0 || saved.Chapters != 2 {
		t.Fatalf("initial add = %+v, %t, %v", saved, created, err)
	}
	if duplicate, created, err := engine.AddOnlineBook(ctx, store, u.Username, u.ID, tickets[b.ID], nil); err != nil ||
		created || duplicate.ID != saved.ID || duplicate.SourceID != a.ID {
		t.Fatalf("duplicate add = %+v, %t, %v", duplicate, created, err)
	}
	list, err := engine.SourcesForBook(ctx, store, u.Username, u.ID, saved.ID, false)
	if err != nil || list.SourceID != a.ID || len(list.Sources) != 3 || list.Sources[0].SourceName != "甲源" || list.Sources[0].Chapters != 2 {
		t.Fatalf("options = %+v, %v", list, err)
	}
	if _, err := engine.SourcesForBook(ctx, store, other.Username, other.ID, saved.ID, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another account could read alternatives: %v", err)
	}
	counts, err := engine.SourceCountsForBook(ctx, store, u.Username, saved.ID)
	if err != nil || counts.SourceID != a.ID || !reflect.DeepEqual(counts.Counts, map[string]int{a.ID: 2, b.ID: 3, c.ID: 3}) {
		t.Fatalf("expected counts from saved catalogs without fetching bodies: %+v, %v", counts, err)
	}
	if _, err := engine.SourceCountsForBook(ctx, store, other.Username, saved.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another account could count the alternatives: %v", err)
	}
	original := Progress{Chapter: 1, Position: .55}
	if _, err := store.SaveProgress(u.Username, saved.ID, original); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.SwitchBookSourceWithPreview(ctx, store, u.Username, saved.ID, c.ID, nil, nil, false); !errors.Is(err, ErrFetch) {
		t.Fatalf("broken chapter should prevent switching: %v", err)
	}
	before, titles, err := store.GetBookDetails(ctx, u.Username, saved.ID)
	if err != nil || before.SourceID != a.ID || before.Progress != original || !reflect.DeepEqual(titles, []string{"第一章 夜雨", "第二章 渡河"}) {
		t.Fatalf("failure changed original book: %+v %v, %v", before, titles, err)
	}
	stale := int64(0)
	switchAt := Progress{Chapter: 1, Position: .73}
	switched, err := engine.SwitchBookSourceWithPreview(ctx, store, u.Username, saved.ID, b.ID, &stale, &switchAt, true)
	if err == nil && (switched.Preview == nil || switched.Preview.Text != "正文来源：beta.example" ||
		switched.Preview.SourceID != b.ID || switched.Preview.SourceRevision != 1 ||
		!reflect.DeepEqual(switched.Titles, []string{"序章", "第1章：夜雨", "第２章 · 渡河"})) {
		t.Fatalf("switch should return a versioned preview with the authoritative catalog: %+v", switched)
	}
	if err != nil || switched.SourceID != b.ID || switched.ID != saved.ID || switched.SourceRevision != 1 ||
		switched.Progress != (Progress{Chapter: 2, Position: .73}) || !switched.AddedAt.Equal(saved.AddedAt) {
		t.Fatalf("switch = %+v, %v", switched, err)
	}
	sourceID, revision, ch, err := store.GetChapterVersioned(ctx, u.Username, saved.ID, 2)
	if err != nil || sourceID != b.ID || revision != 1 || ch.Title != "第２章 · 渡河" || ch.URL != "https://beta.example/2" {
		t.Fatalf("versioned chapter = %s, %d, %+v, %v", sourceID, revision, ch, err)
	}
	if _, err := store.SaveProgress(u.Username, saved.ID, Progress{Chapter: 0, Position: .1, SourceRevision: &stale}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale progress accepted: %v", err)
	}
	if _, err := store.SaveProgress(u.Username, saved.ID, Progress{Chapter: 0, Position: .15}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("versionless progress overwrote switched book: %v", err)
	}
	if _, err := engine.SwitchBookSourceWithPreview(ctx, store, u.Username, saved.ID, a.ID, &stale, nil, false); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale source change accepted: %v", err)
	}
	if _, err := sources.SetEnabled(b.ID, false); err != nil {
		t.Fatal(err)
	}
	list, err = engine.SourcesForBook(ctx, store, u.Username, u.ID, saved.ID, false)
	if err != nil || list.SourceID != b.ID || list.Sources[0].SourceID != b.ID || list.Sources[0].Available {
		t.Fatalf("disabled active source not represented: %+v, %v", list, err)
	}
	back, err := engine.SwitchBookSourceWithPreview(ctx, store, u.Username, saved.ID, a.ID, &revision, nil, false)
	if err != nil || back.ID != saved.ID || back.SourceRevision != 2 || back.SourceID != a.ID || back.Progress != switchAt {
		t.Fatalf("switch back = %+v, %v", back, err)
	}
	if sourceID, revision, _, err := store.GetChapterVersioned(ctx, u.Username, saved.ID, 2); sourceID != a.ID || revision != 2 || !errors.Is(err, ErrNotFound) {
		t.Fatalf("old index should still expose owned catalog version: %s, %d, %v", sourceID, revision, err)
	}
	books, err := store.ListShelf(ctx, u.Username)
	if err != nil || len(books) != 1 {
		t.Fatalf("source switch duplicated shelf item: %+v, %v", books, err)
	}

	legacy, err := store.AddBookContext(ctx, other.Username, Book{Title: "山间夜话", Author: "林岚", Format: "在线", SourceID: a.ID,
		Chapters: []Chapter{{Title: "第一章 夜雨", URL: "https://alpha.example/1"}}})
	if err != nil {
		t.Fatal(err)
	}
	legacyBefore, err := engine.SourcesForBook(ctx, store, other.Username, other.ID, legacy.ID, false)
	if err != nil || len(legacyBefore.Sources) != 1 {
		t.Fatalf("legacy before refresh = %+v, %v", legacyBefore, err)
	}
	legacyAfter, err := engine.SourcesForBook(ctx, store, other.Username, other.ID, legacy.ID, true)
	if err != nil || len(legacyAfter.Sources) != 2 || !slices.ContainsFunc(legacyAfter.Sources, func(v SourceChoice) bool { return v.SourceID == c.ID }) {
		t.Fatalf("legacy after refresh = %+v, %v", legacyAfter, err)
	}
	if err := store.RemoveBook(u.Username, saved.ID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM reader_book_sources WHERE book_id = ?", saved.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("orphaned alternatives: count=%d, err=%v", count, err)
	}
}

func TestSourceSchemaMigratesLegacyShelf(t *testing.T) {
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	legacy, _, _ := strings.Cut(readerSchema, "CREATE TABLE IF NOT EXISTS reader_book_sources")
	legacy = strings.Replace(legacy, "\tsource_revision INTEGER NOT NULL DEFAULT 0 CHECK (source_revision >= 0),\n", "", 1)
	legacy = strings.Replace(legacy, "\timported_bytes INTEGER NOT NULL DEFAULT 0 CHECK (imported_bytes >= 0),\n", "", 1)
	legacy = strings.Replace(legacy, "\tcover_url TEXT NOT NULL DEFAULT '',\n", "", 1)
	if _, err := db.Exec(legacy); err != nil {
		t.Fatal(err)
	}
	const userID, bookID = "legacy-user", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	now := timestamp(time.Now())
	if _, err := db.Exec(`INSERT INTO reader_accounts VALUES (?, 'before', '', 1, ?, X'01')`, userID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO reader_books VALUES (?, ?, '旧书', '旧作者', '在线', 1, 0, .4, ?, NULL, 'old-source')`, userID, bookID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO reader_chapters VALUES (?, ?, 0, '旧章节', '', 'https://alpha.example/1')`, userID, bookID); err != nil {
		t.Fatal(err)
	}
	store, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	item, titles, err := store.GetBookDetails(context.Background(), "before", bookID)
	if err != nil || item.SourceID != "old-source" || item.SourceRevision != 0 || item.Progress.Position != .4 ||
		!reflect.DeepEqual(titles, []string{"旧章节"}) {
		t.Fatalf("legacy shelf lost: %+v %v, %v", item, titles, err)
	}
	if err := initializeReader(db); err != nil {
		t.Fatalf("reopening migrated schema: %v", err)
	}
}

func TestSourceProgressFallback(t *testing.T) {
	p := Progress{Chapter: 4, Position: .6}
	ch := []Chapter{{Title: "序章"}, {Title: "第一百零二章 渡河"}, {Title: "第一百零三章 归途"}}
	if want := (Progress{Chapter: 1, Position: .6}); matchChapter(p, "第102章·渡河", ch) != want {
		t.Fatal("Arabic and Chinese forms of same chapter should preserve position")
	}
	if want := (Progress{Chapter: 2}); matchChapter(p, "第二十章 降温", ch) != want {
		t.Fatal("missing chapter should clamp old index and reset position")
	}
}
