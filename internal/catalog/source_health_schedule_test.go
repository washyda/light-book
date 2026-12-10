package catalog

import (
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestDailyHealthScheduleUpgradesExistingCatalog(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "existing-catalog.sqlite")
	store, db := openTestCatalog(t, dbFile)
	target := testHealthSource(t, store, 7)
	recordTestHealth(t, store, target, 0, HealthReadable, "山风")
	// Match the previous deployed schema, which had health records but no batch table.
	if _, err := db.Exec("DROP TABLE catalog_source_health_batch"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, _ = openTestCatalog(t, dbFile)
	got, err := store.HealthTarget(target.Source.ID)
	if err != nil || got.Health.State != HealthHealthy || len(got.Health.KnownBooks) != 1 || got.Health.KnownBooks[0] != "山风" {
		t.Fatalf("old source health did not survive update: %+v, %v", got.Health, err)
	}
	if last, err := store.SourceHealthBatchStartedAt(); err != nil || !last.IsZero() {
		t.Fatalf("new batch table did not initialize empty: %v, %v", last, err)
	}
}

func TestDailyHealthClaimSurvivesRestart(t *testing.T) {
	const interval = 24 * time.Hour
	dbFile := filepath.Join(t.TempDir(), "daily-health.sqlite")
	store, db := openTestCatalog(t, dbFile)
	start := healthTestEpoch.Add(123 * time.Nanosecond)
	if last, err := store.SourceHealthBatchStartedAt(); err != nil || !last.IsZero() {
		t.Fatalf("new DB has a previous batch: %v, %v", last, err)
	}
	if last, claimed, err := store.ClaimSourceHealthBatch(start, interval); err != nil || !claimed || !last.Equal(start) {
		t.Fatalf("first claim: %v, %v, %v", last, claimed, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	store, _ = openTestCatalog(t, dbFile)
	if last, err := store.SourceHealthBatchStartedAt(); err != nil || !last.Equal(start) {
		t.Fatalf("restarted DB forgot claim: %v, %v", last, err)
	}
	for _, before := range []time.Duration{-maxClockSkew, -time.Minute, 0, interval - time.Nanosecond} {
		if last, claimed, err := store.ClaimSourceHealthBatch(start.Add(before), interval); err != nil || claimed || !last.Equal(start) {
			t.Fatalf("early claim after %v: %v, %v, %v", before, last, claimed, err)
		}
	}
	if last, claimed, err := store.ClaimSourceHealthBatch(start.Add(interval), interval); err != nil || !claimed || !last.Equal(start.Add(interval)) {
		t.Fatalf("next day's claim: %v, %v, %v", last, claimed, err)
	}
}

func TestDailyHealthClaimIsAtomicAcrossStoreInstances(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "daily-health.sqlite")
	s1, _ := openTestCatalog(t, dbFile)
	s2, _ := openTestCatalog(t, dbFile)
	for _, start := range []time.Time{healthTestEpoch, healthTestEpoch.Add(24 * time.Hour)} {
		const callers = 12
		var wg sync.WaitGroup
		results := make(chan bool, callers)
		ready := make(chan struct{})
		for i := range callers {
			store := []*Store{s1, s2}[i%2]
			wg.Go(func() {
				<-ready
				last, claimed, err := store.ClaimSourceHealthBatch(start, 24*time.Hour)
				if err != nil || !last.Equal(start) {
					t.Errorf("concurrent claim: %v, %v, %v", last, claimed, err)
				}
				results <- claimed
			})
		}
		close(ready)
		wg.Wait()
		close(results)
		winners := 0
		for claimed := range results {
			if claimed {
				winners++
			}
		}
		if winners != 1 {
			t.Fatalf("got %d claims for batch %s; want one", winners, start)
		}
	}
}

func TestDailyHealthClaimReclaimsAfterBackwardClockJump(t *testing.T) {
	const interval = 24 * time.Hour
	store, _ := openTestCatalog(t, "")
	start := healthTestEpoch
	if _, claimed, err := store.ClaimSourceHealthBatch(start, interval); err != nil || !claimed {
		t.Fatalf("initial claim failed: claimed=%v err=%v", claimed, err)
	}
	rolledBack := start.Add(-maxClockSkew - time.Nanosecond)
	last, claimed, err := store.ClaimSourceHealthBatch(rolledBack, interval)
	if err != nil || !claimed || !last.Equal(rolledBack) {
		t.Fatalf("expected reclaim beyond maxClockSkew: last=%v claimed=%v err=%v", last, claimed, err)
	}
	overflow := time.Unix(0, 1<<63-1).UTC()
	if _, _, err := store.ClaimSourceHealthBatch(overflow, interval); err == nil {
		t.Fatal("expected overflow error when now+maxClockSkew exceeds int64 nanoseconds")
	}
}
