package http

import (
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"
	pgdomain "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

const (
	// RoleOperator is the Keycloak role that grants access to operator endpoints.
	RoleOperator = "platform_operator"
	// RoleTenantOwner and RoleTenantAdmin may read their own tenant's entitlements (ENT-T1).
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
			gincommon.AbortWithProblem(c, problem.NewForbiddenError("This endpoint requires the platform_operator role.").WithCode(domain.ErrOperatorRoleRequired.Error()))
			return
		}
		c.Next()
	}
}

// internalServiceRequired gates service-to-service internal endpoints.
//
// The router runs gincommon.ProtectedMiddlewares before this gate (D-016), so
// every caller reaching it has already sent valid x-user-id / x-tenant-id
// identity headers. On top of that identity, a caller is admitted when either:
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
//     billingReadOnly then confines that caller to GET ENT-I1.
//
// Each principal in admitted (UM-OQ-3: Usage & Metering's, which calls
// ENT-I1 and ENT-I3 with its mesh identity) is admitted the same way.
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

// tenantIDGate validates that :id in the path is a valid UUID and stores it
// in context. It does not check the caller: on ENT-T1, x-tenant-id == :id and
// the role are checked by tenantAccessRequired (D-015); no JWT is verified.
func tenantIDGate() gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		tenantID, err := uuid.Parse(idStr)
		if err != nil {
			gincommon.AbortWithProblem(c, problem.NewBadRequestError("Path parameter :id must be a valid UUID."))
			return
		}
		c.Set(contextKeyTenantID, tenantID)
		c.Next()
	}
}

// tenantAccessRequired gates tenant-scoped routes (ENT-T1, LLD §5.2/§5.3): the
// caller's x-tenant-id must equal the path :id AND x-tenant-roles must contain
// tenant_owner or tenant_admin; otherwise 403 "forbidden" (§17). It must run
// after ProtectedMiddlewares (which build the request context from the gateway
// headers) and after tenantIDGate (so a non-UUID :id is still a 400). A missing
// request context is a 401, as ProtectedMiddlewares would have answered.
func tenantAccessRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		rc, ok := gincommon.RequestContext(c)
		if !ok {
			gincommon.AbortWithProblem(c, problem.NewUnauthorizedError("Missing or invalid authentication headers."))
			return
		}
		pathTenant := tenantIDFromContext(c)
		callerTenant, err := uuid.Parse(rc.TenantID)
		if err != nil || pathTenant == uuid.Nil || callerTenant != pathTenant {
			gincommon.AbortWithProblem(c, problem.NewForbiddenError("x-tenant-id does not match the tenant in the path.").
				WithCode(domain.ErrForbidden.Error()))
			return
		}
		if !hasRole(rc.Roles, RoleTenantOwner) && !hasRole(rc.Roles, RoleTenantAdmin) {
			gincommon.AbortWithProblem(c, problem.NewForbiddenError("This endpoint requires the tenant_owner or tenant_admin role.").
				WithCode(domain.ErrForbidden.Error()))
			return
		}
		c.Next()
	}
}

// tenantRLSContext puts the RLS identity on the request context (D-013) so
// pgcommon injects app.tenant_id / app.user_id / app.tenant_roles for every
// query the handler runs (GUCProvider = pgcommon.GUCSetFromContext; in
// PgBouncer mode transaction-locally). The tenant is the path :id — the tenant
// being acted on, already validated by tenantIDGate — not the caller's own
// x-tenant-id; user id and roles come from the gateway request context.
// It must run after ProtectedMiddlewares, tenantIDGate and the route's access
// gates. Handlers must pass c.Request.Context() to services.
func tenantRLSContext() gin.HandlerFunc {
	return func(c *gin.Context) {
		rc, ok := gincommon.RequestContext(c)
		if !ok {
			gincommon.AbortWithProblem(c, problem.NewUnauthorizedError("Missing or invalid authentication headers."))
			return
		}
		tenantID := tenantIDFromContext(c)
		if tenantID == uuid.Nil {
			gincommon.AbortWithProblem(c, problem.NewBadRequestError("Path parameter :id must be a valid UUID."))
			return
		}
		ctx, err := pgcommon.WithValidatedGUCSet(c.Request.Context(), pgdomain.GUCSet{
			TenantID:    tenantID.String(),
			UserID:      rc.UserID,
			TenantRoles: rc.Roles,
		})
		if err != nil {
			gincommon.AbortWithProblem(c, problem.NewBadRequestError("Request identity cannot be used for tenant isolation."))
			return
		}
		c.Request = c.Request.WithContext(ctx)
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

// billingReadOnly is layer 3 of W-2 (W-2 app allow-list, BL-OQ-3).
// It restricts Billing to exactly one route: GET
// /api/v1/internal/tenants/:id/entitlements (ENT-I1). All other routes return
// 403, providing defense-in-depth behind the Istio AuthorizationPolicy and
// NetworkPolicy layers.
//
// A request is Billing's when its mTLS principal (X-Forwarded-Client-Cert) is
// billingPrincipal — the identity Billing actually presents (B-2, F-2) — or
// when it sends x-service-name: commercial-billing.
func billingReadOnly(billingPrincipal string) gin.HandlerFunc {
	const billingCaller = "commercial-billing"
	const allowedRoute = "/api/v1/internal/tenants/:id/entitlements"

	return func(c *gin.Context) {
		isBilling := c.GetHeader(headerServiceName) == billingCaller ||
			(billingPrincipal != "" && principalFromXFCC(c.GetHeader(headerXFCC)) == billingPrincipal)
		if !isBilling {
			c.Next()
			return
		}
		if c.Request.Method == http.MethodGet && c.FullPath() == allowedRoute {
			c.Next()
			return
		}
		gincommon.AbortWithProblem(c, problem.NewForbiddenError("commercial-billing is only permitted to read entitlements (ENT-I1)."))
	}
}
