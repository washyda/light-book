// Package sourcehealth schedules small, read-only reviews of existing book sources.
package sourcehealth

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"sync"
	"time"

	"light-book/internal/catalog"
)

const (
	Interval       = 24 * time.Hour
	initialDelay   = 90 * time.Second
	checkTimeout   = 18 * time.Second
	claimRetry     = 5 * time.Minute
	batchWorkers   = 2
	batchSpacing   = time.Second
	ManualCooldown = time.Minute
)

var (
	ErrBusy     = errors.New("书源复检正在运行，请稍后再试")
	ErrTooSoon  = errors.New("刚复检过此书源，请一分钟后再试")
	ErrNoResult = errors.New("未完成这次检查，请稍后再试")
)

type Probe func(context.Context, catalog.SourceHealthTarget) catalog.HealthObservation

type Status struct {
	IntervalSeconds int        `json:"intervalSeconds"`
	Running         bool       `json:"running"`
	LastRunAt       *time.Time `json:"lastRunAt,omitempty"`
	NextRunAt       *time.Time `json:"nextRunAt,omitempty"`
}

type Monitor struct {
	store   *catalog.Store
	probe   Probe
	clock   func() time.Time
	pause   time.Duration
	retry   time.Duration
	timeout time.Duration

	mu          sync.Mutex
	active      map[string]bool
	manual      bool
	running     bool
	loopRunning bool
	lastRun     time.Time
	nextRun     time.Time
}

func New(store *catalog.Store, probe Probe) *Monitor {
	return &Monitor{store: store, probe: probe, clock: time.Now, pause: batchSpacing, retry: claimRetry, timeout: checkTimeout, active: make(map[string]bool)}
}

func (m *Monitor) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	info := Status{IntervalSeconds: int(Interval / time.Second), Running: m.running}
	if !m.lastRun.IsZero() {
		t := m.lastRun
		info.LastRunAt = &t
	}
	if !m.nextRun.IsZero() {
		t := m.nextRun
		info.NextRunAt = &t
	}
	return info
}

func (m *Monitor) Run(ctx context.Context) {
	m.run(ctx, initialDelay, Interval)
}

func (m *Monitor) run(ctx context.Context, delay, interval time.Duration) {
	m.mu.Lock()
	if m.loopRunning {
		m.mu.Unlock()
		return
	}
	m.loopRunning = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.loopRunning = false
		m.nextRun = time.Time{}
		m.mu.Unlock()
	}()
	if ctx.Err() != nil {
		return
	}
	retry := m.retry
	if retry <= 0 {
		retry = claimRetry
	}
	next := m.clock().Add(delay)
	last, err := m.store.SourceHealthBatchStartedAt()
	if err != nil {
		slog.Warn("读取书源健康任务的上次启动时间失败", "error", err)
	} else if !last.IsZero() {
		if due := last.Add(interval); due.After(next) {
			next = due
		}
	}
	m.schedule(last, next)
	timer := time.NewTimer(min(interval, max(0, next.Sub(m.clock()))))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if ctx.Err() != nil {
				return
			}
			start := m.clock().UTC()
			if !m.store.HasDueHealthSource(start) {
				next = start.Add(retry)
				m.schedule(last, next)
			} else {
				saved, claimed, err := m.store.ClaimSourceHealthBatchContext(ctx, start, interval)
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					next = start.Add(retry)
					m.schedule(last, next)
					slog.Warn("记录书源健康任务的启动时间失败，将稍后重试", "error", err)
				} else {
					last = saved
					next = last.Add(interval)
					m.schedule(last, next)
					if claimed {
						if err := m.reviewBatch(ctx, start); err != nil && ctx.Err() == nil && !errors.Is(err, ErrBusy) {
							slog.Warn("书源定时复检未能记录全部结果", "error", err)
						}
					}
				}
			}
			timer.Reset(min(interval, max(0, next.Sub(m.clock()))))
		}
	}
}

func (m *Monitor) schedule(last, next time.Time) {
	m.mu.Lock()
	m.lastRun = last.UTC()
	m.nextRun = next.UTC()
	m.mu.Unlock()
}

// Recheck performs one administrator-initiated review without changing the
// enabled flag. It shares the same per-source exclusion as the scheduler.
func (m *Monitor) Recheck(ctx context.Context, id string) (catalog.SourceHealth, error) {
	return m.reviewRef(ctx, id, "", true)
}

func (m *Monitor) acquire(id string, manual bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active[id] || manual && m.manual {
		return false
	}
	m.active[id] = true
	if manual {
		m.manual = true
	}
	return true
}

func (m *Monitor) release(id string, manual bool) {
	m.mu.Lock()
	delete(m.active, id)
	if manual {
		m.manual = false
	}
	m.mu.Unlock()
}

func (m *Monitor) reviewRef(ctx context.Context, id, expectedRevision string, manual bool) (catalog.SourceHealth, error) {
	if err := ctx.Err(); err != nil {
		return catalog.SourceHealth{}, err
	}
	if !m.acquire(id, manual) {
		return catalog.SourceHealth{}, ErrBusy
	}
	defer m.release(id, manual)

	// A manual request may have waited behind a concurrent completed check,
	// or the source may have been edited since the batch collected its refs.
	target, err := m.store.HealthTarget(id)
	if err != nil {
		return catalog.SourceHealth{}, err
	}
	if manual {
		if last := target.Health.CheckedAt; last != nil {
			if elapsed := m.clock().Sub(*last); elapsed >= 0 && elapsed < ManualCooldown {
				return catalog.SourceHealth{}, ErrTooSoon
			}
		}
	} else {
		if !target.Source.Enabled || target.Revision != expectedRevision {
			return catalog.SourceHealth{}, catalog.ErrStaleHealthTarget
		}
		if due := target.Health.NextCheckAt; due != nil && due.After(m.clock()) {
			return target.Health, nil
		}
	}

	timeout := m.timeout
	if timeout <= 0 {
		timeout = checkTimeout
	}
	check, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	observation := m.probe(check, target)
	if err := ctx.Err(); err != nil {
		return catalog.SourceHealth{}, err
	}
	if errors.Is(check.Err(), context.DeadlineExceeded) &&
		observation.Outcome != catalog.HealthReadable &&
		observation.Outcome != catalog.HealthIncompatible {
		observation.Outcome = catalog.HealthTemporaryError
		observation.Reason = "复检超过时间预算，无法确认此书源是否仍可用"
	}
	if observation.Outcome == "" {
		return catalog.SourceHealth{}, ErrNoResult
	}
	return m.store.RecordHealthContext(ctx, id, target.Revision, m.clock().UTC(), observation)
}

func (m *Monitor) reviewBatch(ctx context.Context, startedAt time.Time) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return ErrBusy
	}
	m.running = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.running = false
		m.mu.Unlock()
	}()

	// A daily run covers all currently due sources instead of carrying a
	// small quota over for months. Work is paced and still capped at two
	// concurrent reviews. Lightweight refs avoid retaining every raw rule body.
	refs := m.store.DueHealthRefs(startedAt, math.MaxInt)
	total := len(refs)
	if total == 0 {
		return nil
	}
	results := make(chan error, total)
	jobs := make(chan catalog.SourceHealthRef, total)
	for _, ref := range refs {
		jobs <- ref
	}
	refs = nil
	close(jobs)

	var workers sync.WaitGroup
	for range min(total, batchWorkers) {
		workers.Go(func() {
			delayNext := false
			for ref := range jobs {
				if ctx.Err() != nil {
					return
				}
				if delayNext && m.pause > 0 && !waitBetweenReviews(ctx, m.pause) {
					return
				}
				delayNext = true
				_, err := m.reviewRef(ctx, ref.ID, ref.Revision, false)
				if err != nil && !errors.Is(err, catalog.ErrStaleHealthTarget) &&
					!errors.Is(err, catalog.ErrNotFound) && !errors.Is(err, ErrBusy) && !errors.Is(err, ErrNoResult) {
					results <- err
				}
			}
		})
	}
	workers.Wait()
	close(results)
	var errs []error
	for err := range results {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func waitBetweenReviews(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}
