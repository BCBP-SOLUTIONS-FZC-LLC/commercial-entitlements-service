package jobs

import (
	"context"
	"fmt"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// OverrideExpirer expires due subscription overrides. Implemented by
// service.OverrideService (ExpireDueOverrides) and wired by cmd/reconciler.
type OverrideExpirer interface {
	ExpireDueOverrides(ctx context.Context) (domain.OverrideExpiryResult, error)
}

// OverrideExpiry removes entitlement overrides whose expires_at has passed,
// records history and the AL-5 config.entitlement_override.expired entry, and
// recomputes each affected tenant (OverrideService.ExpireDueOverrides).
func OverrideExpiry(ctx context.Context, jctx *Context) (Result, error) {
	var res Result
	if jctx.OverrideExpirer == nil {
		return res, fmt.Errorf("override-expiry: no override expirer wired")
	}
	r, err := jctx.OverrideExpirer.ExpireDueOverrides(ctx)
	if err != nil {
		return res, fmt.Errorf("override-expiry: %w", err)
	}
	res.Attempted = r.Due
	res.Succeeded = r.Expired
	res.Failed = r.Failed + r.RecomputeFailed
	for range r.Expired {
		metrics.IncOverrideExpire()
	}
	jctx.Logger.Info("override-expiry complete",
		"due", r.Due, "expired", r.Expired, "failed", r.Failed, "recompute_failed", r.RecomputeFailed)
	return res, nil
}
