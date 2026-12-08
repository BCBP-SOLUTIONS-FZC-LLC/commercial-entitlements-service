package http

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// ── Effective Set ─────────────────────────────────────────────────────────

type EffectiveSetResponse struct {
	TenantID uuid.UUID `json:"tenant_id"`
	Version  int64     `json:"version"`
	PlanCode string    `json:"plan_code"`
	// State is the tenant's entitlement state (LLD §5.4, EC-4). Information
	// only: no state changes a limit. read_only is never emitted.
	State        string   `json:"state" enums:"active,trial,grace_period,suspended,offboarded,provisioning"`
	FeatureFlags []string `json:"feature_flags"`
	ModelTier    string   `json:"model_tier"`
	// CustomBranding is the plan's branding level from Catalog, passed through
	// (C-COM-6). Treat any value other than "none" as branded.
	CustomBranding string                        `json:"custom_branding" example:"logo"`
	Limits         map[string]LimitValueResponse `json:"limits"`
	TrialProfile   *string                       `json:"trial_profile,omitempty"`
	Cause          string                        `json:"cause"`
	ComputedAt     time.Time                     `json:"computed_at"`
	// AddonEligibility reports per-resource eligibility for quota add-on purchases.
	// Billing reads llm_tokens in v1 for the BIL-ADD-1 check (BL-OQ-3).
	AddonEligibility map[string]AddonResourceEligibilityResponse `json:"addon_eligibility"`
}

// AddonResourceEligibilityResponse is the HTTP representation of per-resource
// add-on eligibility. Reason is null when eligible, one of "trial" / "not_active" /
// "unlimited_quota" when not.
type AddonResourceEligibilityResponse struct {
	Eligible bool    `json:"eligible"`
	Reason   *string `json:"reason"`
}

type LimitValueResponse struct {
	Value *int64 `json:"value"` // null means unlimited
	// AddonBalance is the remaining add-on balance included in Value (EN-4,
	// agreed with Usage & Metering as UM-5). Only on llm_token_quota_monthly;
	// omitted when 0 and when Value is null.
	AddonBalance int64 `json:"addon_balance,omitempty" example:"1000000" minimum:"0"`
}

func effectiveSetToResponse(es *domain.EffectiveSet) EffectiveSetResponse {
	limits := make(map[string]LimitValueResponse, len(es.Limits))
	for k, v := range es.Limits {
		lv := LimitValueResponse{Value: v.Value}
		if v.Value != nil {
			lv.AddonBalance = v.AddonBalance
		}
		limits[string(k)] = lv
	}
	// The contract (LLD §5.2) says feature_flags is always an array, never
	// null: Workflow Execution and the AI team treat a non-array as an
	// unreadable answer and fall back.
	flags := es.FeatureFlags
	if flags == nil {
		flags = []string{}
	}
	// A set cached in Valkey before 000014 has no value; never answer "" (a
	// consumer treats anything but "none" as branded).
	branding := es.CustomBranding
	if branding == "" {
		branding = "none"
	}
	return EffectiveSetResponse{
		TenantID:         es.TenantID,
		Version:          es.Version,
		PlanCode:         es.PlanCode,
		State:            string(es.State),
		FeatureFlags:     flags,
		ModelTier:        es.ModelTier,
		CustomBranding:   branding,
		Limits:           limits,
		TrialProfile:     es.TrialProfile,
		Cause:            string(es.Cause),
		ComputedAt:       es.ComputedAt,
		AddonEligibility: addonEligibilityToResponse(es.AddonEligibility),
	}
}

func addonEligibilityToResponse(m map[string]domain.AddonResourceEligibility) map[string]AddonResourceEligibilityResponse {
	out := make(map[string]AddonResourceEligibilityResponse, len(m))
	for k, v := range m {
		out[k] = AddonResourceEligibilityResponse{Eligible: v.Eligible, Reason: v.Reason}
	}
	return out
}

// ── Override ──────────────────────────────────────────────────────────────

// OptionalInt64 is the override `value`: it records whether the field was
// sent, so a missing field is refused while an explicit null still means
// unlimited (LLD :1609, :1701). A wrong type fails as it did for *int64.
type OptionalInt64 struct {
	Set bool
	V   *int64
}

// UnmarshalJSON runs only when the key is present in the body. The decoder
// does not name the field for an error from here, so a wrong type names
// "value" itself and still answers "must be an integer" on field value.
func (o *OptionalInt64) UnmarshalJSON(b []byte) error {
	o.Set = true
	err := json.Unmarshal(b, &o.V)
	var ute *json.UnmarshalTypeError
	if errors.As(err, &ute) && ute.Field == "" {
		ute.Field = "value"
	}
	return err
}

type SetOverrideBody struct {
	// value and reason are required, but checked by the handler and the
	// service (invalid_value, reason_required), not by binding, so each 400
	// carries a field code (LLD §17). validate:"required" only documents them
	// for swag: Gin's validator reads the binding tag alone.

	Value     OptionalInt64 `json:"value" swaggertype:"integer" validate:"required" extensions:"x-nullable"` // null = unlimited
	Reason    string        `json:"reason" validate:"required"`
	ExpiresAt *time.Time    `json:"expires_at,omitempty"`
}

// RemoveOverrideBody carries the optional reason for a DELETE override.
// Reason is intentionally not binding:"required" — DELETE operations do not
// mandate a reason in the HTTP body, though callers should supply one for
// audit trail completeness.
type RemoveOverrideBody struct {
	Reason string `json:"reason"`
}

type OverrideResponse struct {
	TenantID      uuid.UUID  `json:"tenant_id"`
	LimitKey      string     `json:"limit_key"`
	Value         *int64     `json:"value"`
	Reason        string     `json:"reason"`
	SetBy         uuid.UUID  `json:"set_by"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	RecordVersion int64      `json:"record_version"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

type OverrideHistoryResponse struct {
	ID        int64     `json:"id"`
	TenantID  uuid.UUID `json:"tenant_id"`
	LimitKey  string    `json:"limit_key"`
	OldValue  *int64    `json:"old_value"`
	NewValue  *int64    `json:"new_value"`
	Action    string    `json:"action"`
	Reason    string    `json:"reason"`
	ActorID   uuid.UUID `json:"actor_id"`
	CreatedAt time.Time `json:"created_at"`
}

func overrideToResponse(o *domain.Override) OverrideResponse {
	return OverrideResponse{
		TenantID:      o.TenantID,
		LimitKey:      string(o.LimitKey),
		Value:         o.Value,
		Reason:        o.Reason,
		SetBy:         o.SetBy,
		ExpiresAt:     o.ExpiresAt,
		RecordVersion: o.RecordVersion,
		UpdatedAt:     o.UpdatedAt,
	}
}

func overrideHistoryToResponse(h domain.OverrideHistory) OverrideHistoryResponse {
	return OverrideHistoryResponse{
		ID:        h.ID,
		TenantID:  h.TenantID,
		LimitKey:  string(h.LimitKey),
		OldValue:  h.OldValue,
		NewValue:  h.NewValue,
		Action:    string(h.Action),
		Reason:    h.Reason,
		ActorID:   h.ActorID,
		CreatedAt: h.CreatedAt,
	}
}

// ── Addon ─────────────────────────────────────────────────────────────────

type AddAddonBody struct {
	// total_tokens (> 0) and reason are required, but checked by the service
	// (tokens_required, reason_required), not by binding, so missing, 0 and
	// negative carry the field code (LLD §17). validate:"required" only
	// documents them for swag: Gin's validator reads the binding tag alone.

	LimitKey    string     `json:"limit_key" binding:"required"`
	TotalTokens int64      `json:"total_tokens" validate:"required"`
	Reason      string     `json:"reason" validate:"required"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

type AddonResponse struct {
	ID       uuid.UUID `json:"id"`
	TenantID uuid.UUID `json:"tenant_id"`
	LimitKey string    `json:"limit_key"`
	// TotalTokens is the original purchased/granted quantity; immutable.
	TotalTokens int64 `json:"total_tokens"`
	// RemainingTokens is the effective, still-usable balance.
	RemainingTokens int64 `json:"remaining_tokens"`
	// RefundedTokens is the sum of applied Billing refunds (refund ledger).
	RefundedTokens int64 `json:"refunded_tokens"`
	// ConsumedTokens = total − remaining − refunded (drawn by usage). For an
	// expired, revoked or forfeited pack it also includes the forfeited balance.
	ConsumedTokens int64 `json:"consumed_tokens"`
	// Removable: active and nothing drawn — ENT-O5 DELETE would succeed.
	Removable     bool       `json:"removable"`
	GrantedBy     uuid.UUID  `json:"granted_by"`
	Reason        string     `json:"reason"`
	Status        string     `json:"status"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	RecordVersion int64      `json:"record_version"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

func addonToResponse(a *domain.QuotaAddon) AddonResponse {
	return AddonResponse{
		ID:              a.ID,
		TenantID:        a.TenantID,
		LimitKey:        string(a.LimitKey),
		TotalTokens:     a.TotalTokens,
		RemainingTokens: a.RemainingTokens,
		RefundedTokens:  a.RefundedTokens,
		ConsumedTokens:  a.ConsumedTokens(),
		Removable:       a.Removable(),
		GrantedBy:       a.GrantedBy,
		Reason:          a.Reason,
		Status:          string(a.Status),
		ExpiresAt:       a.ExpiresAt,
		RecordVersion:   a.RecordVersion,
		CreatedAt:       a.CreatedAt,
		UpdatedAt:       a.UpdatedAt,
	}
}

// ── Drawdown ──────────────────────────────────────────────────────────────

type RecordDrawdownBody struct {
	LimitKey       string    `json:"limit_key" binding:"required"`
	TokensConsumed int64     `json:"tokens_consumed" binding:"required,gt=0"`
	PeriodStart    time.Time `json:"period_start" binding:"required"`
	RequestID      *string   `json:"request_id,omitempty"` // idempotency key
}

type DrawdownResponse struct {
	ID             uuid.UUID  `json:"id"`
	TenantID       uuid.UUID  `json:"tenant_id"`
	LimitKey       string     `json:"limit_key"`
	TokensConsumed int64      `json:"tokens_consumed"`
	PeriodStart    time.Time  `json:"period_start"`
	RequestID      *uuid.UUID `json:"request_id,omitempty"`
	RecordedAt     time.Time  `json:"recorded_at"`
}

func drawdownToResponse(d *domain.QuotaAddonDrawdown) DrawdownResponse {
	return DrawdownResponse{
		ID:             d.ID,
		TenantID:       d.TenantID,
		LimitKey:       string(d.LimitKey),
		TokensConsumed: d.TokensConsumed,
		PeriodStart:    d.PeriodStart,
		RequestID:      d.RequestID,
		RecordedAt:     d.RecordedAt,
	}
}

// ── Shortfall ─────────────────────────────────────────────────────────────

type ShortfallResponse struct {
	ID               uuid.UUID  `json:"id"`
	TenantID         uuid.UUID  `json:"tenant_id"`
	DrawdownID       uuid.UUID  `json:"drawdown_id"`
	LimitKey         string     `json:"limit_key"`
	Requested        int64      `json:"requested"`
	Available        int64      `json:"available"`
	Shortfall        int64      `json:"shortfall"`
	Status           string     `json:"status" enums:"open,under_review,resolved"`
	Resolution       *string    `json:"resolution,omitempty" enums:"accepted_loss,entitlement_correction,metering_correction,billing_escalation"`
	DispositionOwner *string    `json:"disposition_owner,omitempty" enums:"commercial,entitlements,usage_metering"`
	DispositionBy    *uuid.UUID `json:"disposition_by,omitempty"`
	DispositionRef   *string    `json:"disposition_ref,omitempty"`
	Reason           *string    `json:"reason,omitempty"`
	AutoAccepted     bool       `json:"auto_accepted"`
	Escalated        bool       `json:"escalated"`
	RecordVersion    int64      `json:"record_version"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
	ResolvedAt       *time.Time `json:"resolved_at,omitempty"`
}

// ShortfallPageResponse is one ENT-O6 page across tenants.
type ShortfallPageResponse struct {
	Items      []ShortfallResponse `json:"items"`
	NextCursor *string             `json:"next_cursor"`
}

// ResolveShortfallBody is the ENT-O7 body (ENT-D11).
type ResolveShortfallBody struct {
	// Status is under_review or resolved.
	Status string `json:"status" binding:"required" enums:"under_review,resolved"`
	// Resolution is required when status is resolved.
	Resolution *string `json:"resolution,omitempty" enums:"accepted_loss,entitlement_correction,metering_correction,billing_escalation"`
	// DispositionRef is required for every resolution but accepted_loss: the
	// ENT-O5 correction, Usage & Metering's correction_id (a UUID), or the
	// Billing case.
	DispositionRef *string `json:"disposition_ref,omitempty"`
	Reason         string  `json:"reason" binding:"required"`
}

func shortfallToResponse(s *domain.QuotaAddonShortfall) ShortfallResponse {
	return ShortfallResponse{
		ID:               s.ID,
		TenantID:         s.TenantID,
		DrawdownID:       s.DrawdownID,
		LimitKey:         string(s.LimitKey),
		Requested:        s.Requested,
		Available:        s.Available,
		Shortfall:        s.Shortfall,
		Status:           string(s.Status),
		Resolution:       optEnum(s.Resolution),
		DispositionOwner: optEnum(s.DispositionOwner),
		DispositionBy:    s.DispositionBy,
		DispositionRef:   s.DispositionRef,
		Reason:           s.Reason,
		AutoAccepted:     s.AutoAccepted,
		Escalated:        s.Escalated,
		RecordVersion:    s.RecordVersion,
		CreatedAt:        s.CreatedAt,
		UpdatedAt:        s.UpdatedAt,
		ResolvedAt:       s.ResolvedAt,
	}
}

// optEnum renders an optional enum value.
func optEnum[T ~string](v *T) *string {
	if v == nil {
		return nil
	}
	s := string(*v)
	return &s
}

// ── Trial ─────────────────────────────────────────────────────────────────

type AssignTrialProfileBody struct {
	PlanCode string    `json:"plan_code" binding:"required"`
	Profile  string    `json:"profile" binding:"required"`
	StartsAt time.Time `json:"starts_at" binding:"required"`
	EndsAt   time.Time `json:"ends_at" binding:"required"`
	Reason   string    `json:"reason" binding:"required"`
}

type TrialAssignmentResponse struct {
	TenantID      uuid.UUID `json:"tenant_id"`
	PlanCode      string    `json:"plan_code"`
	Profile       string    `json:"profile"`
	StartsAt      time.Time `json:"starts_at"`
	EndsAt        time.Time `json:"ends_at"`
	SetBy         uuid.UUID `json:"set_by"`
	RecordVersion int64     `json:"record_version"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type SetTrialOverrideBody struct {
	Value OptionalInt64 `json:"value" swaggertype:"integer" validate:"required" extensions:"x-nullable"` // null = unlimited
	// Reason is optional; recorded on the AL-5 audit entry when given.
	Reason string `json:"reason,omitempty" example:"Partner evaluation needs a higher token quota"`
}

type TrialOverrideResponse struct {
	TenantID  uuid.UUID `json:"tenant_id"`
	LimitKey  string    `json:"limit_key"`
	Value     *int64    `json:"value"`
	SetBy     uuid.UUID `json:"set_by"`
	UpdatedAt time.Time `json:"updated_at"`
}

func trialAssignmentToResponse(a *domain.TenantTrialAssignment) TrialAssignmentResponse {
	return TrialAssignmentResponse{
		TenantID:      a.TenantID,
		PlanCode:      a.PlanCode,
		Profile:       string(a.Profile),
		StartsAt:      a.StartsAt,
		EndsAt:        a.EndsAt,
		SetBy:         a.SetBy,
		RecordVersion: a.RecordVersion,
		UpdatedAt:     a.UpdatedAt,
	}
}

func trialOverrideToResponse(o *domain.TrialEntitlementOverride) TrialOverrideResponse {
	return TrialOverrideResponse{
		TenantID:  o.TenantID,
		LimitKey:  string(o.LimitKey),
		Value:     o.Value,
		SetBy:     o.SetBy,
		UpdatedAt: o.UpdatedAt,
	}
}

// ── Plan ──────────────────────────────────────────────────────────────────

type PlanResponse struct {
	Code                    string `json:"code"`
	DisplayName             string `json:"display_name"`
	ModelTier               string `json:"model_tier"`
	LLMTokenQuotaMonthly    *int64 `json:"llm_token_quota_monthly"`
	APIRequestBudgetMonthly *int64 `json:"api_request_budget_monthly"`
	APIRateLimitRPS         int    `json:"api_rate_limit_rps"`
	WorkflowTemplateLimit   *int   `json:"workflow_template_limit"`
	TenderLimit             *int   `json:"tender_limit"`
	RecordVersion           int64  `json:"record_version"`
}

func planToResponse(p *domain.Plan) PlanResponse {
	return PlanResponse{
		Code:                    p.Code,
		DisplayName:             p.DisplayName,
		ModelTier:               p.ModelTier,
		LLMTokenQuotaMonthly:    p.LLMTokenQuotaMonthly,
		APIRequestBudgetMonthly: p.APIRequestBudgetMonthly,
		APIRateLimitRPS:         p.APIRateLimitRPS,
		WorkflowTemplateLimit:   p.WorkflowTemplateLimit,
		TenderLimit:             p.TenderLimit,
		RecordVersion:           p.RecordVersion,
	}
}

// ── Actor extraction helpers ──────────────────────────────────────────────
// (actor extraction is handled by actorFromClaims in override_handler.go)
