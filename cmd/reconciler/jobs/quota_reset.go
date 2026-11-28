package jobs

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// QuotaReset deletes stale per-period usage counters in Valkey at billing
// period rollover (ENT-D13). Uses SCAN+DEL on the pattern
// quota:usage:*:{limitKey}:{prevPeriod} to clear all tenants in one pass
// without enumerating tenant IDs from Postgres.
func QuotaReset(ctx context.Context, jctx *Context) (Result, error) {
	var res Result
	if jctx.Cache == nil {
		jctx.Logger.Warn("quota-reset: no cache wired — skipping")
		return res, nil
	}

	now := time.Now().UTC()
	period := now.Format("2006-01")
	prevPeriod := now.AddDate(0, -1, 0).Format("2006-01")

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

	refreshQuotaCeilings(ctx, jctx, &res)

	jctx.Logger.Info("quota-reset complete",
		"period", prevPeriod, "attempted", res.Attempted, "succeeded", res.Succeeded, "failed", res.Failed)
	return res, nil
}

// refreshQuotaCeilings refreshes every snapshot tenant's ENT-D13 ceiling key
// (R-1). The key has a 32-day TTL and is otherwise set only by recomputes that
// write; a tenant with no events for a month would lose it. This job runs
// monthly, inside the TTL. It uses RefreshQuotaCeiling (SET NX + EXPIRE), so a
// value read here can never overwrite a newer ceiling a concurrent recompute
// set. Tenants Core no longer knows have no snapshot (F1, ForgetTenant), so
// they are not refreshed; offboarded snapshots are skipped as well.
// Best-effort (CACHE-1): a failed write is counted and logged, never fatal.
func refreshQuotaCeilings(ctx context.Context, jctx *Context, res *Result) {
	if jctx.Snapshots == nil {
		jctx.Logger.Warn("quota-reset: no snapshot lister wired — skipping ceiling refresh")
		return
	}
	page := jctx.BatchLimit
	if page <= 0 {
		page = 500
	}
	var after uuid.UUID
	refreshed, failed := 0, 0
	for {
		snaps, err := jctx.Snapshots.ListLimitsAfter(ctx, after, page)
		if err != nil {
			jctx.Logger.Warn("quota-reset: list snapshots failed; ceiling refresh incomplete",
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
			lv, ok := sn.Limits[domain.LimitKeyLLMTokenQuotaMonthly]
			if !ok {
				res.Skipped++
				continue
			}
			res.Attempted++
			if err := jctx.Cache.RefreshQuotaCeiling(ctx, sn.TenantID, domain.LimitKeyLLMTokenQuotaMonthly, lv.Value); err != nil {
				failed++
				res.Failed++
				continue
			}
			refreshed++
			res.Succeeded++
		}
		if len(snaps) < page {
			break
		}
	}
	jctx.Logger.Info("quota-reset: ceilings refreshed", "refreshed", refreshed, "failed", failed)
}
