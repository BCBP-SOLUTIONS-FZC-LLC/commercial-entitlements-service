package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// CounterResetRepository persists conversion counter resets (ENT-D13e,
// quota_counter_resets).
type CounterResetRepository struct {
	pool *pgcommon.Pool
}

// NewCounterResetRepository returns a new CounterResetRepository.
func NewCounterResetRepository(pool *pgcommon.Pool) *CounterResetRepository {
	return &CounterResetRepository{pool: pool}
}

var _ port.CounterResetRepository = (*CounterResetRepository)(nil)

// Record upserts the reset for the month of resetAt, keeping the latest time.
func (r *CounterResetRepository) Record(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey, resetAt time.Time) error {
	resetAt = resetAt.UTC()
	return withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO quota_counter_resets (tenant_id, limit_key, month_start, reset_at)
			VALUES ($1,$2,$3,$4)
			ON CONFLICT (tenant_id, limit_key, month_start)
			DO UPDATE SET reset_at = GREATEST(quota_counter_resets.reset_at, EXCLUDED.reset_at),
			              recorded_at = now()`,
			tenantID, string(limitKey), domain.MonthStart(resetAt), resetAt)
		return err
	})
}

// GetForMonth returns the reset recorded for the month starting at
// monthStart, or nil when there is none.
func (r *CounterResetRepository) GetForMonth(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey, monthStart time.Time) (*time.Time, error) {
	var at time.Time
	var found bool
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT reset_at FROM quota_counter_resets
			WHERE tenant_id=$1 AND limit_key=$2 AND month_start=$3`,
			tenantID, string(limitKey), monthStart.UTC()).Scan(&at)
		if errors.Is(err, pgcommon.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		return nil
	})
	if err != nil || !found {
		return nil, err
	}
	return &at, nil
}
