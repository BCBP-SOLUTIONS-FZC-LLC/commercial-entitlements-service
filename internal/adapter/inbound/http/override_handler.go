package http

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// OverrideHandler handles operator override CRUD (ENT-O1, ENT-O2).
type OverrideHandler struct {
	overrideSvc port.OverrideService
	effectSvc   port.EffectiveSetService
}

// NewOverrideHandler wires up the OverrideHandler. effectSvc serves the ENT-O1
// success body, the tenant's effective set after the change (D-028).
func NewOverrideHandler(overrideSvc port.OverrideService, effectSvc port.EffectiveSetService) *OverrideHandler {
	return &OverrideHandler{overrideSvc: overrideSvc, effectSvc: effectSvc}
}

// List handles GET /api/v1/operator/tenants/:id/entitlements/overrides (ENT-O1).
//
//	@Summary	List active overrides for a tenant
//	@Tags		overrides
//	@Produce	json
//	@Param		id	path		string	true	"Tenant UUID"
//	@Success	200	{array}		OverrideResponse
//	@Failure	400	{object}	map[string]interface{}
//	@Router		/api/v1/operator/tenants/{id}/entitlements/overrides [get]
func (h *OverrideHandler) List(c *gin.Context) {
	tenantID := tenantIDFromContext(c)
	overrides, err := h.overrideSvc.ListOverrides(c.Request.Context(), tenantID)
	if err != nil {
		HandleError(c, err)
		return
	}
	resp := make([]OverrideResponse, len(overrides))
	for i := range overrides {
		resp[i] = overrideToResponse(&overrides[i])
	}
	c.JSON(http.StatusOK, resp)
}

// Get handles GET /api/v1/operator/tenants/:id/entitlements/overrides/:limitKey.
//
//	@Summary	Get a single active override
//	@Tags		overrides
//	@Produce	json
//	@Param		id			path		string	true	"Tenant UUID"
//	@Param		limitKey	path		string	true	"Limit key (e.g. llm_token_quota_monthly)"
//	@Success	200			{object}	OverrideResponse
//	@Failure	404			{object}	map[string]interface{}
//	@Router		/api/v1/operator/tenants/{id}/entitlements/overrides/{limitKey} [get]
func (h *OverrideHandler) Get(c *gin.Context) {
	tenantID := tenantIDFromContext(c)
	key := domain.LimitKey(c.Param("limitKey"))
	o, err := h.overrideSvc.GetOverride(c.Request.Context(), tenantID, key)
	if err != nil {
		HandleError(c, err)
		return
	}
	c.JSON(http.StatusOK, overrideToResponse(o))
}

// Set handles PUT /api/v1/operator/tenants/:id/entitlements/overrides/:limitKey (ENT-O2).
//
//	@Summary	Set or update a limit override
//	@Tags		overrides
//	@Accept		json
//	@Produce	json
//	@Param		id			path		string			true	"Tenant UUID"
//	@Param		limitKey	path		string			true	"Limit key"
//	@Param		body		body		SetOverrideBody	true	"Override value and reason"
//	@Success	200			{object}	EffectiveSetResponse
//	@Failure	400			{object}	map[string]interface{}
//	@Failure	409			{object}	map[string]interface{}
//	@Failure	413			{object}	map[string]interface{}
//	@Router		/api/v1/operator/tenants/{id}/entitlements/overrides/{limitKey} [put]
func (h *OverrideHandler) Set(c *gin.Context) {
	tenantID := tenantIDFromContext(c)
	key := domain.LimitKey(c.Param("limitKey"))
	actorID := actorFromClaims(c)

	var body SetOverrideBody
	if err := c.ShouldBindJSON(&body); err != nil {
		gincommon.AbortWithProblem(c, gincommon.BindingError(err))
		return
	}

	_, err := h.overrideSvc.SetOverride(c.Request.Context(), port.SetOverrideRequest{
		TenantID:      tenantID,
		LimitKey:      key,
		Value:         body.Value,
		Reason:        body.Reason,
		SetBy:         actorID,
		ExpiresAt:     body.ExpiresAt,
		RecordVersion: *body.RecordVersion,
	})
	if err != nil {
		HandleError(c, err)
		return
	}
	metrics.IncOverrideSet(key)
	// LLD §5.4 ENT-O1: 200 with the updated effective set, same shape as
	// ENT-I1 (D-028). SetOverride has already recomputed and re-cached the set,
	// so this read returns it; if that recompute failed (non-fatal) it returns
	// the set actually in force, whose version shows it was not updated.
	es, err := h.effectSvc.GetEffectiveSet(c.Request.Context(), tenantID)
	if err != nil {
		HandleError(c, err)
		return
	}
	c.JSON(http.StatusOK, effectiveSetToResponse(es))
}

// Remove handles DELETE /api/v1/operator/tenants/:id/entitlements/overrides/:limitKey.
//
//	@Summary	Remove a limit override
//	@Tags		overrides
//	@Param		id			path	string	true	"Tenant UUID"
//	@Param		limitKey	path	string	true	"Limit key"
//	@Success	204
//	@Failure	404	{object}	map[string]interface{}
//	@Router		/api/v1/operator/tenants/{id}/entitlements/overrides/{limitKey} [delete]
func (h *OverrideHandler) Remove(c *gin.Context) {
	tenantID := tenantIDFromContext(c)
	key := domain.LimitKey(c.Param("limitKey"))
	actorID := actorFromClaims(c)

	var body RemoveOverrideBody
	// Reason is optional on DELETE; ignore any parsing error from an absent body.
	_ = c.ShouldBindJSON(&body)

	err := h.overrideSvc.RemoveOverride(c.Request.Context(), port.RemoveOverrideRequest{
		TenantID:  tenantID,
		LimitKey:  key,
		RemovedBy: actorID,
		Reason:    body.Reason,
	})
	if err != nil {
		HandleError(c, err)
		return
	}
	metrics.IncOverrideRemove(key)
	c.Status(http.StatusNoContent)
}

// History handles GET /api/v1/operator/tenants/:id/entitlements/overrides/:limitKey/history.
//
//	@Summary	Get override history for a limit key
//	@Tags		overrides
//	@Produce	json
//	@Param		id			path		string	true	"Tenant UUID"
//	@Param		limitKey	path		string	true	"Limit key"
//	@Success	200			{array}		OverrideHistoryResponse
//	@Failure	400			{object}	map[string]interface{}
//	@Router		/api/v1/operator/tenants/{id}/entitlements/overrides/{limitKey}/history [get]
func (h *OverrideHandler) History(c *gin.Context) {
	tenantID := tenantIDFromContext(c)
	key := domain.LimitKey(c.Param("limitKey"))
	hist, err := h.overrideSvc.ListOverrideHistory(c.Request.Context(), tenantID, key)
	if err != nil {
		HandleError(c, err)
		return
	}
	resp := make([]OverrideHistoryResponse, len(hist))
	for i, h := range hist {
		resp[i] = overrideHistoryToResponse(h)
	}
	c.JSON(http.StatusOK, resp)
}

// actorFromClaims extracts the actor UUID from the gincommon RequestContext.
// Returns uuid.Nil for internal service routes where no authenticated user is present.
func actorFromClaims(c *gin.Context) uuid.UUID {
	rc, ok := gincommon.RequestContext(c)
	if !ok {
		return uuid.Nil
	}
	id, _ := uuid.Parse(rc.UserID)
	return id
}
