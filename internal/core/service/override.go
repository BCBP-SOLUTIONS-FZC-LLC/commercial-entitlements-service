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

// OverrideService manages operator-level manual entitlement overrides.
type OverrideService struct {
	overrides port.OverrideRepository
	effectSvc *EffectiveSetService
	txRunner  port.TxRunner
	log       port.Logger
}

// Ensure OverrideService implements port.OverrideService at compile time.
var _ port.OverrideService = (*OverrideService)(nil)

// NewOverrideService wires up the OverrideService.
func NewOverrideService(
	overrides port.OverrideRepository,
	effectSvc *EffectiveSetService,
	txRunner port.TxRunner,
) *OverrideService {
	return &OverrideService{
		overrides: overrides,
		effectSvc: effectSvc,
		txRunner:  txRunner,
	}
}

// WithLogger attaches a logger.
func (s *OverrideService) WithLogger(l port.Logger) *OverrideService {
	s.log = l
	return s
}

func (s *OverrideService) logger() port.Logger {
	if s.log != nil {
		return s.log
	}
	return port.NopLogger{}
}

// SetOverride creates or replaces an operator override for a tenant+key.
// Triggers a recomputation after the write.
func (s *OverrideService) SetOverride(ctx context.Context, req port.SetOverrideRequest) (*domain.Override, error) {
	ctx = port.WithTenantID(ctx, req.TenantID) // RLS-1: bind the tenant for every tx below
	if err := validateLimitKey(req.LimitKey); err != nil {
		return nil, err
	}
	if req.Reason == "" {
		return nil, domain.NewError(domain.ErrReasonRequired, "reason is required when setting an override")
	}
	if err := validateRPSNotUnlimited(req.LimitKey, req.Value); err != nil {
		return nil, err
	}
	// LLD §5.4 ENT-O1 / §17: a numeric value must be > 0 (null = unlimited is allowed).
	if req.Value != nil && *req.Value <= 0 {
		return nil, domain.NewError(domain.ErrInvalidValue, "value must be greater than 0")
	}
	if req.Value != nil && *req.Value > domain.MaxOverrideValue {
		return nil, domain.NewError(domain.ErrInvalidValue, fmt.Sprintf("value must be at most %d", domain.MaxOverrideValue))
	}
	if req.ExpiresAt != nil && req.ExpiresAt.Before(time.Now().UTC()) {
		return nil, domain.NewError(domain.ErrExpiresAtInPast, "expires_at must be in the future")
	}

	// Fetch existing to record history delta.
	existing, _ := s.overrides.Get(ctx, req.TenantID, req.LimitKey)

	now := time.Now().UTC()
	ov := &domain.Override{
		TenantID:  req.TenantID,
		LimitKey:  req.LimitKey,
		Value:     req.Value,
		Reason:    req.Reason,
		SetBy:     req.SetBy,
		ExpiresAt: req.ExpiresAt,
		UpdatedAt: now,
	}
	if existing == nil {
		ov.CreatedAt = now
		ov.RecordVersion = 1
	} else {
		ov.CreatedAt = existing.CreatedAt
		ov.RecordVersion = existing.RecordVersion + 1
	}

	var oldVal *int64
	if existing != nil {
		oldVal = existing.Value
	}
	hist := &domain.OverrideHistory{
		TenantID:  req.TenantID,
		LimitKey:  req.LimitKey,
		OldValue:  oldVal,
		NewValue:  req.Value,
		Action:    domain.ActionSet,
		Reason:    req.Reason,
		ActorID:   req.SetBy,
		CreatedAt: now,
	}

	txErr := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.overrides.Upsert(txCtx, ov); err != nil {
			return fmt.Errorf("upsert override: %w", err)
		}
		if err := s.overrides.InsertHistory(txCtx, hist); err != nil {
			return err
		}
		recordAudit(txCtx, s.log, overrideAudit{
			tenantID: req.TenantID, limitKey: req.LimitKey, scope: overrideScopeSubscription,
			action: domain.ActionSet, actor: port.OperatorActor(req.SetBy),
			value: req.Value, previous: oldVal, hadPrev: existing != nil,
			expiresAt: req.ExpiresAt, reason: req.Reason, at: now,
			version: fmt.Sprint(ov.RecordVersion),
		}.entry())
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}

	// Trigger recompute (advisory; non-fatal if it fails).
	if _, err := s.effectSvc.Recompute(ctx, req.TenantID, domain.CauseOverrideChange); err != nil {
		s.logger().Warn("override set: recompute failed",
			map[string]interface{}{"tenant_id": req.TenantID, "error": err.Error()})
	}

	return ov, nil
}

// validateRPSNotUnlimited enforces LLD §5.4 ENT-O1/ENT-O4 and §17: api_rate_limit_rps
// cannot be unlimited (value null). Every other limit key accepts null.
func validateRPSNotUnlimited(key domain.LimitKey, value *int64) error {
	if key == domain.LimitKeyAPIRateLimitRPS && value == nil {
		return domain.NewError(domain.ErrRPSCannotBeUnlimited, "api_rate_limit_rps cannot be unlimited (value null)")
	}
	return nil
}

// RemoveOverride deletes an existing override and triggers a recomputation.
func (s *OverrideService) RemoveOverride(ctx context.Context, req port.RemoveOverrideRequest) error {
	ctx = port.WithTenantID(ctx, req.TenantID) // RLS-1: bind the tenant for every tx below
	if err := validateLimitKey(req.LimitKey); err != nil {
		return err
	}
	existing, err := s.overrides.Get(ctx, req.TenantID, req.LimitKey)
	if err != nil {
		if errors.Is(err, domain.ErrOverrideNotFound) {
			return domain.NewError(domain.ErrOverrideNotFound, "override not found")
		}
		return fmt.Errorf("get override: %w", err)
	}

	now := time.Now().UTC()
	hist := &domain.OverrideHistory{
		TenantID:  req.TenantID,
		LimitKey:  req.LimitKey,
		OldValue:  existing.Value,
		NewValue:  nil,
		Action:    domain.ActionRemoved,
		Reason:    req.Reason,
		ActorID:   req.RemovedBy,
		CreatedAt: now,
	}

	txErr := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.overrides.Delete(txCtx, req.TenantID, req.LimitKey); err != nil {
			if errors.Is(err, domain.ErrOverrideNotFound) { // a concurrent removal won (EOH-2)
				return domain.NewError(domain.ErrOverrideNotFound, "override not found")
			}
			return fmt.Errorf("delete override: %w", err)
		}
		if err := s.overrides.InsertHistory(txCtx, hist); err != nil {
			return err
		}
		recordAudit(txCtx, s.log, overrideAudit{
			tenantID: req.TenantID, limitKey: req.LimitKey, scope: overrideScopeSubscription,
			action: domain.ActionRemoved, actor: port.OperatorActor(req.RemovedBy),
			previous: existing.Value, hadPrev: true, reason: req.Reason, at: now,
			version: fmt.Sprint(existing.RecordVersion),
		}.entry())
		return nil
	})
	if txErr != nil {
		return txErr
	}

	// Recompute (advisory).
	if _, err := s.effectSvc.Recompute(ctx, req.TenantID, domain.CauseOverrideChange); err != nil {
		s.logger().Warn("override remove: recompute failed",
			map[string]interface{}{"tenant_id": req.TenantID, "error": err.Error()})
	}
	return nil
}

// purgeReason is the history and audit reason of an override deleted by a
// tenant purge.
const purgeReason = "tenant purged"

// PurgeOverridesForTenant deletes every subscription override of a purged
// tenant (LLD §15.2 step 1) in the caller's transaction: the inbox
// transaction of the TenantMembershipsPurged consumer, so a failure
// redelivers the event. Each deletion appends a "removed" history row
// (entitlement_override_history is retained, B-2) and writes
// config.entitlement_override.removed with the Commercial system actor. No
// recompute: the purge handler recomputes once afterwards.
func (s *OverrideService) PurgeOverridesForTenant(ctx context.Context, tenantID uuid.UUID) (int, error) {
	ctx = port.WithTenantID(ctx, tenantID) // RLS-1: bind the tenant for every tx below
	n := 0
	err := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		// Only the rows this statement deleted get history and audit: when both
		// queues deliver the purge at once, the loser's DELETE waits on the
		// winner's locks and returns nothing, so no duplicate is written.
		list, err := s.overrides.DeleteAllForTenant(txCtx, tenantID)
		if err != nil {
			return fmt.Errorf("delete overrides: %w", err)
		}
		now := time.Now().UTC()
		for i := range list {
			ov := &list[i]
			if err := s.overrides.InsertHistory(txCtx, &domain.OverrideHistory{
				TenantID:  tenantID,
				LimitKey:  ov.LimitKey,
				OldValue:  ov.Value,
				Action:    domain.ActionRemoved,
				Reason:    purgeReason,
				ActorID:   ov.SetBy,
				CreatedAt: now,
			}); err != nil {
				return err
			}
			recordAudit(txCtx, s.log, overrideAudit{
				tenantID: tenantID, limitKey: ov.LimitKey, scope: overrideScopeSubscription,
				action: domain.ActionRemoved, actor: port.CommercialSystemActor,
				previous: ov.Value, hadPrev: true, reason: purgeReason, at: now,
				version: purgeVersion(ov),
			}.entry())
		}
		n = len(list)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// purgeVersion keys a purge's audit entry on the deleted row's version and
// last change time. record_version restarts at 1 when an override is set again
// after a removal, so the version alone could repeat an earlier removal's key
// and Audit Log would drop the purge entry as a duplicate.
func purgeVersion(ov *domain.Override) string {
	return fmt.Sprintf("purge:%d:%s", ov.RecordVersion, ov.UpdatedAt.UTC().Format(time.RFC3339Nano))
}

// GetOverride returns a single override for a tenant+key.
func (s *OverrideService) GetOverride(ctx context.Context, tenantID uuid.UUID, key domain.LimitKey) (*domain.Override, error) {
	ctx = port.WithTenantID(ctx, tenantID) // RLS-1: bind the tenant for every tx below
	ov, err := s.overrides.Get(ctx, tenantID, key)
	if err != nil {
		if errors.Is(err, domain.ErrOverrideNotFound) {
			return nil, domain.NewError(domain.ErrOverrideNotFound, "override not found")
		}
		return nil, fmt.Errorf("get override: %w", err)
	}
	return ov, nil
}

// ListOverrides returns all overrides for a tenant.
func (s *OverrideService) ListOverrides(ctx context.Context, tenantID uuid.UUID) ([]domain.Override, error) {
	ctx = port.WithTenantID(ctx, tenantID) // RLS-1: bind the tenant for every tx below
	return s.overrides.ListByTenant(ctx, tenantID)
}

// ListOverrideHistory returns the full audit trail for a tenant+key.
func (s *OverrideService) ListOverrideHistory(ctx context.Context, tenantID uuid.UUID, key domain.LimitKey) ([]domain.OverrideHistory, error) {
	ctx = port.WithTenantID(ctx, tenantID) // RLS-1: bind the tenant for every tx below
	return s.overrides.ListHistory(ctx, tenantID, key)
}

// ExpireOverrides sweeps all overrides whose ExpiresAt has passed and returns
// how many were expired. See ExpireDueOverrides.
func (s *OverrideService) ExpireOverrides(ctx context.Context) (int, error) {
	res, err := s.ExpireDueOverrides(ctx)
	return res.Expired, err
}

// ExpireDueOverrides removes every subscription override whose expires_at has
// passed: in one transaction per override it deletes it, appends the history
// row and writes config.entitlement_override.expired (Commercial system
// actor, scope "subscription"); then it recomputes the tenant. Used by the
// reconciler's override-expiry job and the Temporal expiry workflow.
func (s *OverrideService) ExpireDueOverrides(ctx context.Context) (domain.OverrideExpiryResult, error) {
	var res domain.OverrideExpiryResult
	now := time.Now().UTC()
	expired, err := s.overrides.ListExpired(ctx, now)
	if err != nil {
		return res, fmt.Errorf("list expired overrides: %w", err)
	}
	res.Due = len(expired)
	for i := range expired {
		ov := &expired[i]
		hist := &domain.OverrideHistory{
			TenantID:  ov.TenantID,
			LimitKey:  ov.LimitKey,
			OldValue:  ov.Value,
			NewValue:  nil,
			Action:    domain.ActionExpired,
			Reason:    "override expired",
			ActorID:   ov.SetBy,
			CreatedAt: now,
		}
		txErr := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
			if err := s.overrides.Delete(txCtx, ov.TenantID, ov.LimitKey); err != nil {
				return err
			}
			if err := s.overrides.InsertHistory(txCtx, hist); err != nil {
				return err
			}
			recordAudit(txCtx, s.log, overrideAudit{
				tenantID: ov.TenantID, limitKey: ov.LimitKey, scope: overrideScopeSubscription,
				action: domain.ActionExpired, actor: port.CommercialSystemActor,
				previous: ov.Value, hadPrev: true, expiresAt: ov.ExpiresAt, at: now,
				version: expiryVersion(ov.ExpiresAt),
			}.entry())
			return nil
		})
		if errors.Is(txErr, domain.ErrOverrideNotFound) {
			continue // removed by an operator since the list: nothing to expire
		}
		if txErr != nil {
			res.Failed++
			s.logger().Warn("expire override failed",
				map[string]interface{}{"tenant_id": ov.TenantID, "key": ov.LimitKey, "error": txErr.Error()})
			continue
		}
		res.Expired++
		if _, err := s.effectSvc.Recompute(ctx, ov.TenantID, domain.CauseOverrideChange); err != nil {
			res.RecomputeFailed++
			s.logger().Warn("expire override recompute failed",
				map[string]interface{}{"tenant_id": ov.TenantID, "error": err.Error()})
		}
	}
	return res, nil
}

// expiryVersion keys an expiry entry on the override's due time, so a retried
// expiry of the same override is one entry.
func expiryVersion(expiresAt *time.Time) string {
	if expiresAt == nil {
		return "none"
	}
	return expiresAt.UTC().Format(time.RFC3339Nano)
}
