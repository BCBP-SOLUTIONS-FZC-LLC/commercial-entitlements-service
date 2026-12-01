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
	if req.ExpiresAt != nil && req.ExpiresAt.Before(time.Now().UTC()) {
		return nil, domain.NewError(domain.ErrExpiresAtInPast, "expires_at must be in the future")
	}

	// Fetch existing to record history delta and check the caller's version.
	existing, err := s.overrides.Get(ctx, req.TenantID, req.LimitKey)
	if err != nil {
		if !errors.Is(err, domain.ErrOverrideNotFound) {
			return nil, fmt.Errorf("get override: %w", err)
		}
		existing = nil
	}

	// LLD ENT-O1 / §9.1 optimistic locking (D-030): 0 for a new override,
	// otherwise the stored record_version. Checked before any write.
	var storedVersion int64
	if existing != nil {
		storedVersion = existing.RecordVersion
	}
	if req.RecordVersion != storedVersion {
		return nil, domain.NewError(domain.ErrOptimisticLockConflict,
			fmt.Sprintf("record_version %d does not match current record_version %d", req.RecordVersion, storedVersion))
	}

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
			// A concurrent write with the same record_version won (repository guard).
			if errors.Is(err, domain.ErrOptimisticLockConflict) {
				return domain.NewError(domain.ErrOptimisticLockConflict, "override was changed concurrently; re-read record_version and retry")
			}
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
