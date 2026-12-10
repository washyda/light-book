package catalog

import (
	"database/sql"
	"errors"
	"testing"

	"light-book/internal/database"
)

func TestSQLiteCatalogRollsBackAnUnsuccessfulEdit(t *testing.T) {
	c, db := openTestCatalog(t, "")
	prior, err := c.Save("", []byte(source("https://prior.example", "原地址")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER reject_new_source BEFORE INSERT ON catalog_sources
		BEGIN SELECT RAISE(ABORT, 'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Save(prior.ID, []byte(source("https://new.example", "新地址"))); err == nil {
		t.Fatal("expected SQLite to reject address change")
	}
	if got, _, err := c.Get(prior.ID); err != nil || got.Name != prior.Name {
		t.Fatalf("failed edit changed the in-memory catalog: %+v %v", got, err)
	}
	c, err = Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if got, _, err := c.Get(prior.ID); err != nil || got.Name != prior.Name {
		t.Fatalf("failed edit changed SQLite: %+v %v", got, err)
	}
	renamed, err := parse([]byte(source("https://new.example", "新地址")))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Get(renamed.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed edit persisted renamed source: %v", err)
	}
}

func TestOpenCleansStaleSourceHealthRows(t *testing.T) {
	c, db := openTestCatalog(t, "")
	keep := testHealthSource(t, c, 1)
	recordTestHealth(t, c, keep, 0, HealthReadable)
	other := testHealthSource(t, c, 2)
	if _, err := db.Exec(`INSERT INTO catalog_source_health (source_id, revision, record) VALUES ('orphan', 'rev-x', '{}'), (?, 'old-rev', '{}')`, other.Source.ID); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM catalog_source_health").Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected 1 valid health row after Open, got %d (%v)", count, err)
	}
	if got, err := reopened.HealthTarget(keep.Source.ID); err != nil || got.Health.State != HealthHealthy {
		t.Fatalf("valid health row lost on Open: %+v (%v)", got.Health, err)
	}
}

func openTestCatalog(t *testing.T, file string) (*Store, *sql.DB) {
	t.Helper()
	db, err := database.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	return c, db
}
