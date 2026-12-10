package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const (
	readSourceHealthBatchStart = `SELECT started_at_ns FROM catalog_source_health_batch WHERE id = 1`
	maxClockSkew               = 5 * time.Minute
)

func scanSourceHealthBatchStart(row *sql.Row) (time.Time, error) {
	var ns int64
	if err := row.Scan(&ns); errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	} else if err != nil {
		return time.Time{}, fmt.Errorf("读取定时复检启动时间: %w", err)
	}
	return time.Unix(0, ns).UTC(), nil
}

// SourceHealthBatchStartedAt reports the most recent automatic batch start.
// The zero time means no automatic batch has started.
func (s *Store) SourceHealthBatchStartedAt() (time.Time, error) {
	return scanSourceHealthBatchStart(s.db.QueryRow(readSourceHealthBatchStart))
}

// ClaimSourceHealthBatch reserves one automatic batch before it starts making
// requests. While Store manages catalog state for a single owner instance, the
// batch row still coordinates atomically in SQLite across independent Store
// instances sharing the same database. A stored start time further ahead than
// maxClockSkew is reclaimed to recover from backward wall-clock jumps.
// A declined claim returns the saved start time, so callers can reschedule.
func (s *Store) ClaimSourceHealthBatch(now time.Time, interval time.Duration) (lastStart time.Time, claimed bool, err error) {
	return s.ClaimSourceHealthBatchContext(context.Background(), now, interval)
}

func (s *Store) ClaimSourceHealthBatchContext(ctx context.Context, now time.Time, interval time.Duration) (lastStart time.Time, claimed bool, err error) {
	if now.IsZero() || interval <= 0 {
		return time.Time{}, false, errors.New("无效的定时复检时间或间隔")
	}
	now = now.UTC()
	cutoff := now.Add(-interval)
	skewLimit := now.Add(maxClockSkew)
	startNS, cutoffNS, skewLimitNS := now.UnixNano(), cutoff.UnixNano(), skewLimit.UnixNano()
	if !time.Unix(0, startNS).Equal(now) || !time.Unix(0, cutoffNS).Equal(cutoff) || !time.Unix(0, skewLimitNS).Equal(skewLimit) {
		return time.Time{}, false, errors.New("定时复检时间超出范围")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("开启定时复检事务: %w", err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		INSERT INTO catalog_source_health_batch (id, started_at_ns) VALUES (1, ?)
		ON CONFLICT (id) DO UPDATE SET started_at_ns=excluded.started_at_ns
		WHERE catalog_source_health_batch.started_at_ns <= ?
		   OR catalog_source_health_batch.started_at_ns > ?`, startNS, cutoffNS, skewLimitNS)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("写入定时复检启动时间: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return time.Time{}, false, fmt.Errorf("读取定时复检写入结果: %w", err)
	}
	if changed > 0 {
		lastStart = now
	} else {
		lastStart, err = scanSourceHealthBatchStart(tx.QueryRowContext(ctx, readSourceHealthBatchStart))
		if err != nil {
			return time.Time{}, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return time.Time{}, false, fmt.Errorf("提交定时复检启动时间: %w", err)
	}
	return lastStart, changed > 0, nil
}
