package domain

import (
	"math"
	"time"
)

// QuotaCeilingUnlimited is the value written to the ENT-D13 ceiling key for a
// tenant whose token quota is unlimited (ENT-D13c). A missing key is a fault
// that the Rate Limit Service refuses (fail-closed, ENT-RISK-1), so an
// unlimited tenant must never be represented by the absence of the key.
const QuotaCeilingUnlimited = "unlimited"

// TokenCeiling returns the value Entitlements publishes as the Gateway token
// ceiling (ENT-D13a): the effective llm_token_quota_monthly V plus the add-on
// tokens covered by drawdowns in the current counter segment (Sc). nil means
// unlimited.
//
// The add-back is needed because a drawdown lowers the add-on balance, and
// therefore V, while the Rate Limit Service's counter still holds the drawn
// tokens. Without it a mid-period settlement would drop the ceiling below the
// tenant's entitlement for the rest of the month. Only covered tokens count:
// a shortfall (ENT-D9) was never paid for and gives no headroom.
func TokenCeiling(v LimitValue, coveredThisSegment int64) *int64 {
	if v.IsUnlimited() {
		return nil
	}
	c := *v.Value
	if coveredThisSegment > 0 {
		if c > math.MaxInt64-coveredThisSegment { // int64 overflow: saturate, never wrap negative
			c = math.MaxInt64
		} else {
			c += coveredThisSegment
		}
	}
	return &c
}

// MonthStart returns 00:00 UTC on the first day of t's UTC calendar month,
// the quota period start (CD-12).
func MonthStart(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// CeilingSegment returns the [from, to) window of drawdown period_start values
// whose covered tokens are added back to the ceiling at time now (ENT-D13a).
// It is the UTC calendar month, starting instead at the conversion counter
// reset when one happened this month (ENT-D13e): drawdowns of the trial part
// before the reset are no longer in the counter, so they must not be added
// back. resetAt is the reset recorded for this month, or nil.
func CeilingSegment(now time.Time, resetAt *time.Time) (from, to time.Time) {
	from = MonthStart(now)
	to = from.AddDate(0, 1, 0)
	if resetAt != nil {
		r := resetAt.UTC()
		if !r.Before(from) && r.Before(to) {
			from = r
		}
	}
	return from, to
}

// UsagePeriod returns the YYYY-MM period label of the ENT-D13 usage counter
// key for t.
func UsagePeriod(t time.Time) string {
	return t.UTC().Format("2006-01")
}
