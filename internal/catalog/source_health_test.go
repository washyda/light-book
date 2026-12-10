package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var healthTestEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func testHealthSource(t *testing.T, store *Store, n int) SourceHealthTarget {
	t.Helper()
	item, err := store.Save("", []byte(fmt.Sprintf(`{"bookSourceName":"源 %02d","bookSourceGroup":"阅读","bookSourceUrl":"https://source-%d.example","ruleSearch":{"name":"h2","bookList":".books"}}`, n, n)))
	if err != nil {
		t.Fatal(err)
	}
	target, err := store.HealthTarget(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	return target
}

func recordTestHealth(t *testing.T, s *Store, target SourceHealthTarget, elapsed time.Duration, outcome HealthOutcome, samples ...string) SourceHealth {
	t.Helper()
	health, err := s.RecordHealth(target.Source.ID, target.Revision, healthTestEpoch.Add(elapsed), HealthObservation{
		Outcome: outcome, Reason: string(outcome), KnownBooks: samples,
	})
	if err != nil {
		t.Fatal(err)
	}
	return health
}

func TestSourceHealthRequiresSpacedDefinitiveEvidence(t *testing.T) {
	s, _ := openTestCatalog(t, "")
	target := testHealthSource(t, s, 0)
	for _, tc := range []struct {
		elapsed time.Duration
		outcome HealthOutcome
		state   HealthState
		count   int
	}{
		{0, HealthDeadEvidence, HealthTemporary, 1},
		{time.Minute, HealthDeadEvidence, HealthTemporary, 1},
		{12 * time.Hour, HealthDeadEvidence, HealthTemporary, 2},
		{46 * time.Hour, HealthDeadEvidence, HealthTemporary, 3},
		{48 * time.Hour, HealthDeadEvidence, HealthTemporary, 3}, // This check wasn't spaced from the third.
		{56 * time.Hour, HealthDeadEvidence, HealthSuspected, 3},
		{70 * time.Hour, HealthTemporaryError, HealthSuspected, 3}, // Timeout alone doesn't prove that a suspected site recovered.
		{94 * time.Hour, HealthNoMatch, HealthTemporary, 0},        // A real search response contradicts the hard evidence.
		{119 * time.Hour, HealthRuleError, HealthNeedsRepair, 0},
		{144 * time.Hour, HealthReadable, HealthHealthy, 0},
	} {
		got := recordTestHealth(t, s, target, tc.elapsed, tc.outcome)
		if got.State != tc.state || got.FailureCount != tc.count || got.CheckedAt == nil || got.NextCheckAt == nil || !got.NextCheckAt.After(*got.CheckedAt) {
			t.Fatalf("%s at %s = %#v, want %s/%d", tc.outcome, tc.elapsed, got, tc.state, tc.count)
		}
	}
	original, _, err := s.Get(target.Source.ID)
	if err != nil || !original.Enabled {
		t.Fatalf("monitor changed enabled state or removed source: %+v (%v)", original, err)
	}
	old := healthTestEpoch.Add(time.Hour)
	if _, err := s.RecordHealth(target.Source.ID, target.Revision, old, HealthObservation{Outcome: HealthDeadEvidence}); !errors.Is(err, ErrClockSkew) {
		t.Fatalf("earlier observation returned %v, want ErrClockSkew", err)
	}
	same := healthTestEpoch.Add(144 * time.Hour)
	if _, err := s.RecordHealth(target.Source.ID, target.Revision, same, HealthObservation{Outcome: HealthDeadEvidence}); !errors.Is(err, ErrStaleHealthTarget) {
		t.Fatalf("equal-timestamp observation returned %v, want ErrStaleHealthTarget", err)
	}
}

func TestSourceHealthTemporaryAndNoMatchCannotBecomeSuspected(t *testing.T) {
	s, _ := openTestCatalog(t, "")
	target := testHealthSource(t, s, 3)
	if got := recordTestHealth(t, s, target, -time.Hour, HealthNoMatch); got.State != HealthUnchecked || got.CheckedAt == nil {
		t.Fatalf("an inconclusive first check should stay neutral: %+v", got)
	}
	for n := range 4 {
		at := time.Duration(n) * 50 * time.Hour
		before := recordTestHealth(t, s, target, at, HealthDeadEvidence)
		if before.State != HealthTemporary || before.FailureCount != 1 {
			t.Fatalf("isolated hard evidence became %+v", before)
		}
		got := recordTestHealth(t, s, target, at+time.Hour, HealthTemporaryError)
		if got.State != HealthTemporary || got.FailureCount != 0 {
			t.Fatalf("timeout changed to %+v", got)
		}
		got = recordTestHealth(t, s, target, at+5*time.Hour, HealthNoMatch)
		if got.State == HealthSuspected || got.FailureCount != 0 {
			t.Fatalf("empty response changed to %+v", got)
		}
	}
	healthy := recordTestHealth(t, s, target, 204*time.Hour, HealthReadable, "山风", "旧港")
	if healthy.LastSuccessAt == nil || len(healthy.KnownBooks) != 2 {
		t.Fatalf("missing successful samples: %+v", healthy)
	}
	got := recordTestHealth(t, s, target, 230*time.Hour, HealthNoMatch)
	if got.State != HealthHealthy || got.LastSuccessAt == nil || !got.LastSuccessAt.Equal(*healthy.LastSuccessAt) {
		t.Fatalf("a legitimate empty result made a working source unhealthy: %+v", got)
	}
}

func TestSourceHealthPersistsAndRuleRevisionInvalidates(t *testing.T) {
	file := filepath.Join(t.TempDir(), "test.sqlite")
	s, db := openTestCatalog(t, file)
	target := testHealthSource(t, s, 5)
	health := recordTestHealth(t, s, target, 0, HealthReadable, "山风", " 旧港 ", "旧港", "", "晴空", "夜读", "十月")
	if len(health.KnownBooks) != maxKnownBooks {
		t.Fatalf("unexpected sample size: %+v", health)
	}
	health.KnownBooks[0] = "mutated"
	*health.CheckedAt = time.Time{}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, db = openTestCatalog(t, file)
	current, err := s.HealthTarget(target.Source.ID)
	if err != nil || current.Health.State != HealthHealthy || current.Health.KnownBooks[0] != "山风" || !current.Health.CheckedAt.Equal(healthTestEpoch) {
		t.Fatalf("reopened health=%+v (%v)", current.Health, err)
	}
	serialized, err := json.Marshal(current.Health)
	if err != nil || bytes.Contains(serialized, []byte("旧港")) {
		t.Fatalf("private probe samples leaked in response: %s (%v)", serialized, err)
	}
	// Reordering JSON fields isn't a rule change, and administrative enable
	// toggles, display name and group don't discard diagnostic evidence.
	item, err := s.Save(target.Source.ID, []byte(`{"ruleSearch":{"bookList":".books","name":"h2"},"bookSourceUrl":"https://source-5.example","bookSourceName":"新名称","bookSourceGroup":"馆藏","enabled":false}`))
	if err != nil || item.Enabled {
		t.Fatalf("administrative edit=%+v (%v)", item, err)
	}
	current, err = s.HealthTarget(item.ID)
	if err != nil || current.Revision != target.Revision || current.Health.State != HealthHealthy {
		t.Fatalf("metadata edit reset the evidence: %+v (%v)", current, err)
	}
	_, err = s.Save(item.ID, []byte(`{"ruleSearch":{"bookList":".new-books","name":"h2"},"bookSourceUrl":"https://source-5.example","bookSourceName":"新名称","bookSourceGroup":"馆藏","enabled":false}`))
	if err != nil {
		t.Fatal(err)
	}
	current, err = s.HealthTarget(item.ID)
	if err != nil || current.Revision == target.Revision || current.Health.State != HealthUnchecked || current.Health.CheckedAt != nil {
		t.Fatalf("rule edit did not invalidate stale evidence: %+v (%v)", current, err)
	}
	if _, err := s.RecordHealth(item.ID, target.Revision, healthTestEpoch.Add(time.Hour), HealthObservation{Outcome: HealthDeadEvidence}); !errors.Is(err, ErrStaleHealthTarget) {
		t.Fatalf("stale probe changed revised source: %v", err)
	}
	var persisted int
	if err := db.QueryRow("SELECT count(*) FROM catalog_source_health WHERE source_id = ?", item.ID).Scan(&persisted); err != nil || persisted != 0 {
		t.Fatalf("stale health persisted: count=%d (%v)", persisted, err)
	}
	recordTestHealth(t, s, current, 5*time.Hour, HealthIncompatible)
	if err := s.Delete(item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.HealthTarget(item.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("health lookup for deleted source: %v", err)
	}
	if err := db.QueryRow("SELECT count(*) FROM catalog_source_health").Scan(&persisted); err != nil || persisted != 0 {
		t.Fatalf("deleted source retained an unbounded record: count=%d (%v)", persisted, err)
	}
}

func TestSourceHealthHardEvidenceSurvivesRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "health.sqlite")
	s, db := openTestCatalog(t, file)
	target := testHealthSource(t, s, 6)
	recordTestHealth(t, s, target, 0, HealthDeadEvidence)
	recordTestHealth(t, s, target, 24*time.Hour, HealthDeadEvidence)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, _ = openTestCatalog(t, file)
	if got := recordTestHealth(t, s, target, 48*time.Hour, HealthDeadEvidence); got.State != HealthSuspected || got.FailureCount != 3 {
		t.Fatalf("spaced evidence was discarded on restart: %+v", got)
	}
	if got := recordTestHealth(t, s, target, 72*time.Hour, HealthReadable); got.State != HealthHealthy || got.FailureCount != 0 {
		t.Fatalf("readable probe failed to clear suspected state: %+v", got)
	}
}

func TestSourceHealthDuePriorityFairnessAndFilteredExport(t *testing.T) {
	s, _ := openTestCatalog(t, "")
	a := testHealthSource(t, s, 0)
	b := testHealthSource(t, s, 1)
	for _, target := range []SourceHealthTarget{a, b} {
		for _, elapsed := range []time.Duration{0, 24 * time.Hour, 48 * time.Hour} {
			recordTestHealth(t, s, target, elapsed, HealthDeadEvidence)
		}
	}
	untested := testHealthSource(t, s, 2)
	disabled := testHealthSource(t, s, 3)
	fresh := testHealthSource(t, s, 4)
	if _, err := s.SetEnabled(disabled.Source.ID, false); err != nil {
		t.Fatal(err)
	}
	recordTestHealth(t, s, fresh, 48*time.Hour, HealthReadable)
	now := healthTestEpoch.Add(73 * time.Hour)
	due := s.DueHealthSources(now, 2)
	if len(due) != 2 || due[0].Health.State != HealthSuspected || due[1].Source.ID != untested.Source.ID {
		t.Fatalf("suspect did not get priority, or unchecked starved: %+v", due)
	}
	filtered := s.ListWithHealth(Filter{Group: "阅读"}, HealthSuspected, 2, 1)
	if filtered.Total != 2 || len(filtered.Items) != 1 || filtered.Items[0].ID != b.Source.ID || filtered.Items[0].Health.State != HealthSuspected || !filtered.Items[0].Enabled {
		t.Fatalf("suspect pagination mismatch: %+v", filtered)
	}
	filtered = s.ListWithHealth(Filter{Group: "阅读"}, HealthUnchecked, 1, 10)
	if filtered.Total != 2 {
		t.Fatalf("unchecked includes untested enabled/disabled sources: %+v", filtered)
	}
	counts := s.HealthCounts()
	if len(counts) != 6 || counts[HealthSuspected] != 2 || counts[HealthUnchecked] != 2 || counts[HealthHealthy] != 1 {
		t.Fatalf("invalid health buckets: %v", counts)
	}
	raw := s.ExportWithHealth(Filter{Group: "阅读"}, HealthSuspected)
	if len(raw) != 2 || !bytes.Equal(raw[0], a.Raw) || bytes.Contains(raw[0], []byte("suspected")) {
		t.Fatalf("export should contain only matching original Legado JSON: %s", raw)
	}
	if s.List(Filter{}, 1, 10).Total != 5 {
		t.Fatal("health monitoring removed configured sources from public list")
	}
}

func TestSourceHealthInterleavesWithUnboundedLimitAndRefs(t *testing.T) {
	s, _ := openTestCatalog(t, "")
	if s.HasDueHealthSource(healthTestEpoch) {
		t.Fatal("empty catalog reported due health source")
	}
	var suspected []string
	for i := range 4 {
		target := testHealthSource(t, s, i)
		for _, elapsed := range []time.Duration{0, 24 * time.Hour, 48 * time.Hour} {
			recordTestHealth(t, s, target, elapsed+time.Duration(i)*time.Minute, HealthDeadEvidence)
		}
		suspected = append(suspected, target.Source.ID)
	}
	r0 := testHealthSource(t, s, 10).Source.ID
	r1 := testHealthSource(t, s, 11).Source.ID
	now := healthTestEpoch.Add(80 * time.Hour)
	if !s.HasDueHealthSource(now) {
		t.Fatal("expected due health sources")
	}
	due := s.DueHealthSources(now, math.MaxInt)
	refs := s.DueHealthRefs(now, math.MaxInt)
	want := []string{suspected[0], r0, suspected[1], r1, suspected[2], suspected[3]}
	if len(due) != len(want) || len(refs) != len(want) {
		t.Fatalf("got due=%d refs=%d, want %d", len(due), len(refs), len(want))
	}
	for i, id := range want {
		if due[i].Source.ID != id || refs[i].ID != id || refs[i].Revision != due[i].Revision {
			t.Fatalf("index %d: due=%s refs=%+v want=%s", i, due[i].Source.ID, refs[i], id)
		}
	}
}

func TestObserveHealthNoMatchTransitionsAndMonotonicStrip(t *testing.T) {
	s, _ := openTestCatalog(t, "")
	unsupported := testHealthSource(t, s, 20)
	recordTestHealth(t, s, unsupported, 0, HealthIncompatible)
	if got := recordTestHealth(t, s, unsupported, time.Hour, HealthNoMatch); got.State != HealthUnchecked {
		t.Fatalf("unsupported + no_match = %+v, want unchecked", got)
	}
	repair := testHealthSource(t, s, 21)
	if _, err := s.RecordHealth(repair.Source.ID, repair.Revision, healthTestEpoch, HealthObservation{Outcome: HealthRuleError, Reason: "规则解析失败"}); err != nil {
		t.Fatal(err)
	}
	kept, err := s.RecordHealth(repair.Source.ID, repair.Revision, healthTestEpoch.Add(time.Hour), HealthObservation{Outcome: HealthNoMatch, Reason: "无结果"})
	if err != nil || kept.State != HealthNeedsRepair || kept.Reason != "规则解析失败" {
		t.Fatalf("needs_repair + no_match overwrote reason: %+v (%v)", kept, err)
	}
	repairEmpty := testHealthSource(t, s, 22)
	if _, err := s.RecordHealth(repairEmpty.Source.ID, repairEmpty.Revision, healthTestEpoch, HealthObservation{Outcome: HealthRuleError}); err != nil {
		t.Fatal(err)
	}
	filled, err := s.RecordHealth(repairEmpty.Source.ID, repairEmpty.Revision, healthTestEpoch.Add(time.Hour), HealthObservation{Outcome: HealthNoMatch, Reason: "无结果"})
	if err != nil || filled.State != HealthNeedsRepair || filled.Reason != "无结果" {
		t.Fatalf("needs_repair with empty reason did not take fallback reason: %+v (%v)", filled, err)
	}
	mono := testHealthSource(t, s, 23)
	recorded, err := s.RecordHealth(mono.Source.ID, mono.Revision, time.Now(), HealthObservation{Outcome: HealthReadable})
	if err != nil || strings.Contains(recorded.CheckedAt.String(), "m=") {
		t.Fatalf("CheckedAt kept monotonic reading: %v (%v)", recorded.CheckedAt, err)
	}
}
