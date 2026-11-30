package http

// D-015: tenant route gate (LLD §5.2, §5.3 ENT-T1, §17).
// GET /api/v1/tenants/:id/entitlements requires x-tenant-id == :id AND a
// tenant_owner or tenant_admin role; otherwise 403 with errorCode "forbidden".

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gincommon "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// countingEffectiveSvc wraps fakeEffectiveSvc and counts GetEffectiveSet calls,
// so a test can prove the handler/service was never reached on a 403.
type countingEffectiveSvc struct {
	*fakeEffectiveSvc
	getCalls int
}

func (f *countingEffectiveSvc) GetEffectiveSet(ctx context.Context, tenantID uuid.UUID) (*domain.EffectiveSet, error) {
	f.getCalls++
	return f.fakeEffectiveSvc.GetEffectiveSet(ctx, tenantID)
}

// ── Unit tests: tenantAccessRequired after tenantIDGate ───────────────────

// runTenantGate runs tenantIDGate + tenantAccessRequired for path :id with the
// given request context (nil = none) and reports whether the next handler ran.
func runTenantGate(t *testing.T, pathID string, rc *gincommon.RequestContextData) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	w := httptest.NewRecorder()
	_, engine := gin.CreateTestContext(w)
	reached := false
	engine.GET("/tenants/:id/entitlements",
		func(c *gin.Context) {
			if rc != nil {
				c.Set(gincommon.RequestContextKey, rc)
			}
			c.Next()
		},
		tenantIDGate(),
		tenantAccessRequired(),
		func(c *gin.Context) { reached = true; c.Status(http.StatusOK) },
	)
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tenants/"+pathID+"/entitlements", nil))
	return w, reached
}

func rcFor(tenantID string, roles ...string) *gincommon.RequestContextData {
	return &gincommon.RequestContextData{TenantID: tenantID, UserID: uuid.NewString(), Roles: roles}
}

func TestTenantGate_MatchingTenant_TenantOwner_Passes(t *testing.T) {
	id := uuid.New()
	w, reached := runTenantGate(t, id.String(), rcFor(id.String(), RoleTenantOwner))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, reached)
}

func TestTenantGate_MatchingTenant_TenantAdmin_Passes(t *testing.T) {
	id := uuid.New()
	w, reached := runTenantGate(t, id.String(), rcFor(id.String(), RoleTenantAdmin))
	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, reached)
}

func TestTenantGate_MatchingTenant_UpperCaseHeader_Passes(t *testing.T) {
	id := uuid.New()
	w, reached := runTenantGate(t, id.String(), rcFor(strings.ToUpper(id.String()), RoleTenantAdmin))
	assert.Equal(t, http.StatusOK, w.Code, "UUIDs compare by value, not by text case")
	assert.True(t, reached)
}

func TestTenantGate_TenantMismatch_403Forbidden(t *testing.T) {
	w, reached := runTenantGate(t, uuid.NewString(), rcFor(uuid.NewString(), RoleTenantOwner))
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Equal(t, "forbidden", problemErrorCode(t, w))
	assert.False(t, reached)
}

func TestTenantGate_MatchingTenant_WrongOrNoRole_403Forbidden(t *testing.T) {
	cases := map[string][]string{
		"platform_operator only": {RoleOperator},
		"tenant_member only":     {"tenant_member"},
		"empty roles":            {},
	}
	for name, roles := range cases {
		t.Run(name, func(t *testing.T) {
			id := uuid.New()
			w, reached := runTenantGate(t, id.String(), rcFor(id.String(), roles...))
			assert.Equal(t, http.StatusForbidden, w.Code)
			assert.Equal(t, "forbidden", problemErrorCode(t, w))
			assert.False(t, reached)
		})
	}
}

func TestTenantGate_MissingOrInvalidCallerTenant_403Forbidden(t *testing.T) {
	for name, tid := range map[string]string{"empty": "", "not a uuid": "abc"} {
		t.Run(name, func(t *testing.T) {
			w, reached := runTenantGate(t, uuid.NewString(), rcFor(tid, RoleTenantOwner))
			assert.Equal(t, http.StatusForbidden, w.Code)
			assert.Equal(t, "forbidden", problemErrorCode(t, w))
			assert.False(t, reached)
		})
	}
}

func TestTenantGate_NoRequestContext_401(t *testing.T) {
	w, reached := runTenantGate(t, uuid.NewString(), nil)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.False(t, reached)
}

func TestTenantGate_NonUUIDPath_Still400(t *testing.T) {
	w, reached := runTenantGate(t, "not-a-uuid", rcFor(uuid.NewString(), RoleTenantOwner))
	assert.Equal(t, http.StatusBadRequest, w.Code, "tenantIDGate runs first")
	assert.False(t, reached)
}

// ── Router-level tests: GET /api/v1/tenants/:id/entitlements via NewRouter ──

func tenantRouter(svc *countingEffectiveSvc) *Router {
	return NewRouter(RouterConfig{
		GinConfig:          gincommon.Config{ServiceName: "test", BuildVersion: "test", Domain: "iam", Environment: "test"},
		EntitlementHandler: NewEntitlementHandler(svc),
		OverrideHandler:    NewOverrideHandler(&fakeOverrideSvc{}, &fakeEffectiveSvc{}),
		AddonHandler:       NewAddonHandler(&fakeAddonSvc{}),
		ShortfallHandler:   NewShortfallHandler(&fakeAddonSvc{}),
		TrialHandler:       NewTrialHandler(&fakeTrialSvc{}),
		PlansHandler:       NewPlansHandler(&fakeCatalogSvc{}),
		Postgres:           &fakePinger{},
		Cache:              &fakePinger{},
		Outbox:             &fakePinger{},
		Liveness:           []Pinger{},
		Consumers:          []Pinger{},
	})
}

// callTenantRoute sends GET /api/v1/tenants/{pathID}/entitlements with gateway
// identity headers; an empty headerTenant omits x-tenant-id.
func callTenantRoute(t *testing.T, svc *countingEffectiveSvc, pathID, headerTenant, roles string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tenants/"+pathID+"/entitlements", nil)
	req.Header.Set("x-user-id", uuid.NewString())
	if headerTenant != "" {
		req.Header.Set("x-tenant-id", headerTenant)
	}
	if roles != "" {
		req.Header.Set("x-tenant-roles", roles)
	}
	w := httptest.NewRecorder()
	tenantRouter(svc).Handler().ServeHTTP(w, req)
	return w
}

func TestTenantRoute_MatchingTenant_OwnerOrAdmin_200(t *testing.T) {
	for _, role := range []string{RoleTenantOwner, RoleTenantAdmin} {
		t.Run(role, func(t *testing.T) {
			svc := &countingEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}}
			id := uuid.NewString()
			w := callTenantRoute(t, svc, id, id, role)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Equal(t, 1, svc.getCalls)
		})
	}
}

func TestTenantRoute_TenantMismatch_403Forbidden_ServiceNotCalled(t *testing.T) {
	svc := &countingEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}}
	w := callTenantRoute(t, svc, uuid.NewString(), uuid.NewString(), RoleTenantAdmin)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Equal(t, "forbidden", problemErrorCode(t, w))
	assert.Equal(t, 0, svc.getCalls)
}

func TestTenantRoute_WrongOrNoRole_403Forbidden_ServiceNotCalled(t *testing.T) {
	for name, roles := range map[string]string{"platform_operator": RoleOperator, "tenant_member": "tenant_member", "no roles header": ""} {
		t.Run(name, func(t *testing.T) {
			svc := &countingEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}}
			id := uuid.NewString()
			w := callTenantRoute(t, svc, id, id, roles)
			assert.Equal(t, http.StatusForbidden, w.Code)
			assert.Equal(t, "forbidden", problemErrorCode(t, w))
			assert.Equal(t, 0, svc.getCalls)
		})
	}
}

// Without x-tenant-id the gateway-identity middleware (RequireAuth) rejects
// first with 401; the tenant gate's own missing-tenant 403 is covered by
// TestTenantGate_MissingOrInvalidCallerTenant_403Forbidden.
func TestTenantRoute_MissingTenantHeader_401_ServiceNotCalled(t *testing.T) {
	svc := &countingEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}}
	w := callTenantRoute(t, svc, uuid.NewString(), "", RoleTenantAdmin)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Equal(t, 0, svc.getCalls)
}

func TestTenantRoute_NonUUIDPath_400_ServiceNotCalled(t *testing.T) {
	svc := &countingEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}}
	w := callTenantRoute(t, svc, "not-a-uuid", uuid.NewString(), RoleTenantAdmin)
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, 0, svc.getCalls)
}
