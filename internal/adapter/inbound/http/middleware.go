package http

import (
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

const (
	// RoleOperator is the Keycloak role that grants access to operator endpoints.
	RoleOperator = "platform_operator"
	// RoleTenantOwner and RoleTenantAdmin may read their own tenant's
	// entitlements on ENT-T1.
	RoleTenantOwner    = "tenant_owner"
	RoleTenantAdmin    = "tenant_admin"
	headerServiceToken = "x-service-token"
	headerServiceName  = "x-service-name"
	headerXFCC         = "X-Forwarded-Client-Cert"
	contextKeyTenantID = "tenant_id"
)

// operatorRequired gates operator endpoints — the calling request context must carry
// the platform_operator role, enforced via gincommon.RequestContext.
func operatorRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		rc, ok := gincommon.RequestContext(c)
		if !ok || !hasRole(rc.Roles, RoleOperator) {
			gincommon.AbortWithProblem(c, problem.NewForbiddenError("This endpoint requires the platform_operator role."))
			return
		}
		c.Next()
	}
}

// tenantAdminRequired gates ENT-T1 (LLD §5.4): the caller's x-tenant-id must
// equal the path tenant, and x-tenant-roles must hold tenant_owner or
// tenant_admin; 403 otherwise. Runs after tenantIDGate, which has bound the
// path tenant for RLS, so a caller from another tenant is refused before any
// read.
func tenantAdminRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		rc, ok := gincommon.RequestContext(c)
		if !ok || !strings.EqualFold(rc.TenantID, tenantIDFromContext(c).String()) {
			gincommon.AbortWithProblem(c, problem.NewForbiddenError("x-tenant-id must match the tenant in the path."))
			return
		}
		if !hasRole(rc.Roles, RoleTenantOwner) && !hasRole(rc.Roles, RoleTenantAdmin) {
			gincommon.AbortWithProblem(c, problem.NewForbiddenError("This endpoint requires the tenant_owner or tenant_admin role."))
			return
		}
		c.Next()
	}
}

// internalServiceRequired gates service-to-service internal endpoints.
//
// A caller is admitted when either:
//   - it sends x-service-token (a shared secret validated at the ingress/
//     sidecar layer; here only presence is enforced so the slot is real and
//     can be hardened without changing handlers); or
//   - its mTLS principal is billingPrincipal (B-2, F-2, BL-OQ-28). Billing
//     calls ENT-I1 with its mesh identity and the CD-19 x-user-id /
//     x-tenant-id / x-tenant-roles headers, never x-service-token. The
//     principal is the last X-Forwarded-Client-Cert element: on an mTLS
//     connection the Istio sidecar appends the verified peer certificate's
//     URI there (APPEND_FORWARD), and Envoy drops the header on a non-mTLS
//     connection, so with PeerAuthentication STRICT a caller cannot forge it.
//     readOnlyCallers then confines that caller to GET ENT-I1.
//
// Each principal in admitted is admitted the same way: Usage & Metering's
// (UM-OQ-3), which calls ENT-I1 and ENT-I3 with its mesh identity, and the
// ENT-I1 read callers (readOnlyCallers confines those to GET ENT-I1).
//
// Without a mesh (local dev) the header is caller-controlled, exactly as
// x-service-token presence is; the Istio AuthorizationPolicy is the
// authoritative layer in staging and prod. Empty principals are ignored, so
// with none set principal admission is disabled.
func internalServiceRequired(billingPrincipal string, admitted ...string) gin.HandlerFunc {
	principals := make([]string, 0, 1+len(admitted))
	for _, p := range append([]string{billingPrincipal}, admitted...) {
		if p != "" {
			principals = append(principals, p)
		}
	}
	return func(c *gin.Context) {
		if c.GetHeader(headerServiceToken) != "" {
			c.Next()
			return
		}
		if len(principals) > 0 && slices.Contains(principals, principalFromXFCC(c.GetHeader(headerXFCC))) {
			c.Next()
			return
		}
		gincommon.AbortWithProblem(c, problem.NewUnauthorizedError("This endpoint is only accessible from internal services."))
	}
}

// drawdownCallerRequired restricts ENT-I3 (a write) to Usage & Metering's
// mTLS principal (UM-OQ-3, Entitlements LLD §5.4). internalServiceRequired
// admits any caller that sends a non-empty x-service-token, so on its own it
// would let any in-mesh service record a drawdown. When umPrincipal is set,
// a request whose verified X-Forwarded-Client-Cert principal is not
// umPrincipal gets 403, whatever token it sends. Empty umPrincipal (local dev,
// no mesh to forward the header) leaves ENT-I3 admitted as before; Helm sets
// it only where Istio is enforced.
func drawdownCallerRequired(umPrincipal string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if umPrincipal == "" || principalFromXFCC(c.GetHeader(headerXFCC)) == umPrincipal {
			c.Next()
			return
		}
		gincommon.AbortWithProblem(c, problem.NewForbiddenError("ENT-I3 is only accessible to commercial-usage-metering."))
	}
}

// principalFromXFCC returns the mTLS principal ("cluster.local/ns/<ns>/sa/<sa>")
// from an X-Forwarded-Client-Cert header: the URI=spiffe://… pair of the last
// element, which is the nearest hop (the sidecar in front of this pod).
// Returns "" when the header or the URI pair is absent.
func principalFromXFCC(h string) string {
	if h == "" {
		return ""
	}
	elems := strings.Split(h, ",")
	for _, pair := range strings.Split(elems[len(elems)-1], ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if ok && strings.EqualFold(k, "URI") {
			return strings.TrimPrefix(strings.Trim(v, `"`), "spiffe://")
		}
	}
	return ""
}

// tenantIDGate validates that :id in the path is a valid UUID, stores it in
// the gin context, and binds it to the request context with port.WithTenantID
// so every transaction the request opens sets app.tenant_id to it and RLS
// admits that tenant's rows (RLS-1). The route's own middleware decides who
// may act for the tenant; this gate only binds it. The nil UUID is refused
// too: no tenant has it, and port.WithTenantID ignores it, so a request for it
// would reach the database with no tenant bound.
func tenantIDGate() gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		tenantID, err := uuid.Parse(idStr)
		if err != nil || tenantID == uuid.Nil {
			gincommon.AbortWithProblem(c, problem.NewBadRequestError("Path parameter :id must be a valid UUID."))
			return
		}
		c.Set(contextKeyTenantID, tenantID)
		c.Request = c.Request.WithContext(port.WithTenantID(c.Request.Context(), tenantID))
		c.Next()
	}
}

// tenantIDFromContext retrieves the tenant UUID previously validated by tenantIDGate.
func tenantIDFromContext(c *gin.Context) uuid.UUID {
	v, _ := c.Get(contextKeyTenantID)
	id, _ := v.(uuid.UUID)
	return id
}

// hasRole reports whether the given role is present in the roles slice.
func hasRole(roles []string, role string) bool { //nolint:unparam
	return slices.Contains(roles, role)
}

// readOnlyCallers is layer 3 of W-2 (W-2 app allow-list, BL-OQ-3), for every
// caller admitted to read ENT-I1 only. It restricts each to exactly one route:
// GET /api/v1/internal/tenants/:id/entitlements (ENT-I1). All other routes
// return 403, providing defense-in-depth behind the Istio AuthorizationPolicy
// and NetworkPolicy layers.
//
// A request is a read-only caller's when its mTLS principal
// (X-Forwarded-Client-Cert) is billingPrincipal — the identity Billing
// actually presents (B-2, F-2) — or one of readPrincipals (Helm readCallers:
// the AI team's Retrieval and Generation API (C-1), Workflow Definition W-3
// and Execution W-4), or when it sends x-service-name: commercial-billing.
// Empty principals are ignored.
func readOnlyCallers(billingPrincipal string, readPrincipals ...string) gin.HandlerFunc {
	const billingCaller = "commercial-billing"
	const allowedRoute = "/api/v1/internal/tenants/:id/entitlements"

	principals := make([]string, 0, 1+len(readPrincipals))
	for _, p := range append([]string{billingPrincipal}, readPrincipals...) {
		if p != "" {
			principals = append(principals, p)
		}
	}
	return func(c *gin.Context) {
		readOnly := c.GetHeader(headerServiceName) == billingCaller ||
			(len(principals) > 0 && slices.Contains(principals, principalFromXFCC(c.GetHeader(headerXFCC))))
		if !readOnly {
			c.Next()
			return
		}
		if c.Request.Method == http.MethodGet && c.FullPath() == allowedRoute {
			c.Next()
			return
		}
		gincommon.AbortWithProblem(c, problem.NewForbiddenError("This caller is only permitted to read entitlements (ENT-I1)."))
	}
}
