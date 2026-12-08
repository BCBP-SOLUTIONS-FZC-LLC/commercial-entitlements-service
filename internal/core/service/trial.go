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

// TrialService manages trial profile assignment and trial-specific limit overrides.
type TrialService struct {
	trials    port.TrialRepository
	effectSvc *EffectiveSetService
	txRunner  port.TxRunner
	log       port.Logger
}

// NewTrialService wires up the TrialService.
func NewTrialService(
	trials port.TrialRepository,
	effectSvc *EffectiveSetService,
	txRunner port.TxRunner,
) *TrialService {
	return &TrialService{
		trials:    trials,
		effectSvc: effectSvc,
		txRunner:  txRunner,
	}
}

// WithLogger attaches a logger.
func (s *TrialService) WithLogger(l port.Logger) *TrialService {
	s.log = l
	return s
}

func (s *TrialService) logger() port.Logger {
	if s.log != nil {
		return s.log
	}
	return port.NopLogger{}
}

// AssignTrialProfile sets or replaces a tenant's trial profile (ENT-O3).
func (s *TrialService) AssignTrialProfile(ctx context.Context, req port.AssignTrialProfileRequest) (*domain.TenantTrialAssignment, error) {
	ctx = port.WithTenantID(ctx, req.TenantID) // RLS-1: bind the tenant for every tx below
	if !domain.ValidTrialProfiles[req.Profile] {
		return nil, domain.NewError(domain.ErrInvalidProfile, fmt.Sprintf("unknown trial profile %q", req.Profile))
	}
	if req.EndsAt.IsZero() || req.EndsAt.Before(time.Now().UTC()) {
		return nil, domain.NewError(domain.ErrTrialEndsAtInPast, "trial ends_at must be in the future")
	}
	if req.Reason == "" {
		return nil, domain.NewError(domain.ErrReasonRequired, "reason is required when assigning a trial profile")
	}

	now := time.Now().UTC()
	existing, err := s.trials.GetAssignment(ctx, req.TenantID)
	if err != nil && !errors.Is(err, domain.ErrTrialAssignmentNotFound) {
		// Fail rather than audit an overwrite as a first assignment.
		return nil, fmt.Errorf("get trial assignment: %w", err)
	}
	var version int64 = 1
	if existing != nil {
		version = existing.RecordVersion + 1
	}

	assignment := &domain.TenantTrialAssignment{
		TenantID:      req.TenantID,
		PlanCode:      req.PlanCode,
		Profile:       req.Profile,
		StartsAt:      req.StartsAt,
		EndsAt:        req.EndsAt,
		SetBy:         req.SetBy,
		RecordVersion: version,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	var final *domain.TenantTrialAssignment
	txErr := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.trials.UpsertAssignment(txCtx, assignment); err != nil {
			return fmt.Errorf("upsert trial assignment: %w", err)
		}
		meta := map[string]any{
			"plan_code": req.PlanCode,
			"profile":   string(req.Profile),
			"starts_at": req.StartsAt,
			"ends_at":   req.EndsAt,
			"reason":    req.Reason,
		}
		if existing != nil {
			meta["previous_profile"] = string(existing.Profile)
		}
		recordAudit(txCtx, s.log, port.AuditEntry{
			TenantID: &req.TenantID,
			// Agreed with Audit Log (D-32), ships in iam-audit-log v0.6.0;
			// until that release is deployed AL-5 answers 422
			// UNKNOWN_ENTRY_TYPE and platform-audit keeps the row pending
			// and retries it, so it delivers once the release is deployed.
			EntryType:       "config.trial_assignment.set",
			Action:          "set",
			SourceEventType: "TrialAssignmentSet",
			Actor:           port.OperatorActor(req.SetBy),
			Target:          &port.AuditTarget{Type: "tenant_trial_assignment", ID: req.TenantID.String()},
			OccurredAt:      now,
			Metadata:        meta,
			IdempotencyKey:  trialAssignmentAuditKey(req.TenantID, version, now),
		})
		final = assignment
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}

	if _, err := s.effectSvc.Recompute(ctx, req.TenantID, domain.CauseTrialChange); err != nil {
		s.logger().Warn("assign trial profile: recompute failed",
			map[string]interface{}{"tenant_id": req.TenantID, "error": err.Error()})
	}
	return final, nil
}

// GetTrialAssignment returns the current trial assignment for a tenant.
func (s *TrialService) GetTrialAssignment(ctx context.Context, tenantID uuid.UUID) (*domain.TenantTrialAssignment, error) {
	ctx = port.WithTenantID(ctx, tenantID) // RLS-1: bind the tenant for every tx below
	ta, err := s.trials.GetAssignment(ctx, tenantID)
	if err != nil {
		if errors.Is(err, domain.ErrTrialAssignmentNotFound) {
			return nil, domain.NewError(domain.ErrTrialAssignmentNotFound, "no trial assignment for tenant")
		}
		return nil, fmt.Errorf("get trial assignment: %w", err)
	}
	return ta, nil
}

// SetTrialOverride creates or replaces a trial-scoped limit override (ENT-O4).
func (s *TrialService) SetTrialOverride(ctx context.Context, req port.SetTrialOverrideRequest) (*domain.TrialEntitlementOverride, error) {
	ctx = port.WithTenantID(ctx, req.TenantID) // RLS-1: bind the tenant for every tx below
	if err := validateLimitKey(req.LimitKey); err != nil {
		return nil, err
	}
	if err := validateRPSNotUnlimited(req.LimitKey, req.Value); err != nil {
		return nil, err
	}
	// LLD TEO-3 / §17 invalid_value (ENT-O1/O4): a numeric value must be > 0
	// (null = unlimited is allowed); otherwise the table CHECK answered a 500.
	// The ENT-O1 cap (2^53 − 1, domain.MaxOverrideValue) applies too (TEO-3).
	if req.Value != nil && *req.Value <= 0 {
		return nil, domain.NewError(domain.ErrInvalidValue, "value must be greater than 0")
	}
	if req.Value != nil && *req.Value > domain.MaxOverrideValue {
		return nil, domain.NewError(domain.ErrInvalidValue, fmt.Sprintf("value must be at most %d", domain.MaxOverrideValue))
	}

	now := time.Now().UTC()
	ov := &domain.TrialEntitlementOverride{
		TenantID:  req.TenantID,
		LimitKey:  req.LimitKey,
		Value:     req.Value,
		SetBy:     req.SetBy,
		CreatedAt: now,
		UpdatedAt: now,
	}

	var final *domain.TrialEntitlementOverride
	txErr := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.trials.UpsertOverride(txCtx, ov); err != nil {
			return fmt.Errorf("upsert trial override: %w", err)
		}
		// Trial overrides are audited as overrides with scope "trial"
		// (Audit Log D-32); their automatic deletion at conversion or purge
		// is not (the conversion or purge is its own audited event).
		recordAudit(txCtx, s.log, overrideAudit{
			tenantID: req.TenantID, limitKey: req.LimitKey, scope: overrideScopeTrial,
			action: domain.ActionSet, actor: port.OperatorActor(req.SetBy),
			value: req.Value, reason: req.Reason, at: now,
			version: now.Format(time.RFC3339Nano),
		}.entry())
		final = ov
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}

	if _, err := s.effectSvc.Recompute(ctx, req.TenantID, domain.CauseTrialChange); err != nil {
		s.logger().Warn("set trial override: recompute failed",
			map[string]interface{}{"tenant_id": req.TenantID, "error": err.Error()})
	}
	return final, nil
}

// RemoveTrialOverride deletes a trial-scoped limit override.
func (s *TrialService) RemoveTrialOverride(ctx context.Context, req port.RemoveTrialOverrideRequest) error {
	ctx = port.WithTenantID(ctx, req.TenantID) // RLS-1: bind the tenant for every tx below
	if err := validateLimitKey(req.LimitKey); err != nil {
		return err
	}

	now := time.Now().UTC()
	txErr := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.trials.DeleteOverride(txCtx, req.TenantID, req.LimitKey); err != nil {
			return err
		}
		recordAudit(txCtx, s.log, overrideAudit{
			tenantID: req.TenantID, limitKey: req.LimitKey, scope: overrideScopeTrial,
			action: domain.ActionRemoved, actor: port.OperatorActor(req.RemovedBy),
			at: now, version: now.Format(time.RFC3339Nano),
		}.entry())
		return nil
	})
	if errors.Is(txErr, domain.ErrTrialOverrideNotFound) {
		// LLD ENT-O4 DELETE: no trial override for (tenant_id, key) → 404,
		// wire code TRIAL_OVERRIDE_NOT_FOUND (docs/errors.md).
		return domain.NewError(domain.ErrTrialOverrideNotFound, "trial override not found")
	}
	if txErr != nil {
		return txErr
	}

	if _, err := s.effectSvc.Recompute(ctx, req.TenantID, domain.CauseTrialChange); err != nil {
		s.logger().Warn("remove trial override: recompute failed",
			map[string]interface{}{"tenant_id": req.TenantID, "error": err.Error()})
	}
	return nil
}

// ListTrialOverrides returns all trial overrides for a tenant.
func (s *TrialService) ListTrialOverrides(ctx context.Context, tenantID uuid.UUID) ([]domain.TrialEntitlementOverride, error) {
	ctx = port.WithTenantID(ctx, tenantID) // RLS-1: bind the tenant for every tx below
	return s.trials.ListOverrides(ctx, tenantID)
}

// PurgeTrialForTenant removes all trial data (called on TenantConverted / TenantOffboarded).
func (s *TrialService) PurgeTrialForTenant(ctx context.Context, tenantID uuid.UUID) error {
	ctx = port.WithTenantID(ctx, tenantID) // RLS-1: bind the tenant for every tx below
	if err := s.DeleteTrialDataForTenant(ctx, tenantID); err != nil {
		return err
	}

	if _, err := s.effectSvc.Recompute(ctx, tenantID, domain.CauseTenantLifecycle); err != nil {
		s.logger().Warn("purge trial: recompute failed",
			map[string]interface{}{"tenant_id": tenantID, "error": err.Error()})
	}
	return nil
}

// DeleteTrialDataForTenant deletes the tenant's trial overrides and trial
// assignment in one transaction (the caller's, when it joins one) and does not
// recompute. The lifecycle consumers use it inside their inbox transaction and
// recompute once themselves, so no nested recompute calls I-17 or can emit
// TenantEntitlementsChanged mid-purge (LLD §15.2 step 8).
func (s *TrialService) DeleteTrialDataForTenant(ctx context.Context, tenantID uuid.UUID) error {
	ctx = port.WithTenantID(ctx, tenantID) // RLS-1: bind the tenant for every tx below
	return s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.trials.DeleteAllOverrides(txCtx, tenantID); err != nil {
			return fmt.Errorf("delete trial overrides: %w", err)
		}
		if err := s.trials.DeleteAssignment(txCtx, tenantID); err != nil {
			return fmt.Errorf("delete trial assignment: %w", err)
		}
		return nil
	})
}

// trialAssignmentAuditKey returns a v5 UUID idempotency key for one ENT-O3
// request: uuidv5("tenant_trial_assignments:<tenant>:<version>:<request time>").
// Both inputs are fixed before RunInTx, so a retried transaction reuses the key;
// each new request gets a new one.
func trialAssignmentAuditKey(tenantID uuid.UUID, recordVersion int64, updatedAt time.Time) string {
	seed := fmt.Sprintf("tenant_trial_assignments:%s:%d:%s", tenantID, recordVersion, updatedAt.Format(time.RFC3339Nano))
	return uuid.NewSHA1(uuid.NameSpaceDNS, []byte(seed)).String()
}
