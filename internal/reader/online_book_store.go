package reader

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type bookLocation struct {
	sourceID string
	address  string
}

// saveOnlineBook is called first without chapters to look up books already
// present without making a network request, and again with a fetched catalog
// when necessary. The lookup before the insert happens in the same transaction.
func (s *Store) saveOnlineBook(ctx context.Context, username string, book Book, locations []bookLocation) (ShelfItem, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ShelfItem{}, false, err
	}
	defer tx.Rollback()
	userID, err := enabledAccountID(ctx, tx, username)
	if err != nil {
		return ShelfItem{}, false, err
	}
	item, err := findOnlineBook(ctx, tx, userID, book, locations)
	found := err == nil
	if err != nil && !errors.Is(err, ErrNotFound) {
		return ShelfItem{}, false, err
	}
	if !found {
		if len(book.Chapters) == 0 {
			return ShelfItem{}, false, nil
		}
		item, err = newShelfBook(ctx, tx, userID, book)
		if err != nil {
			return ShelfItem{}, false, err
		}
	} else if item.coverURL == "" && item.SourceID == book.SourceID && book.coverURL != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE reader_books SET cover_url = ? WHERE user_id = ? AND id = ?`, book.coverURL, userID, item.ID); err != nil {
			return ShelfItem{}, false, err
		}
	}
	if err := mergeLocations(ctx, tx, userID, item.ID, locations, false); err != nil {
		return ShelfItem{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return ShelfItem{}, false, err
	}
	return item, !found, nil
}

func findOnlineBook(ctx context.Context, tx *sql.Tx, userID string, book Book, locations []bookLocation) (ShelfItem, error) {
	if loc := locations[0]; loc.sourceID != "" {
		item, err := scanShelf(tx.QueryRowContext(ctx, "SELECT "+shelfColumns+` FROM reader_books WHERE user_id = ? AND id = (
			SELECT book_id FROM reader_book_sources WHERE user_id = ? AND source_id = ? AND book_url = ? ORDER BY book_id LIMIT 1
		)`, userID, userID, loc.sourceID, loc.address))
		if err == nil || !errors.Is(err, sql.ErrNoRows) {
			return item, err
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+shelfColumns+` FROM reader_books
		WHERE user_id = ? AND source_id != '' ORDER BY added_at, id`, userID)
	if err != nil {
		return ShelfItem{}, err
	}
	defer rows.Close()
	for rows.Next() {
		item, err := scanShelf(rows)
		if err != nil {
			return ShelfItem{}, err
		}
		if SameBook(item.Title, item.Author, book.Title, book.Author) {
			return item, nil
		}
	}
	if err := rows.Err(); err != nil {
		return ShelfItem{}, err
	}
	return ShelfItem{}, ErrNotFound
}

func mergeLocations(ctx context.Context, tx *sql.Tx, userID, bookID string, locations []bookLocation, replace bool) error {
	for _, loc := range locations {
		if _, err := tx.ExecContext(ctx, `INSERT INTO reader_book_sources (user_id, book_id, source_id, book_url)
			VALUES (?, ?, ?, ?) ON CONFLICT (user_id, book_id, source_id)
			DO UPDATE SET book_url = excluded.book_url
			WHERE ? AND reader_book_sources.source_id != (
				SELECT b.source_id FROM reader_books AS b
				WHERE b.user_id = reader_book_sources.user_id AND b.id = reader_book_sources.book_id
			)`, userID, bookID, loc.sourceID, loc.address, replace); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) bookLocations(ctx context.Context, username, id string) (ShelfItem, []bookLocation, error) {
	b, err := s.openBookRead(ctx, username, id)
	if err != nil {
		return ShelfItem{}, nil, err
	}
	defer b.tx.Rollback()
	rows, err := b.tx.QueryContext(ctx, `SELECT source_id, book_url FROM reader_book_sources
		WHERE user_id = ? AND book_id = ? ORDER BY source_id`, b.userID, id)
	if err != nil {
		return ShelfItem{}, nil, err
	}
	defer rows.Close()
	locations := []bookLocation{}
	for rows.Next() {
		var loc bookLocation
		if err := rows.Scan(&loc.sourceID, &loc.address); err != nil {
			return ShelfItem{}, nil, err
		}
		locations = append(locations, loc)
	}
	return b.item, locations, rows.Err()
}

func (s *Store) saveBookLocations(ctx context.Context, username, id string, locations []bookLocation) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	userID, err := enabledAccountID(ctx, tx, username)
	if err != nil {
		return err
	}
	item, err := readShelfBook(ctx, tx, userID, id)
	if err != nil {
		return err
	}
	filtered := make([]bookLocation, 0, len(locations))
	for _, loc := range locations {
		if loc.sourceID != item.SourceID {
			filtered = append(filtered, loc)
		}
	}
	if err := mergeLocations(ctx, tx, userID, id, filtered, true); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) replaceBookSource(ctx context.Context, username, id string, revision int64, next Book, progress *Progress) (ShelfItem, error) {
	item, _, err := s.replaceBookSourceChecked(ctx, username, id, revision, next, progress, false)
	return item, err
}

func chaptersMatchCatalog(ctx context.Context, tx *sql.Tx, userID, bookID string, next []Chapter) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT title, url FROM reader_chapters
		WHERE user_id = ? AND book_id = ? ORDER BY chapter_index`, userID, bookID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	i := 0
	for rows.Next() {
		if i >= len(next) {
			return false, nil
		}
		var title, address string
		if err := rows.Scan(&title, &address); err != nil {
			return false, err
		}
		if title != next[i].Title || address != next[i].URL {
			return false, nil
		}
		i++
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	return i == len(next), nil
}

func (s *Store) replaceBookSourceChecked(ctx context.Context, username, id string, revision int64, next Book, progress *Progress, skipIfUnchanged bool) (ShelfItem, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ShelfItem{}, false, err
	}
	defer tx.Rollback()
	userID, err := enabledAccountID(ctx, tx, username)
	if err != nil {
		return ShelfItem{}, false, err
	}
	item, err := readShelfBook(ctx, tx, userID, id)
	if err != nil {
		return ShelfItem{}, false, err
	}
	if item.SourceRevision != revision {
		return ShelfItem{}, false, ErrVersionConflict
	}
	if next.SourceID == "" || len(next.Chapters) == 0 {
		return ShelfItem{}, false, ErrInvalid
	}

	current := item.Progress
	if progress != nil {
		if !validProgress(*progress, item.Chapters) {
			return ShelfItem{}, false, ErrInvalid
		}
		current = *progress
	}
	if skipIfUnchanged && item.SourceID == next.SourceID && item.Chapters == len(next.Chapters) {
		same, err := chaptersMatchCatalog(ctx, tx, userID, id, next.Chapters)
		if err != nil {
			return ShelfItem{}, false, err
		}
		if same {
			coverUpdated := item.coverURL == "" && next.coverURL != ""
			progressUpdated := progress != nil && (item.Progress != *progress || item.ReadAt == nil)
			if coverUpdated || progressUpdated {
				if coverUpdated {
					item.coverURL = next.coverURL
				}
				if progressUpdated {
					now := time.Now().UTC()
					item.Progress = *progress
					item.ReadAt = &now
				}
				var readAt any
				if item.ReadAt != nil {
					readAt = timestamp(*item.ReadAt)
				}
				if _, err := tx.ExecContext(ctx, `UPDATE reader_books SET cover_url = ?, progress_chapter = ?, progress_position = ?, read_at = ?
					WHERE user_id = ? AND id = ?`, item.coverURL, item.Progress.Chapter, item.Progress.Position, readAt, userID, id); err != nil {
					return ShelfItem{}, false, err
				}
				if err := tx.Commit(); err != nil {
					return ShelfItem{}, false, err
				}
			}
			return item, false, nil
		}
	}
	var oldTitle string
	if err := tx.QueryRowContext(ctx, `SELECT title FROM reader_chapters
		WHERE user_id = ? AND book_id = ? AND chapter_index = ?`, userID, id, current.Chapter).Scan(&oldTitle); err != nil {
		return ShelfItem{}, false, err
	}
	item.Progress = matchChapter(current, oldTitle, next.Chapters)
	item.Chapters, item.SourceID = len(next.Chapters), next.SourceID
	if next.coverURL != "" || !skipIfUnchanged {
		item.coverURL = next.coverURL
	}
	item.SourceRevision++
	if progress != nil {
		now := time.Now().UTC()
		item.ReadAt = &now
	}
	var readAt any
	if item.ReadAt != nil {
		readAt = timestamp(*item.ReadAt)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE reader_books SET chapter_count = ?, source_id = ?, source_revision = ?, cover_url = ?,
		progress_chapter = ?, progress_position = ?, read_at = ? WHERE user_id = ? AND id = ?`,
		item.Chapters, item.SourceID, item.SourceRevision, item.coverURL, item.Progress.Chapter, item.Progress.Position, readAt, userID, id); err != nil {
		return ShelfItem{}, false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM reader_chapters WHERE user_id = ? AND book_id = ?`, userID, id); err != nil {
		return ShelfItem{}, false, err
	}
	if err := insertChapters(ctx, tx, userID, id, next.Chapters); err != nil {
		return ShelfItem{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return ShelfItem{}, false, err
	}
	return item, true, nil
}
