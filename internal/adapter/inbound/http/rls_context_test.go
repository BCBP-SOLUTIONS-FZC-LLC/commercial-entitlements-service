package http

// D-013: the HTTP path must put the RLS identity (pgcommon GUCSet) on the
// request context so pgcommon injects app.tenant_id for every query. The RLS
// tenant is the path :id (the tenant acted on), user id and roles come from
// the gateway headers. Not applied to /operator/plans or health routes.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gincommon "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	pgdomain "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// ── Capturing fakes: record the ctx the handler passes to the service ─────

type ctxEffectiveSvc struct {
	*fakeEffectiveSvc
	calls int
	ctx   context.Context
}

func (f *ctxEffectiveSvc) GetEffectiveSet(ctx context.Context, tenantID uuid.UUID) (*domain.EffectiveSet, error) {
	f.calls++
	f.ctx = ctx
	return f.fakeEffectiveSvc.GetEffectiveSet(ctx, tenantID)
}

type ctxOverrideSvc struct {
	*fakeOverrideSvc
	calls int
	ctx   context.Context
}

func (f *ctxOverrideSvc) ListOverrides(ctx context.Context, tenantID uuid.UUID) ([]domain.Override, error) {
	f.calls++
	f.ctx = ctx
	return f.fakeOverrideSvc.ListOverrides(ctx, tenantID)
}

type ctxCatalogSvc struct {
	*fakeCatalogSvc
	calls int
	ctx   context.Context
}

func (f *ctxCatalogSvc) ListPlans(ctx context.Context) ([]string, error) {
	f.calls++
	f.ctx = ctx
	return f.fakeCatalogSvc.ListPlans(ctx)
}

type ctxPinger struct {
	calls int
	ctx   context.Context
}

func (p *ctxPinger) Health(ctx context.Context) error {
	p.calls++
	p.ctx = ctx
	return nil
}

type rlsFakes struct {
	eff     *ctxEffectiveSvc
	ovr     *ctxOverrideSvc
	catalog *ctxCatalogSvc
	pg      *ctxPinger
}

func rlsRouter() (*Router, *rlsFakes) {
	f := &rlsFakes{
		eff:     &ctxEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}},
		ovr:     &ctxOverrideSvc{fakeOverrideSvc: &fakeOverrideSvc{}},
		catalog: &ctxCatalogSvc{fakeCatalogSvc: &fakeCatalogSvc{}},
		pg:      &ctxPinger{},
	}
	r := NewRouter(RouterConfig{
		GinConfig:          gincommon.Config{ServiceName: "test", BuildVersion: "test", Domain: "iam", Environment: "test"},
		EntitlementHandler: NewEntitlementHandler(f.eff),
		OverrideHandler:    NewOverrideHandler(f.ovr, &fakeEffectiveSvc{}),
		AddonHandler:       NewAddonHandler(&fakeAddonSvc{}),
		ShortfallHandler:   NewShortfallHandler(&fakeAddonSvc{}),
		TrialHandler:       NewTrialHandler(&fakeTrialSvc{}),
		PlansHandler:       NewPlansHandler(f.catalog),
		Postgres:           f.pg,
		Cache:              &fakePinger{},
		Outbox:             &fakePinger{},
		Liveness:           []Pinger{},
		Consumers:          []Pinger{},
		BillingPrincipal:   testBillingPrincipal,
	})
	return r, f
}

func serveRLS(r *Router, method, path string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.Handler().ServeHTTP(w, req)
	return w
}

func requireGUC(t *testing.T, ctx context.Context) pgdomain.GUCSet {
	t.Helper()
	require.NotNil(t, ctx, "service was not called")
	g, ok := pgcommon.GUCSetFromContext(ctx)
	require.True(t, ok, "no GUCSet on the context the service received")
	return g
}

// ── One route per group ───────────────────────────────────────────────────

func TestRLSContext_TenantRoute_GUCSetFromPathAndHeaders(t *testing.T) {
	r, f := rlsRouter()
	tenant, user := uuid.NewString(), uuid.NewString()
	w := serveRLS(r, http.MethodGet, "/api/v1/tenants/"+tenant+"/entitlements", map[string]string{
		"x-user-id": user, "x-tenant-id": tenant, "x-tenant-roles": "tenant_admin",
	})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	g := requireGUC(t, f.eff.ctx)
	assert.Equal(t, tenant, g.TenantID)
	assert.Equal(t, user, g.UserID)
	assert.Equal(t, []string{"tenant_admin"}, g.TenantRoles)
}

func TestRLSContext_InternalRoute_UsesPathTenantNotCallerTenant(t *testing.T) {
	r, f := rlsRouter()
	pathTenant, callerTenant, user := uuid.NewString(), uuid.NewString(), uuid.NewString()
	w := serveRLS(r, http.MethodGet, "/api/v1/internal/tenants/"+pathTenant+"/entitlements", map[string]string{
		headerServiceToken: "qa", "x-user-id": user, "x-tenant-id": callerTenant, "x-tenant-roles": "commercial-system",
	})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	g := requireGUC(t, f.eff.ctx)
	assert.Equal(t, pathTenant, g.TenantID, "RLS tenant must be the path tenant")
	assert.NotEqual(t, callerTenant, g.TenantID)
	assert.Equal(t, user, g.UserID)
	assert.Equal(t, []string{"commercial-system"}, g.TenantRoles)
}

func TestRLSContext_OperatorRoute_UsesPathTenantNotCallerTenant(t *testing.T) {
	r, f := rlsRouter()
	pathTenant, callerTenant, user := uuid.NewString(), uuid.NewString(), uuid.NewString()
	w := serveRLS(r, http.MethodGet, "/api/v1/operator/tenants/"+pathTenant+"/entitlements/overrides", map[string]string{
		"x-user-id": user, "x-tenant-id": callerTenant, "x-tenant-roles": RoleOperator,
	})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	g := requireGUC(t, f.ovr.ctx)
	assert.Equal(t, pathTenant, g.TenantID, "RLS tenant must be the path tenant")
	assert.NotEqual(t, callerTenant, g.TenantID)
	assert.Equal(t, user, g.UserID)
	assert.Equal(t, []string{RoleOperator}, g.TenantRoles)
}

// ── Routes that must NOT carry a GUCSet ───────────────────────────────────

func TestRLSContext_OperatorPlans_NoGUCSet(t *testing.T) {
	r, f := rlsRouter()
	w := serveRLS(r, http.MethodGet, "/api/v1/operator/plans", map[string]string{
		"x-user-id": uuid.NewString(), "x-tenant-id": uuid.NewString(), "x-tenant-roles": RoleOperator,
	})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, 1, f.catalog.calls)
	_, ok := pgcommon.GUCSetFromContext(f.catalog.ctx)
	assert.False(t, ok, "/operator/plans is not tenant-scoped")
}

// /healthz passes no context to any dependency; /readyz is the health route
// that does (Pinger.Health), so it is the one that can be checked.
func TestRLSContext_HealthRoutes_NoGUCSet(t *testing.T) {
	r, f := rlsRouter()
	assert.Equal(t, http.StatusOK, serveRLS(r, http.MethodGet, "/healthz", nil).Code)
	w := serveRLS(r, http.MethodGet, "/readyz", nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, 1, f.pg.calls)
	_, ok := pgcommon.GUCSetFromContext(f.pg.ctx)
	assert.False(t, ok)
}

// ── Rejections: service never called ──────────────────────────────────────

func TestRLSContext_InvalidPathUUID_400_ServiceNotCalled(t *testing.T) {
	r, f := rlsRouter()
	w := serveRLS(r, http.MethodGet, "/api/v1/operator/tenants/not-a-uuid/entitlements/overrides", map[string]string{
		"x-user-id": uuid.NewString(), "x-tenant-id": uuid.NewString(), "x-tenant-roles": RoleOperator,
	})
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, 0, f.ovr.calls)
}

// gincommon's header parsing drops role tokens it considers invalid, so a NUL
// (or comma) inside a role cannot reach the GUCSet through the router; the
// middleware is therefore exercised directly with such a request context.
func runRLSMiddleware(t *testing.T, pathID string, rc *gincommon.RequestContextData) (*httptest.ResponseRecorder, context.Context) {
	t.Helper()
	w := httptest.NewRecorder()
	_, engine := gin.CreateTestContext(w)
	var got context.Context
	engine.GET("/tenants/:id/x",
		func(c *gin.Context) {
			if rc != nil {
				c.Set(gincommon.RequestContextKey, rc)
			}
			c.Next()
		},
		tenantIDGate(),
		tenantRLSContext(),
		func(c *gin.Context) { got = c.Request.Context(); c.Status(http.StatusOK) },
	)
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tenants/"+pathID+"/x", nil))
	return w, got
}

func TestRLSContext_InvalidIdentity_400_NextNotCalled(t *testing.T) {
	for name, rc := range map[string]*gincommon.RequestContextData{
		"NUL in role":   {TenantID: uuid.NewString(), UserID: uuid.NewString(), Roles: []string{"tenant_admin\x00x"}},
		"comma in role": {TenantID: uuid.NewString(), UserID: uuid.NewString(), Roles: []string{"a,b"}},
		"empty role":    {TenantID: uuid.NewString(), UserID: uuid.NewString(), Roles: []string{""}},
		"NUL in user":   {TenantID: uuid.NewString(), UserID: "u\x00", Roles: []string{"tenant_admin"}},
	} {
		t.Run(name, func(t *testing.T) {
			w, got := runRLSMiddleware(t, uuid.NewString(), rc)
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Nil(t, got, "handler must not run")
		})
	}
}

func TestRLSContext_NoRequestContext_401_NextNotCalled(t *testing.T) {
	w, got := runRLSMiddleware(t, uuid.NewString(), nil)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Nil(t, got)
}

func TestRLSContext_Middleware_SetsGUCSetOnRequestContext(t *testing.T) {
	path, user := uuid.New(), uuid.NewString()
	w, got := runRLSMiddleware(t, path.String(), &gincommon.RequestContextData{
		TenantID: uuid.NewString(), UserID: user, Roles: []string{"tenant_owner"},
	})
	require.Equal(t, http.StatusOK, w.Code)
	g := requireGUC(t, got)
	assert.Equal(t, path.String(), g.TenantID)
	assert.Equal(t, user, g.UserID)
	assert.Equal(t, []string{"tenant_owner"}, g.TenantRoles)
}
