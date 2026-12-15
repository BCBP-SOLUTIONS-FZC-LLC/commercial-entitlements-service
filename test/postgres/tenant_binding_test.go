//go:build integration

// EC-1 (Usage & Metering contract test, 1 Dec 2026): the server's app pool
// binds app.tenant_id only from the tenant the production code records with
// port.WithTenantID. These tests use that provider (setupProductionGUCDB), the
// app role (NOBYPASSRLS) and no cache, so a read is served from Postgres as on
// a Valkey miss. Before the fix every one of them failed: ENT-I1 answered 404
// and ENT-I3 500.
package postgres_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"

	httpadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/inbound/http"
	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

type bindingEnv struct {
	srv    *httptest.Server
	snaps  *pgadapter.SnapshotRepository
	addons *pgadapter.AddonRepository
	svc    *service.AddonService
	inbox  *pgadapter.IdempotencyRepository
}

func newBindingEnv(t *testing.T) *bindingEnv {
	t.Helper()
	appPool, _, _, _ := setupProductionGUCDB(t)
	tx := pgadapter.NewTxRunner(appPool, idempotencyNoopPublisher{})
	addons := pgadapter.NewAddonRepository(appPool)
	effectSvc := service.NewEffectiveSetService(pgadapter.NewSnapshotRepository(appPool), pgadapter.NewOverrideRepository(appPool),
		addons, pgadapter.NewTrialRepository(appPool), refundCatalog{}, refundIAM{}, nil, tx).WithLogger(port.NopLogger{})
	addonSvc := service.NewAddonService(addons, pgadapter.NewDrawdownRepository(appPool), pgadapter.NewShortfallRepository(appPool), effectSvc, tx).
		WithLogger(port.NopLogger{})
	catalogSvc := service.NewCatalogService(refundIAM{}, nil, nil).WithLogger(port.NopLogger{})
	router := httpadapter.NewRouter(httpadapter.RouterConfig{
		GinConfig:              gincommon.Config{ServiceName: "commercial-entitlements-binding", Domain: "commercial", Environment: "test"},
		EntitlementHandler:     httpadapter.NewEntitlementHandler(effectSvc),
		OverrideHandler:        httpadapter.NewOverrideHandler(service.NewOverrideService(pgadapter.NewOverrideRepository(appPool), effectSvc, tx)),
		AddonHandler:           httpadapter.NewAddonHandler(addonSvc),
		ShortfallHandler:       httpadapter.NewShortfallHandler(addonSvc),
		TrialHandler:           httpadapter.NewTrialHandler(service.NewTrialService(pgadapter.NewTrialRepository(appPool), effectSvc, tx)),
		PlansHandler:           httpadapter.NewPlansHandler(catalogSvc),
		UsageMeteringPrincipal: "cluster.local/ns/commercial/sa/commercial-usage-metering",
	})
	srv := httptest.NewServer(router.Handler())
	t.Cleanup(srv.Close)
	inbox, err := pgadapter.NewIdempotencyRepository(appPool, idempotencyNoopPublisher{}, "billing-entitlements-q")
	require.NoError(t, err)
	return &bindingEnv{srv: srv, snaps: pgadapter.NewSnapshotRepository(appPool), addons: addons, svc: addonSvc, inbox: inbox}
}

// bound is a context bound to tenantID, as production code binds it.
func bound(tenantID uuid.UUID) context.Context {
	return port.WithTenantID(context.Background(), tenantID)
}

// seedSnapshot writes a tenant's snapshot, as an earlier recompute would have.
func (e *bindingEnv) seedSnapshot(t *testing.T, tenantID uuid.UUID) {
	t.Helper()
	_, err := e.snaps.Upsert(bound(tenantID), sampleSnapshot(tenantID, 1))
	require.NoError(t, err)
}

func (e *bindingEnv) seedPack(t *testing.T, tenantID uuid.UUID, remaining int64) uuid.UUID {
	t.Helper()
	a := sampleAddon(tenantID, domain.LimitKeyLLMTokenQuotaMonthly)
	a.RemainingTokens = remaining
	require.NoError(t, e.addons.Insert(bound(tenantID), a))
	return a.ID
}

func (e *bindingEnv) remaining(t *testing.T, tenantID, addonID uuid.UUID) int64 {
	t.Helper()
	a, err := e.addons.GetByID(bound(tenantID), addonID)
	require.NoError(t, err)
	return a.RemainingTokens
}

func (e *bindingEnv) call(t *testing.T, method, path string, body any) (int, []byte) {
	t.Helper()
	var r *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(t, err)
		r = bytes.NewReader(b)
	} else {
		r = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, e.srv.URL+path, r)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-Client-Cert",
		`By=spiffe://cluster.local/ns/commercial/sa/commercial-entitlements;`+
			`Hash=test;Subject="";URI=spiffe://cluster.local/ns/commercial/sa/commercial-usage-metering`)
	req.Header.Set("x-request-id", uuid.NewString())
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, buf.Bytes()
}

// ENT-I1 on a cache miss reads the snapshot through RLS for the path tenant.
func TestTenantBinding_ENTI1_CacheMissReadsSnapshot(t *testing.T) {
	t.Parallel()
	e := newBindingEnv(t)
	tenantID := uuid.New()
	e.seedSnapshot(t, tenantID)

	status, body := e.call(t, http.MethodGet, "/api/v1/internal/tenants/"+tenantID.String()+"/entitlements", nil)
	require.Equal(t, http.StatusOK, status, string(body))
	var got struct {
		TenantID string `json:"tenant_id"`
		PlanCode string `json:"plan_code"`
	}
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Equal(t, tenantID.String(), got.TenantID)
	assert.Equal(t, "starter", got.PlanCode)

	// Another tenant still has no snapshot: 404, not a leak of the first.
	status, _ = e.call(t, http.MethodGet, "/api/v1/internal/tenants/"+uuid.NewString()+"/entitlements", nil)
	assert.Equal(t, http.StatusNotFound, status)
}

// ENT-I3 records a drawdown, and a replayed request_id is answered from the
// stored row without drawing twice (ENT-INV-3).
func TestTenantBinding_ENTI3_DrawdownAndReplay(t *testing.T) {
	t.Parallel()
	e := newBindingEnv(t)
	tenantID := uuid.New()
	e.seedSnapshot(t, tenantID)
	packID := e.seedPack(t, tenantID, 50_000)

	reqID := uuid.NewString()
	body := map[string]any{
		"limit_key": "llm_token_quota_monthly", "tokens_consumed": 20_000,
		"period_start": "2026-11-01T00:00:00Z", "request_id": reqID,
	}
	path := "/api/v1/internal/tenants/" + tenantID.String() + "/entitlements/drawdown"
	status, first := e.call(t, http.MethodPost, path, body)
	require.Equal(t, http.StatusCreated, status, string(first))
	status, replay := e.call(t, http.MethodPost, path, body)
	require.Equal(t, http.StatusCreated, status, string(replay))

	var a, b struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(first, &a))
	require.NoError(t, json.Unmarshal(replay, &b))
	assert.Equal(t, a.ID, b.ID, "a replay returns the recorded drawdown")
	assert.Equal(t, int64(30_000), e.remaining(t, tenantID, packID), "drawn once")
}

// A consumer's inbox transaction opens before the event's tenant is known;
// the service binds the tenant when it joins that transaction.
func TestTenantBinding_InboxTransactionIsBoundWhenJoined(t *testing.T) {
	t.Parallel()
	e := newBindingEnv(t)
	tenantID := uuid.New()
	e.seedSnapshot(t, tenantID)
	packID := e.seedPack(t, tenantID, 50_000)

	reqID := uuid.New()
	_, err := e.inbox.ProcessOnce(context.Background(), uuid.NewString(), "TenantQuotaAddOnChanged", func(txCtx context.Context) error {
		_, err := e.svc.RecordDrawdown(txCtx, port.RecordDrawdownRequest{
			TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TokensConsumed: 5_000,
			PeriodStart: drawdownReq(tenantID, 1).PeriodStart, RequestID: &reqID,
		})
		return err
	})
	require.NoError(t, err)
	assert.Equal(t, int64(45_000), e.remaining(t, tenantID, packID))
}

// RLS still holds: a repository call with no tenant recorded gets no row. On
// a fresh connection app.tenant_id is unset and the policy matches nothing;
// on a pooled connection that served a tenant earlier it reads as ”, and the
// policy's ::uuid cast fails the query. Either way nothing is returned.
func TestTenantBinding_NoTenantSeesNoRows(t *testing.T) {
	t.Parallel()
	e := newBindingEnv(t)
	tenantID := uuid.New()
	e.seedPack(t, tenantID, 50_000)

	packs, err := e.addons.ListActiveByTenantAndKey(context.Background(), tenantID, domain.LimitKeyLLMTokenQuotaMonthly)
	if err == nil {
		assert.Empty(t, packs, "unbound call")
	}

	packs, err = e.addons.ListActiveByTenantAndKey(bound(tenantID), tenantID, domain.LimitKeyLLMTokenQuotaMonthly)
	require.NoError(t, err)
	assert.Len(t, packs, 1, "bound call")
}

// TenantMembershipsPurged deletes the tenant's overrides inside the consumer's
// inbox transaction, as the app role with the tenant bound on join (LLD §15.2
// step 1); the history keeps a "removed" row (B-2) and another tenant's
// overrides are untouched.
func TestTenantBinding_PurgeOverridesInInboxTransaction(t *testing.T) {
	t.Parallel()
	appPool, _, _, _ := setupProductionGUCDB(t)
	tx := pgadapter.NewTxRunner(appPool, idempotencyNoopPublisher{})
	overrides := pgadapter.NewOverrideRepository(appPool)
	effectSvc := service.NewEffectiveSetService(pgadapter.NewSnapshotRepository(appPool), overrides,
		pgadapter.NewAddonRepository(appPool), pgadapter.NewTrialRepository(appPool), refundCatalog{}, refundIAM{}, nil, tx).
		WithLogger(port.NopLogger{})
	svc := service.NewOverrideService(overrides, effectSvc, tx).WithLogger(port.NopLogger{})
	inbox, err := pgadapter.NewIdempotencyRepository(appPool, idempotencyNoopPublisher{}, "membership-entitlements-q")
	require.NoError(t, err)

	ctx := context.Background()
	tenantID, other := uuid.New(), uuid.New()
	val := int64(9)
	for _, tid := range []uuid.UUID{tenantID, other} {
		_, err := svc.SetOverride(ctx, port.SetOverrideRequest{
			TenantID: tid, LimitKey: domain.LimitKeyTenderLimit, Value: &val, Reason: "seed", SetBy: uuid.New(),
		})
		require.NoError(t, err)
	}

	_, err = inbox.ProcessOnce(ctx, uuid.NewString(), "TenantMembershipsPurged", func(txCtx context.Context) error {
		n, err := svc.PurgeOverridesForTenant(txCtx, tenantID)
		if err == nil && n != 1 {
			t.Errorf("purged %d overrides, want 1", n)
		}
		return err
	})
	require.NoError(t, err)

	left, err := overrides.ListByTenant(bound(tenantID), tenantID)
	require.NoError(t, err)
	assert.Empty(t, left)
	kept, err := overrides.ListByTenant(bound(other), other)
	require.NoError(t, err)
	assert.Len(t, kept, 1)
	hist, err := overrides.ListHistory(bound(tenantID), tenantID, domain.LimitKeyTenderLimit)
	require.NoError(t, err)
	require.Len(t, hist, 2)
	assert.Equal(t, domain.ActionRemoved, hist[0].Action, "newest first")
	assert.Equal(t, "tenant purged", hist[0].Reason)
}

// Both queues deliver TenantMembershipsPurged, usually at the same moment.
// Whichever transaction deletes the overrides writes the history; the other's
// DELETE … RETURNING finds nothing after the first commits, so the retained
// history (B-2) gets exactly one "removed" row per override.
func TestTenantBinding_ConcurrentPurgesWriteHistoryOnce(t *testing.T) {
	t.Parallel()
	appPool, _, _, _ := setupProductionGUCDB(t)
	tx := pgadapter.NewTxRunner(appPool, idempotencyNoopPublisher{})
	overrides := pgadapter.NewOverrideRepository(appPool)
	effectSvc := service.NewEffectiveSetService(pgadapter.NewSnapshotRepository(appPool), overrides,
		pgadapter.NewAddonRepository(appPool), pgadapter.NewTrialRepository(appPool), refundCatalog{}, refundIAM{}, nil, tx).
		WithLogger(port.NopLogger{})
	svc := service.NewOverrideService(overrides, effectSvc, tx).WithLogger(port.NopLogger{})

	ctx := context.Background()
	tenantID := uuid.New()
	val := int64(3)
	for _, k := range []domain.LimitKey{domain.LimitKeyTenderLimit, domain.LimitKeyWorkflowTemplateLimit} {
		_, err := svc.SetOverride(ctx, port.SetOverrideRequest{TenantID: tenantID, LimitKey: k, Value: &val, Reason: "seed", SetBy: uuid.New()})
		require.NoError(t, err)
	}

	eventID := uuid.NewString()
	queues := []string{"tenant-entitlements-q", "membership-entitlements-q"}
	purged := make([]int, len(queues))
	errs := make([]error, len(queues))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, q := range queues {
		inbox, err := pgadapter.NewIdempotencyRepository(appPool, idempotencyNoopPublisher{}, q)
		require.NoError(t, err)
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = inbox.ProcessOnce(ctx, eventID, "TenantMembershipsPurged", func(txCtx context.Context) error {
				n, err := svc.PurgeOverridesForTenant(txCtx, tenantID)
				purged[i] = n
				return err
			})
		}(i)
	}
	close(start)
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	assert.Equal(t, 2, purged[0]+purged[1], "the two overrides are deleted once in total")

	for _, k := range []domain.LimitKey{domain.LimitKeyTenderLimit, domain.LimitKeyWorkflowTemplateLimit} {
		hist, err := overrides.ListHistory(bound(tenantID), tenantID, k)
		require.NoError(t, err)
		removed := 0
		for _, h := range hist {
			if h.Action == domain.ActionRemoved {
				removed++
			}
		}
		assert.Equal(t, 1, removed, "one removed row for %s", k)
	}
}
