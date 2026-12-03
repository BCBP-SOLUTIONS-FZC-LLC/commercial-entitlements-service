package http

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// testGinConfig is the gincommon identity every router in this package's
// tests uses (gincommon's metrics identity is process-wide).
var testGinConfig = gincommon.Config{ServiceName: "test", BuildVersion: "test", Domain: "iam", Environment: "test"}

// Build the observability middlewares once before any test runs, as
// cmd/server does at startup: that registers JSON field names on Gin's
// validator before it first caches a request struct, so validationErrors name
// "reason", not "Reason", whatever order the tests run in.
func init() {
	_ = gincommon.ObservabilityMiddlewares(testGinConfig)
}

// panicEffectiveSvc panics on a read, to prove panics become a 500 problem.
type panicEffectiveSvc struct{ fakeEffectiveSvc }

func (p *panicEffectiveSvc) GetEffectiveSet(context.Context, uuid.UUID) (*domain.EffectiveSet, error) {
	panic("boom: secret internal state")
}

// problemRouter builds the full router with the given service fakes.
func problemRouter(eff port.EffectiveSetService, ov *fakeOverrideSvc, ready Pinger) *Router {
	return NewRouter(RouterConfig{
		GinConfig:          testGinConfig,
		EntitlementHandler: NewEntitlementHandler(eff),
		OverrideHandler:    NewOverrideHandler(ov),
		AddonHandler:       NewAddonHandler(&fakeAddonSvc{}),
		ShortfallHandler:   NewShortfallHandler(&fakeAddonSvc{}),
		TrialHandler:       NewTrialHandler(&fakeTrialSvc{}),
		PlansHandler:       NewPlansHandler(&fakeCatalogSvc{}),
		Postgres:           ready, Cache: &fakePinger{}, Outbox: &fakePinger{},
	})
}

type problemCase struct {
	name, method, path, body string
	headers                  map[string]string
	status                   int
	code, typeSuffix         string
	tenantID                 string // expected tenantId member ("" = absent)
	fields                   []string
}

// RFC 9457 adoption §12: every error response is application/problem+json,
// with status, type, title, errorCode and traceId; tenant-scoped routes carry
// the verified tenantId; 5xx bodies carry no internal text.
func TestProblemContract(t *testing.T) {
	tenant := uuid.NewString()
	operator := map[string]string{"x-user-id": uuid.NewString(), "x-tenant-id": tenant, "x-tenant-roles": "platform_operator"}
	member := map[string]string{"x-user-id": uuid.NewString(), "x-tenant-id": tenant, "x-tenant-roles": "tenant_member"}
	admin := map[string]string{"x-user-id": uuid.NewString(), "x-tenant-id": tenant, "x-tenant-roles": "tenant_admin"}
	service := map[string]string{"x-service-token": "t"}
	override := "/api/v1/operator/tenants/" + tenant + "/entitlements/overrides/tender_limit"
	internal := "/api/v1/internal/tenants/" + tenant + "/entitlements"

	for _, tc := range []problemCase{
		{name: "400 binding", method: http.MethodPut, path: override, body: `{"value":5}`, headers: operator,
			status: 400, code: "VALIDATION_FAILED", typeSuffix: "/platform/validation-failed", tenantID: tenant, fields: []string{"reason"}},
		{name: "400 malformed JSON", method: http.MethodPut, path: override, body: `{"value":`, headers: operator,
			status: 400, code: "VALIDATION_FAILED", typeSuffix: "/platform/validation-failed", tenantID: tenant},
		{name: "401 internal without credentials", method: http.MethodGet, path: internal,
			status: 401, code: "UNAUTHORIZED", typeSuffix: "/platform/unauthorized"},
		{name: "401 operator without identity", method: http.MethodPut, path: override, body: `{"value":5,"reason":"r"}`,
			status: 401, code: "UNAUTHORIZED", typeSuffix: "/platform/unauthorized"},
		{name: "403 operator role missing", method: http.MethodPut, path: override, body: `{"value":5,"reason":"r"}`, headers: member,
			status: 403, code: "FORBIDDEN", typeSuffix: "/platform/forbidden", tenantID: tenant},
		{name: "404 no snapshot keeps NOT_FOUND (ENT-I1 contract)", method: http.MethodGet, path: internal, headers: service,
			status: 404, code: "NOT_FOUND", typeSuffix: "/entitlements/snapshot-not-found"},
		{name: "404 tenant route carries tenantId", method: http.MethodGet, path: "/api/v1/tenants/" + tenant + "/entitlements", headers: admin,
			status: 404, code: "NOT_FOUND", typeSuffix: "/entitlements/snapshot-not-found", tenantID: tenant},
		{name: "404 unknown route", method: http.MethodGet, path: internal + "z", headers: service,
			status: 404, code: "ROUTE_NOT_FOUND", typeSuffix: "/platform/not-found"},
		{name: "405 method", method: http.MethodPatch, path: internal, headers: service,
			status: 405, code: "METHOD_NOT_ALLOWED", typeSuffix: "/platform/method-not-allowed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := problemRouter(&fakeEffectiveSvc{getEffErr: domain.NewError(domain.ErrSnapshotNotFound, "no entitlement snapshot for tenant")},
				&fakeOverrideSvc{}, &fakePinger{})
			assertProblem(t, r, tc)
		})
	}

	t.Run("400 domain validation has a field entry with its code", func(t *testing.T) {
		ov := &fakeOverrideSvc{setErr: domain.NewError(domain.ErrExpiresAtInPast, "expires_at must be in the future")}
		r := problemRouter(&fakeEffectiveSvc{}, ov, &fakePinger{})
		p := assertProblem(t, r, problemCase{method: http.MethodPut, path: override, body: `{"value":5,"reason":"r"}`, headers: operator,
			status: 400, code: "VALIDATION_FAILED", typeSuffix: "/platform/validation-failed", tenantID: tenant, fields: []string{"expires_at"}})
		assert.Equal(t, FieldCodeExpiresAtInPast, p.ValidationErrors[0].Code)
		assert.Equal(t, "must be in the future", p.ValidationErrors[0].Message)
	})

	t.Run("409 conflict", func(t *testing.T) {
		ov := &fakeOverrideSvc{setErr: fmt.Errorf("upsert: %w", domain.ErrOptimisticLockConflict)}
		r := problemRouter(&fakeEffectiveSvc{}, ov, &fakePinger{})
		assertProblem(t, r, problemCase{method: http.MethodPut, path: override, body: `{"value":5,"reason":"r"}`, headers: operator,
			status: 409, code: CodeOptimisticLockConflict, typeSuffix: "/entitlements/" + TypeOptimisticLockConflict, tenantID: tenant})
	})

	t.Run("500 unexpected error exposes nothing", func(t *testing.T) {
		r := problemRouter(&fakeEffectiveSvc{getEffErr: fmt.Errorf("pgx: dial tcp 10.0.0.5:5432: connection refused")}, &fakeOverrideSvc{}, &fakePinger{})
		body := assertProblem(t, r, problemCase{method: http.MethodGet, path: internal, headers: service,
			status: 500, code: "INTERNAL_ERROR", typeSuffix: "/platform/internal-error"})
		assert.Empty(t, body.Detail)
	})

	t.Run("500 panic exposes nothing", func(t *testing.T) {
		r := problemRouter(&panicEffectiveSvc{}, &fakeOverrideSvc{}, &fakePinger{})
		assertProblem(t, r, problemCase{method: http.MethodGet, path: internal, headers: service,
			status: 500, code: "INTERNAL_ERROR", typeSuffix: "/platform/internal-error"})
	})

	t.Run("503 readiness names the check, not the error", func(t *testing.T) {
		r := problemRouter(&fakeEffectiveSvc{}, &fakeOverrideSvc{}, &fakePinger{err: fmt.Errorf("dial tcp db.internal:5432: refused")})
		p := assertProblem(t, r, problemCase{method: http.MethodGet, path: "/readyz",
			status: 503, code: CodeNotReady, typeSuffix: "/entitlements/" + TypeNotReady})
		var dep string
		ok, err := p.Extension("dependency", &dep)
		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, "postgres", dep)
	})
}

// assertProblem sends the request and checks the RFC 9457 contract.
func assertProblem(t *testing.T, r *Router, tc problemCase) *problem.Problem {
	t.Helper()
	var body *strings.Reader
	if tc.body != "" {
		body = strings.NewReader(tc.body)
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(tc.method, tc.path, body)
	if tc.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range tc.headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.Handler().ServeHTTP(w, req)

	require.Equal(t, tc.status, w.Code, w.Body.String())
	assert.True(t, problem.IsProblemContentType(w.Header().Get("Content-Type")), w.Header().Get("Content-Type"))
	raw := w.Body.String()
	p, err := problem.Decode(strings.NewReader(raw))
	require.NoError(t, err, raw)
	assert.Equal(t, tc.status, p.Status)
	assert.True(t, strings.HasSuffix(p.Type, tc.typeSuffix), "type %s", p.Type)
	assert.NotEmpty(t, p.Title)
	assert.Equal(t, tc.code, p.ErrorCode)
	assert.NotEmpty(t, p.TraceID)
	assert.Equal(t, tc.tenantID, p.TenantID)
	for i, f := range tc.fields {
		require.Greater(t, len(p.ValidationErrors), i, raw)
		assert.Equal(t, f, p.ValidationErrors[i].Field)
	}
	if tc.status >= 500 {
		for _, leak := range []string{"pgx", "dial tcp", "10.0.0.5", "db.internal", "boom", "secret"} {
			assert.NotContains(t, raw, leak)
		}
	}
	var generic map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &generic))
	return p
}
