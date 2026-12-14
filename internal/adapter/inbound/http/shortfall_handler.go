package http

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/problem"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// ShortfallHandler handles quota shortfall listing and resolution (ENT-O6,
// ENT-O7; ENT-D9, ENT-D11).
type ShortfallHandler struct {
	addonSvc port.AddonService
}

// NewShortfallHandler wires up the ShortfallHandler.
func NewShortfallHandler(addonSvc port.AddonService) *ShortfallHandler {
	return &ShortfallHandler{addonSvc: addonSvc}
}

const shortfallStatusesMsg = "status must be one of: open, under_review, resolved"

// parseShortfallStatus reads the optional status filter.
func parseShortfallStatus(c *gin.Context, def []domain.ShortfallStatus) ([]domain.ShortfallStatus, bool) {
	s := c.Query("status")
	if s == "" {
		return def, true
	}
	st := domain.ShortfallStatus(s)
	if _, ok := domain.ValidShortfallStatuses[st]; !ok {
		gincommon.AbortWithProblem(c, problem.NewBadRequestError(shortfallStatusesMsg))
		return nil, false
	}
	return []domain.ShortfallStatus{st}, true
}

// List handles GET /api/v1/operator/tenants/:id/entitlements/addons/shortfalls:
// one tenant's shortfalls, newest first.
//
//	@Summary	List one tenant's quota shortfalls
//	@Tags		shortfalls
//	@Produce	json,application/problem+json
//	@Param		id		path		string	true	"Tenant UUID"
//	@Param		status	query		string	false	"Filter by status (open, under_review, resolved)"
//	@Success	200		{array}		ShortfallResponse
//	@Failure	400		{object}	problem.Problem
//	@Security	UserID
//	@Security	TenantID
//	@Security	TenantRoles
//	@Router		/api/v1/operator/tenants/{id}/entitlements/addons/shortfalls [get]
func (h *ShortfallHandler) List(c *gin.Context) {
	tenantID := tenantIDFromContext(c)
	statusFilter, ok := parseShortfallStatus(c, nil)
	if !ok {
		return
	}
	shortfalls, err := h.addonSvc.ListShortfalls(c.Request.Context(), tenantID, statusFilter)
	if err != nil {
		HandleError(c, err)
		return
	}
	resp := make([]ShortfallResponse, len(shortfalls))
	for i := range shortfalls {
		resp[i] = shortfallToResponse(&shortfalls[i])
	}
	c.JSON(http.StatusOK, resp)
}

// ListAllTenants handles GET /api/v1/operator/quota-addon-shortfalls (ENT-O6):
// shortfalls across tenants, newest first, keyset-paged. status defaults to
// open; limit is 1..200 (default 50); cursor is the next_cursor of the
// previous page.
//
//	@Summary	List quota shortfalls across tenants (ENT-O6)
//	@Tags		shortfalls
//	@Produce	json,application/problem+json
//	@Param		status	query		string	false	"open (default), under_review or resolved"
//	@Param		limit	query		int		false	"Page size, 1..200 (default 50)"
//	@Param		cursor	query		string	false	"next_cursor from the previous page"
//	@Success	200		{object}	ShortfallPageResponse
//	@Failure	400		{object}	problem.Problem
//	@Security	UserID
//	@Security	TenantID
//	@Security	TenantRoles
//	@Router		/api/v1/operator/quota-addon-shortfalls [get]
func (h *ShortfallHandler) ListAllTenants(c *gin.Context) {
	statuses, ok := parseShortfallStatus(c, []domain.ShortfallStatus{domain.ShortfallStatusOpen})
	if !ok {
		return
	}
	limit := 50
	if s := c.Query("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 200 {
			gincommon.AbortWithProblem(c, problem.NewBadRequestError("limit must be an integer from 1 to 200"))
			return
		}
		limit = n
	}
	f := port.ShortfallListFilter{Statuses: statuses, Limit: limit}
	if s := c.Query("cursor"); s != "" {
		at, id, err := decodeShortfallCursor(s)
		if err != nil {
			gincommon.AbortWithProblem(c, problem.NewBadRequestError("cursor is not a next_cursor from this list"))
			return
		}
		f.BeforeAt, f.BeforeID = &at, &id
	}

	shortfalls, err := h.addonSvc.ListShortfallsAllTenants(c.Request.Context(), f)
	if err != nil {
		HandleError(c, err)
		return
	}
	page := ShortfallPageResponse{Items: make([]ShortfallResponse, len(shortfalls))}
	for i := range shortfalls {
		page.Items[i] = shortfallToResponse(&shortfalls[i])
	}
	if len(shortfalls) == limit {
		last := shortfalls[len(shortfalls)-1]
		next := encodeShortfallCursor(last.CreatedAt, last.ID)
		page.NextCursor = &next
	}
	c.JSON(http.StatusOK, page)
}

// encodeShortfallCursor makes the opaque keyset cursor for (created_at, id).
func encodeShortfallCursor(at time.Time, id uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at.UTC().Format(time.RFC3339Nano) + "|" + id.String()))
}

func decodeShortfallCursor(s string) (time.Time, uuid.UUID, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	atStr, idStr, found := strings.Cut(string(raw), "|")
	if !found {
		return time.Time{}, uuid.Nil, errInvalidCursor
	}
	at, err := time.Parse(time.RFC3339Nano, atStr)
	if err != nil {
		return time.Time{}, uuid.Nil, err
	}
	id, err := uuid.Parse(idStr)
	return at, id, err
}

type cursorError string

func (e cursorError) Error() string { return string(e) }

const errInvalidCursor = cursorError("invalid cursor")

// parseIfMatch reads the record_version from If-Match: 3, "3" or W/"3".
func parseIfMatch(h string) (int64, bool) {
	h = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(h), "W/"))
	h = strings.Trim(h, `"`)
	v, err := strconv.ParseInt(h, 10, 64)
	return v, err == nil && v > 0
}

// Resolve handles PATCH /api/v1/operator/tenants/:id/quota-addon-shortfalls/:shortfall_id
// (ENT-O7, ENT-D11): moves a shortfall to under_review, or resolves it.
// If-Match carries the record_version the operator read; a stale one answers
// 409 optimistic_lock_conflict. A resolved shortfall answers 409
// shortfall_already_resolved, which also makes a retried resolve safe.
//
//	@Summary	Review or resolve a quota shortfall (ENT-O7)
//	@Tags		shortfalls
//	@Accept		json
//	@Produce	json,application/problem+json
//	@Param		id				path		string					true	"Tenant UUID"
//	@Param		shortfall_id	path		string					true	"Shortfall UUID"
//	@Param		If-Match		header		string					true	"record_version the operator read"
//	@Param		body			body		ResolveShortfallBody	true	"under_review, or resolved with a resolution"
//	@Success	200				{object}	ShortfallResponse
//	@Failure	400				{object}	problem.Problem
//	@Failure	404				{object}	problem.Problem
//	@Failure	409				{object}	problem.Problem
//	@Failure	413				{object}	problem.Problem
//	@Security	UserID
//	@Security	TenantID
//	@Security	TenantRoles
//	@Router		/api/v1/operator/tenants/{id}/quota-addon-shortfalls/{shortfall_id} [patch]
func (h *ShortfallHandler) Resolve(c *gin.Context) {
	shortfallID, err := uuid.Parse(c.Param("shortfall_id"))
	if err != nil {
		gincommon.AbortWithProblem(c, problem.NewBadRequestError("shortfall_id must be a valid UUID"))
		return
	}
	ifMatch, ok := parseIfMatch(c.GetHeader("If-Match"))
	if !ok {
		gincommon.AbortWithProblem(c, problem.NewBadRequestError("If-Match must carry the shortfall's record_version"))
		return
	}

	// The resolver is the operator's Keycloak sub (x-user-id): it is recorded
	// as disposition_by and is the AL-5 actor. Without it the resolution would
	// be attributed to no one, so it is refused.
	resolvedBy := actorFromClaims(c)
	if resolvedBy == uuid.Nil {
		gincommon.AbortWithProblem(c, problem.NewForbiddenError("x-user-id must carry the operator's id (Keycloak sub)"))
		return
	}

	var body ResolveShortfallBody
	if err := gincommon.ShouldBindJSON(c, &body); err != nil {
		gincommon.AbortWithProblem(c, err)
		return
	}
	req := port.ResolveShortfallRequest{
		TenantID:       tenantIDFromContext(c),
		ShortfallID:    shortfallID,
		Status:         domain.ShortfallStatus(body.Status),
		DispositionRef: body.DispositionRef,
		Reason:         body.Reason,
		ResolvedBy:     resolvedBy,
		IfMatch:        ifMatch,
	}
	if body.Resolution != nil {
		r := domain.ShortfallResolution(*body.Resolution)
		req.Resolution = &r
	}

	sf, err := h.addonSvc.ResolveShortfall(c.Request.Context(), req)
	if err != nil {
		HandleError(c, err)
		return
	}
	metrics.IncShortfallResolve(sf)
	c.Header("ETag", `"`+strconv.FormatInt(sf.RecordVersion, 10)+`"`)
	c.JSON(http.StatusOK, shortfallToResponse(sf))
}
