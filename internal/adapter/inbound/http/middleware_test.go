package http

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	gincommon "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// ── hasRole ───────────────────────────────────────────────────────────────

func TestHasRole(t *testing.T) {
	assert.True(t, hasRole([]string{"viewer", RoleOperator}, RoleOperator))
	assert.False(t, hasRole([]string{"viewer"}, RoleOperator))
	assert.False(t, hasRole(nil, RoleOperator))
}

// ── tenantIDGate ──────────────────────────────────────────────────────────

func TestTenantIDGate_ValidUUID_SetsContext(t *testing.T) {
	tenantID := uuid.New()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Params = gin.Params{{Key: "id", Value: tenantID.String()}}

	called := false
	tenantIDGate()(c)
	c.Next()
	_ = called

	got, exists := c.Get(contextKeyTenantID)
	assert.True(t, exists)
	assert.Equal(t, tenantID, got.(uuid.UUID))
}

// EC-1: the gate binds the path tenant to the request context, so every
// transaction the request opens sets app.tenant_id to it (RLS-1).
func TestTenantIDGate_BindsPathTenantForRLS(t *testing.T) {
	tenantID := uuid.New()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Params = gin.Params{{Key: "id", Value: tenantID.String()}}

	tenantIDGate()(c)

	got, ok := port.TenantIDFromContext(c.Request.Context())
	assert.True(t, ok)
	assert.Equal(t, tenantID, got)
}

// ── tenantAdminRequired (ENT-T1) ──────────────────────────────────────────

func tenantAdminCheck(t *testing.T, pathTenant uuid.UUID, rc *gincommon.RequestContextData) int {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Set(contextKeyTenantID, pathTenant)
	if rc != nil {
		c.Set(gincommon.RequestContextKey, rc)
	}
	tenantAdminRequired()(c)
	if c.IsAborted() {
		return w.Code
	}
	return http.StatusOK
}

func TestTenantAdminRequired(t *testing.T) {
	tenant := uuid.New()
	cases := []struct {
		name string
		rc   *gincommon.RequestContextData
		want int
	}{
		{"owner of the path tenant", &gincommon.RequestContextData{TenantID: tenant.String(), Roles: []string{RoleTenantOwner}}, http.StatusOK},
		{"admin of the path tenant", &gincommon.RequestContextData{TenantID: tenant.String(), Roles: []string{"member", RoleTenantAdmin}}, http.StatusOK},
		{"admin of another tenant", &gincommon.RequestContextData{TenantID: uuid.NewString(), Roles: []string{RoleTenantAdmin}}, http.StatusForbidden},
		{"member of the path tenant", &gincommon.RequestContextData{TenantID: tenant.String(), Roles: []string{"member"}}, http.StatusForbidden},
		{"no tenant header", &gincommon.RequestContextData{Roles: []string{RoleTenantOwner}}, http.StatusForbidden},
		{"no request context", nil, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tenantAdminCheck(t, tenant, tc.rc))
		})
	}
}

func TestTenantIDGate_InvalidUUID_BadRequest(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	c.Params = gin.Params{{Key: "id", Value: "not-a-uuid"}}

	tenantIDGate()(c)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// The nil UUID parses but names no tenant: the gate refuses it with the same
// 400 as an unparsable id, before any handler (and so any database read) runs.
func TestTenantIDGate_NilUUID_BadRequest(t *testing.T) {
	cases := []struct {
		name       string
		id         string
		wantStatus int
		wantNext   bool
	}{
		{"nil UUID", uuid.Nil.String(), http.StatusBadRequest, false},
		{"valid UUID", uuid.NewString(), http.StatusOK, true},
		{"not a UUID", "not-a-uuid", http.StatusBadRequest, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			nextCalled := false
			r.GET("/tenants/:id", tenantIDGate(), func(c *gin.Context) {
				nextCalled = true
				c.Status(http.StatusOK)
			})
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tenants/"+tc.id, nil))

			assert.Equal(t, tc.wantStatus, w.Code)
			assert.Equal(t, tc.wantNext, nextCalled)
			if !tc.wantNext {
				assert.Contains(t, w.Body.String(), "Path parameter :id must be a valid UUID.")
			}
		})
	}
}

// ── tenantIDFromContext ────────────────────────────────────────────────────

func TestTenantIDFromContext_Missing_ReturnsNil(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	id := tenantIDFromContext(c)
	assert.Equal(t, uuid.Nil, id)
}

// ── operatorRequired ─────────────────────────────────────────────────────

func TestOperatorRequired_WithRole_Passes(t *testing.T) {
	r := gin.New()
	r.Use(operatorRequired())
	r.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	rc := &gincommon.RequestContextData{Roles: []string{RoleOperator}}
	c.Set(gincommon.RequestContextKey, rc)

	operatorRequired()(c)
	assert.NotEqual(t, http.StatusForbidden, w.Code)
}

func TestOperatorRequired_MissingRC_Forbidden(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	operatorRequired()(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestOperatorRequired_WrongRole_Forbidden(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	rc := &gincommon.RequestContextData{Roles: []string{"viewer"}}
	c.Set(gincommon.RequestContextKey, rc)
	operatorRequired()(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

// ── internalServiceRequired ───────────────────────────────────────────────

func TestInternalServiceRequired_NoPrincipal_Unauthorized(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	internalServiceRequired("")(c)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestInternalServiceRequired_MatchingXFCC_Admitted(t *testing.T) {
	const principal = "cluster.local/ns/billing/sa/commercial-billing"
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(headerXFCC, `By=spiffe://x;URI=spiffe://`+principal)
	c.Request = req
	internalServiceRequired(principal)(c)
	assert.NotEqual(t, http.StatusUnauthorized, w.Code)
}

// ── readOnlyCallers ───────────────────────────────────────────────────────

func TestBillingReadOnly_NonBillingCaller_Passes(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/operator/tenants/abc/something", nil)
	req.Header.Set(headerServiceName, "some-other-service")
	c.Request = req
	readOnlyCallers("")(c)
	assert.NotEqual(t, http.StatusForbidden, w.Code)
}

func TestBillingReadOnly_BillingOnAllowedRoute_Passes(t *testing.T) {
	r := gin.New()
	allowedPath := "/api/v1/internal/tenants/:id/entitlements"
	r.Use(readOnlyCallers(""))
	r.GET(allowedPath, func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/internal/tenants/abc/entitlements", nil)
	req.Header.Set(headerServiceName, "commercial-billing")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestBillingReadOnly_BillingOnOtherRoute_Forbidden(t *testing.T) {
	r := gin.New()
	r.Use(readOnlyCallers(""))
	r.POST("/api/v1/operator/tenants/:id/something", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/operator/tenants/abc/something", nil)
	req.Header.Set(headerServiceName, "commercial-billing")
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)
}
