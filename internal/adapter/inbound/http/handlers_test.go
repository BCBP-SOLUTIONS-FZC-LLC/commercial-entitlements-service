package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// newHandlerCtx sets up a gin.Context with tenant_id and optional operator role.
func newHandlerCtx(method, path string, tenantID uuid.UUID, body any) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	var bodyBuf *bytes.Buffer
	if body != nil {
		b, _ := json.Marshal(body)
		bodyBuf = bytes.NewBuffer(b)
	} else {
		bodyBuf = bytes.NewBuffer(nil)
	}
	req := httptest.NewRequest(method, path, bodyBuf)
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	withTenantID(c, tenantID)
	return c, w
}

// ── EntitlementHandler ────────────────────────────────────────────────────

func TestEntitlementHandler_GetEffectiveSetInternal_200(t *testing.T) {
	tenantID := uuid.New()
	h := NewEntitlementHandler(&fakeEffectiveSvc{})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	h.GetEffectiveSetInternal(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestEntitlementHandler_GetEffectiveSetInternal_ServiceError(t *testing.T) {
	tenantID := uuid.New()
	h := NewEntitlementHandler(&fakeEffectiveSvc{getEffErr: domain.NewError(domain.ErrSnapshotNotFound, "not found")})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	h.GetEffectiveSetInternal(c)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestEntitlementHandler_GetEffectiveSetTenant_200(t *testing.T) {
	tenantID := uuid.New()
	h := NewEntitlementHandler(&fakeEffectiveSvc{})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	h.GetEffectiveSetTenant(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestEntitlementHandler_Recompute_200(t *testing.T) {
	tenantID := uuid.New()
	h := NewEntitlementHandler(&fakeEffectiveSvc{})
	c, w := newHandlerCtx(http.MethodPost, "/", tenantID, nil)
	h.Recompute(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestEntitlementHandler_Recompute_ServiceError(t *testing.T) {
	tenantID := uuid.New()
	h := NewEntitlementHandler(&fakeEffectiveSvc{recomputeErr: errors.New("internal error")})
	c, w := newHandlerCtx(http.MethodPost, "/", tenantID, nil)
	h.Recompute(c)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// ── OverrideHandler ───────────────────────────────────────────────────────

func TestOverrideHandler_List_200(t *testing.T) {
	tenantID := uuid.New()
	h := NewOverrideHandler(&fakeOverrideSvc{listRes: []domain.Override{}}, &fakeEffectiveSvc{})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	h.List(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestOverrideHandler_List_ServiceError(t *testing.T) {
	tenantID := uuid.New()
	h := NewOverrideHandler(&fakeOverrideSvc{listErr: errors.New("db error")}, &fakeEffectiveSvc{})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	h.List(c)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestOverrideHandler_Get_200(t *testing.T) {
	tenantID := uuid.New()
	val := int64(100)
	h := NewOverrideHandler(&fakeOverrideSvc{getRes: &domain.Override{TenantID: tenantID, LimitKey: domain.LimitKeyTenderLimit, Value: &val}}, &fakeEffectiveSvc{})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	c.Params = gin.Params{{Key: "limitKey", Value: "tender_limit"}}
	h.Get(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestOverrideHandler_Get_NotFound(t *testing.T) {
	tenantID := uuid.New()
	h := NewOverrideHandler(&fakeOverrideSvc{getErr: domain.NewError(domain.ErrOverrideNotFound, "not found")}, &fakeEffectiveSvc{})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	c.Params = gin.Params{{Key: "limitKey", Value: "tender_limit"}}
	h.Get(c)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestOverrideHandler_Set_200(t *testing.T) {
	tenantID := uuid.New()
	val := int64(50)
	h := NewOverrideHandler(&fakeOverrideSvc{setRes: &domain.Override{TenantID: tenantID, Value: &val}}, &fakeEffectiveSvc{})
	c, w := newHandlerCtx(http.MethodPut, "/", tenantID, map[string]any{"value": 50, "reason": "test", "record_version": 0})
	c.Params = gin.Params{{Key: "limitKey", Value: "tender_limit"}}
	withOperatorRole(c, tenantID, uuid.New().String())
	h.Set(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

// D-028: ENT-O1 success body is the updated effective set (LLD §5.4), not the
// override record.
func TestOverrideHandler_Set_ReturnsEffectiveSet(t *testing.T) {
	tenantID := uuid.New()
	val := int64(50)
	es := &domain.EffectiveSet{
		TenantID: tenantID, Version: 7, PlanCode: "pro", State: domain.EntitlementStateActive,
		Limits:           map[domain.LimitKey]domain.LimitValue{domain.LimitKeyTenderLimit: {Value: &val}},
		AddonEligibility: map[string]domain.AddonResourceEligibility{},
	}
	h := NewOverrideHandler(&fakeOverrideSvc{setRes: &domain.Override{TenantID: tenantID, LimitKey: domain.LimitKeyTenderLimit, Value: &val}},
		&fakeEffectiveSvc{getEffSet: es})
	c, w := newHandlerCtx(http.MethodPut, "/", tenantID, map[string]any{"value": 50, "reason": "test", "record_version": 0})
	c.Params = gin.Params{{Key: "limitKey", Value: "tender_limit"}}
	withOperatorRole(c, tenantID, uuid.New().String())
	h.Set(c)
	require.Equal(t, http.StatusOK, w.Code)

	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, tenantID.String(), body["tenant_id"])
	assert.EqualValues(t, 7, body["version"])
	assert.Equal(t, "pro", body["plan_code"])
	assert.NotContains(t, body, "record_version", "the override record must not be returned")
	limits, ok := body["limits"].(map[string]any)
	require.True(t, ok)
	assert.EqualValues(t, 50, limits["tender_limit"].(map[string]any)["value"])
}

// D-028: the override is stored but the effective set cannot be read → the
// read error is returned, never the override record.
func TestOverrideHandler_Set_EffectiveSetReadError(t *testing.T) {
	tenantID := uuid.New()
	val := int64(50)
	h := NewOverrideHandler(&fakeOverrideSvc{setRes: &domain.Override{TenantID: tenantID, Value: &val}},
		&fakeEffectiveSvc{getEffErr: domain.NewError(domain.ErrUpstreamUnavailable, "core down")})
	c, w := newHandlerCtx(http.MethodPut, "/", tenantID, map[string]any{"value": 50, "reason": "test", "record_version": 0})
	c.Params = gin.Params{{Key: "limitKey", Value: "tender_limit"}}
	withOperatorRole(c, tenantID, uuid.New().String())
	h.Set(c)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestOverrideHandler_Set_BindError(t *testing.T) {
	tenantID := uuid.New()
	h := NewOverrideHandler(&fakeOverrideSvc{}, &fakeEffectiveSvc{})
	c, w := newHandlerCtx(http.MethodPut, "/", tenantID, nil)
	c.Params = gin.Params{{Key: "limitKey", Value: "tender_limit"}}
	h.Set(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestOverrideHandler_Remove_204(t *testing.T) {
	tenantID := uuid.New()
	h := NewOverrideHandler(&fakeOverrideSvc{}, &fakeEffectiveSvc{})
	c, w := newHandlerCtx(http.MethodDelete, "/", tenantID, map[string]any{"reason": "cleanup"})
	c.Params = gin.Params{{Key: "limitKey", Value: "tender_limit"}}
	withOperatorRole(c, tenantID, uuid.New().String())
	h.Remove(c)
	c.Writer.WriteHeaderNow()
	assert.Equal(t, http.StatusNoContent, w.Code)
}

func TestOverrideHandler_Remove_ServiceError(t *testing.T) {
	tenantID := uuid.New()
	h := NewOverrideHandler(&fakeOverrideSvc{removeErr: domain.NewError(domain.ErrOverrideNotFound, "not found")}, &fakeEffectiveSvc{})
	c, w := newHandlerCtx(http.MethodDelete, "/", tenantID, nil)
	c.Params = gin.Params{{Key: "limitKey", Value: "tender_limit"}}
	withOperatorRole(c, tenantID, uuid.New().String())
	h.Remove(c)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestOverrideHandler_History_200(t *testing.T) {
	tenantID := uuid.New()
	h := NewOverrideHandler(&fakeOverrideSvc{histRes: []domain.OverrideHistory{}}, &fakeEffectiveSvc{})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	c.Params = gin.Params{{Key: "limitKey", Value: "tender_limit"}}
	h.History(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

// ── AddonHandler ──────────────────────────────────────────────────────────

func TestAddonHandler_List_200(t *testing.T) {
	tenantID := uuid.New()
	h := NewAddonHandler(&fakeAddonSvc{listRes: []domain.QuotaAddon{}})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	h.List(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestAddonHandler_Add_201(t *testing.T) {
	tenantID := uuid.New()
	now := time.Now().UTC()
	h := NewAddonHandler(&fakeAddonSvc{addRes: &domain.QuotaAddon{ID: uuid.New(), TenantID: tenantID, TotalTokens: 1000, CreatedAt: now, UpdatedAt: now}})
	c, w := newHandlerCtx(http.MethodPost, "/", tenantID, map[string]any{
		"limit_key":    "llm_token_quota_monthly",
		"total_tokens": 1000,
		"reason":       "top-up",
	})
	withOperatorRole(c, tenantID, uuid.New().String())
	h.Add(c)
	assert.Equal(t, http.StatusCreated, w.Code)
}

func TestAddonHandler_Add_BindError(t *testing.T) {
	tenantID := uuid.New()
	h := NewAddonHandler(&fakeAddonSvc{})
	c, w := newHandlerCtx(http.MethodPost, "/", tenantID, nil)
	h.Add(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestAddonHandler_Add_ServiceError(t *testing.T) {
	tenantID := uuid.New()
	h := NewAddonHandler(&fakeAddonSvc{addErr: domain.NewError(domain.ErrTokensRequired, "tokens required")})
	c, w := newHandlerCtx(http.MethodPost, "/", tenantID, map[string]any{
		"limit_key": "llm_token_quota_monthly", "total_tokens": -1, "reason": "test",
	})
	withOperatorRole(c, tenantID, uuid.New().String())
	h.Add(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestAddonHandler_Remove_204(t *testing.T) {
	tenantID := uuid.New()
	h := NewAddonHandler(&fakeAddonSvc{})
	c, w := newHandlerCtx(http.MethodDelete, "/", tenantID, map[string]any{"reason": "cleanup"})
	c.Params = gin.Params{{Key: "addonId", Value: uuid.New().String()}}
	withOperatorRole(c, tenantID, uuid.New().String())
	h.Remove(c)
	c.Writer.WriteHeaderNow()
	assert.Equal(t, http.StatusNoContent, w.Code)
}

func TestAddonHandler_Remove_InvalidAddonID(t *testing.T) {
	tenantID := uuid.New()
	h := NewAddonHandler(&fakeAddonSvc{})
	c, w := newHandlerCtx(http.MethodDelete, "/", tenantID, map[string]any{"reason": "cleanup"})
	c.Params = gin.Params{{Key: "addonId", Value: "not-a-uuid"}}
	h.Remove(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestAddonHandler_Remove_BindError(t *testing.T) {
	tenantID := uuid.New()
	h := NewAddonHandler(&fakeAddonSvc{})
	c, w := newHandlerCtx(http.MethodDelete, "/", tenantID, nil)
	c.Params = gin.Params{{Key: "addonId", Value: uuid.New().String()}}
	h.Remove(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestAddonHandler_ListDrawdowns_200(t *testing.T) {
	tenantID := uuid.New()
	h := NewAddonHandler(&fakeAddonSvc{drawdownsRes: []domain.QuotaAddonDrawdown{}})
	c, w := newHandlerCtx(http.MethodGet, "/?limit_key=llm_token_quota_monthly", tenantID, nil)
	h.ListDrawdowns(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestAddonHandler_RecordDrawdown_201(t *testing.T) {
	tenantID := uuid.New()
	now := time.Now().UTC()
	h := NewAddonHandler(&fakeAddonSvc{recordRes: &domain.QuotaAddonDrawdown{ID: uuid.New(), TenantID: tenantID, RecordedAt: now}})
	c, w := newHandlerCtx(http.MethodPost, "/", tenantID, map[string]any{
		"limit_key":       "llm_token_quota_monthly",
		"tokens_consumed": 100,
		"period_start":    now.Format(time.RFC3339),
	})
	h.RecordDrawdownInternal(c)
	assert.Equal(t, http.StatusCreated, w.Code)
}

func TestAddonHandler_RecordDrawdown_BindError(t *testing.T) {
	tenantID := uuid.New()
	h := NewAddonHandler(&fakeAddonSvc{})
	c, w := newHandlerCtx(http.MethodPost, "/", tenantID, nil)
	h.RecordDrawdownInternal(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestAddonHandler_RecordDrawdown_InvalidRequestID(t *testing.T) {
	tenantID := uuid.New()
	h := NewAddonHandler(&fakeAddonSvc{})
	badReqID := "not-a-uuid"
	c, w := newHandlerCtx(http.MethodPost, "/", tenantID, map[string]any{
		"limit_key": "llm_token_quota_monthly", "tokens_consumed": 100,
		"period_start": time.Now().UTC().Format(time.RFC3339), "request_id": &badReqID,
	})
	h.RecordDrawdownInternal(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// ── ShortfallHandler ──────────────────────────────────────────────────────

func TestShortfallHandler_List_200(t *testing.T) {
	tenantID := uuid.New()
	h := NewShortfallHandler(&fakeAddonSvc{shortfallsRes: []domain.QuotaAddonShortfall{}})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	h.List(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestShortfallHandler_List_WithStatus_200(t *testing.T) {
	tenantID := uuid.New()
	h := NewShortfallHandler(&fakeAddonSvc{shortfallsRes: []domain.QuotaAddonShortfall{}})
	c, w := newHandlerCtx(http.MethodGet, "/?status=under_review", tenantID, nil)
	h.List(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestShortfallHandler_List_OldStatus_400(t *testing.T) {
	h := NewShortfallHandler(&fakeAddonSvc{})
	c, w := newHandlerCtx(http.MethodGet, "/?status=pending_approval", uuid.New(), nil)
	h.List(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func resolveCtx(t *testing.T, h *ShortfallHandler, tenantID, sfID uuid.UUID, ifMatch string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	c, w := newHandlerCtx(http.MethodPatch, "/", tenantID, body)
	c.Params = gin.Params{{Key: "shortfall_id", Value: sfID.String()}}
	if ifMatch != "" {
		c.Request.Header.Set("If-Match", ifMatch)
	}
	withOperatorRole(c, tenantID, uuid.New().String())
	h.Resolve(c)
	return w
}

// ENT-O7 (ENT-D11): a metering correction resolved with Usage & Metering's
// correction_id; the owner is derived, If-Match carries the version read.
func TestShortfallHandler_Resolve_MeteringCorrection_200(t *testing.T) {
	tenantID, sfID := uuid.New(), uuid.New()
	now := time.Now().UTC()
	res, owner := domain.ResolutionMeteringCorrection, domain.OwnerUsageMetering
	ref := uuid.NewString()
	svc := &fakeAddonSvc{resolveRes: &domain.QuotaAddonShortfall{
		ID: sfID, TenantID: tenantID, Status: domain.ShortfallStatusResolved,
		Resolution: &res, DispositionOwner: &owner, DispositionRef: &ref,
		RecordVersion: 4, CreatedAt: now, UpdatedAt: now, ResolvedAt: &now,
	}}
	w := resolveCtx(t, NewShortfallHandler(svc), tenantID, sfID, `"3"`, map[string]any{
		"status": "resolved", "resolution": "metering_correction", "disposition_ref": ref,
		"reason": "late records double-counted; Usage & Metering corrected the period",
	})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, `"4"`, w.Header().Get("ETag"))
	assert.Contains(t, w.Body.String(), `"disposition_owner":"usage_metering"`)

	req := svc.lastResolve
	require.NotNil(t, req)
	assert.Equal(t, tenantID, req.TenantID)
	assert.Equal(t, domain.ShortfallStatusResolved, req.Status)
	assert.Equal(t, domain.ResolutionMeteringCorrection, *req.Resolution)
	assert.Equal(t, int64(3), req.IfMatch)
	assert.Equal(t, ref, *req.DispositionRef)
}

func TestShortfallHandler_Resolve_IfMatchForms(t *testing.T) {
	for _, h := range []string{`3`, `"3"`, `W/"3"`} {
		v, ok := parseIfMatch(h)
		assert.True(t, ok, h)
		assert.Equal(t, int64(3), v, h)
	}
	for _, h := range []string{``, `*`, `"0"`, `abc`} {
		_, ok := parseIfMatch(h)
		assert.False(t, ok, h)
	}
}

func TestShortfallHandler_Resolve_MissingIfMatch_400(t *testing.T) {
	w := resolveCtx(t, NewShortfallHandler(&fakeAddonSvc{}), uuid.New(), uuid.New(), "", map[string]any{
		"status": "under_review", "reason": "looking",
	})
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestShortfallHandler_Resolve_InvalidShortfallID(t *testing.T) {
	tenantID := uuid.New()
	h := NewShortfallHandler(&fakeAddonSvc{})
	c, w := newHandlerCtx(http.MethodPatch, "/", tenantID, nil)
	c.Params = gin.Params{{Key: "shortfall_id", Value: "not-a-uuid"}}
	h.Resolve(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestShortfallHandler_Resolve_BindError(t *testing.T) {
	w := resolveCtx(t, NewShortfallHandler(&fakeAddonSvc{}), uuid.New(), uuid.New(), `"1"`, nil)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestShortfallHandler_Resolve_ServiceErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want int
	}{
		"ref required":     {domain.NewError(domain.ErrDispositionRefRequired, "x"), http.StatusBadRequest},
		"already resolved": {domain.NewError(domain.ErrShortfallAlreadyResolved, "x"), http.StatusConflict},
		"stale If-Match":   {domain.NewError(domain.ErrOptimisticLockConflict, "x"), http.StatusConflict},
		"not found":        {domain.NewError(domain.ErrShortfallNotFound, "x"), http.StatusNotFound},
	} {
		w := resolveCtx(t, NewShortfallHandler(&fakeAddonSvc{resolveErr: tc.err}), uuid.New(), uuid.New(), `"1"`,
			map[string]any{"status": "resolved", "resolution": "accepted_loss", "reason": "r"})
		assert.Equal(t, tc.want, w.Code, name)
	}
}

// ENT-O6 across tenants: default status open, keyset cursor round-trips.
func TestShortfallHandler_ListAllTenants(t *testing.T) {
	now := time.Now().UTC()
	items := []domain.QuotaAddonShortfall{
		{ID: uuid.New(), TenantID: uuid.New(), Status: domain.ShortfallStatusOpen, CreatedAt: now},
		{ID: uuid.New(), TenantID: uuid.New(), Status: domain.ShortfallStatusOpen, CreatedAt: now.Add(-time.Minute)},
	}
	svc := &fakeAddonSvc{shortfallsRes: items}
	h := NewShortfallHandler(svc)

	c, w := newHandlerCtx(http.MethodGet, "/?limit=2", uuid.Nil, nil)
	h.ListAllTenants(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, []domain.ShortfallStatus{domain.ShortfallStatusOpen}, svc.lastShortfallFilter.Statuses)
	assert.Equal(t, 2, svc.lastShortfallFilter.Limit)
	var page ShortfallPageResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
	require.Len(t, page.Items, 2)
	require.NotNil(t, page.NextCursor, "a full page has a next cursor")

	c, w = newHandlerCtx(http.MethodGet, "/?status=resolved&cursor="+*page.NextCursor, uuid.Nil, nil)
	svc.shortfallsRes = items[:1]
	h.ListAllTenants(c)
	require.Equal(t, http.StatusOK, w.Code)
	f := svc.lastShortfallFilter
	assert.Equal(t, []domain.ShortfallStatus{domain.ShortfallStatusResolved}, f.Statuses)
	assert.Equal(t, 50, f.Limit)
	require.NotNil(t, f.BeforeAt)
	assert.True(t, items[1].CreatedAt.Equal(*f.BeforeAt))
	assert.Equal(t, items[1].ID, *f.BeforeID)
	page = ShortfallPageResponse{}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
	assert.Nil(t, page.NextCursor, "a short page is the last")
}

func TestShortfallHandler_ListAllTenants_BadInput_400(t *testing.T) {
	for _, q := range []string{"?limit=0", "?limit=201", "?limit=x", "?cursor=!!!", "?cursor=bm9waXBl", "?status=approved"} {
		c, w := newHandlerCtx(http.MethodGet, "/"+q, uuid.Nil, nil)
		NewShortfallHandler(&fakeAddonSvc{}).ListAllTenants(c)
		assert.Equal(t, http.StatusBadRequest, w.Code, q)
	}
}

func TestShortfallHandler_ListAllTenants_ServiceError(t *testing.T) {
	c, w := newHandlerCtx(http.MethodGet, "/", uuid.Nil, nil)
	NewShortfallHandler(&fakeAddonSvc{shortfallsErr: domain.NewError(domain.ErrDBUnavailable, "x")}).ListAllTenants(c)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

// ── TrialHandler ──────────────────────────────────────────────────────────

func TestTrialHandler_AssignProfile_200(t *testing.T) {
	tenantID := uuid.New()
	now := time.Now().UTC()
	profile := "full_plan"
	h := NewTrialHandler(&fakeTrialSvc{assignRes: &domain.TenantTrialAssignment{
		TenantID: tenantID, Profile: domain.TrialProfileFullPlan,
		StartsAt: now, EndsAt: now.Add(24 * time.Hour), CreatedAt: now, UpdatedAt: now,
	}})
	c, w := newHandlerCtx(http.MethodPut, "/", tenantID, map[string]any{
		"plan_code": "starter",
		"profile":   profile,
		"starts_at": now.Format(time.RFC3339),
		"ends_at":   now.Add(24 * time.Hour).Format(time.RFC3339),
		"reason":    "partner evaluation",
	})
	withOperatorRole(c, tenantID, uuid.New().String())
	h.AssignProfile(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestTrialHandler_AssignProfile_BindError(t *testing.T) {
	tenantID := uuid.New()
	h := NewTrialHandler(&fakeTrialSvc{})
	c, w := newHandlerCtx(http.MethodPut, "/", tenantID, nil)
	h.AssignProfile(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestTrialHandler_GetAssignment_200(t *testing.T) {
	tenantID := uuid.New()
	now := time.Now().UTC()
	h := NewTrialHandler(&fakeTrialSvc{getAssignRes: &domain.TenantTrialAssignment{
		TenantID: tenantID, CreatedAt: now, UpdatedAt: now,
	}})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	h.GetAssignment(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestTrialHandler_GetAssignment_ServiceError(t *testing.T) {
	tenantID := uuid.New()
	h := NewTrialHandler(&fakeTrialSvc{getAssignErr: domain.NewError(domain.ErrTrialAssignmentNotFound, "not found")})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	h.GetAssignment(c)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestTrialHandler_PurgeTrial_204(t *testing.T) {
	tenantID := uuid.New()
	h := NewTrialHandler(&fakeTrialSvc{})
	c, w := newHandlerCtx(http.MethodDelete, "/", tenantID, nil)
	h.PurgeTrial(c)
	c.Writer.WriteHeaderNow()
	assert.Equal(t, http.StatusNoContent, w.Code)
}

func TestTrialHandler_ListOverrides_200(t *testing.T) {
	tenantID := uuid.New()
	h := NewTrialHandler(&fakeTrialSvc{listOvRes: []domain.TrialEntitlementOverride{}})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	h.ListOverrides(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestTrialHandler_SetOverride_200(t *testing.T) {
	tenantID := uuid.New()
	now := time.Now().UTC()
	val := int64(99)
	h := NewTrialHandler(&fakeTrialSvc{setOvRes: &domain.TrialEntitlementOverride{
		TenantID: tenantID, LimitKey: domain.LimitKeyAPIRateLimitRPS, Value: &val, CreatedAt: now, UpdatedAt: now,
	}})
	c, w := newHandlerCtx(http.MethodPut, "/", tenantID, map[string]any{"value": 99})
	c.Params = gin.Params{{Key: "limitKey", Value: "api_rate_limit_rps"}}
	withOperatorRole(c, tenantID, uuid.New().String())
	h.SetOverride(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestTrialHandler_SetOverride_BindError(t *testing.T) {
	tenantID := uuid.New()
	h := NewTrialHandler(&fakeTrialSvc{})
	c, w := newHandlerCtx(http.MethodPut, "/", tenantID, "bad-json-string")
	c.Params = gin.Params{{Key: "limitKey", Value: "tender_limit"}}
	h.SetOverride(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestTrialHandler_RemoveOverride_204(t *testing.T) {
	tenantID := uuid.New()
	h := NewTrialHandler(&fakeTrialSvc{})
	c, w := newHandlerCtx(http.MethodDelete, "/", tenantID, nil)
	c.Params = gin.Params{{Key: "limitKey", Value: "api_rate_limit_rps"}}
	h.RemoveOverride(c)
	c.Writer.WriteHeaderNow()
	assert.Equal(t, http.StatusNoContent, w.Code)
}

func TestTrialHandler_RemoveOverride_ServiceError(t *testing.T) {
	tenantID := uuid.New()
	h := NewTrialHandler(&fakeTrialSvc{removeOvErr: domain.NewError(domain.ErrTrialOverrideNotFound, "not found")})
	c, w := newHandlerCtx(http.MethodDelete, "/", tenantID, nil)
	c.Params = gin.Params{{Key: "limitKey", Value: "tender_limit"}}
	h.RemoveOverride(c)
	assert.Equal(t, http.StatusNotFound, w.Code)
}

// ── actorFromClaims ───────────────────────────────────────────────────────

func TestActorFromClaims_NoRC_ReturnsNil(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	assert.Equal(t, uuid.Nil, actorFromClaims(c))
}

func TestActorFromClaims_ValidUserID_ParsesUUID(t *testing.T) {
	tenantID := uuid.New()
	userID := uuid.New()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	withOperatorRole(c, tenantID, userID.String())
	got := actorFromClaims(c)
	assert.Equal(t, userID, got)
}

func TestActorFromClaims_InvalidUserID_ReturnsNil(t *testing.T) {
	tenantID := uuid.New()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	withOperatorRole(c, tenantID, "not-a-uuid")
	got := actorFromClaims(c)
	assert.Equal(t, uuid.Nil, got)
}

// ── PlansHandler ──────────────────────────────────────────────────────────

func TestPlansHandler_ListPlans_200(t *testing.T) {
	tenantID := uuid.New()
	h := NewPlansHandler(&fakeCatalogSvc{listPlansRes: []string{"starter", "pro"}})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	h.ListPlans(c)
	assert.Equal(t, http.StatusOK, w.Code)
	var resp struct {
		PlanCodes []string `json:"plan_codes"`
	}
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.ElementsMatch(t, []string{"starter", "pro"}, resp.PlanCodes)
}

func TestPlansHandler_GetCurrentPlan_200(t *testing.T) {
	tenantID := uuid.New()
	h := NewPlansHandler(&fakeCatalogSvc{getPlanRes: &domain.Plan{Code: "starter"}})
	c, w := newHandlerCtx(http.MethodGet, "/?plan_code=starter", tenantID, nil)
	h.GetCurrentPlan(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestPlansHandler_GetCurrentPlan_MissingPlanCode(t *testing.T) {
	tenantID := uuid.New()
	h := NewPlansHandler(&fakeCatalogSvc{})
	c, w := newHandlerCtx(http.MethodGet, "/", tenantID, nil)
	h.GetCurrentPlan(c)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestPlansHandler_GetCurrentPlan_ServiceError(t *testing.T) {
	tenantID := uuid.New()
	h := NewPlansHandler(&fakeCatalogSvc{getPlanErr: errors.New("iam down")})
	c, w := newHandlerCtx(http.MethodGet, "/?plan_code=starter", tenantID, nil)
	h.GetCurrentPlan(c)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestPlansHandler_RefreshCatalog_200(t *testing.T) {
	tenantID := uuid.New()
	h := NewPlansHandler(&fakeCatalogSvc{})
	c, w := newHandlerCtx(http.MethodPost, "/", tenantID, nil)
	c.Params = gin.Params{{Key: "planCode", Value: "starter"}}
	h.RefreshCatalog(c)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestPlansHandler_RefreshCatalog_ServiceError(t *testing.T) {
	tenantID := uuid.New()
	h := NewPlansHandler(&fakeCatalogSvc{refreshErr: errors.New("iam down")})
	c, w := newHandlerCtx(http.MethodPost, "/", tenantID, nil)
	c.Params = gin.Params{{Key: "planCode", Value: "starter"}}
	h.RefreshCatalog(c)
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// The resolver is the operator's sub; without it ENT-O7 refuses (Audit Log
// reply, 1 Dec 2026: the actor must be the operator's Keycloak sub).
func TestShortfallHandler_Resolve_NoOperatorID_403(t *testing.T) {
	svc := &fakeAddonSvc{}
	c, w := newHandlerCtx(http.MethodPatch, "/", uuid.New(), map[string]any{
		"status": "resolved", "resolution": "accepted_loss", "reason": "r",
	})
	c.Params = gin.Params{{Key: "shortfall_id", Value: uuid.NewString()}}
	c.Request.Header.Set("If-Match", "1")
	NewShortfallHandler(svc).Resolve(c)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Nil(t, svc.lastResolve, "service not called")
}

func TestShortfallHandler_Resolve_ResolverIsOperatorSub(t *testing.T) {
	svc := &fakeAddonSvc{resolveRes: &domain.QuotaAddonShortfall{ID: uuid.New(), RecordVersion: 2}}
	tenantID, sub := uuid.New(), uuid.New()
	c, w := newHandlerCtx(http.MethodPatch, "/", tenantID, map[string]any{
		"status": "resolved", "resolution": "accepted_loss", "reason": "r",
	})
	c.Params = gin.Params{{Key: "shortfall_id", Value: uuid.NewString()}}
	c.Request.Header.Set("If-Match", "1")
	withOperatorRole(c, tenantID, sub.String())
	NewShortfallHandler(svc).Resolve(c)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, sub, svc.lastResolve.ResolvedBy)
}
