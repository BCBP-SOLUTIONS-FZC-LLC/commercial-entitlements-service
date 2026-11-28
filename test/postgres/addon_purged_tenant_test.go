//go:build integration

// T-1 — a Billing purchase event for a tenant Core no longer knows (purged)
// commits inside the real inbox transaction as a forfeited pack and is acked.
package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

type purgedIAM struct{ refundIAM }

func (purgedIAM) FetchTenantSubscription(context.Context, uuid.UUID) (*port.TenantSubscription, error) {
	return nil, domain.ErrTenantNotFound
}

func TestT1_PurchaseForPurgedTenant_ForfeitedAndAcked(t *testing.T) {
	t.Parallel()
	appPool, _, _, tenantID := setupTestDB(t)
	tx := pgadapter.NewTxRunner(appPool, idempotencyNoopPublisher{})
	addons := pgadapter.NewAddonRepository(appPool)
	effectSvc := service.NewEffectiveSetService(pgadapter.NewSnapshotRepository(appPool), pgadapter.NewOverrideRepository(appPool),
		addons, pgadapter.NewTrialRepository(appPool), refundCatalog{}, purgedIAM{}, nil, tx).WithLogger(port.NopLogger{})
	svc := service.NewAddonService(addons, pgadapter.NewDrawdownRepository(appPool), pgadapter.NewShortfallRepository(appPool), effectSvc, tx).
		WithLogger(port.NopLogger{}).WithRefundRepository(pgadapter.NewRefundRepository(appPool))
	inbox, err := pgadapter.NewIdempotencyRepository(appPool, idempotencyNoopPublisher{}, "billing-entitlements-q")
	require.NoError(t, err)

	ctx := withTenant(context.Background(), tenantID)
	req := port.ApplyBillingPurchaseRequest{TenantID: tenantID, Resource: "llm_tokens", Delta: 500_000,
		BillingRef: uuid.NewString(), PurchasedAt: time.Now().UTC()}
	deliver := func() error {
		_, err := inbox.ProcessOnce(ctx, uuid.NewString(), "TenantQuotaAddOnChanged", func(txCtx context.Context) error {
			return svc.ApplyBillingPurchase(txCtx, req)
		})
		return err
	}

	require.NoError(t, deliver(), "acked, not dead-lettered")
	packs, err := addons.ListByTenant(ctx, tenantID, nil)
	require.NoError(t, err)
	require.Len(t, packs, 1)
	assert.Equal(t, domain.AddonStatusForfeited, packs[0].Status)
	assert.Zero(t, packs[0].RemainingTokens)

	// A replay under a new envelope is idempotent on billing_ref: still one forfeited pack.
	require.NoError(t, deliver())
	packs, err = addons.ListByTenant(ctx, tenantID, nil)
	require.NoError(t, err)
	require.Len(t, packs, 1)
	assert.Equal(t, domain.AddonStatusForfeited, packs[0].Status)
}

func TestT1_RefundWithoutPack_UnknownTenant_Acked(t *testing.T) {
	t.Parallel()
	appPool, seed, _, tenantID := setupTestDB(t)
	tx := pgadapter.NewTxRunner(appPool, idempotencyNoopPublisher{})
	addons := pgadapter.NewAddonRepository(appPool)
	effectSvc := service.NewEffectiveSetService(pgadapter.NewSnapshotRepository(appPool), pgadapter.NewOverrideRepository(appPool),
		addons, pgadapter.NewTrialRepository(appPool), refundCatalog{}, purgedIAM{}, nil, tx).WithLogger(port.NopLogger{})
	svc := service.NewAddonService(addons, pgadapter.NewDrawdownRepository(appPool), pgadapter.NewShortfallRepository(appPool), effectSvc, tx).
		WithLogger(port.NopLogger{}).WithRefundRepository(pgadapter.NewRefundRepository(appPool))
	inbox, err := pgadapter.NewIdempotencyRepository(appPool, idempotencyNoopPublisher{}, "billing-entitlements-q")
	require.NoError(t, err)

	ctx := withTenant(context.Background(), tenantID)
	eventID := uuid.NewString()
	_, err = inbox.ProcessOnce(ctx, eventID, "TenantQuotaAddOnChanged", func(txCtx context.Context) error {
		return svc.ApplyBillingRefund(txCtx, port.ApplyBillingRefundRequest{
			TenantID: tenantID, PurchaseRef: uuid.New(), Delta: -3_000, BillingRef: uuid.New()})
	})
	require.NoError(t, err, "acked, not dead-lettered")

	var claimed int
	require.NoError(t, seed.RunQueryRow(context.Background(), func(r pgcommon.Row) error { return r.Scan(&claimed) },
		`SELECT count(*) FROM processed_events WHERE event_id = $1`, eventID))
	assert.Equal(t, 1, claimed, "the inbox claim committed")
}
