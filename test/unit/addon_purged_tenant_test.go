package unit_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

// T-1 (Commercial open-items hand-off, 29 Nov 2026): a Billing add-on event
// for a tenant purged meanwhile is acked, not dead-lettered, and never leaves
// an active pack behind (E-9, P-5a).

func addonSvcWithSub(t *testing.T, sub func(uuid.UUID) (*port.TenantSubscription, error)) (*service.AddonService, *fakeAddonRepo, *capturingAuditRecorder) {
	t.Helper()
	rec := &capturingAuditRecorder{}
	addons := newAddonRepo()
	tx := newTxRunnerWithAuditRecorder(rec)
	iam := &fakeIAMClient{fetchSubFn: func(_ context.Context, id uuid.UUID) (*port.TenantSubscription, error) { return sub(id) }}
	catalog := &fakeCatalogSvc{getPlanFn: func(_ context.Context, code string) (*domain.Plan, error) { return samplePlan(code), nil }}
	effectSvc := service.NewEffectiveSetService(newSnapshotRepo(), newOverrideRepo(), addons, newTrialRepo(), catalog, iam, nil, tx).
		WithLogger(port.NopLogger{})
	svc := service.NewAddonService(addons, newDrawdownRepo(), newShortfallRepo(), effectSvc, tx).
		WithLogger(port.NopLogger{}).WithRefundRepository(newRefundRepo())
	return svc, addons, rec
}

func purchaseReq(tenantID uuid.UUID) port.ApplyBillingPurchaseRequest {
	return port.ApplyBillingPurchaseRequest{
		TenantID: tenantID, Resource: "llm_tokens", Delta: 500_000,
		BillingRef: uuid.NewString(), PurchasedAt: time.Now().UTC(),
	}
}

func onlyPack(t *testing.T, addons *fakeAddonRepo, tenantID uuid.UUID) domain.QuotaAddon {
	t.Helper()
	packs, err := addons.ListByTenant(context.Background(), tenantID, nil)
	require.NoError(t, err)
	require.Len(t, packs, 1)
	return packs[0]
}

func TestApplyBillingPurchase_TenantPurged_NotFound_AckedAndForfeited(t *testing.T) {
	svc, addons, rec := addonSvcWithSub(t, func(uuid.UUID) (*port.TenantSubscription, error) {
		return nil, domain.ErrTenantNotFound
	})
	tenantID := uuid.New()
	require.NoError(t, svc.ApplyBillingPurchase(context.Background(), purchaseReq(tenantID)), "acked, not retried")

	p := onlyPack(t, addons, tenantID)
	assert.Equal(t, domain.AddonStatusForfeited, p.Status)
	assert.Zero(t, p.RemainingTokens)
	require.Len(t, rec.entries, 1)
	assert.Equal(t, "billing.token_addon.revoked", rec.entries[0].EntryType)
	assert.Equal(t, "tenant_purged", rec.entries[0].Metadata["reason"])
}

func TestApplyBillingPurchase_TenantNotFound_ForfeitsOnlyThisEventsPack(t *testing.T) {
	svc, addons, rec := addonSvcWithSub(t, func(uuid.UUID) (*port.TenantSubscription, error) {
		return nil, domain.ErrTenantNotFound
	})
	tenantID := uuid.New()
	now := time.Now().UTC()
	exp := now.AddDate(1, 0, 0)
	older := &domain.QuotaAddon{ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 100_000, RemainingTokens: 40_000, Status: domain.AddonStatusActive,
		ExpiresAt: &exp, RecordVersion: 1, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, addons.Insert(context.Background(), older))

	req := purchaseReq(tenantID)
	require.NoError(t, svc.ApplyBillingPurchase(context.Background(), req))

	o, _ := addons.GetByID(context.Background(), older.ID)
	assert.Equal(t, domain.AddonStatusActive, o.Status, "other packs are left to the purge (E-9)")
	assert.Equal(t, int64(40_000), o.RemainingTokens)
	p, err := addons.GetByBillingRef(context.Background(), tenantID, req.BillingRef)
	require.NoError(t, err)
	assert.Equal(t, domain.AddonStatusForfeited, p.Status)
	assert.Len(t, rec.entries, 1)

	// Replay: idempotent, no second audit entry.
	require.NoError(t, svc.ApplyBillingPurchase(context.Background(), req))
	assert.Len(t, rec.entries, 1)
}

func TestApplyBillingPurchase_ActiveTenant_PackStaysActive(t *testing.T) {
	svc, addons, rec := addonSvcWithSub(t, func(id uuid.UUID) (*port.TenantSubscription, error) {
		return sampleSub(id, "pro", "trial"), nil
	})
	tenantID := uuid.New()
	require.NoError(t, svc.ApplyBillingPurchase(context.Background(), purchaseReq(tenantID)))
	p := onlyPack(t, addons, tenantID)
	assert.Equal(t, domain.AddonStatusActive, p.Status)
	assert.Equal(t, int64(500_000), p.RemainingTokens)
	assert.Empty(t, rec.entries)
}

func TestApplyBillingPurchase_OtherRecomputeError_StillRetries(t *testing.T) {
	svc, _, _ := addonSvcWithSub(t, func(uuid.UUID) (*port.TenantSubscription, error) {
		return nil, errors.New("iam unavailable")
	})
	err := svc.ApplyBillingPurchase(context.Background(), purchaseReq(uuid.New()))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "event will retry")
}

func TestApplyBillingRefund_TenantPurged_Acked(t *testing.T) {
	svc, addons, _ := addonSvcWithSub(t, func(uuid.UUID) (*port.TenantSubscription, error) {
		return nil, fmt.Errorf("iam: %w", domain.ErrTenantNotFound)
	})
	tenantID, purchaseRef := uuid.New(), uuid.New()
	now := time.Now().UTC()
	ref := purchaseRef.String()
	require.NoError(t, addons.Insert(context.Background(), &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 10_000, RemainingTokens: 0, BillingRef: &ref,
		Status: domain.AddonStatusForfeited, RecordVersion: 2, CreatedAt: now, UpdatedAt: now,
	}))
	err := svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: tenantID, PurchaseRef: purchaseRef, Delta: -3_000, BillingRef: uuid.New(),
	})
	require.NoError(t, err, "a refund for a purged tenant is acked")
	assert.Equal(t, domain.AddonStatusForfeited, onlyPack(t, addons, tenantID).Status)
}

// A refund whose purchase never reached us: acked only when Core no longer
// knows the tenant; for a known tenant it keeps retrying (purchase may be late).
func TestApplyBillingRefund_NoPack_TenantUnknown_Acked(t *testing.T) {
	svc, _, rec := addonSvcWithSub(t, func(uuid.UUID) (*port.TenantSubscription, error) {
		return nil, domain.ErrTenantNotFound
	})
	err := svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: uuid.New(), PurchaseRef: uuid.New(), Delta: -3_000, BillingRef: uuid.New(),
	})
	require.NoError(t, err)
	assert.Empty(t, rec.entries)
}

func TestApplyBillingRefund_NoPack_TenantKnown_StillRetries(t *testing.T) {
	svc, _, _ := addonSvcWithSub(t, func(id uuid.UUID) (*port.TenantSubscription, error) {
		return sampleSub(id, "pro", "active"), nil
	})
	err := svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: uuid.New(), PurchaseRef: uuid.New(), Delta: -3_000, BillingRef: uuid.New(),
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, domain.ErrAddonNotFound)
}

func TestApplyBillingRefund_NoPack_CoreUnavailable_StillRetries(t *testing.T) {
	svc, _, _ := addonSvcWithSub(t, func(uuid.UUID) (*port.TenantSubscription, error) {
		return nil, errors.New("iam unavailable")
	})
	err := svc.ApplyBillingRefund(context.Background(), port.ApplyBillingRefundRequest{
		TenantID: uuid.New(), PurchaseRef: uuid.New(), Delta: -3_000, BillingRef: uuid.New(),
	})
	assert.ErrorIs(t, err, domain.ErrAddonNotFound)
}
