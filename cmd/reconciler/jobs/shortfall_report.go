package jobs

import (
	"context"
	"errors"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/metrics"
)

// DefaultShortfallReviewDays is SHORTFALL_REVIEW_DAYS when unset: a shortfall
// unresolved for longer than this is overdue (LLD §11.3).
const DefaultShortfallReviewDays = 7

// ShortfallReport reads the add-on shortfall backlog across all tenants and
// sets the gauges behind the CommercialEntitlementsAddonShortfall* alerts
// (ENT-D11, QAS-3: every shortfall gets a formal disposition, so one waiting
// too long must be visible). It changes nothing. The values are pushed to the
// Pushgateway when the run ends, like the other reconciler metrics.
func ShortfallReport(ctx context.Context, jctx *Context) (Result, error) {
	var res Result
	if jctx.Shortfalls == nil {
		return res, errors.New("shortfall-report: no shortfall repository wired")
	}
	days := jctx.ShortfallReviewDays
	if days <= 0 {
		days = DefaultShortfallReviewDays
	}
	now := time.Now().UTC()
	overdueBefore := now.AddDate(0, 0, -days)
	periodStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC) // CD-12: UTC calendar month

	res.Attempted = 1
	st, err := jctx.Shortfalls.BacklogStats(ctx, overdueBefore, periodStart)
	if err != nil {
		res.Failed = 1
		return res, err
	}
	metrics.SetShortfallBacklog(st)
	res.Succeeded = 1
	jctx.Logger.Info("shortfall-report complete",
		"open", st.Open, "under_review", st.UnderReview, "escalated_unresolved", st.EscalatedUnresolved,
		"overdue", st.Overdue, "review_days", days, "tenants_current_period", st.TenantsCurrentPeriod)
	return res, nil
}
