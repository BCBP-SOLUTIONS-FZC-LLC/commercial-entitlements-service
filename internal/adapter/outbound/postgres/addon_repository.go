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

// AddonRepository persists quota addon packs using the withPool pattern.
type AddonRepository struct {
	pool *pgcommon.Pool
}

// NewAddonRepository returns a new AddonRepository.
func NewAddonRepository(pool *pgcommon.Pool) *AddonRepository {
	return &AddonRepository{pool: pool}
}

var _ port.AddonRepository = (*AddonRepository)(nil)

// Insert creates a new quota addon pack.
//
// A billing_ref already held by another row returns ErrBillingRefAlreadyClaimed
// without raising a unique violation (B-8, BL-OQ-28): ON CONFLICT DO NOTHING
// leaves the caller's transaction usable. A raised violation would abort it,
// and the Billing consumer runs this inside the inbox transaction, so the
// "drop and ack" would never commit — the event would retry and dead-letter.
// Rows can be invisible to this tenant under RLS, so the conflicting row may
// belong to another tenant; the caller decides.
func (r *AddonRepository) Insert(ctx context.Context, a *domain.QuotaAddon) error {
	inserted := true
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO quota_addons
				(id, tenant_id, limit_key, total_tokens, remaining_tokens, granted_by,
				 reason, billing_ref, status, expires_at, record_version, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
			ON CONFLICT (billing_ref) WHERE billing_ref IS NOT NULL DO NOTHING`,
			a.ID, a.TenantID, string(a.LimitKey), a.TotalTokens, a.RemainingTokens,
			a.GrantedBy, a.Reason, a.BillingRef, string(a.Status), a.ExpiresAt,
			a.RecordVersion, a.CreatedAt, a.UpdatedAt,
		)
		if err != nil {
			return err
		}
		inserted = tag.RowsAffected() == 1
		return nil
	})
	if err == nil && !inserted {
		return domain.NewError(domain.ErrBillingRefAlreadyClaimed, "billing_ref already claimed")
	}
	if pgcommon.IsUniqueViolation(err) && pgcommon.ConstraintName(err) == "uq_quota_addons_billing_ref" {
		return domain.NewError(domain.ErrBillingRefAlreadyClaimed, "billing_ref already claimed by a different tenant")
	}
	return err
}

// GetByBillingRef returns the addon pack created for a Billing purchase,
// identified by billing_ref. Returns ErrAddonNotFound when none exists.
func (r *AddonRepository) GetByBillingRef(ctx context.Context, tenantID uuid.UUID, billingRef string) (*domain.QuotaAddon, error) {
	var a domain.QuotaAddon
	var lk, status string
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT id, tenant_id, limit_key, total_tokens, remaining_tokens, granted_by,
			       reason, status, expires_at, record_version, created_at, updated_at,
			       expiry_deferred_since, expiry_attempts
			FROM quota_addons
			WHERE tenant_id=$1 AND billing_ref=$2`, tenantID, billingRef).
			Scan(&a.ID, &a.TenantID, &lk, &a.TotalTokens, &a.RemainingTokens,
				&a.GrantedBy, &a.Reason, &status, &a.ExpiresAt,
				&a.RecordVersion, &a.CreatedAt, &a.UpdatedAt,
				&a.ExpiryDeferredSince, &a.ExpiryAttempts)
	})
	if err != nil {
		if errors.Is(err, pgcommon.ErrNoRows) {
			return nil, domain.ErrAddonNotFound
		}
		return nil, wrapConnErr(err)
	}
	a.LimitKey = domain.LimitKey(lk)
	a.Status = domain.QuotaAddonStatus(status)
	a.BillingRef = &billingRef
	return &a, nil
}

// Update applies mutations to an existing addon pack.
//
// total_tokens is deliberately not written: it is the original purchased or
// granted quantity and is immutable (ENT-D16). Refunds reduce
// remaining_tokens and are recorded in quota_addon_refunds.
func (r *AddonRepository) Update(ctx context.Context, a *domain.QuotaAddon) error {
	return withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE quota_addons
			SET remaining_tokens = $3, status = $4,
			    record_version   = $5, updated_at = $6,
			    expiry_deferred_since = $8, expiry_attempts = $9
			WHERE id=$1 AND tenant_id=$2 AND record_version=$7`,
			a.ID, a.TenantID,
			a.RemainingTokens, string(a.Status),
			a.RecordVersion, a.UpdatedAt,
			a.RecordVersion-1,
			a.ExpiryDeferredSince, a.ExpiryAttempts,
		)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return domain.ErrOptimisticLockConflict
		}
		return nil
	})
}

// GetByID fetches a single addon by ID regardless of tenant (operator reads).
func (r *AddonRepository) GetByID(ctx context.Context, id uuid.UUID) (*domain.QuotaAddon, error) {
	var a domain.QuotaAddon
	var lk, status string
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT id, tenant_id, limit_key, total_tokens, remaining_tokens, granted_by,
			       reason, status, expires_at, record_version, created_at, updated_at,
			       expiry_deferred_since, expiry_attempts
			FROM quota_addons WHERE id=$1`, id).
			Scan(&a.ID, &a.TenantID, &lk, &a.TotalTokens, &a.RemainingTokens,
				&a.GrantedBy, &a.Reason, &status, &a.ExpiresAt,
				&a.RecordVersion, &a.CreatedAt, &a.UpdatedAt,
				&a.ExpiryDeferredSince, &a.ExpiryAttempts)
	})
	if err != nil {
		if errors.Is(err, pgcommon.ErrNoRows) {
			return nil, domain.ErrAddonNotFound
		}
		return nil, wrapConnErr(err)
	}
	a.LimitKey = domain.LimitKey(lk)
	a.Status = domain.QuotaAddonStatus(status)
	return &a, nil
}

// ListByTenant returns all addon packs for a tenant, optionally filtered by key.
func (r *AddonRepository) ListByTenant(ctx context.Context, tenantID uuid.UUID, limitKey *domain.LimitKey) ([]domain.QuotaAddon, error) {
	var out []domain.QuotaAddon
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		var rows pgcommon.Rows
		var err error
		if limitKey != nil {
			rows, err = tx.Query(ctx, `
				SELECT id, tenant_id, limit_key, total_tokens, remaining_tokens, granted_by,
				       reason, status, expires_at, record_version, created_at, updated_at,
			       expiry_deferred_since, expiry_attempts
				FROM quota_addons WHERE tenant_id=$1 AND limit_key=$2
				ORDER BY created_at DESC`, tenantID, string(*limitKey))
		} else {
			rows, err = tx.Query(ctx, `
				SELECT id, tenant_id, limit_key, total_tokens, remaining_tokens, granted_by,
				       reason, status, expires_at, record_version, created_at, updated_at,
			       expiry_deferred_since, expiry_attempts
				FROM quota_addons WHERE tenant_id=$1
				ORDER BY created_at DESC`, tenantID)
		}
		if err != nil {
			return err
		}
		defer rows.Close()
		out, err = collectAddons(rows)
		return err
	})
	return out, err
}

// ListExpired returns active addons whose expires_at is on or before `before`,
// oldest due first (ENT-D8 §8.8).
func (r *AddonRepository) ListExpired(ctx context.Context, before time.Time) ([]domain.QuotaAddon, error) {
	var out []domain.QuotaAddon
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, limit_key, total_tokens, remaining_tokens, granted_by,
			       reason, status, expires_at, record_version, created_at, updated_at,
			       expiry_deferred_since, expiry_attempts
			FROM quota_addons
			WHERE status='active' AND expires_at IS NOT NULL AND expires_at <= $1
			ORDER BY expires_at ASC, created_at ASC`, before)
		if err != nil {
			return err
		}
		defer rows.Close()
		out, err = collectAddons(rows)
		return err
	})
	return out, err
}

// RecordExpiryDeferral records one failed settlement for a due, still active
// pack (ENT-D8): expiry_attempts + 1, and expiry_deferred_since = at when it
// was not yet deferred. first reports that this was the first deferral. A pack
// that is no longer active (expired or changed meanwhile) is left alone and
// reported as ErrAddonNotFound.
//
// Intentional CONC-1 exception: no record_version check. The UPDATE touches
// only the two deferral columns, guarded by status='active', and touch_row()
// still bumps record_version, so a drawdown, refund, revoke or forfeit that
// read the row earlier fails its own version check and retries; nothing it
// wrote can be lost. A concurrent ENT-I3 drawdown may therefore get one
// ErrOptimisticLockConflict per deferred run; Usage & Metering retries it
// with the same request_id (ENT-INV-3).
func (r *AddonRepository) RecordExpiryDeferral(ctx context.Context, id, tenantID uuid.UUID, at time.Time) (first bool, attempts int, err error) {
	err = withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx, `
			UPDATE quota_addons
			SET expiry_attempts = expiry_attempts + 1,
			    expiry_deferred_since = COALESCE(expiry_deferred_since, $3)
			WHERE id=$1 AND tenant_id=$2 AND status='active'
			RETURNING expiry_attempts = 1, expiry_attempts`, id, tenantID, at).
			Scan(&first, &attempts)
	})
	if errors.Is(err, pgcommon.ErrNoRows) {
		return false, 0, domain.ErrAddonNotFound
	}
	if err != nil {
		return false, 0, wrapConnErr(err)
	}
	return first, attempts, nil
}

// DeferredExpiryStats returns how many active packs have a deferred expiry and
// when the oldest deferral started (nil when none). Feeds the ENT-D8 gauges.
func (r *AddonRepository) DeferredExpiryStats(ctx context.Context) (packs int, oldest *time.Time, err error) {
	err = withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT count(*), min(expiry_deferred_since)
			FROM quota_addons
			WHERE status='active' AND expiry_deferred_since IS NOT NULL`).
			Scan(&packs, &oldest)
	})
	if err != nil {
		return 0, nil, wrapConnErr(err)
	}
	return packs, oldest, nil
}

// ListActiveByTenantAndKey returns active addons for a tenant+key, ordered by
// soonest-expiring first (FIFO drawdown order).
func (r *AddonRepository) ListActiveByTenantAndKey(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey) ([]domain.QuotaAddon, error) {
	var out []domain.QuotaAddon
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, limit_key, total_tokens, remaining_tokens, granted_by,
			       reason, status, expires_at, record_version, created_at, updated_at,
			       expiry_deferred_since, expiry_attempts
			FROM quota_addons
			WHERE tenant_id=$1 AND limit_key=$2 AND status='active' AND remaining_tokens > 0
			ORDER BY expires_at ASC NULLS LAST, created_at ASC`,
			tenantID, string(limitKey))
		if err != nil {
			return err
		}
		defer rows.Close()
		out, err = collectAddons(rows)
		return err
	})
	return out, err
}

// SumRemainingByTenantAndKey returns the total remaining tokens across all
// active addons for a tenant+key.
func (r *AddonRepository) SumRemainingByTenantAndKey(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey) (int64, error) {
	var total int64
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(remaining_tokens),0)
			FROM quota_addons
			WHERE tenant_id=$1 AND limit_key=$2 AND status='active'`,
			tenantID, string(limitKey)).Scan(&total)
	})
	return total, err
}

func collectAddons(rows pgcommon.Rows) ([]domain.QuotaAddon, error) {
	var out []domain.QuotaAddon
	for rows.Next() {
		var a domain.QuotaAddon
		var lk, status string
		if err := rows.Scan(
			&a.ID, &a.TenantID, &lk, &a.TotalTokens, &a.RemainingTokens,
			&a.GrantedBy, &a.Reason, &status, &a.ExpiresAt,
			&a.RecordVersion, &a.CreatedAt, &a.UpdatedAt,
			&a.ExpiryDeferredSince, &a.ExpiryAttempts,
		); err != nil {
			return nil, err
		}
		a.LimitKey = domain.LimitKey(lk)
		a.Status = domain.QuotaAddonStatus(status)
		out = append(out, a)
	}
	return out, rows.Err()
}

// DrawdownRepository persists quota addon drawdown records.
type DrawdownRepository struct {
	pool *pgcommon.Pool
}

// NewDrawdownRepository returns a new DrawdownRepository.
func NewDrawdownRepository(pool *pgcommon.Pool) *DrawdownRepository {
	return &DrawdownRepository{pool: pool}
}

var _ port.DrawdownRepository = (*DrawdownRepository)(nil)

// Insert records a drawdown request and its per-pack ledger rows in one
// transaction (the caller's, when there is one): a
// quota_addon_drawdown_requests row, then one quota_addon_drawdowns row per
// pack drawn (addon_id, tokens > 0). A request fully in shortfall has no
// ledger rows. A second request with the same (tenant, request_id) — a
// concurrent replay that passed the service's read check — returns
// ErrDrawdownAlreadyRecorded.
func (r *DrawdownRepository) Insert(ctx context.Context, d *domain.QuotaAddonDrawdown) error {
	requested := d.TokensRequested
	if requested == 0 {
		requested = d.TokensConsumed + d.ShortfallTokens
	}
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO quota_addon_drawdown_requests
				(id, tenant_id, limit_key, period_start, request_id,
				 tokens_requested, tokens_covered, shortfall_tokens, recorded_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			d.ID, d.TenantID, string(d.LimitKey), d.PeriodStart, d.RequestID,
			requested, d.TokensConsumed, d.ShortfallTokens, d.RecordedAt,
		); err != nil {
			return err
		}
		seq := 0
		for _, p := range d.Packs {
			if p.Drawn <= 0 {
				continue
			}
			seq++
			if _, err := tx.Exec(ctx, `
				INSERT INTO quota_addon_drawdowns
					(addon_id, tenant_id, limit_key, tokens_consumed, period_start,
					 request_id, recorded_at, drawdown_request_id, seq)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
				p.AddonID, d.TenantID, string(d.LimitKey), p.Drawn, d.PeriodStart,
				d.RequestID, d.RecordedAt, d.ID, seq,
			); err != nil {
				return err
			}
		}
		return nil
	})
	if pgcommon.IsUniqueViolation(err) && pgcommon.ConstraintName(err) == "uniq_quota_drawdown_requests_request" {
		return domain.NewError(domain.ErrDrawdownAlreadyRecorded, "request_id already recorded")
	}
	return err
}

// drawdownRequestColumns is the column list scanned by scanDrawdownRequest.
const drawdownRequestColumns = `id, tenant_id, limit_key, period_start, request_id,
	tokens_requested, tokens_covered, shortfall_tokens, recorded_at`

func scanDrawdownRequest(row pgcommon.Row, d *domain.QuotaAddonDrawdown) error {
	var lk string
	if err := row.Scan(&d.ID, &d.TenantID, &lk, &d.PeriodStart, &d.RequestID,
		&d.TokensRequested, &d.TokensConsumed, &d.ShortfallTokens, &d.RecordedAt); err != nil {
		return err
	}
	d.LimitKey = domain.LimitKey(lk)
	return nil
}

// loadPacks fills d.Packs from the request's ledger rows.
func loadPacks(ctx context.Context, tx pgcommon.Tx, d *domain.QuotaAddonDrawdown) error {
	rows, err := tx.Query(ctx, `
		SELECT addon_id, tokens_consumed FROM quota_addon_drawdowns
		WHERE drawdown_request_id = $1 ORDER BY seq`, d.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var p domain.PackDraw
		if err := rows.Scan(&p.AddonID, &p.Drawn); err != nil {
			return err
		}
		d.Packs = append(d.Packs, p)
	}
	return rows.Err()
}

// GetByRequestID returns the drawdown request recorded under requestID, with
// its packs, or nil when there is none (ENT-INV-3 replay check).
func (r *DrawdownRepository) GetByRequestID(ctx context.Context, tenantID uuid.UUID, requestID uuid.UUID) (*domain.QuotaAddonDrawdown, error) {
	var d domain.QuotaAddonDrawdown
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		if err := scanDrawdownRequest(tx.QueryRow(ctx, `
			SELECT `+drawdownRequestColumns+`
			FROM quota_addon_drawdown_requests
			WHERE tenant_id=$1 AND request_id=$2`, tenantID, requestID), &d); err != nil {
			return err
		}
		return loadPacks(ctx, tx, &d)
	})
	if err != nil {
		if errors.Is(err, pgcommon.ErrNoRows) {
			return nil, nil
		}
		return nil, wrapConnErr(err)
	}
	return &d, nil
}

// SumCoveredInWindow returns Σ tokens_covered of the tenant's drawdown
// requests for limitKey with period_start in [from, to): the Sc of the
// ENT-D13a ceiling.
func (r *DrawdownRepository) SumCoveredInWindow(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey, from, to time.Time) (int64, error) {
	var sum int64
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(tokens_covered), 0)::bigint
			FROM quota_addon_drawdown_requests
			WHERE tenant_id=$1 AND limit_key=$2 AND period_start >= $3 AND period_start < $4`,
			tenantID, string(limitKey), from.UTC(), to.UTC()).Scan(&sum)
	})
	return sum, err
}

// ListByTenantAndKey returns the tenant's drawdown requests for limitKey,
// newest first, without their packs.
func (r *DrawdownRepository) ListByTenantAndKey(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey) ([]domain.QuotaAddonDrawdown, error) {
	var out []domain.QuotaAddonDrawdown
	err := withPool(ctx, r.pool, func(tx pgcommon.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT `+drawdownRequestColumns+`
			FROM quota_addon_drawdown_requests
			WHERE tenant_id=$1 AND limit_key=$2
			ORDER BY recorded_at DESC`, tenantID, string(limitKey))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d domain.QuotaAddonDrawdown
			if err := scanDrawdownRequest(rows, &d); err != nil {
				return err
			}
			out = append(out, d)
		}
		return rows.Err()
	})
	return out, err
}
