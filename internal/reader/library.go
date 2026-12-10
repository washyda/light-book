package reader

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"time"
)

type Progress struct {
	Chapter        int     `json:"chapter"`
	Position       float64 `json:"position"`
	SourceRevision *int64  `json:"sourceRevision,omitempty"`
}

type ShelfItem struct {
	ID             string     `json:"id"`
	Title          string     `json:"title"`
	Author         string     `json:"author"`
	Format         string     `json:"format"`
	Chapters       int        `json:"chapters"`
	Progress       Progress   `json:"progress"`
	AddedAt        time.Time  `json:"addedAt"`
	ReadAt         *time.Time `json:"readAt,omitempty"`
	SourceID       string     `json:"sourceId,omitempty"`
	SourceRevision int64      `json:"sourceRevision,omitempty"`
	coverURL       string
}

type Chapter struct {
	Title   string `json:"title"`
	Text    string `json:"text,omitempty"`
	URL     string `json:"url,omitempty"`
	nextURL string
}

type Book struct {
	Title      string    `json:"title"`
	Author     string    `json:"author"`
	Format     string    `json:"format"`
	SourceID   string    `json:"sourceId,omitempty"`
	Chapters   []Chapter `json:"chapters"`
	coverURL   string
	tocPartial bool
}

var bookIDPattern = regexp.MustCompile("^[0-9a-f]{32}$")

const shelfColumns = "id, title, author, format, chapter_count, progress_chapter, progress_position, added_at, read_at, source_id, source_revision, cover_url"

func scanShelf(row rowScanner) (ShelfItem, error) {
	var item ShelfItem
	var addedAt string
	var readAt sql.NullString
	if err := row.Scan(
		&item.ID, &item.Title, &item.Author, &item.Format, &item.Chapters,
		&item.Progress.Chapter, &item.Progress.Position, &addedAt, &readAt,
		&item.SourceID, &item.SourceRevision, &item.coverURL,
	); err != nil {
		return ShelfItem{}, err
	}
	var err error
	item.AddedAt, err = time.Parse(timestampLayout, addedAt)
	if err != nil {
		return ShelfItem{}, err
	}
	if readAt.Valid {
		read, err := time.Parse(timestampLayout, readAt.String)
		if err != nil {
			return ShelfItem{}, err
		}
		item.ReadAt = &read
	}
	return item, nil
}

func readShelfBook(ctx context.Context, tx *sql.Tx, userID, id string) (ShelfItem, error) {
	item, err := scanShelf(tx.QueryRowContext(ctx, "SELECT "+shelfColumns+" FROM reader_books WHERE user_id = ? AND id = ?", userID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ShelfItem{}, ErrNotFound
	}
	return item, err
}

func (s *Store) ListShelf(ctx context.Context, username string) ([]ShelfItem, error) {
	tx, err := s.readDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	userID, err := enabledAccountID(ctx, tx, username)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+shelfColumns+` FROM reader_books
		WHERE user_id = ? ORDER BY COALESCE(read_at, added_at) DESC, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ShelfItem{}
	for rows.Next() {
		item, err := scanShelf(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func insertBook(ctx context.Context, tx *sql.Tx, userID string, item ShelfItem, b Book) error {
	if item.Chapters != len(b.Chapters) || item.Chapters == 0 {
		return ErrInvalid
	}
	var readAt any
	if item.ReadAt != nil {
		readAt = timestamp(*item.ReadAt)
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO reader_books (user_id, "+shelfColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		userID, item.ID, item.Title, item.Author, item.Format, item.Chapters,
		item.Progress.Chapter, item.Progress.Position, timestamp(item.AddedAt), readAt, item.SourceID, item.SourceRevision, item.coverURL)
	if err != nil {
		return err
	}
	return insertChapters(ctx, tx, userID, item.ID, b.Chapters)
}

func insertChapters(ctx context.Context, tx *sql.Tx, userID, bookID string, chapters []Chapter) error {
	statement, err := tx.PrepareContext(ctx, `INSERT INTO reader_chapters
		(user_id, book_id, chapter_index, title, content, url) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer statement.Close()
	for index, chapter := range chapters {
		if _, err := statement.ExecContext(ctx, userID, bookID, index, chapter.Title, chapter.Text, chapter.URL); err != nil {
			return err
		}
	}
	return nil
}

const (
	maxImportedBytesPerAccount = 256 << 20
	maxImportedBytesTotal      = 2 << 30
)

var ErrStorageQuota = errors.New("图书导入空间已满，请先移除部分已导入书籍")

func (s *Store) AddBookContext(ctx context.Context, username string, b Book) (ShelfItem, error) {
	if len(b.Chapters) == 0 {
		return ShelfItem{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ShelfItem{}, err
	}
	defer tx.Rollback()
	userID, err := enabledAccountID(ctx, tx, username)
	if err != nil {
		return ShelfItem{}, err
	}
	var size int64
	if b.Format == "TXT" || b.Format == "EPUB" {
		size = int64(len(b.Title) + len(b.Author))
		for _, chapter := range b.Chapters {
			size += int64(len(chapter.Title) + len(chapter.Text))
		}
		var accountUsed, totalUsed int64
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(CASE WHEN user_id = ? THEN imported_bytes ELSE 0 END), 0),
			coalesce(sum(imported_bytes), 0) FROM reader_books`, userID).Scan(&accountUsed, &totalUsed); err != nil {
			return ShelfItem{}, err
		}
		if size > maxImportedBytesPerAccount-accountUsed || size > maxImportedBytesTotal-totalUsed {
			return ShelfItem{}, ErrStorageQuota
		}
	}
	item, err := newShelfBook(ctx, tx, userID, b)
	if err != nil {
		return ShelfItem{}, err
	}
	if size > 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE reader_books SET imported_bytes = ? WHERE user_id = ? AND id = ?`,
			size, userID, item.ID); err != nil {
			return ShelfItem{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ShelfItem{}, err
	}
	return item, nil
}

func newShelfBook(ctx context.Context, tx *sql.Tx, userID string, b Book) (ShelfItem, error) {
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM reader_books WHERE user_id = ?", userID).Scan(&count); err != nil {
		return ShelfItem{}, err
	}
	if count >= 500 {
		return ShelfItem{}, ErrLimit
	}
	id, err := randomID(16)
	if err != nil {
		return ShelfItem{}, err
	}
	item := ShelfItem{ID: id, Title: b.Title, Author: b.Author, Format: b.Format,
		Chapters: len(b.Chapters), AddedAt: time.Now().UTC(), SourceID: b.SourceID, coverURL: b.coverURL}
	if err := insertBook(ctx, tx, userID, item, b); err != nil {
		return ShelfItem{}, err
	}
	return item, nil
}

type bookRead struct {
	tx     *sql.Tx
	userID string
	item   ShelfItem
}

func (s *Store) openBookRead(ctx context.Context, username, id string) (bookRead, error) {
	if !bookIDPattern.MatchString(id) {
		return bookRead{}, ErrNotFound
	}
	tx, err := s.readDB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return bookRead{}, err
	}
	userID, err := enabledAccountID(ctx, tx, username)
	if err != nil {
		tx.Rollback()
		return bookRead{}, err
	}
	item, err := readShelfBook(ctx, tx, userID, id)
	if err != nil {
		tx.Rollback()
		return bookRead{}, err
	}
	return bookRead{tx: tx, userID: userID, item: item}, nil
}

func (s *Store) GetBookDetails(ctx context.Context, username, id string) (ShelfItem, []string, error) {
	b, err := s.openBookRead(ctx, username, id)
	if err != nil {
		return ShelfItem{}, nil, err
	}
	defer b.tx.Rollback()
	rows, err := b.tx.QueryContext(ctx, `SELECT title FROM reader_chapters
		WHERE user_id = ? AND book_id = ? ORDER BY chapter_index`, b.userID, id)
	if err != nil {
		return ShelfItem{}, nil, err
	}
	defer rows.Close()
	titles := make([]string, 0, b.item.Chapters)
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			return ShelfItem{}, nil, err
		}
		titles = append(titles, title)
	}
	if err := rows.Err(); err != nil {
		return ShelfItem{}, nil, err
	}
	if len(titles) != b.item.Chapters {
		return ShelfItem{}, nil, fmt.Errorf("书籍 %s 的章节记录不完整", id)
	}
	return b.item, titles, nil
}

// GetChapterVersioned returns the version for an owned book even if the index
// does not exist, so a caller can distinguish a stale catalog from a bad index.
func (s *Store) GetChapterVersioned(ctx context.Context, username, id string, index int) (string, int64, Chapter, error) {
	b, err := s.openBookRead(ctx, username, id)
	if err != nil {
		return "", 0, Chapter{}, err
	}
	defer b.tx.Rollback()
	if index < 0 || index >= b.item.Chapters {
		return b.item.SourceID, b.item.SourceRevision, Chapter{}, ErrNotFound
	}
	var c Chapter
	if err := b.tx.QueryRowContext(ctx, `SELECT chapter.title, chapter.content, chapter.url, coalesce(next.url, '')
		FROM reader_chapters AS chapter
		LEFT JOIN reader_chapters AS next ON next.user_id = chapter.user_id
			AND next.book_id = chapter.book_id AND next.chapter_index = chapter.chapter_index + 1
		WHERE chapter.user_id = ? AND chapter.book_id = ? AND chapter.chapter_index = ?`, b.userID, id, index).
		Scan(&c.Title, &c.Text, &c.URL, &c.nextURL); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return b.item.SourceID, b.item.SourceRevision, Chapter{}, ErrNotFound
		}
		return "", 0, Chapter{}, err
	}
	return b.item.SourceID, b.item.SourceRevision, c, nil
}

func (s *Store) GetOfflineChapters(ctx context.Context, username, id string, from, count int) ([]Chapter, error) {
	b, err := s.openBookRead(ctx, username, id)
	if err != nil {
		return nil, err
	}
	defer b.tx.Rollback()
	if b.item.Format != "TXT" && b.item.Format != "EPUB" {
		return nil, ErrUnsupported
	}
	if from < 0 || from >= b.item.Chapters {
		return nil, ErrNotFound
	}
	if count < 1 || count > 8 {
		return nil, ErrInvalid
	}
	return b.chapterRange(ctx, from, min(count, b.item.Chapters-from))
}

func (b bookRead) chapterRange(ctx context.Context, from, count int) ([]Chapter, error) {
	rows, err := b.tx.QueryContext(ctx, `SELECT chapter_index, title, content, url FROM reader_chapters
		WHERE user_id = ? AND book_id = ? AND chapter_index >= ?
		ORDER BY chapter_index LIMIT ?`, b.userID, b.item.ID, from, count)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Chapter, 0, count)
	for rows.Next() {
		var c Chapter
		var index int
		if err := rows.Scan(&index, &c.Title, &c.Text, &c.URL); err != nil {
			return nil, err
		}
		if index != from+len(out) {
			return nil, fmt.Errorf("书籍 %s 的章节记录不完整", b.item.ID)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) != count {
		return nil, fmt.Errorf("书籍 %s 的章节记录不完整", b.item.ID)
	}
	return out, nil
}

func validProgress(p Progress, chapterCount int) bool {
	return p.Chapter >= 0 && p.Chapter < chapterCount && p.Position >= 0 && p.Position <= 1
}

func (s *Store) SaveProgress(username, id string, p Progress) (ShelfItem, error) {
	return s.SaveProgressContext(context.Background(), username, id, p)
}

func (s *Store) SaveProgressContext(ctx context.Context, username, id string, p Progress) (ShelfItem, error) {
	return s.SaveProgressAt(ctx, username, id, p, nil, false)
}

func (s *Store) SaveProgressAt(ctx context.Context, username, id string, p Progress, readAt *time.Time, onlyIfNewer bool) (ShelfItem, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ShelfItem{}, err
	}
	defer tx.Rollback()
	userID, err := enabledAccountID(ctx, tx, username)
	if err != nil {
		return ShelfItem{}, err
	}
	item, err := readShelfBook(ctx, tx, userID, id)
	if err != nil {
		return ShelfItem{}, err
	}
	if p.SourceRevision == nil && item.SourceRevision != 0 || p.SourceRevision != nil && *p.SourceRevision != item.SourceRevision {
		return ShelfItem{}, ErrVersionConflict
	}
	if !validProgress(p, item.Chapters) {
		return ShelfItem{}, ErrInvalid
	}
	// An interrupted acknowledgement can leave an already superseded checkpoint
	// on the device. Return the winning position so the client can retire it.
	if onlyIfNewer && item.ReadAt != nil && (readAt == nil || readAt.Before(*item.ReadAt)) {
		return item, nil
	}
	now := time.Now().UTC()
	if readAt != nil && readAt.Before(now) {
		now = readAt.UTC()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE reader_books SET progress_chapter = ?, progress_position = ?, read_at = ?
		WHERE user_id = ? AND id = ?`, p.Chapter, p.Position, timestamp(now), userID, id); err != nil {
		return ShelfItem{}, err
	}
	if err := tx.Commit(); err != nil {
		return ShelfItem{}, err
	}
	item.Progress, item.ReadAt = Progress{Chapter: p.Chapter, Position: p.Position}, &now
	return item, nil
}

func (s *Store) RemoveBook(username, id string) error {
	return s.RemoveBookContext(context.Background(), username, id)
}

func (s *Store) RemoveBookContext(ctx context.Context, username, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	userID, err := enabledAccountID(ctx, tx, username)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM reader_books WHERE user_id = ? AND id = ?", userID, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return ErrNotFound
	}
	return tx.Commit()
}
