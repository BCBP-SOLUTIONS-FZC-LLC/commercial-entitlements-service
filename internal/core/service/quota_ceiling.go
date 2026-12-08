package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// ENT-D13 token ceiling (UM-OQ-1). This service is the only writer of
// quota:tenant:{id}:llm_token_quota_monthly (ENT-INV-8). The Rate Limit
// Service enforces against it and refuses a tenant whose key is missing
// (fail-closed, ENT-RISK-1), so the value must be right and present:
//
//   - ENT-D13a: value = V + Sc (domain.TokenCeiling).
//   - ENT-D13b: SET after every committed recompute that writes, and by the
//     monthly quota-reset job (Sc = 0 for the new month).
//   - ENT-D13c: unlimited is the sentinel "unlimited", never a deleted key.
//   - ENT-D13d: writes are retried and counted by the cache adapter; a write
//     that still fails is logged here at error level and retried next time.
//   - ENT-D13e: a conversion counter reset restarts the add-back window.

// CeilingSources reads what the ceiling adds back on top of V. Both fields
// are optional: a nil Drawdowns means Sc = 0, a nil Resets means no
// conversion reset is ever recorded.
type CeilingSources struct {
	Drawdowns port.DrawdownRepository
	Resets    port.CounterResetRepository
}

// ComputeTokenCeiling returns the ENT-D13a ceiling for a tenant at time now
// from its effective limits. ok is false when the limits carry no token key
// (nothing to publish). A nil value with ok = true means unlimited.
func ComputeTokenCeiling(ctx context.Context, src CeilingSources, tenantID uuid.UUID, limits map[domain.LimitKey]domain.LimitValue, now time.Time) (value *int64, ok bool, err error) {
	lv, ok := limits[domain.LimitKeyLLMTokenQuotaMonthly]
	if !ok {
		return nil, false, nil
	}
	if lv.IsUnlimited() {
		return nil, true, nil
	}
	covered, err := src.coveredThisSegment(ctx, tenantID, now)
	if err != nil {
		return nil, true, err
	}
	return domain.TokenCeiling(lv, covered), true, nil
}

// coveredThisSegment returns Sc: the covered drawdown tokens whose
// period_start is in the current counter segment (domain.CeilingSegment).
func (src CeilingSources) coveredThisSegment(ctx context.Context, tenantID uuid.UUID, now time.Time) (int64, error) {
	if src.Drawdowns == nil {
		return 0, nil
	}
	var resetAt *time.Time
	if src.Resets != nil {
		r, err := src.Resets.GetForMonth(ctx, tenantID, domain.LimitKeyLLMTokenQuotaMonthly, domain.MonthStart(now))
		if err != nil {
			return 0, fmt.Errorf("get counter reset: %w", err)
		}
		resetAt = r
	}
	from, to := domain.CeilingSegment(now, resetAt)
	sum, err := src.Drawdowns.SumCoveredInWindow(ctx, tenantID, domain.LimitKeyLLMTokenQuotaMonthly, from, to)
	if err != nil {
		return 0, fmt.Errorf("sum covered drawdowns: %w", err)
	}
	return sum, nil
}

// TokenCeiling is ComputeTokenCeiling with these sources. It lets callers
// outside core/service (the reconciler's quota-reset job) depend on a small
// interface rather than on this package.
func (src CeilingSources) TokenCeiling(ctx context.Context, tenantID uuid.UUID, limits map[domain.LimitKey]domain.LimitValue, now time.Time) (*int64, bool, error) {
	return ComputeTokenCeiling(ctx, src, tenantID, limits, now)
}

// WithCeilingSources wires what the ENT-D13a ceiling adds back (Sc). Without
// it the ceiling is V alone (the pre-UM-OQ-1 behaviour).
func (s *EffectiveSetService) WithCeilingSources(src CeilingSources) *EffectiveSetService {
	s.ceiling = src
	return s
}

// WithClock overrides the clock that picks the ceiling's month (tests).
func (s *EffectiveSetService) WithClock(now func() time.Time) *EffectiveSetService {
	s.now = now
	return s
}

func (s *EffectiveSetService) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now().UTC()
}

// writeQuotaCeiling SETs the ENT-D13 ceiling (ENT-D13b) after a recompute
// committed a new snapshot, and on an ENT-I1b internal recompute that changed
// nothing (LLD rev 1.62 (16): repairs a ceiling left stale by a failed write). If Sc
// cannot be read the write is skipped rather
// than publishing V alone, which would under-serve a tenant with a mid-period
// settlement; the next recompute or quota-reset run writes it.
func (s *EffectiveSetService) writeQuotaCeiling(ctx context.Context, tenantID uuid.UUID, limits map[domain.LimitKey]domain.LimitValue) {
	if s.cache == nil {
		return
	}
	val, ok, err := ComputeTokenCeiling(ctx, s.ceiling, tenantID, limits, s.clock())
	if err != nil {
		s.logger().Error("ENT-D13: cannot compute quota ceiling; not written",
			map[string]interface{}{"tenant_id": tenantID, "error": err.Error()})
		return
	}
	if !ok {
		return
	}
	if err := s.cache.SetQuotaCeiling(ctx, tenantID, domain.LimitKeyLLMTokenQuotaMonthly, val); err != nil {
		s.logger().Error("ENT-D13: failed to write quota ceiling",
			map[string]interface{}{"tenant_id": tenantID, "error": err.Error()})
	}
}

// refreshQuotaCeiling extends (or restores) the ceiling key without
// overwriting a newer value (R-1). The value used to restore a missing key is
// the full ENT-D13a ceiling, unlimited included (ENT-D13c).
func (s *EffectiveSetService) refreshQuotaCeiling(ctx context.Context, tenantID uuid.UUID, limits map[domain.LimitKey]domain.LimitValue) {
	if s.cache == nil {
		return
	}
	val, ok, err := ComputeTokenCeiling(ctx, s.ceiling, tenantID, limits, s.clock())
	if err != nil {
		s.logger().Warn("R-1: cannot compute quota ceiling; not refreshed",
			map[string]interface{}{"tenant_id": tenantID, "error": err.Error()})
		return
	}
	if !ok {
		return
	}
	if err := s.cache.RefreshQuotaCeiling(ctx, tenantID, domain.LimitKeyLLMTokenQuotaMonthly, val); err != nil {
		s.logger().Error("R-1: failed to refresh quota ceiling",
			map[string]interface{}{"tenant_id": tenantID, "error": err.Error()})
	}
}

// ResetConversionCounter performs the conversion counter reset (ENT-D13e). It
// runs only when Product has decided that conversion resets the counters
// (E-7 / P-6; the server wires it under FEATURE_CONVERSION_RESET). It records
// the reset, so the ceiling stops adding back the trial part's drawdowns,
// deletes the tenant's token counter for the month of resetAt, and rewrites
// the ceiling (SET) from the latest snapshot with the new Sc.
//
// The reset row is written in the caller's transaction (the inbox tx), while
// the Valkey writes happen at once, before that commit: if the transaction
// rolls back the event is redelivered and the reset is repeated (ENT-RISK-3).
// A reset for an earlier month than now is recorded but leaves the counter and
// ceiling alone: that month's counter has already rolled over.
func (s *EffectiveSetService) ResetConversionCounter(ctx context.Context, tenantID uuid.UUID, resetAt time.Time) error {
	ctx = port.WithTenantID(ctx, tenantID) // RLS-1: bind the tenant for every tx below
	if s.ceiling.Resets == nil {
		return fmt.Errorf("conversion counter reset: no counter-reset repository wired")
	}
	resetAt = resetAt.UTC()
	if err := s.ceiling.Resets.Record(ctx, tenantID, domain.LimitKeyLLMTokenQuotaMonthly, resetAt); err != nil {
		return fmt.Errorf("conversion counter reset: record: %w", err)
	}
	now := s.clock()
	if !domain.MonthStart(resetAt).Equal(domain.MonthStart(now)) {
		s.logger().Warn("ENT-D13e: conversion reset is for an earlier month; counter and ceiling left as they are",
			map[string]interface{}{"tenant_id": tenantID, "reset_at": resetAt})
		return nil
	}
	if s.cache == nil {
		return nil
	}
	// Read the snapshot before touching Valkey, so a read error fails the
	// event before the counter is deleted and a retry never deletes it twice.
	snap, err := s.snapshots.GetLatest(ctx, tenantID)
	switch {
	case errors.Is(err, domain.ErrSnapshotNotFound):
		// No snapshot yet: the recompute that follows conversion writes the
		// ceiling with the new segment.
		snap = nil
	case err != nil:
		return fmt.Errorf("conversion counter reset: get snapshot: %w", err)
	}
	if err := s.cache.DeleteUsageCounter(ctx, tenantID, domain.LimitKeyLLMTokenQuotaMonthly, domain.UsagePeriod(now)); err != nil {
		return fmt.Errorf("conversion counter reset: delete counter: %w", err)
	}
	if snap != nil {
		s.writeQuotaCeiling(ctx, tenantID, snap.Limits)
	}
	return nil
}
