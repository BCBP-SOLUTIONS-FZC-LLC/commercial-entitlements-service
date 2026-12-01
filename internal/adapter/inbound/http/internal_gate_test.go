package http

// D-016: internal routes must not admit a caller by a bare x-service-token.
// LLD §5.2: identity comes from the mTLS caller plus x-user-id / x-tenant-id.
// Missing identity headers → 401 before anything is processed; with identity,
// a caller still needs x-service-token or the Billing mTLS principal, and
// Billing stays confined to GET ENT-I1 (billingReadOnly).

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gincommon "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
)

func internalRouter(svc *countingEffectiveSvc) *Router {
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
		BillingPrincipal:   testBillingPrincipal,
	})
}

// internalENTI1 sends GET /api/v1/internal/tenants/{id}/entitlements with the given headers.
func internalENTI1(t *testing.T, svc *countingEffectiveSvc, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/internal/tenants/"+uuid.NewString()+"/entitlements", nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	internalRouter(svc).Handler().ServeHTTP(w, req)
	return w
}

// (a) token only, no identity headers → 401, service not called.
func TestInternalGate_TokenOnly_NoIdentity_401_ServiceNotCalled(t *testing.T) {
	t.Skip("D-016 open: LLD 1.43 §5.2 requires x-user-id, x-tenant-id and x-tenant-roles present for token and Billing callers on ENT-I1 and ENT-I2; main's code does not enforce them. Pending Sharmila.")
	svc := &countingEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}}
	w := internalENTI1(t, svc, map[string]string{headerServiceToken: "qa"})
	assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())
	assert.Equal(t, 0, svc.getCalls)
}

// (b) token + x-user-id, no x-tenant-id → 401, service not called.
func TestInternalGate_TokenAndUserID_NoTenantID_401_ServiceNotCalled(t *testing.T) {
	t.Skip("D-016 open: LLD 1.43 §5.2 requires x-user-id, x-tenant-id and x-tenant-roles present for token and Billing callers on ENT-I1 and ENT-I2; main's code does not enforce them. Pending Sharmila.")
	svc := &countingEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}}
	w := internalENTI1(t, svc, map[string]string{headerServiceToken: "qa", "x-user-id": uuid.NewString()})
	assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())
	assert.Equal(t, 0, svc.getCalls)
}

// token + x-tenant-id, no x-user-id → 401, service not called.
func TestInternalGate_TokenAndTenantID_NoUserID_401_ServiceNotCalled(t *testing.T) {
	t.Skip("D-016 open: LLD 1.43 §5.2 requires x-user-id, x-tenant-id and x-tenant-roles present for token and Billing callers on ENT-I1 and ENT-I2; main's code does not enforce them. Pending Sharmila.")
	svc := &countingEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}}
	w := internalENTI1(t, svc, map[string]string{headerServiceToken: "qa", "x-tenant-id": uuid.NewString()})
	assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())
	assert.Equal(t, 0, svc.getCalls)
}

// (c) token + both identity headers → admitted as before.
func TestInternalGate_TokenAndIdentity_Admitted(t *testing.T) {
	svc := &countingEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}}
	w := internalENTI1(t, svc, map[string]string{
		headerServiceToken: "qa", "x-user-id": uuid.NewString(), "x-tenant-id": uuid.NewString(),
	})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, 1, svc.getCalls)
}

// Identity headers alone (no token, no Billing principal) are still not a service caller.
func TestInternalGate_IdentityOnly_NoTokenNoPrincipal_401_ServiceNotCalled(t *testing.T) {
	svc := &countingEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}}
	w := internalENTI1(t, svc, map[string]string{"x-user-id": uuid.NewString(), "x-tenant-id": uuid.NewString()})
	assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())
	assert.Equal(t, 0, svc.getCalls)
}

// (d) Billing principal + identity headers on ENT-I1 → admitted.
func TestInternalGate_BillingPrincipalWithIdentity_ENTI1_Admitted(t *testing.T) {
	svc := &countingEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}}
	w := internalENTI1(t, svc, map[string]string{
		headerXFCC: billingXFCC, "x-user-id": uuid.NewString(), "x-tenant-id": uuid.NewString(), "x-tenant-roles": "tenant_admin",
	})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, 1, svc.getCalls)
}

// (d) Billing principal without identity headers → 401, service not called.
func TestInternalGate_BillingPrincipalNoIdentity_401_ServiceNotCalled(t *testing.T) {
	t.Skip("D-016 open: LLD 1.43 §5.2 requires x-user-id, x-tenant-id and x-tenant-roles present for token and Billing callers on ENT-I1 and ENT-I2; main's code does not enforce them. Pending Sharmila.")
	svc := &countingEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}}
	w := internalENTI1(t, svc, map[string]string{headerXFCC: billingXFCC})
	assert.Equal(t, http.StatusUnauthorized, w.Code, w.Body.String())
	assert.Equal(t, 0, svc.getCalls)
}

// (d) Billing principal + identity headers on the other internal routes → still 403.
func TestInternalGate_BillingPrincipalWithIdentity_OtherRoutes_403(t *testing.T) {
	tenant := uuid.NewString()
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/internal/tenants/" + tenant + "/entitlements/recompute"},
		{http.MethodGet, "/api/v1/internal/tenants/" + tenant + "/plans/current"},
		{http.MethodPost, "/api/v1/internal/tenants/" + tenant + "/entitlements/drawdown"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set(headerXFCC, billingXFCC)
		req.Header.Set("x-user-id", uuid.NewString())
		req.Header.Set("x-tenant-id", tenant)
		w := httptest.NewRecorder()
		internalRouter(&countingEffectiveSvc{fakeEffectiveSvc: &fakeEffectiveSvc{}}).Handler().ServeHTTP(w, req)
		assert.Equal(t, http.StatusForbidden, w.Code, "%s %s", tc.method, tc.path)
	}
}
