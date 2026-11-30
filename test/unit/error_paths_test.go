package unit_test

// Error paths of the add-on and ceiling services that the behaviour tests
// don't reach: a failing repository or ledger must surface as an error (so the
// caller or the event retries), never as a silent success.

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

var errRepo = errors.New("repository down")

func addonSvcWithRefunds(refunds *fakeRefundRepo) (*service.AddonService, *fakeAddonRepo) {
	addons := newAddonRepo()
	tx := newTxRunner()
	effectSvc := buildEffectSvcForAddon(newSnapshotRepo(), newOverrideRepo(), addons, newTrialRepo(), tx)
	svc := service.NewAddonService(addons, newDrawdownRepo(), newShortfallRepo(), effectSvc, tx).
		WithLogger(port.NopLogger{})
	if refunds != nil {
		svc = svc.WithRefundRepository(refunds)
	}
	return svc, addons
}

func TestListAddons_ListError(t *testing.T) {
	svc, addons := addonSvcWithRefunds(newRefundRepo())
	addons.listErr = errRepo
	_, err := svc.ListAddons(context.Background(), uuid.New())
	assert.ErrorIs(t, err, errRepo)
}

func TestListAddons_RefundLedgerError(t *testing.T) {
	refunds := newRefundRepo()
	svc, addons := addonSvcWithRefunds(refunds)
	tenantID := uuid.New()
	activePack(t, addons, tenantID)
	refunds.sumErr = errRepo
	_, err := svc.ListAddons(context.Background(), tenantID)
	assert.ErrorIs(t, err, errRepo)
}

func TestRemoveAddon_RefundLedgerError(t *testing.T) {
	refunds := newRefundRepo()
	svc, addons := addonSvcWithRefunds(refunds)
	tenantID := uuid.New()
	a := activePack(t, addons, tenantID)
	refunds.sumErr = errRepo
	err := svc.RemoveAddon(context.Background(), port.RemoveAddonRequest{
		TenantID: tenantID, AddonID: a.ID, RemovedBy: uuid.New(), Reason: "test",
	})
	assert.ErrorIs(t, err, errRepo)
}

func TestForfeitAddonsAtPurge_Errors(t *testing.T) {
	t.Run("list fails", func(t *testing.T) {
		svc, addons := addonSvcWithRefunds(nil)
		addons.listErr = errRepo
		_, err := svc.ForfeitAddonsAtPurge(context.Background(), uuid.New())
		assert.ErrorIs(t, err, errRepo)
	})
	t.Run("update fails", func(t *testing.T) {
		svc, addons := addonSvcWithRefunds(nil)
		tenantID := uuid.New()
		activePack(t, addons, tenantID)
		addons.updateErr = errRepo
		n, err := svc.ForfeitAddonsAtPurge(context.Background(), tenantID)
		assert.ErrorIs(t, err, errRepo)
		assert.Zero(t, n)
	})
	t.Run("inactive packs are skipped", func(t *testing.T) {
		svc, addons := addonSvcWithRefunds(nil)
		tenantID := uuid.New()
		a := activePack(t, addons, tenantID)
		a.Status = domain.AddonStatusExpired
		require.NoError(t, addons.Update(context.Background(), a))
		n, err := svc.ForfeitAddonsAtPurge(context.Background(), tenantID)
		require.NoError(t, err)
		assert.Zero(t, n)
	})
}

func TestApplyBillingRefund_Rejections(t *testing.T) {
	tenantID, purchase, refund := uuid.New(), uuid.New(), uuid.New()
	req := port.ApplyBillingRefundRequest{TenantID: tenantID, PurchaseRef: purchase, BillingRef: refund, Delta: -10}

	svc, addons := addonSvcWithRefunds(newRefundRepo())
	bad := req
	bad.Delta = 0
	assert.Error(t, svc.ApplyBillingRefund(context.Background(), bad), "delta must be negative")
	bad = req
	bad.BillingRef = uuid.Nil
	assert.Error(t, svc.ApplyBillingRefund(context.Background(), bad), "refund id required")

	addons.getBilErr = errRepo
	assert.ErrorIs(t, svc.ApplyBillingRefund(context.Background(), req), errRepo)

	noLedger, _ := addonSvcWithRefunds(nil)
	assert.ErrorContains(t, noLedger.ApplyBillingRefund(context.Background(), req), "refund ledger not wired")
}

func TestComputeTokenCeiling_ResetReadError(t *testing.T) {
	resets := newCounterResetRepo()
	resets.err = errRepo
	v := int64(1000)
	_, _, err := service.ComputeTokenCeiling(context.Background(),
		service.CeilingSources{Drawdowns: newDrawdownRepo(), Resets: resets}, uuid.New(),
		map[domain.LimitKey]domain.LimitValue{domain.LimitKeyLLMTokenQuotaMonthly: {Value: &v}}, ceilingNow)
	assert.ErrorIs(t, err, errRepo)
}

func TestResetConversionCounter_Errors(t *testing.T) {
	tenantID := uuid.New()
	at := ceilingNow.Add(-time.Hour)

	noResets := ceilingSvc(newFakeCache(), newSnapshotRepo(), newDrawdownRepo(), nil, nil)
	assert.ErrorContains(t, noResets.ResetConversionCounter(context.Background(), tenantID, at), "no counter-reset repository")

	failing := newCounterResetRepo()
	failing.err = errRepo
	svc := ceilingSvc(newFakeCache(), newSnapshotRepo(), newDrawdownRepo(), failing, nil)
	assert.ErrorIs(t, svc.ResetConversionCounter(context.Background(), tenantID, at), errRepo)

	// No cache wired: the reset is recorded and nothing else is touched.
	resets := newCounterResetRepo()
	noCache := newEffectSvc(newSnapshotRepo(), newOverrideRepo(), newAddonRepo(), newTrialRepo(), &fakeCatalogSvc{}, &fakeIAMClient{}, nil, newTxRunner()).
		WithLogger(port.NopLogger{}).
		WithCeilingSources(service.CeilingSources{Drawdowns: newDrawdownRepo(), Resets: resets}).
		WithClock(func() time.Time { return ceilingNow })
	require.NoError(t, noCache.ResetConversionCounter(context.Background(), tenantID, at))
	got, err := resets.GetForMonth(context.Background(), tenantID, domain.LimitKeyLLMTokenQuotaMonthly, domain.MonthStart(at))
	require.NoError(t, err)
	assert.NotNil(t, got)
}

// purchasedPack stores an active pack bought through Billing under purchase.
func purchasedPack(t *testing.T, addons *fakeAddonRepo, tenantID, purchase uuid.UUID, remaining int64) *domain.QuotaAddon {
	t.Helper()
	a := activePack(t, addons, tenantID)
	ref := purchase.String()
	a.BillingRef = &ref
	a.RemainingTokens = remaining
	require.NoError(t, addons.Update(context.Background(), a))
	return a
}

func TestApplyBillingRefund_LedgerErrors(t *testing.T) {
	tenantID, purchase := uuid.New(), uuid.New()
	refundReq := func(delta int64) port.ApplyBillingRefundRequest {
		return port.ApplyBillingRefundRequest{TenantID: tenantID, PurchaseRef: purchase, BillingRef: uuid.New(), Delta: delta}
	}

	t.Run("claim fails", func(t *testing.T) {
		refunds := newRefundRepo()
		svc, addons := addonSvcWithRefunds(refunds)
		purchasedPack(t, addons, tenantID, purchase, 500)
		refunds.claimErr = errRepo
		assert.ErrorIs(t, svc.ApplyBillingRefund(context.Background(), refundReq(-10)), errRepo)
	})
	t.Run("replay lookup fails", func(t *testing.T) {
		refunds := newRefundRepo()
		svc, addons := addonSvcWithRefunds(refunds)
		purchasedPack(t, addons, tenantID, purchase, 500)
		req := refundReq(-10)
		require.NoError(t, svc.ApplyBillingRefund(context.Background(), req))
		refunds.getErr = errRepo
		assert.ErrorIs(t, svc.ApplyBillingRefund(context.Background(), req), errRepo, "a redelivery whose lookup fails retries")
	})
	t.Run("sum fails when the refund empties the pack", func(t *testing.T) {
		refunds := newRefundRepo()
		svc, addons := addonSvcWithRefunds(refunds)
		purchasedPack(t, addons, tenantID, purchase, 10)
		refunds.sumErr = errRepo
		assert.ErrorIs(t, svc.ApplyBillingRefund(context.Background(), refundReq(-10)), errRepo)
	})
}

func TestApplyBillingPurchase_ReadError(t *testing.T) {
	svc, addons := addonSvcWithRefunds(newRefundRepo())
	addons.getBilErr = errRepo
	err := svc.ApplyBillingPurchase(context.Background(), port.ApplyBillingPurchaseRequest{
		TenantID: uuid.New(), Resource: "llm_tokens", Delta: 1000,
		BillingRef: uuid.NewString(), PurchasedAt: time.Now().UTC(),
	})
	assert.ErrorIs(t, err, errRepo)
}

func TestOverrideService_HistoryWriteFails(t *testing.T) {
	ctx := context.Background()
	tenantID := uuid.New()
	v := int64(10)

	svc, overrides, _ := newOverrideService()
	overrides.insertHistErr = errRepo
	_, err := svc.SetOverride(ctx, port.SetOverrideRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyTenderLimit, Value: &v, Reason: "r", SetBy: uuid.New(),
	})
	assert.ErrorIs(t, err, errRepo)

	svc, overrides, _ = newOverrideService()
	_, err = svc.SetOverride(ctx, port.SetOverrideRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyTenderLimit, Value: &v, Reason: "r", SetBy: uuid.New(),
	})
	require.NoError(t, err)
	overrides.insertHistErr = errRepo
	err = svc.RemoveOverride(ctx, port.RemoveOverrideRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyTenderLimit, RemovedBy: uuid.New(), Reason: "r",
	})
	assert.ErrorIs(t, err, errRepo)

	svc, overrides, _ = newOverrideService()
	past := time.Now().Add(-time.Hour)
	overrides.expiredList = []domain.Override{{TenantID: tenantID, LimitKey: domain.LimitKeyTenderLimit, Value: &v, ExpiresAt: &past, SetBy: uuid.New()}}
	overrides.insertHistErr = errRepo
	res, err := svc.ExpireDueOverrides(ctx)
	require.NoError(t, err, "one failed override doesn't stop the sweep")
	assert.Equal(t, 1, res.Failed)
}

func TestForgetTenant_Errors(t *testing.T) {
	tenantID := uuid.New()

	snaps := newSnapshotRepo()
	snaps.deleteErr = errRepo
	svc := ceilingSvc(newFakeCache(), snaps, newDrawdownRepo(), nil, nil)
	assert.ErrorIs(t, svc.ForgetTenant(context.Background(), tenantID), errRepo)

	// A failed ceiling delete is logged; the tenant is still forgotten.
	cache := newFakeCache()
	cache.deleteCeilErr = errRepo
	svc = ceilingSvc(cache, newSnapshotRepo(), newDrawdownRepo(), nil, nil)
	assert.NoError(t, svc.ForgetTenant(context.Background(), tenantID))
}
