package catalog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// HealthState describes the latest evidence about a source, independently of
// whether the administrator has enabled it.
type HealthState string

const (
	HealthUnchecked   HealthState = "unchecked"
	HealthHealthy     HealthState = "healthy"
	HealthTemporary   HealthState = "temporary"
	HealthNeedsRepair HealthState = "needs_repair"
	HealthSuspected   HealthState = "suspected"
	HealthUnsupported HealthState = "unsupported"
)

func (state HealthState) Valid() bool {
	switch state {
	case HealthUnchecked, HealthHealthy, HealthTemporary, HealthNeedsRepair, HealthSuspected, HealthUnsupported:
		return true
	}
	return false
}

// HealthOutcome is one observation made by a reader-compatible source probe.
type HealthOutcome string

const (
	HealthReadable       HealthOutcome = "readable"
	HealthNoMatch        HealthOutcome = "no_match"
	HealthTemporaryError HealthOutcome = "temporary_error"
	HealthRuleError      HealthOutcome = "rule_error"
	HealthDeadEvidence   HealthOutcome = "dead_evidence"
	HealthIncompatible   HealthOutcome = "unsupported"
)

const (
	minHardFailureGap  = 8 * time.Hour
	minHardFailureSpan = 48 * time.Hour
	neededHardFailures = 3
	maxKnownBooks      = 4
)

var (
	ErrStaleHealthTarget        = errors.New("书源规则或检测记录已变更，请重新复检")
	ErrClockSkew                = errors.New("系统时间早于上次检测记录")
	ErrInvalidHealthObservation = errors.New("无效的书源检测结果")
)

type HealthObservation struct {
	Outcome    HealthOutcome
	Reason     string
	KnownBooks []string
}

type SourceHealth struct {
	State         HealthState `json:"state"`
	Reason        string      `json:"reason,omitempty"`
	CheckedAt     *time.Time  `json:"checkedAt,omitempty"`
	NextCheckAt   *time.Time  `json:"nextCheckAt,omitempty"`
	LastSuccessAt *time.Time  `json:"lastSuccessAt,omitempty"`
	FailureCount  int         `json:"failureCount"`
	KnownBooks    []string    `json:"-"`
}

type SourceHealthRef struct {
	ID       string
	Revision string
}

type SourceHealthTarget struct {
	Source   Source
	Raw      json.RawMessage
	Revision string
	Health   SourceHealth
}

type SourceWithHealth struct {
	Source
	Health SourceHealth `json:"health"`
}

type SourceHealthPage struct {
	Items    []SourceWithHealth `json:"items"`
	Total    int                `json:"total"`
	Page     int                `json:"page"`
	PageSize int                `json:"pageSize"`
}

type storedHealth struct {
	Revision string
	Health   SourceHealth `json:"health"`
	Books    []string     `json:"knownBooks,omitempty"`
	First    *time.Time   `json:"firstHardFailureAt,omitempty"`
	Last     *time.Time   `json:"lastHardFailureAt,omitempty"`
}

// Probe revisions ignore presentation/enable state and JSON key ordering. Any
// other edit invalidates old observations so it cannot condemn a revised rule.
func sourceHealthRevision(raw []byte) string {
	var fields map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&fields) == nil {
		for key := range fields {
			switch strings.ToLower(key) {
			case "booksourcegroup", "booksourcename", "booksourcecomment", "enabled", "customorder", "weight", "lastupdatetime", "enabledexplore":
				delete(fields, key)
			}
		}
		if canonical, err := json.Marshal(fields); err == nil {
			raw = canonical
		}
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func (s *Store) healthFor(e entry) SourceHealth {
	record, ok := s.health[e.ID]
	if !ok || record.Revision != e.healthRevision {
		return SourceHealth{State: HealthUnchecked}
	}
	h := record.Health
	h.CheckedAt = cloneTime(h.CheckedAt)
	h.NextCheckAt = cloneTime(h.NextCheckAt)
	h.LastSuccessAt = cloneTime(h.LastSuccessAt)
	h.KnownBooks = append([]string(nil), record.Books...)
	return h
}

func (s *Store) targetFor(e entry) SourceHealthTarget {
	return SourceHealthTarget{Source: cloneSource(e.Source), Raw: bytes.Clone(e.raw), Revision: e.healthRevision, Health: s.healthFor(e)}
}

func (s *Store) HealthTarget(id string) (SourceHealthTarget, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.byID[id]
	if !ok {
		return SourceHealthTarget{}, ErrNotFound
	}
	return s.targetFor(e), nil
}

// HealthCounts returns a single snapshot, including sources without any
// observations and zero counts for states with no current sources.
func (s *Store) HealthCounts() map[HealthState]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	counts := map[HealthState]int{
		HealthUnchecked: 0, HealthHealthy: 0, HealthTemporary: 0,
		HealthNeedsRepair: 0, HealthSuspected: 0, HealthUnsupported: 0,
	}
	for _, e := range s.sorted {
		counts[s.healthState(e)]++
	}
	return counts
}

func (s *Store) healthState(e entry) HealthState {
	if record, ok := s.health[e.ID]; ok && record.Revision == e.healthRevision {
		return record.Health.State
	}
	return HealthUnchecked
}

func (s *Store) ListWithHealth(f Filter, health HealthState, page, size int) SourceHealthPage {
	query := strings.ToLower(strings.TrimSpace(f.Query))
	s.mu.RLock()
	defer s.mu.RUnlock()
	page, size, start, inRange := pageBounds(page, size, len(s.sorted))
	result := SourceHealthPage{Items: []SourceWithHealth{}, Page: page, PageSize: size}
	for _, e := range s.sorted {
		if !f.matches(e, query) {
			continue
		}
		if health != "" && health != s.healthState(e) {
			continue
		}
		if inRange && result.Total >= start && len(result.Items) < size {
			result.Items = append(result.Items, SourceWithHealth{Source: cloneSource(e.Source), Health: s.healthFor(e)})
		}
		result.Total++
	}
	return result
}

// ExportWithHealth applies the admin health filter without adding monitoring
// metadata to the original Legado records.
func (s *Store) ExportWithHealth(f Filter, health HealthState) []json.RawMessage {
	query := strings.ToLower(strings.TrimSpace(f.Query))
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]json.RawMessage, 0, len(s.sorted))
	for _, e := range s.sorted {
		if f.matches(e, query) && (health == "" || health == s.healthState(e)) {
			out = append(out, bytes.Clone(e.raw))
		}
	}
	return out
}

func (s *Store) dueHealthAtLocked(e entry, now time.Time) (HealthState, time.Time, bool) {
	if !e.Enabled {
		return "", time.Time{}, false
	}
	state := HealthUnchecked
	var next time.Time
	if record, ok := s.health[e.ID]; ok && record.Revision == e.healthRevision {
		h := record.Health
		state = h.State
		if h.NextCheckAt != nil {
			next = *h.NextCheckAt
		}
	}
	if next.After(now) {
		return "", time.Time{}, false
	}
	return state, next, true
}

// HasDueHealthSource reports whether at least one enabled source is due for a
// health check at now.
func (s *Store) HasDueHealthSource(now time.Time) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, e := range s.sorted {
		if _, _, ok := s.dueHealthAtLocked(e, now); ok {
			return true
		}
	}
	return false
}

func (s *Store) dueEntriesLocked(now time.Time, limit int) []entry {
	if limit <= 0 {
		return nil
	}
	type due struct {
		entry
		at time.Time
	}
	var suspected, regular []due
	for _, e := range s.sorted {
		state, next, ok := s.dueHealthAtLocked(e, now)
		if !ok {
			continue
		}
		candidate := due{entry: e, at: next}
		if state == HealthSuspected {
			suspected = append(suspected, candidate)
		} else {
			regular = append(regular, candidate)
		}
	}
	byTime := func(group []due) {
		sort.SliceStable(group, func(i, j int) bool { return group[i].at.Before(group[j].at) })
	}
	byTime(suspected)
	byTime(regular)
	effective := min(limit, len(suspected)+len(regular))
	result := make([]entry, 0, effective)
	for i := 0; len(result) < effective; i++ {
		if i < len(suspected) {
			result = append(result, suspected[i].entry)
		}
		if len(result) < effective && i < len(regular) {
			result = append(result, regular[i].entry)
		}
	}
	return result
}

// DueHealthRefs returns lightweight references for overdue enabled sources in
// the same interleaved priority order as DueHealthSources without cloning raw JSON.
func (s *Store) DueHealthRefs(now time.Time, limit int) []SourceHealthRef {
	if limit <= 0 {
		return []SourceHealthRef{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	entries := s.dueEntriesLocked(now, limit)
	result := make([]SourceHealthRef, len(entries))
	for i, e := range entries {
		result[i] = SourceHealthRef{ID: e.ID, Revision: e.healthRevision}
	}
	return result
}

// DueHealthSources interleaves overdue suspected sources with other overdue
// sources (starting with suspected), earliest due first within each group, so
// unchecked sources are never starved even when limit is unbounded.
func (s *Store) DueHealthSources(now time.Time, limit int) []SourceHealthTarget {
	if limit <= 0 {
		return []SourceHealthTarget{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	entries := s.dueEntriesLocked(now, limit)
	result := make([]SourceHealthTarget, len(entries))
	for i, e := range entries {
		result[i] = s.targetFor(e)
	}
	return result
}

func boundedReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > 220 {
		return string([]rune(reason)[:220])
	}
	return reason
}

func mergeHealthBooks(books, known []string) []string {
	seen := make(map[string]bool)
	var result []string
	for _, list := range [][]string{books, known} {
		for _, title := range list {
			title = strings.TrimSpace(title)
			key := strings.ToLower(title)
			if title == "" || utf8.RuneCountInString(title) > 80 || seen[key] {
				continue
			}
			seen[key] = true
			result = append(result, title)
			if len(result) == maxKnownBooks {
				return result
			}
		}
	}
	return result
}

func observeHealth(old storedHealth, at time.Time, o HealthObservation) (storedHealth, error) {
	h := &old.Health
	prevReason := h.Reason
	h.CheckedAt = &at
	h.Reason = boundedReason(o.Reason)
	resetFailures := func() {
		h.FailureCount, old.First, old.Last = 0, nil, nil
	}
	var interval time.Duration
	switch o.Outcome {
	case HealthReadable:
		resetFailures()
		h.State, h.LastSuccessAt = HealthHealthy, &at
		old.Books = mergeHealthBooks(o.KnownBooks, old.Books)
		interval = 72 * time.Hour
	case HealthNoMatch:
		// Absence of search results says nothing about whether a site is dead.
		// A response also contradicts a prior record that the site was gone.
		resetFailures()
		switch h.State {
		case HealthSuspected:
			h.State = HealthTemporary
		case HealthUnsupported:
			h.State = HealthUnchecked
		case HealthNeedsRepair:
			if prevReason != "" {
				h.Reason = prevReason
			}
		}
		interval = 36 * time.Hour
	case HealthTemporaryError:
		// A transport interruption or access restriction isn't evidence of a
		// permanent shutdown. Do not promote it into one.
		if h.State != HealthSuspected {
			resetFailures()
			if h.State != HealthNeedsRepair {
				h.State = HealthTemporary
			}
		}
		interval = 12 * time.Hour
		if h.State == HealthSuspected {
			h.Reason = boundedReason("此前多次检测到明确故障，本次复检尚未确认恢复。" + h.Reason)
			interval = 24 * time.Hour
		}
	case HealthRuleError:
		resetFailures()
		h.State = HealthNeedsRepair
		interval = 36 * time.Hour
	case HealthDeadEvidence:
		if old.Last == nil || at.Sub(*old.Last) >= minHardFailureGap {
			if old.First == nil {
				old.First = &at
			}
			h.FailureCount = min(neededHardFailures, h.FailureCount+1)
			old.Last = &at
		}
		if h.State == HealthSuspected || (h.FailureCount >= neededHardFailures && old.First != nil && old.Last != nil && old.Last.Sub(*old.First) >= minHardFailureSpan) {
			h.State = HealthSuspected
		} else {
			h.State = HealthTemporary
		}
		interval = 24 * time.Hour
	case HealthIncompatible:
		resetFailures()
		h.State = HealthUnsupported
		interval = 14 * 24 * time.Hour
	default:
		return storedHealth{}, ErrInvalidHealthObservation
	}
	if h.State == "" {
		h.State = HealthUnchecked
	}
	next := at.Add(interval)
	h.NextCheckAt = &next
	return old, nil
}

func (s *Store) RecordHealth(id, revision string, at time.Time, o HealthObservation) (SourceHealth, error) {
	return s.RecordHealthContext(context.Background(), id, revision, at, o)
}

func (s *Store) RecordHealthContext(ctx context.Context, id, revision string, at time.Time, o HealthObservation) (SourceHealth, error) {
	if at.IsZero() {
		return SourceHealth{}, ErrInvalidHealthObservation
	}
	at = at.UTC().Round(0)
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.RLock()
	e, ok := s.byID[id]
	var old storedHealth
	if ok {
		old = s.health[id]
	}
	s.mu.RUnlock()
	if !ok {
		return SourceHealth{}, ErrNotFound
	}
	if revision != e.healthRevision {
		return SourceHealth{}, ErrStaleHealthTarget
	}
	if old.Revision != revision {
		old = storedHealth{Revision: revision, Health: SourceHealth{State: HealthUnchecked}}
	}
	if old.Health.CheckedAt != nil {
		if at.Before(*old.Health.CheckedAt) {
			return SourceHealth{}, ErrClockSkew
		}
		if at.Equal(*old.Health.CheckedAt) {
			return SourceHealth{}, ErrStaleHealthTarget
		}
	}
	record, err := observeHealth(old, at, o)
	if err != nil {
		return SourceHealth{}, err
	}
	data, err := json.Marshal(record)
	if err != nil {
		return SourceHealth{}, err
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO catalog_source_health (source_id, revision, record) VALUES (?, ?, ?)
		ON CONFLICT (source_id) DO UPDATE SET revision=excluded.revision, record=excluded.record`,
		id, revision, string(data)); err != nil {
		return SourceHealth{}, fmt.Errorf("保存书源检测记录: %w", err)
	}
	s.mu.Lock()
	if (old.Health.State == HealthSuspected) != (record.Health.State == HealthSuspected) {
		s.searchRevision++
	}
	s.health[id] = record
	result := s.healthFor(e)
	s.mu.Unlock()
	return result, nil
}

type rawHealthRow struct {
	id       string
	revision string
	payload  string
}

func readRawSourceHealth(tx *sql.Tx) ([]rawHealthRow, error) {
	var rows []rawHealthRow
	err := eachRow(tx, "SELECT source_id, revision, record FROM catalog_source_health", func(row *sql.Rows) error {
		var item rawHealthRow
		if err := row.Scan(&item.id, &item.revision, &item.payload); err != nil {
			return err
		}
		rows = append(rows, item)
		return nil
	})
	return rows, err
}

func decodeSourceHealth(rows []rawHealthRow, current map[string]entry) (map[string]storedHealth, []SourceHealthRef, error) {
	out := make(map[string]storedHealth, len(rows))
	var stale []SourceHealthRef
	for _, item := range rows {
		if e, ok := current[item.id]; !ok || e.healthRevision != item.revision {
			stale = append(stale, SourceHealthRef{ID: item.id, Revision: item.revision})
			continue
		}
		var record storedHealth
		if err := json.Unmarshal([]byte(item.payload), &record); err != nil {
			return nil, nil, fmt.Errorf("读取书源检测记录: %w", err)
		}
		if record.Revision != item.revision || !record.Health.State.Valid() || record.Health.CheckedAt == nil || record.Health.NextCheckAt == nil {
			return nil, nil, fmt.Errorf("无效的书源检测记录 (%s)", item.id)
		}
		out[item.id] = record
	}
	return out, stale, nil
}
