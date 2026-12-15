package http

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// EntitlementHandler handles read and recompute requests for effective entitlement sets.
type EntitlementHandler struct {
	effectSvc port.EffectiveSetService
}

// NewEntitlementHandler wires up the EntitlementHandler.
func NewEntitlementHandler(effectSvc port.EffectiveSetService) *EntitlementHandler {
	return &EntitlementHandler{effectSvc: effectSvc}
}

// GetEffectiveSetInternal handles ENT-I1: GET /api/v1/internal/tenants/:id/entitlements
// Called by internal services to retrieve the latest effective set.
//
//	@Summary		Get effective entitlement set (internal)
//	@Description	ENT-I1: reads Valkey cache then snapshot; no recompute, no I-17 call. Admitted by mTLS principal (X-Forwarded-Client-Cert).
//	@Tags			internal
//	@Produce		json,application/problem+json
//	@Param			id		path	string	true	"Tenant UUID"
//	@Success		200		{object}	EffectiveSetResponse
//	@Security		ServiceToken
//	@Router			/api/v1/internal/tenants/{id}/entitlements [get]
func (h *EntitlementHandler) GetEffectiveSetInternal(c *gin.Context) {
	tenantID := tenantIDFromContext(c)
	es, err := h.effectSvc.GetEffectiveSet(c.Request.Context(), tenantID)
	if err != nil {
		HandleError(c, err)
		return
	}
	c.JSON(http.StatusOK, effectiveSetToResponse(es))
}

// GetEffectiveSetTenant handles ENT-T1: GET /api/v1/tenants/:id/entitlements
// Called by the tenant's own authenticated session.
//
//	@Summary		Get effective entitlement set (tenant)
//	@Description	ENT-T1: x-tenant-id must equal :id (tenantAdminRequired); role tenant_owner or tenant_admin.
//	@Tags			tenant
//	@Produce		json,application/problem+json
//	@Param			id		path	string	true	"Tenant UUID"
//	@Success		200		{object}	EffectiveSetResponse
//	@Security		UserID
//	@Security		TenantID
//	@Security		TenantRoles
//	@Router			/api/v1/tenants/{id}/entitlements [get]
func (h *EntitlementHandler) GetEffectiveSetTenant(c *gin.Context) {
	tenantID := tenantIDFromContext(c)
	es, err := h.effectSvc.GetEffectiveSet(c.Request.Context(), tenantID)
	if err != nil {
		HandleError(c, err)
		return
	}
	c.JSON(http.StatusOK, effectiveSetToResponse(es))
}

// GetEffectiveSetOperator handles GET /api/v1/operator/tenants/:id/entitlements
// Allows a platform operator to read a tenant's current effective set.
//
//	@Summary		Get effective entitlement set (operator)
//	@Description	Operator read of any tenant's effective set; read-only, no recompute, no audit entry (HLD §11.4).
//	@Tags			operator
//	@Produce		json,application/problem+json
//	@Param			id		path	string	true	"Tenant UUID"
//	@Success		200		{object}	EffectiveSetResponse
//	@Security		UserID
//	@Security		TenantID
//	@Security		TenantRoles
//	@Router			/api/v1/operator/tenants/{id}/entitlements [get]
func (h *EntitlementHandler) GetEffectiveSetOperator(c *gin.Context) {
	tenantID := tenantIDFromContext(c)
	es, err := h.effectSvc.GetEffectiveSet(c.Request.Context(), tenantID)
	if err != nil {
		HandleError(c, err)
		return
	}
	c.JSON(http.StatusOK, effectiveSetToResponse(es))
}

// Recompute handles POST /api/v1/internal/tenants/:id/entitlements/recompute
// Triggers a full recomputation of the tenant's effective set.
//
//	@Summary		Force recompute entitlement set
//	@Description	ENT-I1b: triggers the 5-step recompute; cause is always manual_recompute; body ignored. Admitted by mTLS principal (X-Forwarded-Client-Cert).
//	@Tags			internal
//	@Produce		json,application/problem+json
//	@Param			id		path	string	true	"Tenant UUID"
//	@Success		200		{object}	EffectiveSetResponse
//	@Failure		404		{object}	github_com_BCBP-SOLUTIONS-FZC-LLC_platform-gincommon_v2_pkg_problem.Problem
//	@Failure		503		{object}	github_com_BCBP-SOLUTIONS-FZC-LLC_platform-gincommon_v2_pkg_problem.Problem
//	@Security		ServiceToken
//	@Router			/api/v1/internal/tenants/{id}/entitlements/recompute [post]
func (h *EntitlementHandler) Recompute(c *gin.Context) {
	tenantID := tenantIDFromContext(c)
	es, err := h.effectSvc.Recompute(c.Request.Context(), tenantID, domain.CauseManualRecompute)
	if err != nil {
		HandleError(c, err)
		return
	}
	c.JSON(http.StatusOK, effectiveSetToResponse(es))
}
