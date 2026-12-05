package metrics

import (
	"context"
	"errors"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// outcome constants for the recompute counter / histogram.
const (
	OutcomeComputed = "computed"
	OutcomeNoop     = "noop"
	OutcomeError    = "error"
)

// IncRecompute increments the recompute counter.
// outcome must be one of OutcomeComputed, OutcomeNoop, OutcomeError.
func IncRecompute(cause domain.EffectiveSetCause, outcome string) {
	if RecomputeTotal != nil {
		RecomputeTotal.WithLabelValues(string(cause), outcome).Inc()
	}
}

// ObserveRecomputeDuration records the duration of one Recompute call.
func ObserveRecomputeDuration(cause domain.EffectiveSetCause, outcome string, d time.Duration) {
	if RecomputeDuration != nil {
		RecomputeDuration.WithLabelValues(string(cause), outcome).Observe(d.Seconds())
	}
}

// IncOverrideSet increments the override-set counter for a limit key.
func IncOverrideSet(key domain.LimitKey) {
	if OverrideSetTotal != nil {
		OverrideSetTotal.WithLabelValues(string(key)).Inc()
	}
}

// IncOverrideRemove increments the override-remove counter for a limit key.
func IncOverrideRemove(key domain.LimitKey) {
	if OverrideRemoveTotal != nil {
		OverrideRemoveTotal.WithLabelValues(string(key)).Inc()
	}
}

// IncOverrideExpire increments the override-expire counter (reconciler sweep).
func IncOverrideExpire() {
	if OverrideExpireTotal != nil {
		OverrideExpireTotal.Inc()
	}
}

// IncAddonGrant increments the addon-grant counter for a limit key.
func IncAddonGrant(key domain.LimitKey) {
	if AddonGrantTotal != nil {
		AddonGrantTotal.WithLabelValues(string(key)).Inc()
	}
}

// IncAddonRemove increments the addon-remove counter.
// Called when an operator explicitly removes an addon pack (ENT-O5 DELETE).
// No limit_key label: the handler receives only addonId; resolving the
// limit_key would require an extra DB round-trip.
func IncAddonRemove() {
	if AddonRemoveTotal != nil {
		AddonRemoveTotal.Inc()
	}
}

// IncTrialAssignment increments the trial-assignment counter for a profile.
// Called when an operator assigns or updates a trial profile (ENT-O3).
func IncTrialAssignment(profile string) {
	if TrialAssignmentTotal != nil {
		TrialAssignmentTotal.WithLabelValues(profile).Inc()
	}
}

// IncAddonExpire increments the addon-expire counter (reconciler sweep).
func IncAddonExpire() {
	if AddonExpireTotal != nil {
		AddonExpireTotal.Inc()
	}
}

// AddAddonExpiryDeferrals adds n deferred pack expiries (ENT-D8).
func AddAddonExpiryDeferrals(n int) {
	if AddonExpiryDeferralsTotal != nil && n > 0 {
		AddonExpiryDeferralsTotal.Add(float64(n))
	}
}

// SetAddonExpiryDeferred sets the ENT-D8 deferral gauges: packs currently
// deferred and the age of the oldest deferral.
func SetAddonExpiryDeferred(packs int, maxAge time.Duration) {
	if AddonExpiryDeferredPacks != nil {
		AddonExpiryDeferredPacks.Set(float64(packs))
	}
	if AddonExpiryDeferredMaxAgeSecs != nil {
		AddonExpiryDeferredMaxAgeSecs.Set(maxAge.Seconds())
	}
}

// IncDrawdown increments the drawdown counter for a limit key.
// hadShortfall indicates whether a quota shortfall occurred.
func IncDrawdown(key domain.LimitKey, hadShortfall bool) {
	if DrawdownTotal != nil {
		sf := "no"
		if hadShortfall {
			sf = "yes"
		}
		DrawdownTotal.WithLabelValues(string(key), sf).Inc()
	}
}

// IncShortfallRaised increments the shortfall-raised counter: status is
// auto_accepted for a shortfall resolved at ENT-I3, open otherwise.
func IncShortfallRaised(key domain.LimitKey, autoAccepted bool) {
	if ShortfallRaisedTotal != nil {
		status := "open"
		if autoAccepted {
			status = "auto_accepted"
		}
		ShortfallRaisedTotal.WithLabelValues(string(key), status).Inc()
	}
}

// IncShortfallResolve counts an operator's ENT-O7 change: disposition is the
// resolution, or under_review.
func IncShortfallResolve(sf *domain.QuotaAddonShortfall) {
	if ShortfallResolveTotal == nil || sf == nil {
		return
	}
	disposition := string(domain.ShortfallStatusUnderReview)
	if sf.Resolution != nil {
		disposition = string(*sf.Resolution)
	}
	ShortfallResolveTotal.WithLabelValues(disposition).Inc()
}

// IncCacheHit increments the cache-hit counter for a named resource kind.
// kind should be one of "effective_set", "plan".
func IncCacheHit(kind string) {
	if CacheHitTotal != nil {
		CacheHitTotal.WithLabelValues(kind).Inc()
	}
}

// IncCacheMiss increments the cache-miss counter for a named resource kind.
func IncCacheMiss(kind string) {
	if CacheMissTotal != nil {
		CacheMissTotal.WithLabelValues(kind).Inc()
	}
}

// IncUnknownEventAcknowledged increments the unknown-event-acknowledged counter.
// consumer is the stable queue-name string; eventType is sanitized via sanitizeEventType.
func IncUnknownEventAcknowledged(consumer, eventType string) {
	if UnknownEventAcknowledged != nil {
		UnknownEventAcknowledged.WithLabelValues(consumer, eventType).Inc()
	}
}

// IncConsumedEventRejected increments the consumed-event-rejected counter.
// consumer is the stable queue-name string; eventType is the raw event type from
// the SQS envelope; reason is "schema_violation" for ValidatingCodec failures.
func IncConsumedEventRejected(consumer, eventType, reason string) {
	if ConsumedEventRejectedTotal != nil {
		ConsumedEventRejectedTotal.WithLabelValues(consumer, eventType, reason).Inc()
	}
}

// IncBillingRefConflict increments the billing-ref-conflict counter (B-8,
// F-3): a Billing add-on event whose billing_ref is already held by another
// tenant. eventType and reason are bounded (TenantQuotaAddOnChanged;
// purchase | refund_ref_other_tenant | refund_ref_other_purchase).
func IncBillingRefConflict(eventType, reason string) {
	if BillingRefConflictTotal != nil {
		BillingRefConflictTotal.WithLabelValues(eventType, reason).Inc()
	}
}

// IncQuotaCeilingWrite counts one ENT-D13 token ceiling write (ENT-D13d).
// op is set | refresh | delete; outcome is ok | retried | failed.
func IncQuotaCeilingWrite(kind, outcome string) {
	if QuotaCeilingWritesTotal != nil {
		QuotaCeilingWritesTotal.WithLabelValues(kind, outcome).Inc()
	}
}

// IncRLSViolation increments the RLS-violations counter.
// violationType should be "cross_tenant_access" for the standard alert.
func IncRLSViolation(violationType string) {
	if RLSViolationsTotal != nil {
		RLSViolationsTotal.WithLabelValues(violationType).Inc()
	}
}

// Dependency outcomes (global registry vocabulary for outcome; "error" is
// OutcomeError, shared with the recompute outcomes).
const (
	OutcomeSuccess = "success"
	OutcomeFailure = "failure"
)

// DependencyOutcome classifies one outbound HTTP call: a transport error or a
// 5xx is "error" (the dependency failed), a 4xx is "failure" (it answered and
// refused, e.g. tenant not found or caller not admitted), anything else is
// "success".
func DependencyOutcome(status int, err error) string {
	switch {
	case err != nil, status >= 500:
		return OutcomeError
	case status >= 400:
		return OutcomeFailure
	default:
		return OutcomeSuccess
	}
}

// ObserveDependency records one outbound HTTP call that started at start.
// dependency and operation come from the bounded vocabulary in registry.go;
// status is 0 when no response was received (err set).
//
// A call cancelled by our own side (context.Canceled: caller gone, shutdown)
// says nothing about the dependency and is not recorded.
func ObserveDependency(dependency, operation string, start time.Time, status int, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	if DependencyRequestSeconds != nil {
		DependencyRequestSeconds.WithLabelValues(dependency, operation, DependencyOutcome(status, err)).
			Observe(time.Since(start).Seconds())
	}
}

// SetShortfallBacklog sets the ENT-D11 shortfall backlog gauges from one
// database read (shortfall-report job).
func SetShortfallBacklog(st domain.ShortfallStats) {
	if ShortfallsUnresolved != nil {
		ShortfallsUnresolved.WithLabelValues(string(domain.ShortfallStatusOpen)).Set(float64(st.Open))
		ShortfallsUnresolved.WithLabelValues(string(domain.ShortfallStatusUnderReview)).Set(float64(st.UnderReview))
	}
	if ShortfallsEscalatedUnresolved != nil {
		ShortfallsEscalatedUnresolved.Set(float64(st.EscalatedUnresolved))
	}
	if ShortfallsOverdue != nil {
		ShortfallsOverdue.Set(float64(st.Overdue))
	}
	if ShortfallTenantsCurrentPeriod != nil {
		ShortfallTenantsCurrentPeriod.Set(float64(st.TenantsCurrentPeriod))
	}
}
