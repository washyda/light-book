package sourcehealth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"light-book/internal/catalog"
	"light-book/internal/database"
)

func healthFixture(t *testing.T) (*catalog.Store, catalog.Source, catalog.Source) {
	t.Helper()
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	source := func(host string, enabled bool) catalog.Source {
		item, err := store.Save("", []byte(fmt.Sprintf(`{"bookSourceName":"%s","bookSourceUrl":"https://%s.example.org","enabled":%t}`, host, host, enabled)))
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	return store, source("enabled", true), source("paused", false)
}

func TestSchedulerChecksDueEnabledSource(t *testing.T) {
	store, enabled, disabled := healthFixture(t)
	observed := make(chan string, 4)
	monitor := New(store, func(_ context.Context, target catalog.SourceHealthTarget) catalog.HealthObservation {
		observed <- target.Source.ID
		return catalog.HealthObservation{Outcome: catalog.HealthReadable, Reason: "读到了正文"}
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitor.run(ctx, time.Millisecond, 24*time.Hour)
	}()
	select {
	case id := <-observed:
		if id != enabled.ID {
			t.Fatalf("scheduler checked the wrong source: %s", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler never started")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		status := monitor.Status()
		if status.LastRunAt != nil && !status.Running {
			health, _ := store.HealthTarget(enabled.ID)
			if health.Health.State == catalog.HealthHealthy {
				break
			}
		}
		time.Sleep(time.Millisecond)
	}
	info := monitor.Status()
	if info.LastRunAt == nil || info.NextRunAt == nil || info.Running {
		t.Fatalf("scheduler status: %+v", info)
	}
	cancel()
	<-done

	updated, err := store.HealthTarget(enabled.ID)
	if err != nil || updated.Health.State != catalog.HealthHealthy || updated.Health.NextCheckAt == nil {
		t.Fatalf("scheduled observation was not persisted: %+v, %v", updated.Health, err)
	}
	ignored, err := store.HealthTarget(disabled.ID)
	if err != nil || ignored.Health.State != catalog.HealthUnchecked || ignored.Source.Enabled {
		t.Fatalf("scheduler changed a disabled source: %+v, %v", ignored, err)
	}
	if len(observed) != 0 {
		t.Fatal("scheduler performed an unexpected check")
	}
}

func TestDailySchedulerChecksAllDueAndDoesNotRepeatOnRestart(t *testing.T) {
	store, _, _ := healthFixture(t)
	const additionalSources = 27
	for i := range additionalSources {
		raw := fmt.Appendf(nil, `{"bookSourceName":"fixture-%d","bookSourceUrl":"https://fixture-%d.example.org"}`, i, i)
		if _, err := store.Save("", raw); err != nil {
			t.Fatal(err)
		}
	}
	progress := make(chan string, additionalSources+1)
	root := New(store, func(_ context.Context, target catalog.SourceHealthTarget) catalog.HealthObservation {
		progress <- target.Source.ID
		return catalog.HealthObservation{Outcome: catalog.HealthIncompatible}
	})
	root.pause = 0
	ctx, finish := context.WithCancel(context.Background())
	done := make(chan struct{})
	defer func() { finish(); <-done }()
	go func() {
		defer close(done)
		root.run(ctx, 0, Interval)
	}()
	seen := make(map[string]bool)
	timeout := time.After(2 * time.Second)
	for len(seen) <= additionalSources {
		select {
		case id := <-progress:
			if seen[id] {
				t.Fatalf("duplicate source in the same run: %s", id)
			}
			seen[id] = true
		case <-timeout:
			t.Fatalf("daily run checked only %d sources", len(seen))
		}
	}
	started, err := store.SourceHealthBatchStartedAt()
	if started.IsZero() || err != nil {
		t.Fatalf("daily run did not persist its start: %v, %v", started, err)
	}
	sibling := New(store, func(_ context.Context, target catalog.SourceHealthTarget) catalog.HealthObservation {
		progress <- target.Source.ID
		return catalog.HealthObservation{Outcome: catalog.HealthIncompatible}
	})
	restarted, stop := context.WithCancel(context.Background())
	restartedDone := make(chan struct{})
	defer func() { stop(); <-restartedDone }()
	go func() {
		defer close(restartedDone)
		sibling.run(restarted, 0, Interval)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for sibling.Status().NextRunAt == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	info := sibling.Status()
	if info.LastRunAt == nil || !info.LastRunAt.Equal(started) ||
		info.NextRunAt == nil || !info.NextRunAt.Equal(started.Add(Interval)) || info.Running {
		t.Fatalf("restart did not keep the daily schedule: %+v", info)
	}
	if len(progress) != 0 {
		t.Fatal("daily batch repeated within the same window")
	}
}

func TestCheckDoesNotOverlapAndCanceledProbeIsNotSaved(t *testing.T) {
	store, enabled, disabled := healthFixture(t)
	started := make(chan struct{})
	probe := func(ctx context.Context, _ catalog.SourceHealthTarget) catalog.HealthObservation {
		close(started)
		<-ctx.Done()
		// Even if a probe mistakenly returns evidence when the parent is
		// canceled, it must never poison the durable health state.
		return catalog.HealthObservation{Outcome: catalog.HealthDeadEvidence, Reason: "not trustworthy"}
	}
	monitor := New(store, probe)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := monitor.Recheck(ctx, enabled.ID)
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("manual review never started")
	}
	if _, err := monitor.Recheck(context.Background(), disabled.ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second manual check was not bounded: %v", err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled probe returned %v", err)
	}
	info, err := store.HealthTarget(enabled.ID)
	if err != nil || info.Health.State != catalog.HealthUnchecked {
		t.Fatalf("canceled evidence was persisted: %+v, %v", info.Health, err)
	}
}

func TestManualCheckCanReviewDisabledSourceAndEnforcesCooldown(t *testing.T) {
	store, _, disabled := healthFixture(t)
	monitor := New(store, func(context.Context, catalog.SourceHealthTarget) catalog.HealthObservation {
		return catalog.HealthObservation{Outcome: catalog.HealthTemporaryError, Reason: "限流"}
	})
	checked, err := monitor.Recheck(context.Background(), disabled.ID)
	if err != nil || checked.State != catalog.HealthTemporary {
		t.Fatalf("unexpected manual health result: %+v, %v", checked, err)
	}
	item, _, err := store.Get(disabled.ID)
	if err != nil || item.Enabled {
		t.Fatalf("manual check changed enablement: %+v, %v", item, err)
	}
	if _, err := monitor.Recheck(context.Background(), disabled.ID); !errors.Is(err, ErrTooSoon) {
		t.Fatalf("expected manual cooldown, got %v", err)
	}
}

func TestSchedulerSkipsClaimWhenNoSourceIsDue(t *testing.T) {
	db, err := database.Open("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store, err := catalog.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	probed := false
	monitor := New(store, func(context.Context, catalog.SourceHealthTarget) catalog.HealthObservation {
		probed = true
		return catalog.HealthObservation{Outcome: catalog.HealthReadable}
	})
	monitor.retry = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitor.run(ctx, time.Millisecond, Interval)
	}()
	time.Sleep(25 * time.Millisecond)
	cancel()
	<-done
	if probed {
		t.Fatal("probe ran on an empty catalog")
	}
	if started, err := store.SourceHealthBatchStartedAt(); err != nil || !started.IsZero() {
		t.Fatalf("empty catalog claimed daily window: started=%v err=%v", started, err)
	}
}

func TestSchedulerRunIgnoresConcurrentCaller(t *testing.T) {
	store, _, _ := healthFixture(t)
	monitor := New(store, func(context.Context, catalog.SourceHealthTarget) catalog.HealthObservation {
		return catalog.HealthObservation{Outcome: catalog.HealthReadable}
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitor.run(ctx, time.Hour, Interval)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for monitor.Status().NextRunAt == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	firstNext := monitor.Status().NextRunAt
	if firstNext == nil {
		t.Fatal("primary run loop never scheduled")
	}
	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		monitor.run(ctx, time.Millisecond, Interval)
	}()
	select {
	case <-secondDone:
	case <-time.After(2 * time.Second):
		t.Fatal("concurrent run call did not exit immediately")
	}
	if got := monitor.Status().NextRunAt; got == nil || !got.Equal(*firstNext) {
		t.Fatalf("concurrent run call altered primary schedule: got=%v want=%v", got, firstNext)
	}
	cancel()
	<-done
	if got := monitor.Status().NextRunAt; got != nil {
		t.Fatalf("primary run exit did not clear NextRunAt: %v", got)
	}
}

func TestSchedulerHonorsInitialDelayWhenOverdueOnRestart(t *testing.T) {
	store, _, _ := healthFixture(t)
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	if _, claimed, err := store.ClaimSourceHealthBatch(now.Add(-30*time.Hour), Interval); err != nil || !claimed {
		t.Fatalf("seed claim: claimed=%v err=%v", claimed, err)
	}
	monitor := New(store, func(context.Context, catalog.SourceHealthTarget) catalog.HealthObservation {
		return catalog.HealthObservation{Outcome: catalog.HealthReadable}
	})
	monitor.clock = func() time.Time { return now }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		monitor.run(ctx, initialDelay, Interval)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for monitor.Status().NextRunAt == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	info := monitor.Status()
	cancel()
	<-done
	want := now.Add(initialDelay)
	if info.NextRunAt == nil || !info.NextRunAt.Equal(want) {
		t.Fatalf("NextRunAt = %v, want %v", info.NextRunAt, want)
	}
}

func TestManualRecheckAllowsClockRollback(t *testing.T) {
	store, enabled, _ := healthFixture(t)
	var mu sync.Mutex
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	monitor := New(store, func(context.Context, catalog.SourceHealthTarget) catalog.HealthObservation {
		return catalog.HealthObservation{Outcome: catalog.HealthReadable}
	})
	monitor.clock = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	if _, err := monitor.Recheck(context.Background(), enabled.ID); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	now = now.Add(-10 * time.Second)
	mu.Unlock()
	if _, err := monitor.Recheck(context.Background(), enabled.ID); errors.Is(err, ErrTooSoon) || !errors.Is(err, catalog.ErrClockSkew) {
		t.Fatalf("rollback recheck returned %v, want ErrClockSkew (not ErrTooSoon)", err)
	}
}

func TestReviewPreservesConclusiveOutcomeOnCheckDeadline(t *testing.T) {
	for _, tc := range []struct {
		outcome catalog.HealthOutcome
		want    catalog.HealthState
	}{
		{catalog.HealthReadable, catalog.HealthHealthy},
		{catalog.HealthIncompatible, catalog.HealthUnsupported},
		{catalog.HealthRuleError, catalog.HealthTemporary},
		{catalog.HealthDeadEvidence, catalog.HealthTemporary},
	} {
		store, enabled, _ := healthFixture(t)
		monitor := New(store, func(ctx context.Context, _ catalog.SourceHealthTarget) catalog.HealthObservation {
			<-ctx.Done()
			return catalog.HealthObservation{Outcome: tc.outcome, Reason: "result"}
		})
		monitor.timeout = 5 * time.Millisecond
		got, err := monitor.Recheck(context.Background(), enabled.ID)
		if err != nil || got.State != tc.want {
			t.Fatalf("outcome %s after deadline => state=%s err=%v, want %s", tc.outcome, got.State, err, tc.want)
		}
	}
}
