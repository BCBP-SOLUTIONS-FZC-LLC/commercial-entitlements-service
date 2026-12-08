package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// ShortfallConfig holds the ENT-D11/D12 thresholds approved in the LLD
// (§12 configuration table). All five values are configurable without a code
// change per the ENT-D12 resolution. Defaults match the approved LLD values.
//
//	SHORTFALL_TOLERANCE_TOKENS = 10000
//	SHORTFALL_TOLERANCE_PCT    = 1
//	SHORTFALL_HIGH_VALUE_TOKENS = 250000
//	SHORTFALL_REPEAT_COUNT     = 2
//	SHORTFALL_REPEAT_WINDOW_MONTHS = 3
type ShortfallConfig struct {
	// ToleranceTokens: auto-accept shortfalls at or below this many tokens.
	// ENV: SHORTFALL_TOLERANCE_TOKENS. Default: 10000.
	ToleranceTokens int64
	// TolerancePct: auto-accept shortfalls at or below this % of reported
	// consumption (both ToleranceTokens AND TolerancePct must hold).
	// ENV: SHORTFALL_TOLERANCE_PCT. Default: 1.0.
	TolerancePct float64
	// HighValueTokens: escalate any shortfall at or above this size regardless
	// of tolerance. ENV: SHORTFALL_HIGH_VALUE_TOKENS. Default: 250000.
	HighValueTokens int64
	// RepeatCount: escalate when a tenant has at least this many shortfalls
	// within RepeatWindowMonths. ENV: SHORTFALL_REPEAT_COUNT. Default: 2.
	RepeatCount int
	// RepeatWindowMonths: repeat window in UTC calendar quota periods: the
	// drawdown's period and the RepeatWindowMonths-1 before it (CD-12).
	// ENV: SHORTFALL_REPEAT_WINDOW_MONTHS. Default: 3.
	RepeatWindowMonths int
}

// DefaultShortfallConfig returns the LLD §12 / ENT-D12 approved defaults.
func DefaultShortfallConfig() ShortfallConfig {
	return ShortfallConfig{
		ToleranceTokens:    10_000,
		TolerancePct:       1.0,
		HighValueTokens:    250_000,
		RepeatCount:        2,
		RepeatWindowMonths: 3,
	}
}

// AddonService manages quota addon packs and drawdowns with full shortfall lifecycle.
type AddonService struct {
	addons     port.AddonRepository
	drawdowns  port.DrawdownRepository
	shortfalls port.ShortfallRepository
	refunds    port.RefundRepository
	effectSvc  *EffectiveSetService
	txRunner   port.TxRunner
	log        port.Logger

	sfCfg ShortfallConfig

	// Observability hooks injected by the wiring layer so the core service
	// stays free of adapter imports.
	onDrawdown  func(key domain.LimitKey, hadShortfall bool)
	onShortfall func(key domain.LimitKey, autoAccepted bool)

	// settler asks Usage & Metering to settle a pack before it expires (UM-I2,
	// ENT-D8). Nil: packs expire without settlement (pre-ENT-D8 behaviour).
	settler port.AddonSettler

	// auditDeferrals writes billing.token_addon.expiry_deferred on a pack's
	// first deferral (FEATURE_AUDIT_EXPIRY_DEFERRED). Off until iam-audit-log
	// v0.6.0, which adds the type, is deployed in the environment.
	auditDeferrals bool

	// asyncDrawdownRecompute runs the advisory recompute after an ENT-I3
	// drawdown in the background, so the 201 does not wait on IAM (UM U-3).
	asyncDrawdownRecompute bool

	// auditShortfalls writes billing.token_addon.shortfall_resolved for every
	// disposition, auto-accepted or by an operator (QAS-5, ENT-D11)
	// (FEATURE_AUDIT_SHORTFALL_RESOLVED). Off until iam-audit-log v0.6.0, which
	// registers the type, is deployed in the environment.
	auditShortfalls bool
}

// drawdownRecomputeTimeout bounds a background post-drawdown recompute: the
// I-17 read and, on a plan-cache miss, the Catalog read (10 s each) and the
// bulk fallback (2 s).
const drawdownRecomputeTimeout = 30 * time.Second

// Ensure AddonService implements port.AddonService at compile time.
var _ port.AddonService = (*AddonService)(nil)

// NewAddonService wires up the AddonService. Shortfall thresholds default to
// the LLD §12 / ENT-D12 approved values; call WithShortfallConfig to override.
func NewAddonService(
	addons port.AddonRepository,
	drawdowns port.DrawdownRepository,
	shortfalls port.ShortfallRepository,
	effectSvc *EffectiveSetService,
	txRunner port.TxRunner,
) *AddonService {
	return &AddonService{
		addons:     addons,
		drawdowns:  drawdowns,
		shortfalls: shortfalls,
		effectSvc:  effectSvc,
		txRunner:   txRunner,
		sfCfg:      DefaultShortfallConfig(),
	}
}

// WithRefundRepository wires the quota_addon_refunds ledger that makes
// ApplyBillingRefund idempotent on billing_ref (F-3). Without it
// ApplyBillingRefund fails closed.
func (s *AddonService) WithRefundRepository(r port.RefundRepository) *AddonService {
	s.refunds = r
	return s
}

// WithShortfallConfig injects configurable ENT-D11/D12 thresholds. Called by
// cmd/server/main.go after reading the five SHORTFALL_* env vars (LLD §12).
func (s *AddonService) WithShortfallConfig(cfg ShortfallConfig) *AddonService {
	s.sfCfg = cfg
	return s
}

// WithSettler enables ENT-D8 deferred expiry: a due pack is settled through
// Usage & Metering (UM-I2) before it is expired, and deferred if that fails.
// Wired only when FEATURE_ADDON_EXPIRY_SETTLEMENT is true.
func (s *AddonService) WithSettler(st port.AddonSettler) *AddonService {
	s.settler = st
	return s
}

// WithDeferralAudit enables the billing.token_addon.expiry_deferred AL-5
// entry on a pack's first deferral (ENT-D8, Audit Log D-32).
func (s *AddonService) WithDeferralAudit(on bool) *AddonService {
	s.auditDeferrals = on
	return s
}

// WithAsyncDrawdownRecompute makes RecordDrawdown answer as soon as the
// drawdown commits and run its advisory recompute in the background (UM U-3).
// The recompute changes only the advisory addon_balance and the snapshot
// version: the drawdown moves tokens from the pack balance to the covered sum,
// so the ENT-D13 ceiling V + Sc is unchanged. A lost recompute (shutdown,
// IAM down) is logged; the next recompute for the tenant catches up.
func (s *AddonService) WithAsyncDrawdownRecompute(on bool) *AddonService {
	s.asyncDrawdownRecompute = on
	return s
}

// WithShortfallAudit enables the billing.token_addon.shortfall_resolved AL-5
// entry on every shortfall disposition (ENT-D11).
func (s *AddonService) WithShortfallAudit(on bool) *AddonService {
	s.auditShortfalls = on
	return s
}

// WithLogger attaches a logger.
func (s *AddonService) WithLogger(l port.Logger) *AddonService {
	s.log = l
	return s
}

// WithAddonMetricsHooks registers observability callbacks invoked after
// RecordDrawdown succeeds. onDrawdown(key, hadShortfall) is always called.
// onShortfall(key, autoAccepted) is called only when a shortfall was raised.
func (s *AddonService) WithAddonMetricsHooks(
	onDrawdown func(domain.LimitKey, bool),
	onShortfall func(domain.LimitKey, bool),
) *AddonService {
	s.onDrawdown = onDrawdown
	s.onShortfall = onShortfall
	return s
}

func (s *AddonService) logger() port.Logger {
	if s.log != nil {
		return s.log
	}
	return port.NopLogger{}
}

// AddAddon grants a new quota addon pack to a tenant.
func (s *AddonService) AddAddon(ctx context.Context, req port.AddAddonRequest) (*domain.QuotaAddon, error) {
	ctx = port.WithTenantID(ctx, req.TenantID) // RLS-1: bind the tenant for every tx below
	if req.TotalTokens <= 0 {
		return nil, domain.NewError(domain.ErrTokensRequired, "total_tokens must be positive")
	}
	// Same cap as an override value (2^53 − 1), so a pack and the Σ of a
	// tenant's packs stay exact in JSON and within int64.
	if req.TotalTokens > domain.MaxOverrideValue {
		return nil, domain.NewError(domain.ErrInvalidValue, fmt.Sprintf("total_tokens must be at most %d", domain.MaxOverrideValue)).WithField("total_tokens")
	}
	if req.Reason == "" {
		return nil, domain.NewError(domain.ErrReasonRequired, "reason is required")
	}
	if err := validateLimitKey(req.LimitKey); err != nil {
		return nil, err
	}
	if req.ExpiresAt != nil && req.ExpiresAt.Before(time.Now().UTC()) {
		return nil, domain.NewError(domain.ErrExpiresAtInPast, "expires_at must be in the future")
	}

	now := time.Now().UTC()
	a := &domain.QuotaAddon{
		ID:              uuid.New(),
		TenantID:        req.TenantID,
		LimitKey:        req.LimitKey,
		TotalTokens:     req.TotalTokens,
		RemainingTokens: req.TotalTokens,
		GrantedBy:       req.GrantedBy,
		Reason:          req.Reason,
		Status:          domain.AddonStatusActive,
		ExpiresAt:       req.ExpiresAt,
		RecordVersion:   1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	var final *domain.QuotaAddon
	txErr := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.addons.Insert(txCtx, a); err != nil {
			return fmt.Errorf("insert addon: %w", err)
		}
		recordAudit(txCtx, s.log, port.AuditEntry{
			TenantID:        &req.TenantID,
			EntryType:       "billing.token_addon.granted",
			Action:          "granted",
			SourceEventType: "TokenAddonGranted",
			Actor:           port.OperatorActor(req.GrantedBy),
			Target:          &port.AuditTarget{Type: "quota_addon", ID: a.ID.String()},
			OccurredAt:      now,
			Metadata: map[string]any{
				"limit_key":    string(req.LimitKey),
				"total_tokens": req.TotalTokens,
				"reason":       req.Reason,
			},
			IdempotencyKey: addonAuditKey(a.ID, a.RecordVersion, a.UpdatedAt),
		})
		final = a
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}

	// Recompute (advisory).
	if _, err := s.effectSvc.Recompute(ctx, req.TenantID, domain.CauseAddonChange); err != nil {
		s.logger().Warn("add addon: recompute failed",
			map[string]interface{}{"tenant_id": req.TenantID, "error": err.Error()})
	}
	return final, nil
}

// RemoveAddon revokes an active addon pack from which nothing was drawn.
// Refunded tokens are not use (ENT-D16): an undrawn pack that was partly
// refunded is still removable. Requires the refund ledger to tell refunds
// from draws; without it the pack is treated as drawn wherever
// remaining < total (fail closed).
func (s *AddonService) RemoveAddon(ctx context.Context, req port.RemoveAddonRequest) error {
	ctx = port.WithTenantID(ctx, req.TenantID) // RLS-1: bind the tenant for every tx below
	if req.Reason == "" {
		return domain.NewError(domain.ErrReasonRequired, "reason is required")
	}

	// Read and write inside the same transaction to close the CONC-1
	// read-modify-write race between RemoveAddon and concurrent RecordDrawdown.
	txErr := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		a, err := s.addons.GetByID(txCtx, req.AddonID)
		if err != nil {
			return domain.NewError(domain.ErrAddonNotFound, "addon not found")
		}
		if a.TenantID != req.TenantID {
			return domain.NewError(domain.ErrForbidden, "addon does not belong to tenant")
		}
		if a.Status != domain.AddonStatusActive {
			return domain.NewError(domain.ErrInvalidAction,
				fmt.Sprintf("only an active addon pack can be removed (status %s)", a.Status))
		}
		if err := s.fillRefunded(txCtx, req.TenantID, []*domain.QuotaAddon{a}); err != nil {
			return err
		}
		if !a.Removable() {
			return domain.NewError(domain.ErrPackPartiallyUsed, "cannot remove a partially-used addon pack")
		}

		now := time.Now().UTC()
		a.Status = domain.AddonStatusRevoked
		a.RemainingTokens = 0
		a.RecordVersion++
		a.UpdatedAt = now

		if err := s.addons.Update(txCtx, a); err != nil {
			return err
		}
		recordAudit(txCtx, s.log, port.AuditEntry{
			TenantID:        &req.TenantID,
			EntryType:       "billing.token_addon.revoked",
			Action:          "revoked",
			SourceEventType: "TokenAddonRevoked",
			Actor:           port.OperatorActor(req.RemovedBy),
			Target:          &port.AuditTarget{Type: "quota_addon", ID: a.ID.String()},
			OccurredAt:      now,
			Metadata: map[string]any{
				"limit_key": string(a.LimitKey),
				"reason":    req.Reason,
			},
			IdempotencyKey: addonAuditKey(a.ID, a.RecordVersion, a.UpdatedAt),
		})
		return nil
	})
	if txErr != nil {
		return txErr
	}

	if _, err := s.effectSvc.Recompute(ctx, req.TenantID, domain.CauseAddonChange); err != nil {
		s.logger().Warn("remove addon: recompute failed",
			map[string]interface{}{"tenant_id": req.TenantID, "error": err.Error()})
	}
	return nil
}

// ListAddons returns all quota addon packs for a tenant.
// Each pack carries RefundedTokens from the refund ledger, so callers can
// show consumed vs refunded quantities and removability (ENT-D16).
func (s *AddonService) ListAddons(ctx context.Context, tenantID uuid.UUID) ([]domain.QuotaAddon, error) {
	ctx = port.WithTenantID(ctx, tenantID) // RLS-1: bind the tenant for every tx below
	list, err := s.addons.ListByTenant(ctx, tenantID, nil)
	if err != nil {
		return nil, err
	}
	ptrs := make([]*domain.QuotaAddon, len(list))
	for i := range list {
		ptrs[i] = &list[i]
	}
	if err := s.fillRefunded(ctx, tenantID, ptrs); err != nil {
		return nil, err
	}
	return list, nil
}

// fillRefunded sets RefundedTokens on each pack from the refund ledger, the
// system of record for refunded amounts. With no ledger wired it leaves 0.
func (s *AddonService) fillRefunded(ctx context.Context, tenantID uuid.UUID, packs []*domain.QuotaAddon) error {
	if s.refunds == nil || len(packs) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(packs))
	for i, a := range packs {
		ids[i] = a.ID
	}
	sums, err := s.refunds.SumByAddon(ctx, tenantID, ids)
	if err != nil {
		return fmt.Errorf("sum refunded tokens: %w", err)
	}
	for _, a := range packs {
		a.RefundedTokens = sums[a.ID]
	}
	return nil
}

// RecordDrawdown draws against active addon packs FIFO by expiry (ENT-D11/D12).
// When a shortfall occurs it auto-accepts within tolerance or raises for operator
// review based on ShortfallAutoAcceptPolicy.
func (s *AddonService) RecordDrawdown(ctx context.Context, req port.RecordDrawdownRequest) (*domain.QuotaAddonDrawdown, error) {
	ctx = port.WithTenantID(ctx, req.TenantID) // RLS-1: bind the tenant for every tx below
	if req.PeriodStart.IsZero() {
		return nil, domain.NewError(domain.ErrInvalidPeriodStart, "period_start is required")
	}
	if req.TokensConsumed <= 0 {
		return nil, domain.NewError(domain.ErrTokensRequired, "tokens_consumed must be positive").WithField("tokens_consumed")
	}
	if err := validateLimitKey(req.LimitKey); err != nil {
		return nil, err
	}

	// Idempotency: check if request was already recorded.
	if req.RequestID != nil {
		if existing, err := s.drawdowns.GetByRequestID(ctx, req.TenantID, *req.RequestID); err == nil && existing != nil {
			return existing, nil
		}
	}

	// Load active addons ordered by expiry (soonest-expiring first).
	activeAddons, err := s.addons.ListActiveByTenantAndKey(ctx, req.TenantID, req.LimitKey)
	if err != nil {
		return nil, fmt.Errorf("list active addons: %w", err)
	}
	sortAddonsByExpiry(activeAddons)

	remaining := req.TokensConsumed
	var updatedAddons []*domain.QuotaAddon
	var packs []domain.PackDraw

	now := time.Now().UTC()
	for i := range activeAddons {
		if remaining <= 0 {
			break
		}
		a := &activeAddons[i]
		if a.RemainingTokens <= 0 {
			continue
		}
		draw := min64(a.RemainingTokens, remaining)
		packs = append(packs, domain.PackDraw{AddonID: a.ID, Drawn: draw})
		a.RemainingTokens -= draw
		remaining -= draw
		if a.RemainingTokens == 0 {
			a.Status = domain.AddonStatusConsumed
		}
		a.RecordVersion++
		a.UpdatedAt = now
		updatedAddons = append(updatedAddons, a)
	}

	tokensDrawn := req.TokensConsumed - remaining
	shortfall := remaining

	// One request row plus one ledger row per pack drawn (UM-OQ-2; a request
	// fully in shortfall has no ledger rows).
	drawdown := &domain.QuotaAddonDrawdown{
		ID:              uuid.New(),
		TenantID:        req.TenantID,
		LimitKey:        req.LimitKey,
		TokensRequested: req.TokensConsumed,
		TokensConsumed:  tokensDrawn,
		ShortfallTokens: shortfall,
		PeriodStart:     req.PeriodStart.UTC().Truncate(time.Microsecond), // as stored: the 201 and a replay echo the same value
		RequestID:       req.RequestID,
		RecordedAt:      now.Truncate(time.Microsecond), // Postgres keeps µs: the 201 and a replay echo the same value
		Packs:           packs,
	}

	var sfRecord *domain.QuotaAddonShortfall
	txErr := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		for _, a := range updatedAddons {
			if err := s.addons.Update(txCtx, a); err != nil {
				return fmt.Errorf("update addon %s: %w", a.ID, err)
			}
		}
		if err := s.drawdowns.Insert(txCtx, drawdown); err != nil {
			return fmt.Errorf("insert drawdown: %w", err)
		}
		sfRecord = nil
		if shortfall > 0 {
			// QAS-7: counted in this transaction, before the row is inserted.
			var err error
			if sfRecord, err = s.buildShortfall(txCtx, drawdown.ID, req.TenantID, req.LimitKey, req.TokensConsumed, tokensDrawn, shortfall, drawdown.PeriodStart); err != nil {
				return err
			}
		}
		if sfRecord != nil {
			if err := s.shortfalls.Insert(txCtx, sfRecord); err != nil {
				return fmt.Errorf("insert shortfall: %w", err)
			}
			if sfRecord.Status == domain.ShortfallStatusResolved && s.auditShortfalls {
				recordAudit(txCtx, s.log, shortfallResolvedEntry(sfRecord, port.CommercialSystemActor))
			}
		}
		return nil
	})
	if txErr != nil {
		// A concurrent call with the same request_id committed first (both
		// passed the read check above): this transaction rolled back, nothing
		// was drawn twice; answer with the recorded request (ENT-INV-3). The
		// loser can also fail first on a pack's version (CONC-1): then the
		// request is answered only if it was recorded, else the 409 stands.
		if req.RequestID != nil && (errors.Is(txErr, domain.ErrDrawdownAlreadyRecorded) || errors.Is(txErr, domain.ErrOptimisticLockConflict)) {
			if existing, err := s.drawdowns.GetByRequestID(ctx, req.TenantID, *req.RequestID); err == nil && existing != nil {
				return existing, nil
			}
		}
		return nil, txErr
	}

	// Observability hooks — fire after successful commit.
	if s.onDrawdown != nil {
		s.onDrawdown(req.LimitKey, shortfall > 0)
	}
	if s.onShortfall != nil && sfRecord != nil {
		s.onShortfall(req.LimitKey, sfRecord.AutoAccepted)
	}

	s.recomputeAfterDrawdown(ctx, req.TenantID)
	return drawdown, nil
}

// recomputeAfterDrawdown runs the advisory recompute after a drawdown: in the
// background when asyncDrawdownRecompute is on and the caller holds no
// transaction (the drawdown committed its own), otherwise inline. A failure
// is logged, never returned: the drawdown is recorded either way.
func (s *AddonService) recomputeAfterDrawdown(ctx context.Context, tenantID uuid.UUID) {
	run := func(ctx context.Context) {
		if _, err := s.effectSvc.Recompute(ctx, tenantID, domain.CauseAddonChange); err != nil {
			s.logger().Warn("record drawdown: recompute failed",
				map[string]interface{}{"tenant_id": tenantID, "error": err.Error()})
		}
	}
	if _, inTx := port.TxFromContext(ctx); !s.asyncDrawdownRecompute || inTx {
		run(ctx)
		return
	}
	// Detached from the request: it must outlive the 201. Keeps the tenant
	// binding (RLS-1) and trace values.
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), drawdownRecomputeTimeout)
	go func() {
		defer cancel()
		run(bg)
	}()
}

// buildShortfall applies ENT-D11/D12 using the configurable thresholds from
// ShortfallConfig (env-var driven per LLD §12 and ENT-D12 resolution).
//
// Escalation (QAS-7): a shortfall is ALWAYS escalated — and therefore never
// auto-accepted — when it meets either condition:
//   - shortfallTokens >= cfg.HighValueTokens  (reason: "high_value")
//   - recentCount     >= cfg.RepeatCount      (reason: "repeated"; this
//     shortfall plus the tenant's others in the window, auto-accepted included)
//
// Auto-accept (QAS-5): when NOT escalated AND both tolerance conditions hold:
//   - shortfallTokens <= cfg.ToleranceTokens
//   - shortfallPct    <= cfg.TolerancePct
func (s *AddonService) buildShortfall(ctx context.Context, drawdownID, tenantID uuid.UUID, limitKey domain.LimitKey, requested, drawn, shortfallTokens int64, periodStart time.Time) (*domain.QuotaAddonShortfall, error) {
	now := time.Now().UTC()
	sf := &domain.QuotaAddonShortfall{
		ID:            uuid.New(),
		TenantID:      tenantID,
		DrawdownID:    drawdownID,
		LimitKey:      limitKey,
		Requested:     requested,
		Available:     drawn,
		Shortfall:     shortfallTokens,
		Status:        domain.ShortfallStatusOpen,
		RecordVersion: 1,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	cfg := s.sfCfg
	// QAS-7 repeat count: every shortfall of the tenant (auto-accepted
	// included) in the drawdown's UTC calendar period and the previous
	// RepeatWindowMonths-1 periods, plus this one.
	period := domain.MonthStart(periodStart)
	prior, err := s.shortfalls.CountRecentForTenant(ctx, tenantID, period.AddDate(0, 1-cfg.RepeatWindowMonths, 0), period.AddDate(0, 1, 0))
	if err != nil {
		// Returned, not ignored: in Postgres a failed count aborts the
		// transaction, and the next statement would hide the cause (25P02).
		return nil, fmt.Errorf("count recent shortfalls: %w", err)
	}
	recentCount := prior + 1

	shortfallPct := float64(shortfallTokens) / float64(requested) * 100

	// ENT-D12 / QAS-7: escalation check — overrides tolerance.
	escalated := shortfallTokens >= cfg.HighValueTokens || recentCount >= cfg.RepeatCount
	sf.Escalated = escalated

	if !escalated && shortfallTokens <= cfg.ToleranceTokens && shortfallPct <= cfg.TolerancePct {
		// ENT-D11 / QAS-5: auto-accept as commercial loss, resolved by the
		// commercial system in the drawdown's transaction.
		resolution := domain.ResolutionAcceptedLoss
		owner := domain.OwnerCommercial
		by := uuid.MustParse(port.CommercialSystemActorID)
		reason := "auto-accepted within tolerance (ENT-D11)"
		sf.Status = domain.ShortfallStatusResolved
		sf.Resolution = &resolution
		sf.DispositionOwner = &owner
		sf.DispositionBy = &by
		sf.Reason = &reason
		sf.AutoAccepted = true
		sf.ResolvedAt = &now
		s.logger().Info("shortfall auto-accepted (ENT-D11)",
			map[string]interface{}{
				"tenant_id":        tenantID,
				"shortfall_tokens": shortfallTokens,
				"pct":              shortfallPct,
				"tolerance_tokens": cfg.ToleranceTokens,
				"tolerance_pct":    cfg.TolerancePct,
			})
	} else {
		// ENT-D12 / QAS-7: open for operator review (ENT-O7).
		s.logger().Warn("shortfall escalated for review (ENT-D12)",
			map[string]interface{}{
				"tenant_id":        tenantID,
				"shortfall_tokens": shortfallTokens,
				"pct":              shortfallPct,
				"recent_count":     recentCount,
				"escalated":        escalated,
				"high_value":       shortfallTokens >= cfg.HighValueTokens,
				"repeated":         recentCount >= cfg.RepeatCount,
			})
	}

	return sf, nil
}

// ListDrawdowns returns drawdown records for a tenant+key.
func (s *AddonService) ListDrawdowns(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey) ([]domain.QuotaAddonDrawdown, error) {
	ctx = port.WithTenantID(ctx, tenantID) // RLS-1: bind the tenant for every tx below
	return s.drawdowns.ListByTenantAndKey(ctx, tenantID, limitKey)
}

// ResolveShortfall applies an operator's ENT-O7 change (ENT-D11, QAS-3,
// QAS-6): moves an open shortfall to under_review, or resolves it with a
// resolution whose owner is derived and, for every resolution but
// accepted_loss, a disposition_ref. A resolved shortfall is never reopened.
// The change and its AL-5 entry commit together.
//
// Only an entitlement_correction recomputes: the ENT-O5 correction it refers
// to already changed the balance, and the recompute makes sure the effective
// set and ceiling reflect it. The other resolutions change nothing in
// Entitlements (a metering correction is made in Usage & Metering, an
// escalation in Billing), so they make no IAM call (UM S-3).
func (s *AddonService) ResolveShortfall(ctx context.Context, req port.ResolveShortfallRequest) (*domain.QuotaAddonShortfall, error) {
	if req.TenantID != uuid.Nil {
		ctx = port.WithTenantID(ctx, req.TenantID) // RLS-1
	}
	if strings.TrimSpace(req.Reason) == "" {
		return nil, domain.NewError(domain.ErrReasonRequired, "reason is required")
	}
	var owner domain.ShortfallDispositionOwner
	switch req.Status {
	case domain.ShortfallStatusUnderReview:
		if req.Resolution != nil {
			return nil, domain.NewError(domain.ErrInvalidAction, "resolution is set only with status resolved").WithField("resolution")
		}
	case domain.ShortfallStatusResolved:
		if req.Resolution == nil {
			return nil, domain.NewError(domain.ErrInvalidAction, "resolution is required with status resolved").WithField("resolution")
		}
		o, ok := req.Resolution.Owner()
		if !ok {
			return nil, domain.NewError(domain.ErrInvalidAction,
				"resolution must be one of: accepted_loss, entitlement_correction, metering_correction, billing_escalation").WithField("resolution")
		}
		owner = o
		if req.Resolution.RequiresRef() && (req.DispositionRef == nil || strings.TrimSpace(*req.DispositionRef) == "") {
			return nil, domain.NewError(domain.ErrDispositionRefRequired,
				"disposition_ref is required for "+string(*req.Resolution))
		}
	case domain.ShortfallStatusOpen:
		return nil, domain.NewError(domain.ErrInvalidAction, "status must be under_review or resolved").WithField("status")
	default:
		return nil, domain.NewError(domain.ErrInvalidAction, "status must be under_review or resolved").WithField("status")
	}

	sf, err := s.shortfalls.GetByID(ctx, req.ShortfallID)
	if errors.Is(err, domain.ErrShortfallNotFound) {
		return nil, domain.NewError(domain.ErrShortfallNotFound, "shortfall not found")
	}
	if err != nil {
		return nil, fmt.Errorf("get shortfall: %w", err) // e.g. 503 db_unavailable, not 404
	}
	if req.TenantID != uuid.Nil && sf.TenantID != req.TenantID {
		return nil, domain.NewError(domain.ErrShortfallNotFound, "shortfall not found")
	}
	if sf.Status == domain.ShortfallStatusResolved {
		return nil, domain.NewError(domain.ErrShortfallAlreadyResolved, "shortfall already resolved")
	}
	if req.IfMatch != 0 && req.IfMatch != sf.RecordVersion {
		return nil, domain.NewError(domain.ErrOptimisticLockConflict, "the shortfall changed since it was read")
	}

	now := time.Now().UTC()
	by := req.ResolvedBy
	reason := strings.TrimSpace(req.Reason)
	sf.Status = req.Status
	sf.DispositionBy = &by
	sf.Reason = &reason
	sf.UpdatedAt = now
	if req.Status == domain.ShortfallStatusResolved {
		resolution := *req.Resolution
		sf.Resolution = &resolution
		sf.DispositionOwner = &owner
		sf.DispositionRef = req.DispositionRef
		sf.ResolvedAt = &now
	}

	expected := sf.RecordVersion
	txErr := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		// A deadlock/serialization retry re-runs this closure: start each
		// attempt from the version read, not the one a failed attempt bumped.
		sf.RecordVersion = expected
		if err := s.shortfalls.Update(txCtx, sf); err != nil {
			return err
		}
		if sf.Status == domain.ShortfallStatusResolved && s.auditShortfalls {
			recordAudit(txCtx, s.log, shortfallResolvedEntry(sf, port.OperatorActor(req.ResolvedBy)))
		}
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}

	if sf.Resolution != nil && *sf.Resolution == domain.ResolutionEntitlementCorrection {
		if _, err := s.effectSvc.Recompute(ctx, sf.TenantID, domain.CauseShortfallResolution); err != nil {
			s.logger().Warn("shortfall resolve: recompute failed",
				map[string]any{"shortfall_id": req.ShortfallID, "tenant_id": sf.TenantID, "error": err.Error()})
		}
	}
	return sf, nil
}

// shortfallResolvedEntry is the AL-5 billing.token_addon.shortfall_resolved
// entry for a disposition (ENT-D11): the auto-acceptance (actor the
// commercial system) or an operator's resolution. One per shortfall: a
// resolved shortfall is never reopened.
func shortfallResolvedEntry(sf *domain.QuotaAddonShortfall, actor port.AuditActor) port.AuditEntry {
	tenantID := sf.TenantID
	meta := map[string]any{
		"limit_key":        string(sf.LimitKey),
		"shortfall_tokens": sf.Shortfall,
		"tokens_requested": sf.Requested,
		"tokens_covered":   sf.Available,
		"auto_accepted":    sf.AutoAccepted,
		"escalated":        sf.Escalated,
	}
	if sf.Resolution != nil {
		meta["resolution"] = string(*sf.Resolution)
	}
	if sf.DispositionOwner != nil {
		meta["disposition_owner"] = string(*sf.DispositionOwner)
	}
	if sf.DispositionRef != nil {
		meta["disposition_ref"] = *sf.DispositionRef
	}
	if sf.Reason != nil {
		meta["reason"] = *sf.Reason
	}
	occurred := sf.UpdatedAt
	if sf.ResolvedAt != nil {
		occurred = *sf.ResolvedAt
	}
	return port.AuditEntry{
		TenantID:        &tenantID,
		EntryType:       "billing.token_addon.shortfall_resolved",
		Action:          "shortfall_resolved",
		SourceEventType: "TokenAddonShortfallResolved",
		Actor:           actor,
		Target:          &port.AuditTarget{Type: "quota_addon_shortfall", ID: sf.ID.String()},
		OccurredAt:      occurred,
		Metadata:        meta,
		IdempotencyKey:  uuid.NewSHA1(uuid.NameSpaceDNS, []byte("shortfall_resolved:"+sf.ID.String())).String(),
	}
}

// ListShortfallsAllTenants lists shortfalls across tenants, newest first
// (ENT-O6), through the repository's SECURITY DEFINER read.
func (s *AddonService) ListShortfallsAllTenants(ctx context.Context, f port.ShortfallListFilter) ([]domain.QuotaAddonShortfall, error) {
	return s.shortfalls.ListAllTenants(ctx, f)
}

// ListShortfalls returns shortfalls for a tenant, optionally filtered by status.
func (s *AddonService) ListShortfalls(ctx context.Context, tenantID uuid.UUID, statusFilter []domain.ShortfallStatus) ([]domain.QuotaAddonShortfall, error) {
	ctx = port.WithTenantID(ctx, tenantID) // RLS-1: bind the tenant for every tx below
	return s.shortfalls.ListByTenant(ctx, tenantID, statusFilter)
}

// GetShortfall returns a shortfall by ID.
func (s *AddonService) GetShortfall(ctx context.Context, id uuid.UUID) (*domain.QuotaAddonShortfall, error) {
	return s.shortfalls.GetByID(ctx, id)
}

// ExpireAddons expires due add-on packs and returns how many were expired.
// See ExpireDueAddons; kept for the port.AddonService callers (Temporal).
func (s *AddonService) ExpireAddons(ctx context.Context) (int, error) {
	res, err := s.ExpireDueAddons(ctx)
	return res.Expired, err
}

// ExpireDueAddons expires every active pack whose expires_at has passed,
// oldest first, with ENT-D8 deferral (LLD §8.8, UM-OQ-5):
//
//  1. With a settler wired (FEATURE_ADDON_EXPIRY_SETTLEMENT), ask Usage &
//     Metering to settle the pack's consumption first (UM-I2). It records the
//     settlement through ENT-I3, which draws the pack down.
//  2. If that fails, the pack stays active: the deferral is recorded
//     (expiry_deferred_since on the first failure, expiry_attempts + 1) and
//     the next run retries. The tenant keeps the pack's tokens meanwhile.
//     After settlerBreakerThreshold consecutive failures Usage & Metering is
//     treated as down for the rest of the run: the remaining packs are
//     deferred without calling it, so one hanging dependency cannot use up the
//     run's deadline and leave packs neither deferred nor expired.
//  3. Otherwise the pack is re-read (the drawdown changed it), expired with
//     its remaining balance forfeited, audited (billing.token_addon.expired,
//     with the deferral history), and the tenant is recomputed. A version
//     conflict (a concurrent drawdown) re-reads and retries in the same run,
//     so the settlement just made is the one the expiry follows.
//
// Without a settler a due pack is expired directly, as before ENT-D8.
func (s *AddonService) ExpireDueAddons(ctx context.Context) (domain.AddonExpiryResult, error) {
	var res domain.AddonExpiryResult
	now := time.Now().UTC()
	due, err := s.addons.ListExpired(ctx, now)
	if err != nil {
		return res, fmt.Errorf("list expired addons: %w", err)
	}
	res.Due = len(due)
	consecutiveSettleErrs := 0
	for i := range due {
		a := &due[i]
		var settled *int64
		if s.settler != nil && a.ExpiresAt != nil {
			var settleErr error
			if consecutiveSettleErrs >= settlerBreakerThreshold || ctx.Err() != nil {
				settleErr = errSettlerSkipped
			} else {
				var n int64
				n, settleErr = s.settler.SettleBeforeExpiry(ctx, a.TenantID, a.ID, *a.ExpiresAt, now)
				settled = &n
			}
			if settleErr != nil {
				consecutiveSettleErrs++
				s.countExpiry(&res, s.deferExpiry(ctx, a, now, settleErr))
				continue
			}
			consecutiveSettleErrs = 0
		}
		s.countExpiry(&res, s.expireDue(ctx, a, now, settled))
	}
	return res, nil
}

// settlerBreakerThreshold is how many consecutive UM-I2 failures end the
// run's settlement attempts (ENT-D8); the remaining packs are deferred.
const settlerBreakerThreshold = 3

// errSettlerSkipped is the deferral cause for packs not sent to Usage &
// Metering after the breaker opened or the run's deadline passed.
var errSettlerSkipped = errors.New("usage & metering not called: earlier settlements in this run failed or the run's deadline passed")

// expiryOutcome is what happened to one due pack.
type expiryOutcome int

const (
	outcomeExpired expiryOutcome = iota
	outcomeExpiredRecomputeFailed
	outcomeDeferred
	outcomeSkipped
	outcomeFailed
)

func (s *AddonService) countExpiry(res *domain.AddonExpiryResult, o expiryOutcome) {
	switch o {
	case outcomeExpired:
		res.Expired++
	case outcomeExpiredRecomputeFailed:
		res.Expired++
		res.RecomputeFailed++
	case outcomeDeferred:
		res.Deferred++
	case outcomeSkipped:
		res.Skipped++
	case outcomeFailed:
		res.Failed++
	}
}

// expireAttempts bounds the re-read + expire retries after a version
// conflict (a concurrent ENT-I3 drawdown or refund).
const expireAttempts = 3

// expireDue expires one due pack. After a settlement (settled != nil) it
// re-reads the pack first, because UM-I2's ENT-I3 drawdown changed it; a
// version conflict re-reads and retries.
func (s *AddonService) expireDue(ctx context.Context, a *domain.QuotaAddon, now time.Time, settled *int64) expiryOutcome {
	reread := settled != nil
	for attempt := 1; ; attempt++ {
		if reread {
			fresh, err := s.addons.GetByID(ctx, a.ID)
			if err != nil {
				s.logger().Warn("addon expiry: re-read failed",
					map[string]interface{}{"addon_id": a.ID, "tenant_id": a.TenantID, "error": err.Error()})
				return outcomeFailed
			}
			if fresh.Status != domain.AddonStatusActive {
				// Consumed by the settlement, or expired, revoked or forfeited
				// meanwhile: nothing left to expire.
				return outcomeSkipped
			}
			a = fresh
		}
		err := s.expireAddon(ctx, a, now, settled)
		if err == nil {
			break
		}
		if errors.Is(err, domain.ErrOptimisticLockConflict) && attempt < expireAttempts {
			reread = true
			continue
		}
		s.logger().Warn("expire addon failed",
			map[string]interface{}{"addon_id": a.ID, "tenant_id": a.TenantID, "attempt": attempt, "error": err.Error()})
		return outcomeFailed
	}
	if _, err := s.effectSvc.Recompute(ctx, a.TenantID, domain.CauseAddonChange); err != nil {
		s.logger().Warn("expire addon recompute failed",
			map[string]interface{}{"tenant_id": a.TenantID, "error": err.Error()})
		return outcomeExpiredRecomputeFailed
	}
	return outcomeExpired
}

// expireAddon marks the pack expired, forfeits its remaining balance, clears
// the deferral and writes billing.token_addon.expired, in one transaction.
func (s *AddonService) expireAddon(ctx context.Context, a *domain.QuotaAddon, now time.Time, settled *int64) error {
	forfeited := a.RemainingTokens
	deferredSince, attempts := a.ExpiryDeferredSince, a.ExpiryAttempts
	a.Status = domain.AddonStatusExpired
	a.RemainingTokens = 0
	a.ExpiryDeferredSince = nil
	a.ExpiryAttempts = 0
	a.RecordVersion++
	a.UpdatedAt = now
	return s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.addons.Update(txCtx, a); err != nil {
			return err
		}
		meta := map[string]any{
			"limit_key":        string(a.LimitKey),
			"forfeited_tokens": forfeited,
		}
		if a.ExpiresAt != nil {
			meta["expires_at"] = a.ExpiresAt.UTC().Format(time.RFC3339)
		}
		if settled != nil {
			meta["tokens_settled"] = *settled
		}
		// ENT-D8: Audit Log has no billing.token_addon.expiry_deferred type
		// yet (AL-5 answers 422), so the deferral is recorded on the expiry.
		if deferredSince != nil {
			meta["expiry_deferred_since"] = deferredSince.UTC().Format(time.RFC3339)
			meta["expiry_attempts"] = attempts
		}
		recordAudit(txCtx, s.log, port.AuditEntry{
			TenantID:        &a.TenantID,
			EntryType:       "billing.token_addon.expired",
			Action:          "expired",
			SourceEventType: "TokenAddonExpired",
			Actor:           port.CommercialSystemActor,
			Target:          &port.AuditTarget{Type: "quota_addon", ID: a.ID.String()},
			OccurredAt:      now,
			Metadata:        meta,
			IdempotencyKey:  addonAuditKey(a.ID, a.RecordVersion, a.UpdatedAt),
		})
		return nil
	})
}

// deferExpiryTimeout bounds the deferral write, which runs detached from the
// run's context so it is recorded even after the run's deadline has passed.
const deferExpiryTimeout = 10 * time.Second

// deferExpiry records a failed settlement for a due pack (ENT-D8 step 3). A
// pack that is no longer active is reported as skipped.
func (s *AddonService) deferExpiry(ctx context.Context, a *domain.QuotaAddon, now time.Time, cause error) expiryOutcome {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), deferExpiryTimeout)
	defer cancel()
	var first bool
	var attempts int
	err := s.txRunner.RunInTx(wctx, func(txCtx context.Context) error {
		var err error
		first, attempts, err = s.addons.RecordExpiryDeferral(txCtx, a.ID, a.TenantID, now)
		if err != nil {
			return err
		}
		if first && s.auditDeferrals {
			recordAudit(txCtx, s.log, expiryDeferredEntry(a, now, cause))
		}
		return nil
	})
	if errors.Is(err, domain.ErrAddonNotFound) {
		return outcomeSkipped
	}
	if err != nil {
		s.logger().Warn("addon expiry: settlement failed and deferral not recorded",
			map[string]interface{}{"addon_id": a.ID, "tenant_id": a.TenantID,
				"settle_error": cause.Error(), "error": err.Error()})
		return outcomeFailed
	}
	s.logger().Warn("addon expiry deferred: Usage & Metering could not settle the pack",
		map[string]interface{}{"addon_id": a.ID, "tenant_id": a.TenantID, "expires_at": a.ExpiresAt,
			"first_deferral": first, "attempts": attempts, "error": cause.Error()})
	return outcomeDeferred
}

// ForfeitAddonsAtPurge forfeits every active pack of a purged tenant (E-9).
// The balance is forfeited without refund: at offboarding (CD-55) and for a
// trial that expired without converting (HLD v0.69 P-5a), which reaches
// Entitlements as the same TenantMembershipsPurged. Rows are kept (status
// forfeited, remaining 0) because the drawdown and refund ledgers reference
// them. Runs in the caller's transaction when one is in ctx (inbox claim).
func (s *AddonService) ForfeitAddonsAtPurge(ctx context.Context, tenantID uuid.UUID) (int, error) {
	ctx = port.WithTenantID(ctx, tenantID) // RLS-1: bind the tenant for every tx below
	now := time.Now().UTC()
	count := 0
	txErr := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		count = 0
		packs, err := s.addons.ListByTenant(txCtx, tenantID, nil)
		if err != nil {
			return fmt.Errorf("list addons: %w", err)
		}
		// Lock rows in drawdown FIFO order (expires_at, created_at) so a purge
		// racing a multi-pack drawdown cannot deadlock.
		sortAddonsFIFO(packs)
		for i := range packs {
			if packs[i].Status != domain.AddonStatusActive {
				continue
			}
			if err := s.forfeitPack(txCtx, &packs[i], now); err != nil {
				return err
			}
			count++
		}
		return nil
	})
	if txErr != nil {
		return 0, txErr
	}
	return count, nil
}

// forfeitPack moves one active pack to forfeited with a zero balance and writes
// its AL-5 billing.token_addon.revoked entry, in the caller's transaction.
func (s *AddonService) forfeitPack(txCtx context.Context, a *domain.QuotaAddon, now time.Time) error {
	forfeited := a.RemainingTokens
	a.Status = domain.AddonStatusForfeited
	a.RemainingTokens = 0
	a.RecordVersion++
	a.UpdatedAt = now
	if err := s.addons.Update(txCtx, a); err != nil {
		return fmt.Errorf("forfeit addon %s: %w", a.ID, err)
	}
	recordAudit(txCtx, s.log, port.AuditEntry{
		TenantID:        &a.TenantID,
		EntryType:       "billing.token_addon.revoked",
		Action:          "revoked",
		SourceEventType: "TokenAddonRevoked",
		Actor:           port.CommercialSystemActor,
		Target:          &port.AuditTarget{Type: "quota_addon", ID: a.ID.String()},
		OccurredAt:      now,
		Metadata: map[string]any{
			"limit_key":        string(a.LimitKey),
			"forfeited_tokens": forfeited,
			"reason":           "tenant_purged",
		},
		IdempotencyKey: addonAuditKey(a.ID, a.RecordVersion, a.UpdatedAt),
	})
	return nil
}

// ApplyBillingPurchase creates a new quota addon pack from a confirmed Billing
// purchase event (E-1 / BL-OQ-4). Idempotent on BillingRef; expiry is
// PurchasedAt + 12 months.
func (s *AddonService) ApplyBillingPurchase(ctx context.Context, req port.ApplyBillingPurchaseRequest) error {
	ctx = port.WithTenantID(ctx, req.TenantID) // RLS-1: bind the tenant for every tx below
	if req.Delta <= 0 {
		return domain.NewError(domain.ErrInvalidValue, "delta must be positive for a purchase")
	}
	if req.BillingRef == "" {
		return domain.NewError(domain.ErrInvalidValue, "billing_ref is required")
	}

	limitKey, ok := domain.BillingResourceToLimitKey(req.Resource)
	if !ok {
		return domain.NewError(domain.ErrInvalidLimitKey, "unknown billing resource: "+req.Resource)
	}

	expiresAt := req.PurchasedAt.UTC().AddDate(1, 0, 0)
	now := time.Now().UTC()
	a := &domain.QuotaAddon{
		ID:              uuid.New(),
		TenantID:        req.TenantID,
		LimitKey:        limitKey,
		TotalTokens:     req.Delta,
		RemainingTokens: req.Delta,
		GrantedBy:       uuid.Nil, // system actor — Billing confirmed purchase
		Reason:          "billing_purchase",
		BillingRef:      &req.BillingRef,
		Status:          domain.AddonStatusActive,
		ExpiresAt:       &expiresAt,
		RecordVersion:   1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	txErr := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		existing, err := s.addons.GetByBillingRef(txCtx, req.TenantID, req.BillingRef)
		if err != nil && !errors.Is(err, domain.ErrAddonNotFound) {
			return err
		}
		if existing != nil {
			s.logger().Info("billing purchase: idempotent replay, addon already exists",
				map[string]interface{}{"billing_ref": req.BillingRef, "addon_id": existing.ID})
			return nil
		}
		err = s.addons.Insert(txCtx, a)
		if !errors.Is(err, domain.ErrBillingRefAlreadyClaimed) {
			return err
		}
		// Lost a race with a concurrent grant of the same billing_ref for
		// this tenant: that is a replay, not a conflict.
		again, gerr := s.addons.GetByBillingRef(txCtx, req.TenantID, req.BillingRef)
		switch {
		case gerr == nil && again != nil:
			return nil
		case gerr != nil && !errors.Is(gerr, domain.ErrAddonNotFound):
			// A real read error is not a conflict: retry, don't raise the
			// billing_ref conflict alert.
			return gerr
		}
		return err
	})
	if txErr != nil {
		// ErrBillingRefAlreadyClaimed is returned to the caller (B-8): the
		// billing_ref is held by another tenant's pack, a duplicate or
		// conflicting paid grant. The Billing consumer counts and alerts on
		// it and acks the event; nothing is granted.
		return txErr
	}

	if _, err := s.effectSvc.Recompute(ctx, req.TenantID, domain.CauseAddonChange); err != nil {
		if !errors.Is(err, domain.ErrTenantNotFound) {
			return fmt.Errorf("billing purchase: recompute failed, event will retry: %w", err)
		}
		// T-1: Core no longer knows the tenant (offboarded or purged; I-17
		// TENANT_NOT_FOUND only, never a bare 404). The event was committed by
		// Billing before that and delivered after it. Ack instead of
		// dead-lettering, but never leave this event's pack active: forfeit
		// it in this transaction, as the purge does (E-9, P-5a). Other packs
		// are left to the purge.
		if ferr := s.forfeitPurchasedPack(ctx, req.TenantID, req.BillingRef); ferr != nil {
			return fmt.Errorf("billing purchase: forfeit for unknown tenant: %w", ferr)
		}
		s.logger().Warn("billing purchase: tenant unknown to Core; pack forfeited and event acked",
			map[string]interface{}{"tenant_id": req.TenantID, "billing_ref": req.BillingRef})
	}
	return nil
}

// tenantUnknownToCore reports whether I-17 answers TENANT_NOT_FOUND for the
// tenant. A plain read: no snapshot, outbox or cache write. Any other answer
// (known tenant, Core unreachable) is false, so the caller keeps retrying.
func (s *AddonService) tenantUnknownToCore(ctx context.Context, tenantID uuid.UUID) bool {
	return s.effectSvc.tenantUnknownToCore(ctx, tenantID)
}

// forfeitPurchasedPack forfeits the pack granted for billingRef if it is still
// active (T-1). A replay finds it already forfeited and does nothing.
func (s *AddonService) forfeitPurchasedPack(ctx context.Context, tenantID uuid.UUID, billingRef string) error {
	now := time.Now().UTC()
	return s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		a, err := s.addons.GetByBillingRef(txCtx, tenantID, billingRef)
		if err != nil {
			return err
		}
		if a.Status != domain.AddonStatusActive {
			return nil
		}
		return s.forfeitPack(txCtx, a, now)
	})
}

// ApplyBillingRefund reduces unused tokens on an addon pack in response to a
// Billing refund event (C-5). It removes at most |delta| unused tokens, never
// below zero and never consuming already-drawn tokens (CONC-1 optimistic lock).
//
// Idempotent on billing_ref (Billing's refund_id) via the quota_addon_refunds
// ledger (F-3, BL-OQ-20 W-5); processOnce only dedups redeliveries within the
// processed_events TTL. The refund row is claimed in the same transaction as
// the pack update, before it:
//   - claimed: the reduction is applied and recorded (0 when nothing was
//     unused, so a later delivery still finds the row);
//   - already recorded for this tenant: idempotent replay — the pack is not
//     touched (the follow-up recompute is a no-op, ENT-INV-6);
//   - recorded for another tenant, or for a different purchase of this
//     tenant: ErrBillingRefAlreadyClaimed (Details["conflict"] says which) is
//     returned; nothing changes; the Billing consumer counts it, alerts and acks.
//
// A refund that arrives before its purchase returns ErrAddonNotFound and
// writes no row, so it is retried.
func (s *AddonService) ApplyBillingRefund(ctx context.Context, req port.ApplyBillingRefundRequest) error {
	ctx = port.WithTenantID(ctx, req.TenantID) // RLS-1: bind the tenant for every tx below
	if req.Delta >= 0 {
		return domain.NewError(domain.ErrInvalidValue, "delta must be negative for a refund")
	}
	if req.BillingRef == uuid.Nil {
		return domain.NewError(domain.ErrInvalidValue, "billing_ref (refund_id) is required")
	}
	if s.refunds == nil {
		// Fail closed: without the ledger a redelivery after the
		// processed_events prune would apply the refund twice.
		return fmt.Errorf("billing refund: refund ledger not wired (WithRefundRepository)")
	}

	// Read and write inside the same transaction to close the CONC-1
	// read-modify-write race between ApplyBillingRefund and concurrent RecordDrawdown.
	txErr := s.txRunner.RunInTx(ctx, func(txCtx context.Context) error {
		a, err := s.addons.GetByBillingRef(txCtx, req.TenantID, req.PurchaseRef.String())
		if err != nil {
			if errors.Is(err, domain.ErrAddonNotFound) {
				return domain.NewError(domain.ErrAddonNotFound, "addon not found for purchase_ref")
			}
			return err
		}

		// reduction = min(|delta|, remaining_tokens) — never reduces consumed tokens.
		reduction := -req.Delta
		if reduction > a.RemainingTokens {
			reduction = a.RemainingTokens
		}

		now := time.Now().UTC()
		claimed, err := s.refunds.Claim(txCtx, &domain.QuotaAddonRefund{
			BillingRef:    req.BillingRef,
			TenantID:      req.TenantID,
			AddonID:       a.ID,
			PurchaseRef:   req.PurchaseRef,
			TokensRemoved: reduction,
			AppliedAt:     now,
		})
		if err != nil {
			return err
		}
		if !claimed {
			prior, err := s.refunds.GetForTenant(txCtx, req.TenantID, req.BillingRef)
			if err != nil {
				return err
			}
			if prior == nil {
				return domain.NewError(domain.ErrBillingRefAlreadyClaimed, "refund billing_ref already recorded for another tenant").
					WithDetails(map[string]any{"conflict": domain.RefundConflictOtherTenant})
			}
			if prior.PurchaseRef != req.PurchaseRef {
				// Same tenant, but Billing reused the refund_id for a different
				// purchase: not a replay. Apply nothing; surface it.
				return domain.NewError(domain.ErrBillingRefAlreadyClaimed, "refund billing_ref already recorded for a different purchase").
					WithDetails(map[string]any{"conflict": domain.RefundConflictOtherPurchase, "recorded_purchase_ref": prior.PurchaseRef.String()})
			}
			s.logger().Info("billing refund: idempotent replay, refund already applied",
				map[string]interface{}{"billing_ref": req.BillingRef, "tenant_id": req.TenantID, "addon_id": a.ID})
			return nil
		}

		if reduction == 0 {
			s.logger().Info("billing refund: no unused tokens to remove",
				map[string]interface{}{"addon_id": a.ID, "tenant_id": req.TenantID, "billing_ref": req.BillingRef})
			return nil
		}

		// ENT-D16: total_tokens is the original purchased quantity and never
		// changes; the refund lowers the effective balance and is recorded in
		// the ledger (claimed above, so the sum below includes it).
		a.RemainingTokens -= reduction
		if a.RemainingTokens == 0 && a.Status == domain.AddonStatusActive {
			refunded, err := s.refunds.SumByAddon(txCtx, req.TenantID, []uuid.UUID{a.ID})
			if err != nil {
				return err
			}
			// ENT-D16: status records the disposition of the purchased
			// quantity, not the operation that removed the last tokens.
			// refunded only when cumulative refunds equal total_tokens
			// (refunds are capped at the remaining balance, so they can never
			// exceed it; >= is equality); any mix of consumption and refunds
			// that empties the pack is consumed.
			if refunded[a.ID] >= a.TotalTokens {
				a.Status = domain.AddonStatusRefunded
			} else {
				a.Status = domain.AddonStatusConsumed
			}
		}
		a.RecordVersion++
		a.UpdatedAt = now

		return s.addons.Update(txCtx, a)
	})
	if txErr != nil {
		if errors.Is(txErr, domain.ErrAddonNotFound) && s.tenantUnknownToCore(ctx, req.TenantID) {
			// T-1 follow-up: a refund for a tenant Core no longer knows whose
			// purchase never reached us. There is no pack to reduce and none
			// will come (the tenant is offboarded or purged). Ack instead of
			// retrying into the DLQ. A known tenant keeps the retry: its
			// purchase event may simply not have arrived yet.
			s.logger().Warn("billing refund: no pack and tenant unknown to Core; refund dropped and event acked",
				map[string]interface{}{"tenant_id": req.TenantID, "billing_ref": req.BillingRef, "purchase_ref": req.PurchaseRef})
			return nil
		}
		return txErr
	}

	// Also runs on a replay: if an earlier delivery committed the refund but
	// failed this recompute (possible outside an inbox transaction), the
	// replay is what brings the snapshot up to date. When the snapshot is
	// already current this writes and emits nothing (ENT-INV-6).
	if _, err := s.effectSvc.Recompute(ctx, req.TenantID, domain.CauseAddonChange); err != nil {
		if errors.Is(err, domain.ErrTenantNotFound) {
			// T-1: a refund for a tenant purged meanwhile. The ledger claim
			// above is committed (the pack was already forfeited, so nothing
			// is removed); there is no snapshot left to refresh. Ack.
			s.logger().Warn("billing refund: tenant purged; refund recorded, recompute skipped, event acked",
				map[string]interface{}{"tenant_id": req.TenantID, "billing_ref": req.BillingRef})
			return nil
		}
		return fmt.Errorf("billing refund: recompute failed, event will retry: %w", err)
	}
	return nil
}

func sortAddonsByExpiry(addons []domain.QuotaAddon) {
	sort.Slice(addons, func(i, j int) bool {
		ai, aj := addons[i].ExpiresAt, addons[j].ExpiresAt
		if ai == nil && aj == nil {
			return false
		}
		if ai == nil {
			return false // nil expiry = never expires, so sort last
		}
		if aj == nil {
			return true
		}
		return ai.Before(*aj)
	})
}

// sortAddonsFIFO orders packs as the drawdown FIFO query does
// (expires_at ASC NULLS LAST, created_at ASC), with id as a final tie-break.
func sortAddonsFIFO(addons []domain.QuotaAddon) {
	sort.Slice(addons, func(i, j int) bool {
		ai, aj := addons[i].ExpiresAt, addons[j].ExpiresAt
		switch {
		case ai != nil && aj != nil && !ai.Equal(*aj):
			return ai.Before(*aj)
		case ai == nil && aj != nil:
			return false
		case ai != nil && aj == nil:
			return true
		}
		if !addons[i].CreatedAt.Equal(addons[j].CreatedAt) {
			return addons[i].CreatedAt.Before(addons[j].CreatedAt)
		}
		return addons[i].ID.String() < addons[j].ID.String()
	})
}

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// addonAuditKey returns a stable v5 UUID idempotency key for a quota_addons row
// following the LLD pattern: uuidv5("quota_addons:<id>:<version>:<updated_at>").
func addonAuditKey(addonID uuid.UUID, recordVersion int64, updatedAt time.Time) string {
	seed := fmt.Sprintf("quota_addons:%s:%d:%s", addonID, recordVersion, updatedAt.Format(time.RFC3339Nano))
	return uuid.NewSHA1(uuid.NameSpaceDNS, []byte(seed)).String()
}

// recordAudit writes an AL-5 audit entry inside the current transaction.
// If no AuditRecorder is in ctx the call is a no-op — audit failures never
// block the business write (AUDIT-CALLER-1).
func recordAudit(ctx context.Context, log port.Logger, entry port.AuditEntry) {
	rec, ok := port.AuditRecorderFromContext(ctx)
	if !ok {
		if log != nil {
			log.Warn("audit: recorder not in context, skipping",
				map[string]interface{}{"entry_type": entry.EntryType})
		}
		return
	}
	if err := rec.Record(ctx, entry); err != nil {
		if log != nil {
			log.Warn("audit: record failed",
				map[string]interface{}{"entry_type": entry.EntryType, "error": err.Error()})
		}
	}
}

// maxDeferReasonBytes bounds the expiry_deferred reason. It carries Usage &
// Metering's problem detail verbatim; a long one could push the entry's
// metadata past Audit Log's 8192-byte limit and the entry would be dropped at
// enqueue.
const maxDeferReasonBytes = 1024

// truncateReason cuts s to maxDeferReasonBytes on a rune boundary.
func truncateReason(s string) string {
	if len(s) <= maxDeferReasonBytes {
		return s
	}
	cut := maxDeferReasonBytes - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// expiryDeferredEntry is the AL-5 entry for a pack's first deferred expiry
// (billing.token_addon.expiry_deferred, Audit Log LLD §7.1 rev 0.41): once
// per pack per due date, keyed on addon_id and expires_at.
func expiryDeferredEntry(a *domain.QuotaAddon, now time.Time, cause error) port.AuditEntry {
	tenantID := a.TenantID
	meta := map[string]any{
		"limit_key":        string(a.LimitKey),
		"remaining_tokens": a.RemainingTokens,
		"reason":           truncateReason(cause.Error()),
	}
	key := "expiry_deferred:" + a.ID.String()
	if a.ExpiresAt != nil {
		meta["expires_at"] = a.ExpiresAt.UTC().Format(time.RFC3339)
		key += ":" + a.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return port.AuditEntry{
		TenantID:        &tenantID,
		EntryType:       "billing.token_addon.expiry_deferred",
		Action:          "expiry_deferred",
		SourceEventType: "TokenAddonExpiryDeferred",
		Actor:           port.CommercialSystemActor,
		Target:          &port.AuditTarget{Type: "quota_addon", ID: a.ID.String()},
		OccurredAt:      now,
		Metadata:        meta,
		IdempotencyKey:  uuid.NewSHA1(uuid.NameSpaceDNS, []byte(key)).String(),
	}
}
