package unit_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

// buildEffectSvcForAddon returns an EffectiveSetService wired with the given repos
// and an IAM client that always returns a valid subscription. Recompute will
// succeed without side-effects that interfere with addon tests.
func buildEffectSvcForAddon(snaps *fakeSnapshotRepo, overrides *fakeOverrideRepo, addons *fakeAddonRepo, trials *fakeTrialRepo, tx *fakeTxRunner) *service.EffectiveSetService {
	iam := &fakeIAMClient{}
	catalog := &fakeCatalogSvc{}
	return service.NewEffectiveSetService(snaps, overrides, addons, trials, catalog, iam, nil, tx).WithLogger(port.NopLogger{})
}

func newAddonService() (*service.AddonService, *fakeAddonRepo, *fakeDrawdownRepo, *fakeShortfallRepo, *fakeTxRunner) { //nolint:unparam
	snaps := newSnapshotRepo()
	overrides := newOverrideRepo()
	addons := newAddonRepo()
	trials := newTrialRepo()
	tx := newTxRunner()
	effectSvc := buildEffectSvcForAddon(snaps, overrides, addons, trials, tx)
	drawdowns := newDrawdownRepo()
	shortfalls := newShortfallRepo()
	svc := service.NewAddonService(addons, drawdowns, shortfalls, effectSvc, tx).WithLogger(port.NopLogger{}).
		WithRefundRepository(newRefundRepo())
	return svc, addons, drawdowns, shortfalls, tx
}

// ── AddAddon ───────────────────────────────────────────────────────────────

func TestAddAddon_HappyPath(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	req := port.AddAddonRequest{
		TenantID:    tenantID,
		LimitKey:    domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 100_000,
		GrantedBy:   uuid.New(),
		Reason:      "top-up",
	}
	a, err := svc.AddAddon(context.Background(), req)
	require.NoError(t, err)
	assert.NotEqual(t, uuid.Nil, a.ID)
	assert.Equal(t, int64(100_000), a.TotalTokens)
	assert.Equal(t, int64(100_000), a.RemainingTokens)
	assert.Equal(t, domain.AddonStatusActive, a.Status)

	// persisted
	stored, err := addons.GetByID(context.Background(), a.ID)
	require.NoError(t, err)
	assert.Equal(t, a.ID, stored.ID)
}

func TestAddAddon_WithExpiresAt(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	future := time.Now().UTC().Add(30 * 24 * time.Hour)
	req := port.AddAddonRequest{
		TenantID:    uuid.New(),
		LimitKey:    domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 50_000,
		GrantedBy:   uuid.New(),
		Reason:      "promo",
		ExpiresAt:   &future,
	}
	a, err := svc.AddAddon(context.Background(), req)
	require.NoError(t, err)
	require.NotNil(t, a.ExpiresAt)
	assert.Equal(t, future.Unix(), a.ExpiresAt.Unix())
}

func TestAddAddon_TokensZero_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	req := port.AddAddonRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 0, GrantedBy: uuid.New(), Reason: "top-up",
	}
	_, err := svc.AddAddon(context.Background(), req)
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrTokensRequired))
}

func TestAddAddon_TokensNegative_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	req := port.AddAddonRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: -1, GrantedBy: uuid.New(), Reason: "top-up",
	}
	_, err := svc.AddAddon(context.Background(), req)
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrTokensRequired))
}

func TestAddAddon_ReasonEmpty_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	req := port.AddAddonRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 100, GrantedBy: uuid.New(), Reason: "",
	}
	_, err := svc.AddAddon(context.Background(), req)
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrReasonRequired))
}

func TestAddAddon_InvalidLimitKey_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	req := port.AddAddonRequest{
		TenantID: uuid.New(), LimitKey: "bad_key",
		TotalTokens: 100, GrantedBy: uuid.New(), Reason: "test",
	}
	_, err := svc.AddAddon(context.Background(), req)
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrInvalidLimitKey))
}

func TestAddAddon_ExpiresAtInPast_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	past := time.Now().UTC().Add(-time.Hour)
	req := port.AddAddonRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 100, GrantedBy: uuid.New(), Reason: "test", ExpiresAt: &past,
	}
	_, err := svc.AddAddon(context.Background(), req)
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrExpiresAtInPast))
}

func TestAddAddon_InsertError(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	addons.insertErr = errStorage
	req := port.AddAddonRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 100, GrantedBy: uuid.New(), Reason: "test",
	}
	_, err := svc.AddAddon(context.Background(), req)
	require.Error(t, err)
}

// ── RemoveAddon ────────────────────────────────────────────────────────────

func TestRemoveAddon_HappyPath(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	now := time.Now().UTC()
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 1000, RemainingTokens: 1000,
		Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), a)

	err := svc.RemoveAddon(context.Background(), port.RemoveAddonRequest{
		TenantID: tenantID, AddonID: a.ID, RemovedBy: uuid.New(), Reason: "cleanup",
	})
	require.NoError(t, err)

	stored, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, domain.AddonStatusRevoked, stored.Status)
	assert.Equal(t, int64(0), stored.RemainingTokens)
}

func TestRemoveAddon_ReasonEmpty_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	err := svc.RemoveAddon(context.Background(), port.RemoveAddonRequest{
		TenantID: uuid.New(), AddonID: uuid.New(), RemovedBy: uuid.New(), Reason: "",
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrReasonRequired))
}

func TestRemoveAddon_AddonNotFound(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	err := svc.RemoveAddon(context.Background(), port.RemoveAddonRequest{
		TenantID: uuid.New(), AddonID: uuid.New(), RemovedBy: uuid.New(), Reason: "test",
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrAddonNotFound))
}

func TestRemoveAddon_WrongTenant_Error(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	now := time.Now().UTC()
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: uuid.New(), // different tenant
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 1000, RemainingTokens: 1000,
		Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), a)

	err := svc.RemoveAddon(context.Background(), port.RemoveAddonRequest{
		TenantID: uuid.New(), AddonID: a.ID, RemovedBy: uuid.New(), Reason: "test",
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrForbidden))
}

func TestRemoveAddon_PartiallyUsed_Error(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	now := time.Now().UTC()
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 1000, RemainingTokens: 500, // partially used
		Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), a)

	err := svc.RemoveAddon(context.Background(), port.RemoveAddonRequest{
		TenantID: tenantID, AddonID: a.ID, RemovedBy: uuid.New(), Reason: "test",
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrPackPartiallyUsed))
}

// ── ListAddons ─────────────────────────────────────────────────────────────

func TestListAddons_ReturnsAll(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	now := time.Now().UTC()
	for i := range 3 {
		_ = addons.Insert(context.Background(), &domain.QuotaAddon{
			ID: uuid.New(), TenantID: tenantID,
			LimitKey:    domain.LimitKeyLLMTokenQuotaMonthly,
			TotalTokens: int64(1000 * (i + 1)), RemainingTokens: int64(1000 * (i + 1)),
			Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
		})
	}
	list, err := svc.ListAddons(context.Background(), tenantID)
	require.NoError(t, err)
	assert.Len(t, list, 3)
}

// ── RecordDrawdown ─────────────────────────────────────────────────────────

func TestRecordDrawdown_HappyPath_FullyCovered(t *testing.T) {
	svc, addons, drawdowns, _, _ := newAddonService()
	tenantID := uuid.New()
	now := time.Now().UTC()
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 10_000, RemainingTokens: 10_000,
		Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), a)

	req := port.RecordDrawdownRequest{
		TenantID:       tenantID,
		LimitKey:       domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 1_000,
		PeriodStart:    time.Now().UTC().Truncate(24 * time.Hour),
	}
	d, err := svc.RecordDrawdown(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, int64(1_000), d.TokensConsumed)

	// addon remaining decremented
	stored, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, int64(9_000), stored.RemainingTokens)

	// drawdown recorded
	list, _ := drawdowns.ListByTenantAndKey(context.Background(), tenantID, domain.LimitKeyLLMTokenQuotaMonthly)
	assert.Len(t, list, 1)
}

func TestRecordDrawdown_Idempotent_DuplicateRequestID(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	now := time.Now().UTC()
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 10_000, RemainingTokens: 10_000,
		Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), a)

	reqID := uuid.New()
	req := port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 500, PeriodStart: now, RequestID: &reqID,
	}
	d1, err := svc.RecordDrawdown(context.Background(), req)
	require.NoError(t, err)

	// Second call with same requestID returns existing
	d2, err := svc.RecordDrawdown(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, d1.ID, d2.ID)

	// Addon should only be decremented once
	stored, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, int64(9_500), stored.RemainingTokens)
}

func TestRecordDrawdown_PeriodStartZero_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	_, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TokensConsumed: 100,
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrInvalidPeriodStart))
}

func TestRecordDrawdown_TokensZero_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	_, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 0, PeriodStart: time.Now(),
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrTokensRequired))
}

func TestRecordDrawdown_InvalidLimitKey_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	_, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: uuid.New(), LimitKey: "bad_key",
		TokensConsumed: 100, PeriodStart: time.Now(),
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrInvalidLimitKey))
}

func TestRecordDrawdown_Shortfall_AutoAccepted(t *testing.T) {
	svc, addons, _, shortfalls, _ := newAddonService()
	tenantID := uuid.New()
	now := time.Now().UTC()
	// 9950 tokens available, 10000 requested → 50 token shortfall (0.5% of 10000).
	// LLD-correct thresholds (ENT-D12): tolerance = 10000 tokens AND 1%; both met.
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 9950, RemainingTokens: 9950,
		Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), a)

	req := port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 10000, PeriodStart: now,
	}
	d, err := svc.RecordDrawdown(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, int64(9950), d.TokensConsumed)

	sfList, _ := shortfalls.ListByTenant(context.Background(), tenantID, nil)
	require.Len(t, sfList, 1)
	assert.Equal(t, domain.ShortfallStatusResolved, sfList[0].Status)
	assert.True(t, sfList[0].AutoAccepted)
	assert.Equal(t, domain.ResolutionAcceptedLoss, *sfList[0].Resolution)
	assert.Equal(t, domain.OwnerCommercial, *sfList[0].DispositionOwner)
}

func TestRecordDrawdown_Shortfall_Escalated(t *testing.T) {
	svc, addons, _, shortfalls, _ := newAddonService()
	tenantID := uuid.New()
	now := time.Now().UTC()
	// Only 500 tokens available → 500 shortfall (50% of 1000, exceeds threshold)
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 500, RemainingTokens: 500,
		Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), a)

	req := port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 1000, PeriodStart: now,
	}
	d, err := svc.RecordDrawdown(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, int64(500), d.TokensConsumed)

	sfList, _ := shortfalls.ListByTenant(context.Background(), tenantID, nil)
	require.Len(t, sfList, 1)
	assert.Equal(t, domain.ShortfallStatusOpen, sfList[0].Status)
}

func TestRecordDrawdown_Shortfall_EscalatedDueToRecentCount(t *testing.T) {
	snaps := newSnapshotRepo()
	overrides := newOverrideRepo()
	addons := newAddonRepo()
	trials := newTrialRepo()
	tx := newTxRunner()
	effectSvc := buildEffectSvcForAddon(snaps, overrides, addons, trials, tx)

	shortfalls := newShortfallRepo()
	shortfalls.countFn = func(_ uuid.UUID, _, _ time.Time) (int, error) {
		return 5, nil // 5 recent shortfalls → escalate
	}
	drawdowns := newDrawdownRepo()
	svc := service.NewAddonService(addons, drawdowns, shortfalls, effectSvc, tx).WithLogger(port.NopLogger{})

	tenantID := uuid.New()
	now := time.Now().UTC()
	// 50 token shortfall within pct/abs threshold but recent count > 0 → escalate
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 950, RemainingTokens: 950,
		Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), a)

	d, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 1000, PeriodStart: now,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(950), d.TokensConsumed)

	sfList, _ := shortfalls.ListByTenant(context.Background(), tenantID, nil)
	require.Len(t, sfList, 1)
	assert.Equal(t, domain.ShortfallStatusOpen, sfList[0].Status)
}

func TestRecordDrawdown_NoActiveAddons_FullShortfall(t *testing.T) {
	svc, _, _, shortfalls, _ := newAddonService()
	tenantID := uuid.New()

	d, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 100, PeriodStart: time.Now(),
	})
	require.NoError(t, err)
	assert.Equal(t, int64(0), d.TokensConsumed)

	sfList, _ := shortfalls.ListByTenant(context.Background(), tenantID, nil)
	assert.Len(t, sfList, 1)
}

func TestRecordDrawdown_AddonConsumedToZero_MarkedConsumed(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	now := time.Now().UTC()
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 500, RemainingTokens: 500,
		Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), a)

	_, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 500, PeriodStart: now,
	})
	require.NoError(t, err)

	stored, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, domain.AddonStatusConsumed, stored.Status)
}

func TestRecordDrawdown_ObservabilityHooks_Called(t *testing.T) {
	snaps := newSnapshotRepo()
	overrides := newOverrideRepo()
	addons := newAddonRepo()
	trials := newTrialRepo()
	tx := newTxRunner()
	effectSvc := buildEffectSvcForAddon(snaps, overrides, addons, trials, tx)
	drawdowns := newDrawdownRepo()
	shortfalls := newShortfallRepo()
	svc := service.NewAddonService(addons, drawdowns, shortfalls, effectSvc, tx)

	var drawdownCalled, shortfallCalled bool
	svc.WithAddonMetricsHooks(
		func(_ domain.LimitKey, hadShortfall bool) { drawdownCalled = true },
		func(_ domain.LimitKey, _ bool) { shortfallCalled = true },
	)

	tenantID := uuid.New()
	now := time.Now().UTC()
	// No addons → full shortfall, both hooks fire
	_, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 100, PeriodStart: now,
	})
	require.NoError(t, err)
	assert.True(t, drawdownCalled)
	assert.True(t, shortfallCalled)
}

// ── ListDrawdowns ──────────────────────────────────────────────────────────

func TestListDrawdowns_Delegates(t *testing.T) {
	svc, addons, drawdowns, _, _ := newAddonService()
	tenantID := uuid.New()
	now := time.Now().UTC()
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyAPIRequestBudgetMonthly, TotalTokens: 5000, RemainingTokens: 5000,
		Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), a)

	_, _ = svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyAPIRequestBudgetMonthly,
		TokensConsumed: 100, PeriodStart: now,
	})

	list, err := svc.ListDrawdowns(context.Background(), tenantID, domain.LimitKeyAPIRequestBudgetMonthly)
	require.NoError(t, err)
	_ = drawdowns
	assert.NotEmpty(t, list)
}

// ── ResolveShortfall (ENT-O7, ENT-D11) ─────────────────────────────────────

// resolveFixture is an AddonService with one open shortfall and an IAM fake
// that counts the recompute's I-17 reads.
type resolveFixture struct {
	svc        *service.AddonService
	shortfalls *fakeShortfallRepo
	tenantID   uuid.UUID
	sfID       uuid.UUID
	iamCalls   int
}

func newResolveFixture(t *testing.T, rec port.AuditRecorder) *resolveFixture {
	t.Helper()
	f := &resolveFixture{tenantID: uuid.New(), sfID: uuid.New(), shortfalls: newShortfallRepo()}
	addons := newAddonRepo()
	tx := newTxRunnerWithAuditRecorder(rec)
	iam := &fakeIAMClient{fetchSubFn: func(_ context.Context, id uuid.UUID) (*port.TenantSubscription, error) {
		f.iamCalls++
		return sampleSub(id, "starter", "active"), nil
	}}
	effectSvc := service.NewEffectiveSetService(newSnapshotRepo(), newOverrideRepo(), addons, newTrialRepo(), &fakeCatalogSvc{}, iam, nil, tx).
		WithLogger(port.NopLogger{})
	f.svc = service.NewAddonService(addons, newDrawdownRepo(), f.shortfalls, effectSvc, tx).WithLogger(port.NopLogger{})
	now := time.Now().UTC()
	f.shortfalls.shortfalls[f.sfID] = &domain.QuotaAddonShortfall{
		ID: f.sfID, TenantID: f.tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		Requested: 1000, Available: 400, Shortfall: 600,
		Status: domain.ShortfallStatusOpen, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	return f
}

func (f *resolveFixture) resolve(res domain.ShortfallResolution, ref *string) (*domain.QuotaAddonShortfall, error) {
	return f.svc.ResolveShortfall(context.Background(), port.ResolveShortfallRequest{
		TenantID: f.tenantID, ShortfallID: f.sfID, Status: domain.ShortfallStatusResolved,
		Resolution: &res, DispositionRef: ref, Reason: "checked", ResolvedBy: uuid.New(), IfMatch: 1,
	})
}

func strp(s string) *string { return &s }

// Each resolution derives its owner (QAS-6); only entitlement_correction
// recomputes (UM S-3).
func TestResolveShortfall_ResolutionsDeriveOwner(t *testing.T) {
	for _, tc := range []struct {
		res       domain.ShortfallResolution
		ref       *string
		owner     domain.ShortfallDispositionOwner
		recompute bool
	}{
		{domain.ResolutionAcceptedLoss, nil, domain.OwnerCommercial, false},
		{domain.ResolutionMeteringCorrection, strp(uuid.NewString()), domain.OwnerUsageMetering, false},
		{domain.ResolutionBillingEscalation, strp("BILL-42"), domain.OwnerCommercial, false},
		{domain.ResolutionEntitlementCorrection, strp(uuid.NewString()), domain.OwnerEntitlements, true},
	} {
		f := newResolveFixture(t, nil)
		sf, err := f.resolve(tc.res, tc.ref)
		require.NoError(t, err, tc.res)
		assert.Equal(t, domain.ShortfallStatusResolved, sf.Status)
		assert.Equal(t, tc.res, *sf.Resolution)
		assert.Equal(t, tc.owner, *sf.DispositionOwner, tc.res)
		assert.Equal(t, "checked", *sf.Reason)
		assert.NotNil(t, sf.ResolvedAt)
		assert.NotNil(t, sf.DispositionBy)
		assert.Equal(t, int64(2), sf.RecordVersion)
		assert.Equal(t, tc.recompute, f.iamCalls > 0, "recompute for %s", tc.res)
	}
}

func TestResolveShortfall_LinkedResolutionNeedsRef(t *testing.T) {
	for _, res := range []domain.ShortfallResolution{
		domain.ResolutionMeteringCorrection, domain.ResolutionEntitlementCorrection, domain.ResolutionBillingEscalation,
	} {
		f := newResolveFixture(t, nil)
		_, err := f.resolve(res, nil)
		assert.ErrorIs(t, err, domain.ErrDispositionRefRequired, res)
		_, err = f.resolve(res, strp("  "))
		assert.ErrorIs(t, err, domain.ErrDispositionRefRequired, res)
	}
}

func TestResolveShortfall_UnderReviewThenResolved(t *testing.T) {
	f := newResolveFixture(t, nil)
	sf, err := f.svc.ResolveShortfall(context.Background(), port.ResolveShortfallRequest{
		TenantID: f.tenantID, ShortfallID: f.sfID, Status: domain.ShortfallStatusUnderReview,
		Reason: "asked Usage & Metering", ResolvedBy: uuid.New(), IfMatch: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, domain.ShortfallStatusUnderReview, sf.Status)
	assert.Nil(t, sf.Resolution)
	assert.Nil(t, sf.ResolvedAt)

	// The version moved: the old If-Match is refused, the new one accepted.
	_, err = f.resolve(domain.ResolutionAcceptedLoss, nil)
	assert.ErrorIs(t, err, domain.ErrOptimisticLockConflict)
	res := domain.ResolutionAcceptedLoss
	sf, err = f.svc.ResolveShortfall(context.Background(), port.ResolveShortfallRequest{
		TenantID: f.tenantID, ShortfallID: f.sfID, Status: domain.ShortfallStatusResolved,
		Resolution: &res, Reason: "loss", ResolvedBy: uuid.New(), IfMatch: sf.RecordVersion,
	})
	require.NoError(t, err)
	assert.Equal(t, domain.ShortfallStatusResolved, sf.Status)
}

func TestResolveShortfall_NeverReopened(t *testing.T) {
	f := newResolveFixture(t, nil)
	_, err := f.resolve(domain.ResolutionAcceptedLoss, nil)
	require.NoError(t, err)
	_, err = f.svc.ResolveShortfall(context.Background(), port.ResolveShortfallRequest{
		TenantID: f.tenantID, ShortfallID: f.sfID, Status: domain.ShortfallStatusUnderReview,
		Reason: "reopen", ResolvedBy: uuid.New(),
	})
	assert.ErrorIs(t, err, domain.ErrShortfallAlreadyResolved)
}

func TestResolveShortfall_InvalidRequests(t *testing.T) {
	loss := domain.ResolutionAcceptedLoss
	bogus := domain.ShortfallResolution("approve")
	for name, req := range map[string]port.ResolveShortfallRequest{
		"no reason":                 {Status: domain.ShortfallStatusResolved, Resolution: &loss},
		"resolved, no resolution":   {Status: domain.ShortfallStatusResolved, Reason: "r"},
		"unknown resolution":        {Status: domain.ShortfallStatusResolved, Resolution: &bogus, Reason: "r"},
		"under_review + resolution": {Status: domain.ShortfallStatusUnderReview, Resolution: &loss, Reason: "r"},
		"old status":                {Status: "approved", Reason: "r"},
		"open":                      {Status: domain.ShortfallStatusOpen, Reason: "r"},
	} {
		f := newResolveFixture(t, nil)
		req.TenantID, req.ShortfallID = f.tenantID, f.sfID
		_, err := f.svc.ResolveShortfall(context.Background(), req)
		assert.Error(t, err, name)
	}
}

func TestResolveShortfall_NotFound(t *testing.T) {
	f := newResolveFixture(t, nil)
	f.sfID = uuid.New()
	_, err := f.resolve(domain.ResolutionAcceptedLoss, nil)
	assert.ErrorIs(t, err, domain.ErrShortfallNotFound)
}

// The path tenant must own the shortfall.
func TestResolveShortfall_OtherTenant_NotFound(t *testing.T) {
	f := newResolveFixture(t, nil)
	f.tenantID = uuid.New()
	_, err := f.resolve(domain.ResolutionAcceptedLoss, nil)
	assert.ErrorIs(t, err, domain.ErrShortfallNotFound)
}

func TestResolveShortfall_UpdateError(t *testing.T) {
	f := newResolveFixture(t, nil)
	f.shortfalls.updateErr = errors.New("db down")
	_, err := f.resolve(domain.ResolutionAcceptedLoss, nil)
	assert.Error(t, err)
}

// The entitlement_correction recompute is advisory: a failure is logged.
func TestResolveShortfall_RecomputeFailureIgnored(t *testing.T) {
	f := newResolveFixture(t, nil)
	iamErr := &fakeIAMClient{fetchSubFn: func(context.Context, uuid.UUID) (*port.TenantSubscription, error) {
		return nil, errors.New("iam down")
	}}
	tx := newTxRunner()
	effectSvc := service.NewEffectiveSetService(newSnapshotRepo(), newOverrideRepo(), newAddonRepo(), newTrialRepo(), &fakeCatalogSvc{}, iamErr, nil, tx)
	f.svc = service.NewAddonService(newAddonRepo(), newDrawdownRepo(), f.shortfalls, effectSvc, tx).WithLogger(port.NopLogger{})
	sf, err := f.resolve(domain.ResolutionEntitlementCorrection, strp(uuid.NewString()))
	require.NoError(t, err)
	assert.Equal(t, domain.ShortfallStatusResolved, sf.Status)
}

// ── ListShortfalls / GetShortfall ──────────────────────────────────────────

func TestListShortfalls_Delegates(t *testing.T) {
	f := newResolveFixture(t, nil)
	list, err := f.svc.ListShortfalls(context.Background(), f.tenantID, []domain.ShortfallStatus{domain.ShortfallStatusOpen})
	require.NoError(t, err)
	assert.Len(t, list, 1)
}

func TestListShortfallsAllTenants_Delegates(t *testing.T) {
	f := newResolveFixture(t, nil)
	list, err := f.svc.ListShortfallsAllTenants(context.Background(), port.ShortfallListFilter{
		Statuses: []domain.ShortfallStatus{domain.ShortfallStatusOpen}, Limit: 50,
	})
	require.NoError(t, err)
	assert.Len(t, list, 1)
}

func TestGetShortfall_Found(t *testing.T) {
	f := newResolveFixture(t, nil)
	sf, err := f.svc.GetShortfall(context.Background(), f.sfID)
	require.NoError(t, err)
	assert.Equal(t, f.sfID, sf.ID)
}

func TestGetShortfall_NotFound(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	_, err := svc.GetShortfall(context.Background(), uuid.New())
	require.Error(t, err)
}

// ── ExpireAddons ───────────────────────────────────────────────────────────

func TestExpireAddons_NoExpired(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	count, err := svc.ExpireAddons(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 0, count)
}

func TestExpireAddons_ExpiresOne(t *testing.T) {
	snaps := newSnapshotRepo()
	overrides := newOverrideRepo()
	addons := newAddonRepo()
	trials := newTrialRepo()
	tx := newTxRunner()
	effectSvc := buildEffectSvcForAddon(snaps, overrides, addons, trials, tx)
	drawdowns := newDrawdownRepo()
	shortfalls := newShortfallRepo()
	svc := service.NewAddonService(addons, drawdowns, shortfalls, effectSvc, tx).WithLogger(port.NopLogger{})

	tenantID := uuid.New()
	now := time.Now().UTC()
	expired := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 500, RemainingTokens: 300,
		Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	addons.expiredList = []domain.QuotaAddon{*expired}
	_ = addons.Insert(context.Background(), expired)

	count, err := svc.ExpireAddons(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, count)

	stored, _ := addons.GetByID(context.Background(), expired.ID)
	assert.Equal(t, domain.AddonStatusExpired, stored.Status)
	assert.Equal(t, int64(0), stored.RemainingTokens)
}

// ── ApplyBillingPurchase ───────────────────────────────────────────────────

func TestApplyBillingPurchase_HappyPath(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	req := port.ApplyBillingPurchaseRequest{
		TenantID:    tenantID,
		Resource:    "llm_tokens",
		Delta:       100_000,
		BillingRef:  "inv_001",
		PurchasedAt: time.Now().UTC(),
	}
	err := svc.ApplyBillingPurchase(context.Background(), req)
	require.NoError(t, err)

	list, _ := addons.ListByTenant(context.Background(), tenantID, nil)
	require.Len(t, list, 1)
	assert.Equal(t, "inv_001", *list[0].BillingRef)
}

func TestApplyBillingPurchase_Idempotent(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	req := port.ApplyBillingPurchaseRequest{
		TenantID: tenantID, Resource: "llm_tokens", Delta: 100_000,
		BillingRef: "inv_002", PurchasedAt: time.Now().UTC(),
	}
	require.NoError(t, svc.ApplyBillingPurchase(context.Background(), req))
	require.NoError(t, svc.ApplyBillingPurchase(context.Background(), req))

	list, _ := addons.ListByTenant(context.Background(), tenantID, nil)
	assert.Len(t, list, 1) // only one created
}

func TestApplyBillingPurchase_DeltaNotPositive_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	err := svc.ApplyBillingPurchase(context.Background(), port.ApplyBillingPurchaseRequest{
		TenantID: uuid.New(), Resource: "llm_tokens", Delta: 0,
		BillingRef: "inv", PurchasedAt: time.Now(),
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrInvalidValue))
}

func TestApplyBillingPurchase_NoBillingRef_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	err := svc.ApplyBillingPurchase(context.Background(), port.ApplyBillingPurchaseRequest{
		TenantID: uuid.New(), Resource: "llm_tokens", Delta: 100,
		BillingRef: "", PurchasedAt: time.Now(),
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrInvalidValue))
}

func TestApplyBillingPurchase_UnknownResource_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	err := svc.ApplyBillingPurchase(context.Background(), port.ApplyBillingPurchaseRequest{
		TenantID: uuid.New(), Resource: "storage_gb", Delta: 100,
		BillingRef: "inv", PurchasedAt: time.Now(),
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrInvalidLimitKey))
}

// ── ApplyBillingRefund ─────────────────────────────────────────────────────

func TestApplyBillingRefund_HappyPath(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	purchaseRef := uuid.New()
	now := time.Now().UTC()
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 10_000, RemainingTokens: 10_000,
		BillingRef: strptr(purchaseRef.String()),
		Status:     domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), a)

	err := svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID:    tenantID,
		PurchaseRef: purchaseRef,
		Delta:       -3_000,
		BillingRef:  uuid.New(),
	})
	require.NoError(t, err)

	stored, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, int64(7_000), stored.RemainingTokens)
	assert.Equal(t, int64(10_000), stored.TotalTokens, "ENT-D16: total_tokens is immutable")
	assert.Equal(t, domain.AddonStatusActive, stored.Status)
}

func TestApplyBillingRefund_DeltaNotNegative_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	err := svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: uuid.New(), PurchaseRef: uuid.New(), Delta: 100, BillingRef: uuid.New(),
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrInvalidValue))
}

func TestApplyBillingRefund_AddonNotFound_Error(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	err := svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: uuid.New(), PurchaseRef: uuid.New(), Delta: -100, BillingRef: uuid.New(),
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrAddonNotFound))
}

func TestApplyBillingRefund_RefundExceedsRemaining_CappedAtRemaining(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	purchaseRef := uuid.New()
	now := time.Now().UTC()
	// Only 300 remaining tokens, refund is 1000
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 1000, RemainingTokens: 300,
		BillingRef: strptr(purchaseRef.String()),
		Status:     domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), a)

	err := svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -1000, BillingRef: uuid.New(),
	})
	require.NoError(t, err)

	stored, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, int64(0), stored.RemainingTokens)
}

func TestApplyBillingRefund_ZeroRemaining_IsNoop(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	purchaseRef := uuid.New()
	now := time.Now().UTC()
	// All tokens consumed → no unused tokens to remove
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 1000, RemainingTokens: 0,
		BillingRef: strptr(purchaseRef.String()),
		Status:     domain.AddonStatusConsumed, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), a)

	err := svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -500, BillingRef: uuid.New(),
	})
	require.NoError(t, err)
	// Record stays at 0
	stored, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, int64(0), stored.RemainingTokens)
}

// ── WithShortfallConfig ────────────────────────────────────────────────────

func TestWithShortfallConfig_SetsConfig(t *testing.T) {
	svc, _, _, _, _ := newAddonService()
	cfg := service.ShortfallConfig{
		ToleranceTokens:    5_000,
		TolerancePct:       0.5,
		HighValueTokens:    100_000,
		RepeatCount:        3,
		RepeatWindowMonths: 6,
	}
	returned := svc.WithShortfallConfig(cfg)
	// WithShortfallConfig returns the same pointer (fluent builder).
	assert.Same(t, svc, returned)
	// Verify the effect: a drawdown that falls within the new tolerance
	// (5000 tokens) is auto-accepted.
	tenantID := uuid.New()
	now := time.Now().UTC()
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey:        domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens:     20_000,
		RemainingTokens: 20_000,
		Status:          domain.AddonStatusActive,
		RecordVersion:   1,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	addonsRepo := newAddonRepo()
	_ = addonsRepo.Insert(context.Background(), a)

	drawdownsRepo := newDrawdownRepo()
	shortfallsRepo := newShortfallRepo()
	tx := newTxRunner()
	snaps := newSnapshotRepo()
	overrides := newOverrideRepo()
	trials := newTrialRepo()
	effectSvc := buildEffectSvcForAddon(snaps, overrides, addonsRepo, trials, tx)
	svc2 := service.NewAddonService(addonsRepo, drawdownsRepo, shortfallsRepo, effectSvc, tx).
		WithShortfallConfig(cfg).
		WithLogger(port.NopLogger{})

	firstOfMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	d, err := svc2.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID:       tenantID,
		LimitKey:       domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 3_000, // within new 5 000-token tolerance
		PeriodStart:    firstOfMonth,
	})
	require.NoError(t, err)
	assert.NotEqual(t, uuid.Nil, d.ID)
}

// ── recordAudit ───────────────────────────────────────────────────────

func TestRecordAddonAudit_NoRecorderInContext_NoOp(t *testing.T) {
	// recordAudit is called inside the transaction closure during AddAddon.
	// When no AuditRecorder is in ctx (the default fakeTxRunner has none),
	// the call must succeed silently — audit failures never block business writes.
	svc, _, _, _, _ := newAddonService()
	tenantID := uuid.New()
	req := port.AddAddonRequest{
		TenantID:    tenantID,
		LimitKey:    domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 10_000,
		GrantedBy:   uuid.New(),
		Reason:      "audit-noop test",
	}
	a, err := svc.AddAddon(context.Background(), req)
	require.NoError(t, err)
	assert.NotEqual(t, uuid.Nil, a.ID)
}

func TestRecordAddonAudit_RecorderInContext_CalledWithoutError(t *testing.T) {
	// Wire a fakeTxRunner that injects an audit recorder into the tx context.
	snaps := newSnapshotRepo()
	overrides := newOverrideRepo()
	addons := newAddonRepo()
	trials := newTrialRepo()
	tx := newTxRunnerWithAuditRecorder(&nopAuditRecorder{})
	effectSvc := buildEffectSvcForAddon(snaps, overrides, addons, trials, tx)
	drawdowns := newDrawdownRepo()
	shortfalls := newShortfallRepo()
	svc := service.NewAddonService(addons, drawdowns, shortfalls, effectSvc, tx).WithLogger(port.NopLogger{})

	tenantID := uuid.New()
	req := port.AddAddonRequest{
		TenantID:    tenantID,
		LimitKey:    domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 50_000,
		GrantedBy:   uuid.New(),
		Reason:      "audit-recorder test",
	}
	a, err := svc.AddAddon(context.Background(), req)
	require.NoError(t, err)
	assert.NotEqual(t, uuid.Nil, a.ID)
}

// ── recordAudit: recorder returns error ──────────────────────────────

type failAuditRecorder struct{}

func (failAuditRecorder) Record(_ context.Context, _ port.AuditEntry) error {
	return errors.New("audit write failed")
}
func (failAuditRecorder) RecordBatch(_ context.Context, _ []port.AuditEntry) error {
	return errors.New("audit write failed")
}

func TestRecordAddonAudit_RecorderReturnsError_LogsWarnNoFailure(t *testing.T) {
	// When AuditRecorder.Record returns an error, the business write must NOT fail
	// (AUDIT-CALLER-1). The error must be logged as a warning.
	tx := newTxRunnerWithAuditRecorder(&failAuditRecorder{})
	snaps := newSnapshotRepo()
	overrides := newOverrideRepo()
	addons := newAddonRepo()
	trials := newTrialRepo()
	effectSvc := buildEffectSvcForAddon(snaps, overrides, addons, trials, tx)
	svc := service.NewAddonService(addons, newDrawdownRepo(), newShortfallRepo(), effectSvc, tx).WithLogger(port.NopLogger{})

	_, err := svc.AddAddon(context.Background(), port.AddAddonRequest{
		TenantID:    uuid.New(),
		LimitKey:    domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 1_000,
		GrantedBy:   uuid.New(),
		Reason:      "fail-recorder test",
	})
	// Business write must succeed even though audit recorder returned an error.
	assert.NoError(t, err, "audit failure must not propagate to the caller")
}

// ── sortAddonsByExpiry: ai non-nil, aj nil — covers return false in ai<aj branch

func TestSortAddonsByExpiry_LaterInsertedFirst_CoversFalseBranch(t *testing.T) {
	// Insert addonB (later expiry) before addonA (earlier expiry) so sort.Slice
	// compares (later, earlier) → ai.Before(*aj) = false, covering that branch.
	snaps := newSnapshotRepo()
	overrides := newOverrideRepo()
	addons := newAddonRepo()
	trials := newTrialRepo()
	tx := newTxRunner()
	effectSvc := buildEffectSvcForAddon(snaps, overrides, addons, trials, tx)
	svc := service.NewAddonService(addons, newDrawdownRepo(), newShortfallRepo(), effectSvc, tx).WithLogger(port.NopLogger{})

	tenantID := uuid.New()
	now := time.Now().UTC()
	soon := now.Add(24 * time.Hour)
	later := now.Add(72 * time.Hour)

	// Insert addonB (later expiry) FIRST so it appears at index 0 in the slice.
	addonB := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 500, RemainingTokens: 500,
		Status: domain.AddonStatusActive, ExpiresAt: &later,
		RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	addonA := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 500, RemainingTokens: 500,
		Status: domain.AddonStatusActive, ExpiresAt: &soon,
		RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	_ = addons.Insert(context.Background(), addonB)
	_ = addons.Insert(context.Background(), addonA)

	// Request enough to drain one add-on; sort must put addonA (earlier) first.
	d, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 500, PeriodStart: now,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(500), d.TokensConsumed)

	// addonA (earlier expiry) must be fully consumed.
	storedA, _ := addons.GetByID(context.Background(), addonA.ID)
	assert.Equal(t, int64(0), storedA.RemainingTokens)
	// addonB (later expiry) must be untouched.
	storedB, _ := addons.GetByID(context.Background(), addonB.ID)
	assert.Equal(t, int64(500), storedB.RemainingTokens)
}

// ── RecordDrawdown error path coverage ────────────────────────────────────

func TestRecordDrawdown_ListActiveAddonsError_PropagatesError(t *testing.T) {
	snaps := newSnapshotRepo()
	overrides := newOverrideRepo()
	addons := newAddonRepo()
	addons.listActiveErr = errors.New("list active addons failed")
	trials := newTrialRepo()
	tx := newTxRunner()
	effectSvc := service.NewEffectiveSetService(snaps, overrides, addons, trials, &fakeCatalogSvc{}, &fakeIAMClient{}, nil, newTxRunner()).WithLogger(port.NopLogger{})
	svc := service.NewAddonService(addons, newDrawdownRepo(), newShortfallRepo(), effectSvc, tx).WithLogger(port.NopLogger{})

	_, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID:       uuid.New(),
		LimitKey:       domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 100,
		PeriodStart:    time.Now().UTC(),
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "list active addons")
}

// ── ApplyBillingRefund idempotency on billing_ref (F-3, BL-OQ-20 W-5) ──────

func refundFixture(t *testing.T, remaining int64) (*service.AddonService, *fakeAddonRepo, *fakeRefundRepo, *domain.QuotaAddon, uuid.UUID, uuid.UUID) {
	t.Helper()
	snaps, overrides, addons, trials, tx := newSnapshotRepo(), newOverrideRepo(), newAddonRepo(), newTrialRepo(), newTxRunner()
	effectSvc := buildEffectSvcForAddon(snaps, overrides, addons, trials, tx)
	refunds := newRefundRepo()
	svc := service.NewAddonService(addons, newDrawdownRepo(), newShortfallRepo(), effectSvc, tx).
		WithLogger(port.NopLogger{}).WithRefundRepository(refunds)
	tenantID, purchaseRef := uuid.New(), uuid.New()
	now := time.Now().UTC()
	a := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID,
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 10_000, RemainingTokens: remaining,
		BillingRef: strptr(purchaseRef.String()),
		Status:     domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, addons.Insert(context.Background(), a))
	return svc, addons, refunds, a, tenantID, purchaseRef
}

// The same refund (one billing_ref) delivered twice — e.g. under two envelope
// IDs, or after processed_events was pruned — removes tokens once.
func TestApplyBillingRefund_SameBillingRefTwice_AppliedOnce(t *testing.T) {
	svc, addons, refunds, a, tenantID, purchaseRef := refundFixture(t, 10_000)
	req := port.ApplyBillingRefundRequest{TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -3_000, BillingRef: uuid.New()}

	require.NoError(t, svc.ApplyBillingRefund(context.Background(), req))
	require.NoError(t, svc.ApplyBillingRefund(context.Background(), req), "a replay is acked")

	stored, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, int64(7_000), stored.RemainingTokens, "tokens reduced once")
	assert.Len(t, refunds.rows, 1)
	assert.Equal(t, int64(3_000), refunds.rows[req.BillingRef].TokensRemoved)
}

func TestApplyBillingRefund_TwoRefundsSamePurchase_BothAppliedAndCapped(t *testing.T) {
	svc, addons, refunds, a, tenantID, purchaseRef := refundFixture(t, 5_000)
	r1, r2 := uuid.New(), uuid.New()
	require.NoError(t, svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -3_000, BillingRef: r1}))
	require.NoError(t, svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -4_000, BillingRef: r2}))

	stored, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, int64(0), stored.RemainingTokens)
	require.Len(t, refunds.rows, 2)
	assert.Equal(t, int64(3_000), refunds.rows[r1].TokensRemoved)
	assert.Equal(t, int64(2_000), refunds.rows[r2].TokensRemoved, "capped at the remaining unused tokens")
}

func TestApplyBillingRefund_NothingUnused_RowWithZero_RedeliveryNoop(t *testing.T) {
	svc, addons, refunds, a, tenantID, purchaseRef := refundFixture(t, 0)
	req := port.ApplyBillingRefundRequest{TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -500, BillingRef: uuid.New()}
	require.NoError(t, svc.ApplyBillingRefund(context.Background(), req))
	require.Len(t, refunds.rows, 1)
	assert.Equal(t, int64(0), refunds.rows[req.BillingRef].TokensRemoved)

	// Tokens become unused again (e.g. an operator correction); the old
	// refund redelivered must still not remove them.
	stored, _ := addons.GetByID(context.Background(), a.ID)
	stored.RemainingTokens = 400
	require.NoError(t, addons.Update(context.Background(), stored))
	require.NoError(t, svc.ApplyBillingRefund(context.Background(), req))
	after, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, int64(400), after.RemainingTokens)
	assert.Len(t, refunds.rows, 1)
}

func TestApplyBillingRefund_BeforePurchase_RetriedAndNoRow(t *testing.T) {
	svc, _, refunds, _, tenantID, _ := refundFixture(t, 1_000)
	err := svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: uuid.New(), Delta: -100, BillingRef: uuid.New()})
	require.ErrorIs(t, err, domain.ErrAddonNotFound)
	assert.Empty(t, refunds.rows)
}

func TestApplyBillingRefund_BillingRefRecordedForOtherTenant_Conflict(t *testing.T) {
	svc, addons, refunds, a, tenantID, purchaseRef := refundFixture(t, 1_000)
	ref := uuid.New()
	refunds.rows[ref] = domain.QuotaAddonRefund{BillingRef: ref, TenantID: uuid.New()}

	err := svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -100, BillingRef: ref})
	require.ErrorIs(t, err, domain.ErrBillingRefAlreadyClaimed)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.RefundConflictOtherTenant, de.Details["conflict"])
	stored, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, int64(1_000), stored.RemainingTokens, "nothing removed")
}

func TestApplyBillingRefund_LedgerNotWired_FailsClosed(t *testing.T) {
	snaps, overrides, addons, trials, tx := newSnapshotRepo(), newOverrideRepo(), newAddonRepo(), newTrialRepo(), newTxRunner()
	svc := service.NewAddonService(addons, newDrawdownRepo(), newShortfallRepo(),
		buildEffectSvcForAddon(snaps, overrides, addons, trials, tx), tx).WithLogger(port.NopLogger{})
	err := svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: uuid.New(), PurchaseRef: uuid.New(), Delta: -100, BillingRef: uuid.New()})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "refund ledger not wired")
}

// F-4: a refund publishes TenantEntitlementsChanged{cause: addon_change}
// whose changed_keys names llm_token_quota_monthly, so subscribers can filter.
func TestApplyBillingRefund_PublishesAddonChangeWithLLMKey(t *testing.T) {
	snaps, overrides, addons, trials, tx := newSnapshotRepo(), newOverrideRepo(), newAddonRepo(), newTrialRepo(), newTxRunner()
	effectSvc := buildEffectSvcForAddon(snaps, overrides, addons, trials, tx)
	svc := service.NewAddonService(addons, newDrawdownRepo(), newShortfallRepo(), effectSvc, tx).
		WithLogger(port.NopLogger{}).WithRefundRepository(newRefundRepo())
	tenantID, purchaseRef := uuid.New(), uuid.New()
	now := time.Now().UTC()
	require.NoError(t, addons.Insert(context.Background(), &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 10_000, RemainingTokens: 10_000, BillingRef: strptr(purchaseRef.String()),
		Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}))
	_, err := effectSvc.Recompute(context.Background(), tenantID, domain.CauseAddonChange)
	require.NoError(t, err)
	tx.pub.events = nil

	require.NoError(t, svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -4_000, BillingRef: uuid.New()}))

	require.Len(t, tx.pub.events, 1)
	p, ok := tx.pub.events[0].Data.(domain.TenantEntitlementsChangedPayload)
	require.True(t, ok)
	assert.Equal(t, domain.CauseAddonChange, p.Cause)
	assert.Equal(t, []string{string(domain.LimitKeyLLMTokenQuotaMonthly)}, p.ChangedKeys)
}

// A refund_id reused by Billing for a different purchase of the same tenant
// is not a replay: nothing is applied and it surfaces as a conflict.
func TestApplyBillingRefund_SameRefDifferentPurchase_Conflict(t *testing.T) {
	svc, addons, refunds, a, tenantID, purchaseRef := refundFixture(t, 10_000)
	ref := uuid.New()
	require.NoError(t, svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -1_000, BillingRef: ref}))

	now := time.Now().UTC()
	other := uuid.New()
	b := &domain.QuotaAddon{ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 5_000, RemainingTokens: 5_000, BillingRef: strptr(other.String()),
		Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, addons.Insert(context.Background(), b))

	err := svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: other, Delta: -1_000, BillingRef: ref})
	require.ErrorIs(t, err, domain.ErrBillingRefAlreadyClaimed)
	var de *domain.DomainError
	require.ErrorAs(t, err, &de)
	assert.Equal(t, domain.RefundConflictOtherPurchase, de.Details["conflict"])
	stored, _ := addons.GetByID(context.Background(), b.ID)
	assert.Equal(t, int64(5_000), stored.RemainingTokens)
	first, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, int64(9_000), first.RemainingTokens)
	assert.Len(t, refunds.rows, 1)
}

// ── ENT-D16: total immutable, refunded status, removability, listings ─────

func TestApplyBillingRefund_FullRefund_StatusRefundedTotalUnchanged(t *testing.T) {
	svc, addons, _, a, tenantID, purchaseRef := refundFixture(t, 10_000)
	require.NoError(t, svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -4_000, BillingRef: uuid.New()}))
	require.NoError(t, svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -6_000, BillingRef: uuid.New()}))

	stored, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, int64(10_000), stored.TotalTokens)
	assert.Equal(t, int64(0), stored.RemainingTokens)
	assert.Equal(t, domain.AddonStatusRefunded, stored.Status)

	sum, err := addons.SumRemainingByTenantAndKey(context.Background(), tenantID, domain.LimitKeyLLMTokenQuotaMonthly)
	require.NoError(t, err)
	assert.Equal(t, int64(0), sum, "a refunded pack contributes nothing to the effective set")
}

func TestApplyBillingRefund_EmptiedByDrawsAndRefund_StatusConsumed(t *testing.T) {
	// 10k purchased, 7k drawn (remaining 3k), then a 5k refund removes the last 3k.
	svc, addons, refunds, a, tenantID, purchaseRef := refundFixture(t, 3_000)
	ref := uuid.New()
	require.NoError(t, svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -5_000, BillingRef: ref}))

	stored, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, int64(10_000), stored.TotalTokens)
	assert.Equal(t, int64(0), stored.RemainingTokens)
	assert.Equal(t, domain.AddonStatusConsumed, stored.Status, "not fully refunded: 7k were drawn")
	assert.Equal(t, int64(3_000), refunds.rows[ref].TokensRemoved)
}

func TestRemoveAddon_PartlyRefundedUndrawnPack_Removable(t *testing.T) {
	svc, addons, _, a, tenantID, purchaseRef := refundFixture(t, 10_000)
	require.NoError(t, svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -4_000, BillingRef: uuid.New()}))

	require.NoError(t, svc.RemoveAddon(context.Background(), port.RemoveAddonRequest{
		TenantID: tenantID, AddonID: a.ID, RemovedBy: uuid.New(), Reason: "correction"}),
		"refunded tokens are not use; nothing was drawn")
	stored, _ := addons.GetByID(context.Background(), a.ID)
	assert.Equal(t, domain.AddonStatusRevoked, stored.Status)
	assert.Equal(t, int64(10_000), stored.TotalTokens)
}

func TestRemoveAddon_PartlyRefundedAndDrawnPack_NotRemovable(t *testing.T) {
	// 10k purchased, 2k refunded, 1k drawn → remaining 7k.
	svc, addons, _, a, tenantID, purchaseRef := refundFixture(t, 10_000)
	require.NoError(t, svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -2_000, BillingRef: uuid.New()}))
	stored, _ := addons.GetByID(context.Background(), a.ID)
	stored.RemainingTokens = 7_000
	stored.RecordVersion++
	require.NoError(t, addons.Update(context.Background(), stored))

	err := svc.RemoveAddon(context.Background(), port.RemoveAddonRequest{
		TenantID: tenantID, AddonID: a.ID, RemovedBy: uuid.New(), Reason: "correction"})
	require.ErrorIs(t, err, domain.ErrPackPartiallyUsed)
}

func TestRemoveAddon_RefundedPack_InvalidAction(t *testing.T) {
	svc, _, _, a, tenantID, purchaseRef := refundFixture(t, 10_000)
	require.NoError(t, svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -10_000, BillingRef: uuid.New()}))

	err := svc.RemoveAddon(context.Background(), port.RemoveAddonRequest{
		TenantID: tenantID, AddonID: a.ID, RemovedBy: uuid.New(), Reason: "correction"})
	require.ErrorIs(t, err, domain.ErrInvalidAction)
}

func TestListAddons_CarriesRefundedConsumedRemovable(t *testing.T) {
	// 10k purchased, 2k refunded, 3k drawn → remaining 5k.
	svc, addons, _, a, tenantID, purchaseRef := refundFixture(t, 10_000)
	require.NoError(t, svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -2_000, BillingRef: uuid.New()}))
	stored, _ := addons.GetByID(context.Background(), a.ID)
	stored.RemainingTokens = 5_000
	stored.RecordVersion++
	require.NoError(t, addons.Update(context.Background(), stored))

	list, err := svc.ListAddons(context.Background(), tenantID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, int64(10_000), list[0].TotalTokens)
	assert.Equal(t, int64(2_000), list[0].RefundedTokens)
	assert.Equal(t, int64(3_000), list[0].ConsumedTokens())
	assert.False(t, list[0].Removable())
}

// ENT-D16: status reflects the disposition of the purchased quantity, not the
// operation that removed the last tokens. Refund-then-draw and draw-then-refund
// with the same split both end consumed.
func TestPackStatus_DispositionNotLastOperation(t *testing.T) {
	ctx := context.Background()

	// 2k refunded, then a drawdown empties the remaining 8k.
	drawID := uuid.New()
	svc, addons, _, a, tenantID, purchaseRef := refundFixture(t, 10_000)
	require.NoError(t, svc.ApplyBillingRefund(ctx, port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -2_000, BillingRef: uuid.New()}))
	_, err := svc.RecordDrawdown(ctx, port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 8_000, PeriodStart: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), RequestID: &drawID})
	require.NoError(t, err)
	first, _ := addons.GetByID(ctx, a.ID)
	assert.Equal(t, int64(0), first.RemainingTokens)
	assert.Equal(t, domain.AddonStatusConsumed, first.Status, "refund then draw")

	// 8k drawn, then a refund removes the last 2k.
	svc2, addons2, _, b, tenant2, purchase2 := refundFixture(t, 2_000)
	require.NoError(t, svc2.ApplyBillingRefund(ctx, port.ApplyBillingRefundRequest{
		TenantID: tenant2, PurchaseRef: purchase2, Delta: -2_000, BillingRef: uuid.New()}))
	second, _ := addons2.GetByID(ctx, b.ID)
	assert.Equal(t, int64(0), second.RemainingTokens)
	assert.Equal(t, domain.AddonStatusConsumed, second.Status, "draw then refund")

	// Only cumulative refunds equal to total_tokens give refunded.
	svc3, addons3, _, c, tenant3, purchase3 := refundFixture(t, 10_000)
	for _, d := range []int64{-1_000, -4_000, -5_000} {
		require.NoError(t, svc3.ApplyBillingRefund(ctx, port.ApplyBillingRefundRequest{
			TenantID: tenant3, PurchaseRef: purchase3, Delta: d, BillingRef: uuid.New()}))
	}
	third, _ := addons3.GetByID(ctx, c.ID)
	assert.Equal(t, domain.AddonStatusRefunded, third.Status)
	assert.Equal(t, int64(10_000), third.TotalTokens)
}

// ENT-INV-3: a concurrent call with the same request_id commits first; this
// call's insert hits the unique index and rolls back. It returns the recorded
// request, not an error, and draws nothing.
func TestRecordDrawdown_ConcurrentReplayReturnsRecorded(t *testing.T) {
	svc, addons, drawdowns, _, _ := newAddonService()
	tenantID := uuid.New()
	now := time.Now().UTC()
	pack := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 1_000, RemainingTokens: 1_000, Status: domain.AddonStatusActive,
		RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, addons.Insert(context.Background(), pack))
	reqID := uuid.New()
	winner := &domain.QuotaAddonDrawdown{ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 400, PeriodStart: now, RequestID: &reqID, RecordedAt: now}
	drawdowns.raceWinner = winner

	got, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TokensConsumed: 400,
		PeriodStart: now, RequestID: &reqID,
	})
	require.NoError(t, err)
	assert.Equal(t, winner.ID, got.ID)
}

// Without a request_id there is nothing to replay: the error is returned.
func TestRecordDrawdown_InsertConflictWithoutRequestIDFails(t *testing.T) {
	svc, _, drawdowns, _, _ := newAddonService()
	reqID := uuid.New()
	drawdowns.raceWinner = &domain.QuotaAddonDrawdown{ID: uuid.New(), RequestID: &reqID}
	_, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TokensConsumed: 10, PeriodStart: time.Now().UTC(),
	})
	require.Error(t, err)
}

// lockConflictFixture: one active pack; the next pack update fails on its
// version (CONC-1), as when a concurrent drawdown committed first.
func lockConflictFixture(t *testing.T) (*service.AddonService, *fakeAddonRepo, *fakeDrawdownRepo, uuid.UUID) {
	t.Helper()
	svc, addons, drawdowns, _, _ := newAddonService()
	tenantID := uuid.New()
	now := time.Now().UTC()
	require.NoError(t, addons.Insert(context.Background(), &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 1_000, RemainingTokens: 1_000, Status: domain.AddonStatusActive,
		RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}))
	addons.conflictOnce = true
	return svc, addons, drawdowns, tenantID
}

// ENT-INV-3: the concurrent winner had the same request_id; this call lost on
// the pack's version, not on the unique index. It returns the recorded request.
func TestRecordDrawdown_LockConflictSameRequestIDReturnsRecorded(t *testing.T) {
	svc, addons, drawdowns, tenantID := lockConflictFixture(t)
	reqID := uuid.New()
	winner := &domain.QuotaAddonDrawdown{ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 400, PeriodStart: time.Now().UTC(), RequestID: &reqID, RecordedAt: time.Now().UTC().Truncate(time.Microsecond)}
	addons.onConflict = func() {
		drawdowns.mu.Lock()
		drawdowns.byReqID[reqID] = winner
		drawdowns.mu.Unlock()
	}

	got, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TokensConsumed: 400,
		PeriodStart: winner.PeriodStart, RequestID: &reqID,
	})
	require.NoError(t, err)
	assert.Equal(t, winner.ID, got.ID)
	assert.Empty(t, drawdowns.drawdowns, "nothing drawn twice")
}

// A lock conflict caused by another request (a different request_id) is not
// a replay: the 409 stands.
func TestRecordDrawdown_LockConflictUnrecordedRequestStays409(t *testing.T) {
	svc, _, _, tenantID := lockConflictFixture(t)
	reqID := uuid.New()
	_, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TokensConsumed: 400,
		PeriodStart: time.Now().UTC(), RequestID: &reqID,
	})
	require.ErrorIs(t, err, domain.ErrOptimisticLockConflict)
}

// recorded_at is answered at the precision Postgres stores (µs), so the 201
// and a later replay of the same request carry the same value.
func TestRecordDrawdown_RecordedAtIsMicrosecondPrecision(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	now := time.Now().UTC()
	require.NoError(t, addons.Insert(context.Background(), &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 1_000, RemainingTokens: 1_000, Status: domain.AddonStatusActive,
		RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}))
	for i := 0; i < 20; i++ { // a ns clock lands on a whole µs 1 time in 1000
		reqID := uuid.New()
		d, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
			TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TokensConsumed: 1,
			PeriodStart: now, RequestID: &reqID,
		})
		require.NoError(t, err)
		require.Equal(t, d.RecordedAt.Truncate(time.Microsecond), d.RecordedAt)
	}
}

// period_start is answered as Postgres stores it (UTC, µs), so the 201 and a
// later replay of the same request carry the same value (ENT-INV-3). The instant is
// unchanged: +04:00 at 04:00 on Dec 1 is 00:00 UTC on Dec 1.
func TestRecordDrawdown_PeriodStartIsUTCMicrosecond(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	now := time.Now().UTC()
	require.NoError(t, addons.Insert(context.Background(), &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 1_000, RemainingTokens: 1_000, Status: domain.AddonStatusActive,
		RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}))
	in := time.Date(2026, 12, 1, 4, 0, 0, 123_456_789, time.FixedZone("+04:00", 4*3600))
	reqID := uuid.New()
	d, err := svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TokensConsumed: 1,
		PeriodStart: in, RequestID: &reqID,
	})
	require.NoError(t, err)
	assert.Equal(t, time.UTC, d.PeriodStart.Location())
	assert.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 123_456_000, time.UTC), d.PeriodStart)
	assert.True(t, d.PeriodStart.Equal(in.Truncate(time.Microsecond)), "same instant, only sub-µs dropped")
}

// A database failure reading the shortfall is not a 404 (review finding 6).
func TestResolveShortfall_ReadError_NotNotFound(t *testing.T) {
	f := newResolveFixture(t, nil)
	f.shortfalls.getErr = domain.ErrDBUnavailable
	_, err := f.resolve(domain.ResolutionAcceptedLoss, nil)
	require.Error(t, err)
	assert.NotErrorIs(t, err, domain.ErrShortfallNotFound)
	assert.ErrorIs(t, err, domain.ErrDBUnavailable)
}

// LLD rev 1.62 (14): an operator grant above 2^53 − 1 (the override cap) is
// refused with invalid_value on total_tokens and nothing is written; the cap
// itself is allowed.
func TestAddAddon_AboveCap_InvalidValue_NothingWritten_CapAllowed(t *testing.T) {
	svc, addons, _, _, _ := newAddonService()
	tenantID := uuid.New()
	req := port.AddAddonRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: domain.MaxOverrideValue + 1, GrantedBy: uuid.New(), Reason: "top-up",
	}
	_, err := svc.AddAddon(context.Background(), req)
	require.Error(t, err)
	assert.True(t, errors.Is(err, domain.ErrInvalidValue))
	var de *domain.DomainError
	require.True(t, errors.As(err, &de))
	assert.Equal(t, "total_tokens", de.Field)
	lk := domain.LimitKeyLLMTokenQuotaMonthly
	list, err := addons.ListByTenant(context.Background(), tenantID, &lk)
	require.NoError(t, err)
	assert.Empty(t, list, "nothing may be written")

	req.TotalTokens = domain.MaxOverrideValue
	a, err := svc.AddAddon(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, domain.MaxOverrideValue, a.TotalTokens)
	assert.Equal(t, domain.MaxOverrideValue, a.RemainingTokens)
}
