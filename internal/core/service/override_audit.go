package service

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// Override audit (Audit Log LLD §7.1, D-32). Subscription and trial overrides
// share config.entitlement_override.set / .removed / .expired, told apart by
// metadata scope. Both scopes share the target type entitlement_override, so a
// query by target shows a limit's whole override history (Audit Log D-32).
const (
	overrideScopeSubscription = "subscription"
	overrideScopeTrial        = "trial"
)

// overrideAuditAction maps an override action to its AL-5 entry type,
// action and source_event_type.
var overrideAuditAction = map[domain.OverrideAction]struct{ entryType, action, sourceEventType string }{
	domain.ActionSet:     {"config.entitlement_override.set", "set", "EntitlementOverrideSet"},
	domain.ActionRemoved: {"config.entitlement_override.removed", "removed", "EntitlementOverrideRemoved"},
	domain.ActionExpired: {"config.entitlement_override.expired", "expired", "EntitlementOverrideExpired"},
}

// overrideAudit is one override change to record on AL-5.
type overrideAudit struct {
	tenantID  uuid.UUID
	limitKey  domain.LimitKey
	scope     string
	action    domain.OverrideAction
	actor     port.AuditActor
	value     *int64 // new value; nil = unlimited (set) or none (removed/expired)
	previous  *int64 // value before the change, when there was one
	hadPrev   bool
	expiresAt *time.Time
	reason    string
	at        time.Time
	// version distinguishes successive changes of the same override in the
	// idempotency key (record_version, or the expiry time for expiries).
	version string
}

func (o overrideAudit) entry() port.AuditEntry {
	a := overrideAuditAction[o.action]
	meta := map[string]any{
		"scope":     o.scope,
		"limit_key": string(o.limitKey),
	}
	if o.action == domain.ActionSet {
		meta["value"] = o.value // null means unlimited
	}
	if o.hadPrev {
		meta["previous_value"] = o.previous
	}
	if o.expiresAt != nil {
		meta["expires_at"] = o.expiresAt.UTC().Format(time.RFC3339)
	}
	if o.reason != "" {
		putAuditReason(meta, o.reason) // capped at maxAuditReasonBytes (D-037)
	}
	tenantID := o.tenantID
	seed := fmt.Sprintf("override:%s:%s:%s:%s:%s", o.scope, o.tenantID, o.limitKey, a.action, o.version)
	return port.AuditEntry{
		TenantID:        &tenantID,
		EntryType:       a.entryType,
		Action:          a.action,
		SourceEventType: a.sourceEventType,
		Actor:           o.actor,
		Target:          &port.AuditTarget{Type: "entitlement_override", ID: string(o.limitKey)},
		OccurredAt:      o.at,
		Metadata:        meta,
		IdempotencyKey:  uuid.NewSHA1(uuid.NameSpaceDNS, []byte(seed)).String(),
	}
}
