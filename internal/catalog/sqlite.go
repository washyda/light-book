package catalog

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

const catalogSchema = `
CREATE TABLE IF NOT EXISTS catalog_meta (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	etag TEXT NOT NULL,
	last_success TEXT
) STRICT;
INSERT INTO catalog_meta (id, etag) VALUES (1, '') ON CONFLICT (id) DO NOTHING;
CREATE TABLE IF NOT EXISTS catalog_sources (
	layer TEXT NOT NULL CHECK (layer IN ('upstream', 'local')),
	source_id TEXT NOT NULL,
	raw BLOB NOT NULL,
	PRIMARY KEY (layer, source_id)
) STRICT, WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS catalog_hidden (
	source_id TEXT NOT NULL PRIMARY KEY
) STRICT, WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS catalog_source_health (
	source_id TEXT NOT NULL PRIMARY KEY,
	revision TEXT NOT NULL,
	record TEXT NOT NULL
) STRICT, WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS catalog_source_health_batch (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	started_at_ns INTEGER NOT NULL
) STRICT;
CREATE TABLE IF NOT EXISTS catalog_sync_history (
	position INTEGER PRIMARY KEY,
	at TEXT NOT NULL,
	status TEXT NOT NULL,
	added INTEGER NOT NULL,
	updated INTEGER NOT NULL,
	removed INTEGER NOT NULL,
	source_count INTEGER NOT NULL,
	error TEXT NOT NULL
) STRICT;`

// Open creates the catalog tables if needed and builds the in-memory index.
// The application owns the supplied database.
func Open(db *sql.DB) (*Store, error) {
	ctx := context.Background()
	if err := initCatalogSchema(ctx, db); err != nil {
		return nil, err
	}
	state, rawHealth, err := loadCatalogState(ctx, db)
	if err != nil {
		return nil, err
	}
	upstream, err := parseStoredLayer(state.Upstream, "upstream")
	if err != nil {
		return nil, err
	}
	local, err := parseStoredLayer(state.Local, "local")
	if err != nil {
		return nil, err
	}
	idx := buildIndexFromEntries(state, upstream, local)
	health, stale, err := decodeSourceHealth(rawHealth, idx.byID)
	if err != nil {
		return nil, err
	}
	if len(stale) > 0 {
		if err := deleteStaleSourceHealth(ctx, db, stale); err != nil {
			return nil, fmt.Errorf("清理过期书源检测记录: %w", err)
		}
	}
	return &Store{
		db:             db,
		state:          state,
		upstream:       upstream,
		local:          local,
		byID:           idx.byID,
		sorted:         idx.sorted,
		stats:          idx.stats,
		health:         health,
		searchRevision: 1,
	}, nil
}

func initCatalogSchema(ctx context.Context, db *sql.DB) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("获取书源数据库连接: %w", err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("开启书源数据库事务: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
	}()
	if _, err := conn.ExecContext(ctx, catalogSchema); err != nil {
		return fmt.Errorf("创建书源数据库表: %w", err)
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return fmt.Errorf("提交书源数据库事务: %w", err)
	}
	committed = true
	return nil
}

func loadCatalogState(ctx context.Context, db *sql.DB) (snapshot, []rawHealthRow, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return snapshot{}, nil, fmt.Errorf("开启书源读取事务: %w", err)
	}
	defer tx.Rollback()
	state := emptySnapshot()
	var last sql.NullString
	if err := tx.QueryRowContext(ctx, "SELECT etag, last_success FROM catalog_meta WHERE id = 1").Scan(&state.ETag, &last); err != nil {
		return snapshot{}, nil, fmt.Errorf("读取书源数据库配置: %w", err)
	}
	if last.Valid {
		synced, err := time.Parse(time.RFC3339Nano, last.String)
		if err != nil {
			return snapshot{}, nil, fmt.Errorf("读取书源同步时间: %w", err)
		}
		state.LastSuccess = &synced
	}
	if err := readCatalogRows(tx, &state); err != nil {
		return snapshot{}, nil, fmt.Errorf("读取书源数据库: %w", err)
	}
	rawHealth, err := readRawSourceHealth(tx)
	if err != nil {
		return snapshot{}, nil, err
	}
	if err := tx.Commit(); err != nil {
		return snapshot{}, nil, fmt.Errorf("提交书源读取事务: %w", err)
	}
	return state, rawHealth, nil
}

func deleteStaleSourceHealth(ctx context.Context, db *sql.DB, stale []SourceHealthRef) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, "DELETE FROM catalog_source_health WHERE source_id = ? AND revision = ?")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, ref := range stale {
		if _, err := stmt.ExecContext(ctx, ref.ID, ref.Revision); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func emptySnapshot() snapshot {
	return snapshot{
		Upstream: map[string]json.RawMessage{},
		Local:    map[string]json.RawMessage{},
		Hidden:   map[string]bool{},
	}
}

func readCatalogRows(tx *sql.Tx, state *snapshot) error {
	if err := eachRow(tx, "SELECT layer, source_id, raw FROM catalog_sources", func(row *sql.Rows) error {
		var layer, id string
		var raw []byte
		if err := row.Scan(&layer, &id, &raw); err != nil {
			return err
		}
		switch layer {
		case "upstream":
			state.Upstream[id] = bytes.Clone(raw)
		case "local":
			state.Local[id] = bytes.Clone(raw)
		default:
			return fmt.Errorf("无效的书源层 %q", layer)
		}
		return nil
	}); err != nil {
		return err
	}
	if err := eachRow(tx, "SELECT source_id FROM catalog_hidden", func(row *sql.Rows) error {
		var id string
		if err := row.Scan(&id); err != nil {
			return err
		}
		state.Hidden[id] = true
		return nil
	}); err != nil {
		return err
	}
	return eachRow(tx, "SELECT at, status, added, updated, removed, source_count, error FROM catalog_sync_history ORDER BY position", func(row *sql.Rows) error {
		var r SyncRun
		var at string
		if err := row.Scan(&at, &r.Status, &r.Added, &r.Updated, &r.Removed, &r.Count, &r.Error); err != nil {
			return err
		}
		when, err := time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return err
		}
		r.At = when
		state.History = append(state.History, r)
		return nil
	})
}

func eachRow(tx *sql.Tx, query string, scan func(*sql.Rows) error) error {
	rows, err := tx.Query(query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// writeSnapshot commits the diff from prev to next and drops stale health rows.
// Callers must hold s.writeMu and must not hold s.mu.
func (s *Store) writeSnapshot(ctx context.Context, prev, next snapshot, staleHealth []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := writeCatalogDiff(ctx, tx, prev, next); err != nil {
		return err
	}
	if err := execIDList(ctx, tx, "DELETE FROM catalog_source_health WHERE source_id = ?", staleHealth); err != nil {
		return err
	}
	return tx.Commit()
}

func execIDList(ctx context.Context, tx *sql.Tx, query string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, query)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, id := range ids {
		if _, err := stmt.ExecContext(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func writeCatalogDiff(ctx context.Context, tx *sql.Tx, prev, next snapshot) error {
	var last any
	if next.LastSuccess != nil {
		last = next.LastSuccess.Format(time.RFC3339Nano)
	}
	if prev.ETag != next.ETag || !sameTime(prev.LastSuccess, next.LastSuccess) {
		if _, err := tx.ExecContext(ctx, "UPDATE catalog_meta SET etag = ?, last_success = ? WHERE id = 1", next.ETag, last); err != nil {
			return err
		}
	}
	if err := writeSourceDiff(ctx, tx, "upstream", prev.Upstream, next.Upstream); err != nil {
		return err
	}
	if err := writeSourceDiff(ctx, tx, "local", prev.Local, next.Local); err != nil {
		return err
	}
	var unhide, hide []string
	for id, hidden := range prev.Hidden {
		if hidden && !next.Hidden[id] {
			unhide = append(unhide, id)
		}
	}
	if err := execIDList(ctx, tx, "DELETE FROM catalog_hidden WHERE source_id = ?", unhide); err != nil {
		return err
	}
	for id, hidden := range next.Hidden {
		if hidden && !prev.Hidden[id] {
			hide = append(hide, id)
		}
	}
	if err := execIDList(ctx, tx, "INSERT INTO catalog_hidden (source_id) VALUES (?)", hide); err != nil {
		return err
	}
	if !slices.Equal(prev.History, next.History) {
		if _, err := tx.ExecContext(ctx, "DELETE FROM catalog_sync_history"); err != nil {
			return err
		}
		if len(next.History) > 0 {
			stmt, err := tx.PrepareContext(ctx, "INSERT INTO catalog_sync_history (position, at, status, added, updated, removed, source_count, error) VALUES (?, ?, ?, ?, ?, ?, ?, ?)")
			if err != nil {
				return err
			}
			defer stmt.Close()
			for i, r := range next.History {
				if _, err := stmt.ExecContext(ctx, i, r.At.Format(time.RFC3339Nano), r.Status, r.Added, r.Updated, r.Removed, r.Count, r.Error); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func writeSourceDiff(ctx context.Context, tx *sql.Tx, layer string, prev, next map[string]json.RawMessage) error {
	var del, save *sql.Stmt
	for id := range prev {
		if _, exists := next[id]; exists {
			continue
		}
		if del == nil {
			stmt, err := tx.PrepareContext(ctx, "DELETE FROM catalog_sources WHERE layer = ? AND source_id = ?")
			if err != nil {
				return err
			}
			del = stmt
			defer del.Close()
		}
		if _, err := del.ExecContext(ctx, layer, id); err != nil {
			return err
		}
	}
	for id, raw := range next {
		if bytes.Equal(prev[id], raw) {
			continue
		}
		if save == nil {
			stmt, err := tx.PrepareContext(ctx, `
				INSERT INTO catalog_sources (layer, source_id, raw) VALUES (?, ?, ?)
				ON CONFLICT (layer, source_id) DO UPDATE SET raw = excluded.raw`)
			if err != nil {
				return err
			}
			save = stmt
			defer save.Close()
		}
		if _, err := save.ExecContext(ctx, layer, id, []byte(raw)); err != nil {
			return err
		}
	}
	return nil
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}
