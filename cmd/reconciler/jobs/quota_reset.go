package jobs

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// QuotaReset deletes stale per-period usage counters in Valkey at billing
// period rollover (ENT-D13). Uses SCAN+DEL on the pattern
// quota:usage:*:{limitKey}:{period} to clear all tenants in one pass
// without enumerating tenant IDs from Postgres.
//
// It clears month M−2, not the month that just ended (UM-OQ-6). Usage &
// Metering takes the final sample of month M−1 at 00:00:05 UTC on the 1st and
// may re-read it for late re-closes, while this job runs at 00:00; counters
// are month-keyed, so keeping M−1 does not affect enforcement in month M.
func QuotaReset(ctx context.Context, jctx *Context) (Result, error) {
	var res Result
	if jctx.Cache == nil {
		jctx.Logger.Warn("quota-reset: no cache wired — skipping")
		return res, nil
	}

	now := time.Now().UTC()
	period := now.Format("2006-01")
	prevPeriod := clearedPeriod(now)

	jctx.Logger.Info("quota-reset: clearing stale usage counters",
		"active_period", period, "clearing_period", prevPeriod)

	periodicKeys := []domain.LimitKey{
		domain.LimitKeyLLMTokenQuotaMonthly,
		domain.LimitKeyAPIRequestBudgetMonthly,
	}

	for _, key := range periodicKeys {
		res.Attempted++
		deleted, err := jctx.Cache.DeleteUsageCounters(ctx, key, prevPeriod)
		if err != nil {
			jctx.Logger.Warn("quota-reset: delete usage counters failed",
				"limit_key", string(key), "period", prevPeriod, "error", err.Error())
			res.Failed++
			continue
		}
		jctx.Logger.Info("quota-reset: cleared usage counters",
			"limit_key", string(key), "period", prevPeriod, "deleted_keys", deleted)
		res.Succeeded++
	}

	rewriteQuotaCeilings(ctx, jctx, &res, now)

	jctx.Logger.Info("quota-reset complete",
		"period", prevPeriod, "attempted", res.Attempted, "succeeded", res.Succeeded, "failed", res.Failed)
	return res, nil
}

// clearedPeriod returns the period ("YYYY-MM") whose usage counters
// quota-reset deletes when it runs at now: month M−2 (UM-OQ-6). It counts from
// the first of the month so day-of-month normalisation cannot skip a month.
func clearedPeriod(now time.Time) string {
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	return first.AddDate(0, -2, 0).Format("2006-01")
}

// rewriteQuotaCeilings rewrites (SET) every snapshot tenant's ENT-D13 token
// ceiling from its latest committed snapshot at the month rollover (ENT-D13b).
// The new month's add-back Sc starts empty, so the ceiling drops last month's
// drawdowns and becomes V; the close drawdown's recompute then lowers V. Sc is
// still computed (not assumed 0) so a late or manual run mid-month publishes
// the right value. Because it is a SET, this also renews the 32-day TTL of
// stable tenants (R-1) and repairs a stale value left by a failed write
// (ENT-D13d). Tenants Core no longer knows have no snapshot (F1, ForgetTenant)
// and offboarded snapshots are skipped. A recompute committing between this
// job's read and its write can be overwritten by the older snapshot value;
// the next recompute corrects it and Usage & Metering's read-back reports the
// window. A failed write is counted and logged, never fatal.
func rewriteQuotaCeilings(ctx context.Context, jctx *Context, res *Result, now time.Time) {
	if jctx.Snapshots == nil {
		jctx.Logger.Warn("quota-reset: no snapshot lister wired — skipping ceiling rewrite")
		return
	}
	page := jctx.BatchLimit
	if page <= 0 {
		page = 500
	}
	var after uuid.UUID
	written, failed := 0, 0
	for {
		snaps, err := jctx.Snapshots.ListLimitsAfter(ctx, after, page)
		if err != nil {
			jctx.Logger.Warn("quota-reset: list snapshots failed; ceiling rewrite incomplete",
				"after", after.String(), "error", err.Error())
			res.Failed++
			return
		}
		for i := range snaps {
			sn := &snaps[i]
			after = sn.TenantID
			if sn.State == domain.EntitlementStateOffboarded {
				res.Skipped++
				continue
			}
			val, ok, err := tokenCeiling(ctx, jctx.Ceiling, sn.TenantID, sn.Limits, now)
			if !ok {
				res.Skipped++
				continue
			}
			res.Attempted++
			if err != nil {
				jctx.Logger.Warn("quota-reset: cannot compute ceiling; not written",
					"tenant_id", sn.TenantID.String(), "error", err.Error())
				failed++
				res.Failed++
				continue
			}
			if err := jctx.Cache.SetQuotaCeiling(ctx, sn.TenantID, domain.LimitKeyLLMTokenQuotaMonthly, val); err != nil {
				jctx.Logger.Warn("quota-reset: ceiling write failed",
					"tenant_id", sn.TenantID.String(), "error", err.Error())
				failed++
				res.Failed++
				continue
			}
			written++
			res.Succeeded++
		}
		if len(snaps) < page {
			break
		}
	}
	jctx.Logger.Info("quota-reset: ceilings rewritten", "written", written, "failed", failed)
}

// tokenCeiling uses c when wired; without it the ceiling is V alone, as a
// zero service.CeilingSources would compute.
func tokenCeiling(ctx context.Context, c CeilingComputer, tenantID uuid.UUID, limits map[domain.LimitKey]domain.LimitValue, now time.Time) (*int64, bool, error) {
	if c != nil {
		return c.TokenCeiling(ctx, tenantID, limits, now)
	}
	lv, ok := limits[domain.LimitKeyLLMTokenQuotaMonthly]
	if !ok {
		return nil, false, nil
	}
	if lv.IsUnlimited() {
		return nil, true, nil
	}
	return domain.TokenCeiling(lv, 0), true, nil
}
