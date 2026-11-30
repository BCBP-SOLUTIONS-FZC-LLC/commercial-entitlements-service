package jobs

import (
	"context"
	"fmt"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// AddonExpirer expires due add-on packs with ENT-D8 deferral. Implemented by
// service.AddonService (ExpireDueAddons) and wired by cmd/reconciler.
type AddonExpirer interface {
	ExpireDueAddons(ctx context.Context) (domain.AddonExpiryResult, error)
}

// AddonExpiry expires add-on packs whose expires_at has passed (ENT-D8, LLD
// §8.8). With FEATURE_ADDON_EXPIRY_SETTLEMENT the service first has Usage &
// Metering settle each pack (UM-I2) and defers the expiry when that fails; the
// next run retries. Deferred packs (and packs no longer active) are counted as
// Skipped, not Failed: the deferral is the designed outcome of an upstream
// outage and is alerted on by CommercialEntitlementsAddonExpiryDeferred through the
// gauges set here.
func AddonExpiry(ctx context.Context, jctx *Context) (Result, error) {
	var res Result
	if jctx.AddonExpirer == nil {
		return res, fmt.Errorf("addon-expiry: no addon expirer wired")
	}
	r, err := jctx.AddonExpirer.ExpireDueAddons(ctx)
	if err != nil {
		return res, fmt.Errorf("addon-expiry: %w", err)
	}
	res.Attempted = r.Due
	res.Succeeded = r.Expired
	res.Skipped = r.Deferred + r.Skipped
	res.Failed = r.Failed + r.RecomputeFailed

	for range r.Expired {
		metrics.IncAddonExpire()
	}
	metrics.AddAddonExpiryDeferrals(r.Deferred)
	recordDeferralGauges(ctx, jctx)

	jctx.Logger.Info("addon-expiry complete",
		"due", r.Due, "expired", r.Expired, "deferred", r.Deferred, "skipped", r.Skipped,
		"failed", r.Failed, "recompute_failed", r.RecomputeFailed)
	return res, nil
}

// recordDeferralGauges sets the ENT-D8 gauges from the database, so they
// include packs deferred by earlier runs. Best-effort: a failed read leaves
// the gauges unset for this run and is logged.
func recordDeferralGauges(ctx context.Context, jctx *Context) {
	// Detached from the run's context: a run that used up its deadline on
	// Usage & Metering timeouts must still publish the gauges.
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	packs, oldest, err := jctx.Addons.DeferredExpiryStats(sctx)
	if err != nil {
		jctx.Logger.Warn("addon-expiry: deferral stats unavailable", "error", err.Error())
		return
	}
	var age time.Duration
	if oldest != nil {
		age = time.Since(*oldest)
	}
	metrics.SetAddonExpiryDeferred(packs, age)
}
