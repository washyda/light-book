package reader

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

const MaxOnlineAlternatives = 48
const (
	automaticAddCandidates = 3
	addCatalogBudget       = 7 * time.Second
	addCatalogCompare      = 850 * time.Millisecond
)

type SourceChoice struct {
	SourceID   string `json:"sourceId"`
	SourceName string `json:"sourceName"`
	Available  bool   `json:"available"`
	Chapters   int    `json:"chapters,omitempty"`
}

type BookSources struct {
	SourceID string         `json:"sourceId,omitempty"`
	Sources  []SourceChoice `json:"sources"`
}

type BookSourceCounts struct {
	SourceID string         `json:"sourceId,omitempty"`
	Counts   map[string]int `json:"counts"`
}

type SourceMatchConfirmation struct {
	Chapter int    `json:"candidateChapter"`
	Title   string `json:"candidateTitle"`
}

func (*SourceMatchConfirmation) Error() string {
	return "新书源没有匹配到当前章节，请确认后再切换"
}

type BookSourcePreview struct {
	Title          string `json:"title"`
	Text           string `json:"text"`
	SourceID       string `json:"sourceId"`
	SourceRevision int64  `json:"sourceRevision"`
}

type BookSourceSwitch struct {
	ShelfItem
	Titles  []string           `json:"titles"`
	Preview *BookSourcePreview `json:"preview,omitempty"`
}

// AddOnlineBook uses signed, reader-bound tickets to save the selected catalog
// and confirmed alternative locations without accepting any URL from the client.
func (e *Engine) AddOnlineBook(ctx context.Context, s *Store, username, uid, ticket string, alternatives []string) (ShelfItem, bool, error) {
	return e.addOnlineBook(ctx, s, username, uid, ticket, alternatives, false)
}

func (e *Engine) AddOnlineBookBest(ctx context.Context, s *Store, username, uid, ticket string, alternatives []string) (ShelfItem, bool, error) {
	return e.addOnlineBook(ctx, s, username, uid, ticket, alternatives, true)
}

func (e *Engine) addOnlineBook(ctx context.Context, s *Store, username, uid, ticket string, alternatives []string, preferLonger bool) (ShelfItem, bool, error) {
	if len(alternatives) > MaxOnlineAlternatives {
		return ShelfItem{}, false, ErrInvalid
	}
	selected, err := e.openTicket(uid, ticket)
	if err != nil {
		return ShelfItem{}, false, err
	}
	locations := []bookLocation{{selected.Source, selected.URL}}
	covers := map[string]string{selected.Source: selected.Cover}
	seen := map[string]bool{selected.Source: true}
	for _, alt := range alternatives {
		t, err := e.openTicket(uid, alt)
		if err != nil {
			return ShelfItem{}, false, err
		}
		if t.Source != selected.Source || t.URL != selected.URL {
			if !SameBook(selected.Title, selected.Author, t.Title, t.Author) {
				return ShelfItem{}, false, fmt.Errorf("%w：备选来源不是同一本书", ErrInvalid)
			}
		}
		if !seen[t.Source] {
			seen[t.Source] = true
			locations = append(locations, bookLocation{t.Source, t.URL})
			covers[t.Source] = t.Cover
		}
	}
	book := Book{Title: selected.Title, Author: selected.Author, SourceID: selected.Source, Format: "在线", coverURL: selected.Cover}
	item, _, err := s.saveOnlineBook(ctx, username, book, locations)
	if err != nil || item.ID != "" {
		return item, false, err
	}
	var opened Book
	if preferLonger && len(locations) > 1 {
		opened, err = e.bestAddCatalog(ctx, selected.Title, selected.Author, locations[:min(automaticAddCandidates, len(locations))])
	} else {
		probe, cancel := context.WithTimeout(ctx, addCatalogBudget)
		opened, err = e.openLocation(probe, selected.Title, selected.Author, locations[0])
		timedOut := errors.Is(probe.Err(), context.DeadlineExceeded)
		cancel()
		if err != nil && timedOut {
			err = fmt.Errorf("%w：读取目录超时", ErrFetch)
		}
	}
	if err != nil {
		return ShelfItem{}, false, err
	}
	if opened.coverURL == "" {
		opened.coverURL = covers[opened.SourceID]
	}
	return s.saveOnlineBook(ctx, username, opened, locations)
}

// Start the likely candidates together. Once one works, give the others only
// a short window to beat its catalog instead of making the reader wait on all.
func (e *Engine) bestAddCatalog(ctx context.Context, title, author string, locations []bookLocation) (Book, error) {
	probe, cancel := context.WithTimeout(ctx, addCatalogBudget)
	defer cancel()
	type result struct {
		index int
		book  Book
		err   error
	}
	results := make(chan result, len(locations))
	for i, location := range locations {
		go func() {
			book, err := e.openLocation(probe, title, author, location)
			results <- result{i, book, err}
		}()
	}
	best, bestOrder := Book{}, len(locations)
	var timeout *time.Timer
	var grace <-chan time.Time
	defer func() {
		if timeout != nil {
			timeout.Stop()
		}
	}()
	var firstFailure error
	record := func(r result) {
		if r.err != nil {
			if r.index == 0 {
				firstFailure = r.err
			}
			return
		}
		if len(r.book.Chapters) > len(best.Chapters) || len(r.book.Chapters) == len(best.Chapters) && r.index < bestOrder {
			best, bestOrder = r.book, r.index
		}
	}
	finished := 0
	for finished < len(locations) {
		select {
		case r := <-results:
			record(r)
			finished++
			if r.err == nil && grace == nil && finished < len(locations) {
				timeout = time.NewTimer(addCatalogCompare)
				grace = timeout.C
			}
		case <-grace:
			goto collected
		case <-probe.Done():
			goto collected
		}
	}
collected:
	// Keep any completed result already queued at the deadline.
	for len(results) > 0 {
		record(<-results)
	}
	if err := ctx.Err(); err != nil {
		return Book{}, err
	}
	if len(best.Chapters) > 0 {
		return best, nil
	}
	if firstFailure != nil && !errors.Is(firstFailure, context.DeadlineExceeded) {
		return Book{}, firstFailure
	}
	return Book{}, fmt.Errorf("%w：未能读取候选目录", ErrFetch)
}

func (e *Engine) SourcesForBook(ctx context.Context, s *Store, username, uid, id string, refresh bool) (BookSources, error) {
	item, locations, err := s.bookLocations(ctx, username, id)
	if err != nil {
		return BookSources{}, err
	}
	if refresh && item.SourceID != "" && SameBook(item.Title, item.Author, item.Title, item.Author) {
		keyword := []rune(item.Title)
		discovered, err := e.SearchAll(ctx, uid, string(keyword[:min(80, len(keyword))]))
		if err != nil {
			return BookSources{}, err
		}
		fresh := e.discoveredBookLocations(uid, item, discovered.Results)
		if len(fresh) > 0 {
			if err := s.saveBookLocations(ctx, username, id, fresh); err != nil {
				return BookSources{}, err
			}
		}
		// The source may have changed while the search was running.
		item, locations, err = s.bookLocations(ctx, username, id)
		if err != nil {
			return BookSources{}, err
		}
	}
	return e.bookSourceChoices(item, locations), nil
}

func (e *Engine) discoveredBookLocations(uid string, item ShelfItem, results []GroupedSearchResult) []bookLocation {
	var locations []bookLocation
	seen := make(map[string]bool)
	for _, result := range results {
		if !SameBook(item.Title, item.Author, result.Title, result.Author) {
			continue
		}
		for _, variant := range result.Variants {
			if seen[variant.SourceID] {
				continue
			}
			t, err := e.openTicket(uid, variant.Ticket)
			if err == nil && SameBook(item.Title, item.Author, t.Title, t.Author) {
				seen[t.Source] = true
				locations = append(locations, bookLocation{t.Source, t.URL})
			}
		}
	}
	return locations
}

func (e *Engine) bookSourceChoices(item ShelfItem, locations []bookLocation) BookSources {
	response := BookSources{SourceID: item.SourceID, Sources: []SourceChoice{}}
	if item.SourceID == "" {
		return response
	}
	choice, _ := e.sourceChoice(item.SourceID)
	choice.Chapters = item.Chapters
	response.Sources = append(response.Sources, choice)
	other := []SourceChoice{}
	for _, loc := range locations {
		if loc.sourceID == item.SourceID {
			continue
		}
		if choice, ok := e.sourceChoice(loc.sourceID); ok {
			other = append(other, choice)
		}
	}
	slices.SortFunc(other, func(a, b SourceChoice) int {
		if a.SourceName < b.SourceName || a.SourceName == b.SourceName && a.SourceID < b.SourceID {
			return -1
		}
		if a.SourceID == b.SourceID {
			return 0
		}
		return 1
	})
	response.Sources = append(response.Sources, other...)
	return response
}

// Count only catalogs attached to this reader's saved book. Chapter bodies are
// never fetched, and a slow or broken catalog does not hide the other counts.
func (e *Engine) SourceCountsForBook(ctx context.Context, s *Store, username, id string) (BookSourceCounts, error) {
	item, locations, err := s.bookLocations(ctx, username, id)
	if err != nil {
		return BookSourceCounts{}, err
	}
	response := BookSourceCounts{SourceID: item.SourceID, Counts: make(map[string]int)}
	if item.SourceID == "" {
		return response, nil
	}
	response.Counts[item.SourceID] = item.Chapters
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	jobs := make(chan bookLocation, min(len(locations), MaxOnlineAlternatives))
	for _, loc := range locations {
		if loc.sourceID == item.SourceID || len(jobs) == cap(jobs) {
			continue
		}
		if _, available := e.sourceChoice(loc.sourceID); available {
			jobs <- loc
		}
	}
	close(jobs)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for range min(3, len(jobs)) {
		wg.Go(func() {
			for loc := range jobs {
				if ctx.Err() != nil {
					return
				}
				probe, cancel := context.WithTimeout(ctx, 6*time.Second)
				book, err := e.openLocation(backgroundSourceContext(probe), item.Title, item.Author, loc)
				cancel()
				if err == nil {
					mu.Lock()
					response.Counts[loc.sourceID] = len(book.Chapters)
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	return response, nil
}

func (e *Engine) sourceChoice(id string) (SourceChoice, bool) {
	choice := SourceChoice{SourceID: id, SourceName: "原书源"}
	item, raw, err := e.catalog.Get(id)
	if err == nil {
		choice.SourceName = item.Name
		_, choice.Available = compatible(item, raw)
	}
	return choice, choice.Available
}

func (e *Engine) SwitchBookSourceWithPreview(ctx context.Context, s *Store, username, id, sourceID string, revision *int64, progress *Progress, requireConfident bool) (result BookSourceSwitch, err error) {
	ctx, cancelRound := context.WithTimeout(ctx, 14*time.Second)
	defer cancelRound()
	defer func() {
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("%w：换源超时，仍在使用原书源", ErrFetch)
		}
	}()
	if sourceID == "" || len(sourceID) > 128 {
		return BookSourceSwitch{}, ErrInvalid
	}
	item, locations, err := s.bookLocations(ctx, username, id)
	if err != nil {
		return BookSourceSwitch{}, err
	}
	if item.SourceID == "" {
		return BookSourceSwitch{}, fmt.Errorf("%w：本地导入的书籍没有可切换的书源", ErrUnsupported)
	}
	if revision != nil && *revision != item.SourceRevision {
		return BookSourceSwitch{}, ErrVersionConflict
	}
	if sourceID == item.SourceID {
		item, titles, err := s.GetBookDetails(ctx, username, id)
		if err == nil && (item.SourceID != sourceID || revision != nil && item.SourceRevision != *revision) {
			err = ErrVersionConflict
		}
		return BookSourceSwitch{ShelfItem: item, Titles: titles}, err
	}
	var location bookLocation
	for _, loc := range locations {
		if loc.sourceID == sourceID {
			location = loc
			break
		}
	}
	if location.address == "" {
		return BookSourceSwitch{}, ErrNotFound
	}
	if requireConfident && progress == nil || progress != nil && !validProgress(*progress, item.Chapters) {
		return BookSourceSwitch{}, ErrInvalid
	}
	current := item.Progress
	if progress != nil {
		current = *progress
	}
	_, currentRevision, currentChapter, err := s.GetChapterVersioned(ctx, username, id, current.Chapter)
	if err != nil {
		return BookSourceSwitch{}, err
	}
	if currentRevision != item.SourceRevision {
		return BookSourceSwitch{}, ErrVersionConflict
	}
	// Fetch first; network and parsing failures leave the old catalog and
	// progress untouched. Check the mapped chapter as well as the catalog:
	// some sources have a functioning index but no accessible content.
	next, err := e.openLocation(ctx, item.Title, item.Author, location)
	if err != nil {
		return BookSourceSwitch{}, err
	}
	mapped, confidence := matchChapterRank(current, currentChapter.Title, next.Chapters)
	if requireConfident && confidence < 2 {
		return BookSourceSwitch{}, &SourceMatchConfirmation{Chapter: mapped.Chapter, Title: next.Chapters[mapped.Chapter].Title}
	}
	probe, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	verified, err := e.ReadChapter(probe, next.SourceID, next.Chapters[mapped.Chapter])
	if err != nil {
		return BookSourceSwitch{}, err
	}
	// The optimistic revision check is repeated with the database lock held.
	saved, err := s.replaceBookSource(ctx, username, id, item.SourceRevision, next, progress)
	if err != nil {
		return BookSourceSwitch{}, err
	}
	result = BookSourceSwitch{ShelfItem: saved, Titles: make([]string, len(next.Chapters))}
	for i, chapter := range next.Chapters {
		result.Titles[i] = chapter.Title
	}
	if saved.Progress.Chapter == mapped.Chapter && verified.Text != "" {
		result.Preview = &BookSourcePreview{verified.Title, verified.Text, saved.SourceID, saved.SourceRevision}
	}
	return result, nil
}

type BookCatalogRefresh struct {
	ShelfItem
	Titles  []string `json:"titles"`
	Changed bool     `json:"changed"`
	Added   int      `json:"added"`
}

// RefreshBookCatalog fetches the current online source's catalog bypassing the
// in-memory catalog cache. When titles and chapter URLs are unchanged, the
// stored source revision is preserved so downloaded offline chapters stay valid.
func (e *Engine) RefreshBookCatalog(ctx context.Context, s *Store, username, id string, revision *int64, progress *Progress) (result BookCatalogRefresh, err error) {
	ctx, cancelRound := context.WithTimeout(ctx, 14*time.Second)
	defer cancelRound()
	defer func() {
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("%w：刷新目录超时，仍保留当前目录", ErrFetch)
		}
	}()
	item, locations, err := s.bookLocations(ctx, username, id)
	if err != nil {
		return BookCatalogRefresh{}, err
	}
	if item.SourceID == "" {
		return BookCatalogRefresh{}, fmt.Errorf("%w：本地导入的书籍不支持刷新在线目录", ErrUnsupported)
	}
	if revision != nil && *revision != item.SourceRevision {
		return BookCatalogRefresh{}, ErrVersionConflict
	}
	if progress != nil && !validProgress(*progress, item.Chapters) {
		return BookCatalogRefresh{}, ErrInvalid
	}
	var location bookLocation
	for _, loc := range locations {
		if loc.sourceID == item.SourceID {
			location = loc
			break
		}
	}
	if location.address == "" {
		return BookCatalogRefresh{}, ErrNotFound
	}
	next, err := e.openLocationFresh(ctx, item.Title, item.Author, location)
	if err != nil {
		return BookCatalogRefresh{}, err
	}
	saved, changed, err := s.replaceBookSourceChecked(ctx, username, id, item.SourceRevision, next, progress, true)
	if err != nil {
		return BookCatalogRefresh{}, err
	}
	titles := make([]string, len(next.Chapters))
	for i, chapter := range next.Chapters {
		titles[i] = chapter.Title
	}
	return BookCatalogRefresh{
		ShelfItem: saved,
		Titles:    titles,
		Changed:   changed,
		Added:     max(0, saved.Chapters-item.Chapters),
	}, nil
}
