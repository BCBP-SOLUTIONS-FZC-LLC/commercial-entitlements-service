// Package domain holds the core entity types for the Commercial Entitlements service.
package domain

import (
	"time"

	"github.com/google/uuid"
)

// UUID is an alias for uuid.UUID for use in domain code and adapter key builders.
type UUID = uuid.UUID

// EventTypeTenantEntitlementsChanged is the canonical event type emitted after
// every recomputation of a tenant's effective entitlement set.
const EventTypeTenantEntitlementsChanged = "tenant_entitlements_changed"

// TopicEntitlements is the SNS topic that carries entitlement events.
const TopicEntitlements = "entitlements"

// TopicForEvent returns the topic name for the given event type.
// Currently all events go to the single entitlements topic.
func TopicForEvent(_ string) string {
	return TopicEntitlements
}

// DomainEvent wraps a typed payload for transactional outbox enqueue.
// The eventbus adapter constructs the platform-events envelope from these fields.
// Field names follow the reference implementation (iam-org-membership).
type DomainEvent struct {
	// Type is the event type string, e.g. "tenant_entitlements_changed".
	Type string

	// Data is the JSON-serialisable body of the event (called Payload in LLD).
	Data any

	// TenantID is used as the tenant envelope field.
	TenantID uuid.UUID

	// Subject identifies the primary resource (e.g. tenant ID string).
	Subject string

	// Actor is the user/service that triggered the event.
	Actor string

	// IPAddress is set for user-initiated events (from HTTP request context).
	IPAddress string

	// UserAgent is set for user-initiated events (from HTTP request context).
	UserAgent string

	// OccurredAt is the wall-clock time the domain action completed.
	OccurredAt time.Time
}

// CommercialSystemActor is the envelope actor of events the commercial system
// produces on its own (D-30). Audit Log records it as the service account
// 00000000-0000-0000-0000-0000000000c1, not as an unattributed IAM event.
const CommercialSystemActor = "commercial-system"

// NewEvent constructs a DomainEvent with current time.
func NewEvent(eventType string, payload any) *DomainEvent {
	return &DomainEvent{
		Type:       eventType,
		Data:       payload,
		OccurredAt: time.Now().UTC(),
	}
}

// NewTenantEvent constructs a DomainEvent scoped to a specific tenant.
func NewTenantEvent(eventType string, tenantID uuid.UUID, payload any) *DomainEvent {
	ev := NewEvent(eventType, payload)
	ev.TenantID = tenantID
	ev.Subject = tenantID.String()
	return ev
}

// TenantEntitlementsChangedPayload is the SNS/SQS event payload emitted after
// every recomputation. Downstream services key off Cause to react selectively.
type TenantEntitlementsChangedPayload struct {
	TenantID        uuid.UUID         `json:"tenant_id"`
	Version         int64             `json:"version"`
	Cause           EffectiveSetCause `json:"cause"`
	ChangedKeys     []string          `json:"changed_keys"`
	PreviousVersion int64             `json:"previous_version"`
	ComputedAt      time.Time         `json:"computed_at"`
}

// InboundBillingAddonRefundEvent is the payload of TenantQuotaAddOnChanged {reason: "refund"}
// consumed from billing.events (BL-OQ-23 / C-5). Delta is always negative.
type InboundBillingAddonRefundEvent struct {
	TenantID    uuid.UUID `json:"tenant_id"`
	Resource    string    `json:"resource"`
	Delta       int64     `json:"delta"`
	Reason      string    `json:"reason"`
	BillingRef  uuid.UUID `json:"billing_ref"` // Billing refund_id; idempotency key (F-3)
	PurchaseRef uuid.UUID `json:"purchase_ref"`
}

// InboundBillingAddonPurchaseEvent is the payload of TenantQuotaAddOnChanged {reason: "purchase"}
// consumed from billing.events (E-1 / BL-OQ-4). Delta is always positive.
// PurchasedAt is Billing's payment-confirmation time and anchors the 12-month expiry.
type InboundBillingAddonPurchaseEvent struct {
	TenantID    uuid.UUID `json:"tenant_id"`
	Resource    string    `json:"resource"`
	Delta       int64     `json:"delta"`
	Reason      string    `json:"reason"`
	BillingRef  string    `json:"billing_ref"`
	PurchasedAt time.Time `json:"purchased_at"`
}

// InboundBillingPlanChangedEvent is the payload of TenantPlanChanged consumed
// from billing.events. Field names mirror Billing's tenant_plan_changed.json
// (B-5, BL-OQ-28). Only TenantID drives the handler: the new plan is read
// from Core (I-17), which owns tenant plan and status.
type InboundBillingPlanChangedEvent struct {
	TenantID              uuid.UUID `json:"tenant_id"`
	Plan                  string    `json:"plan"`
	PreviousPlan          string    `json:"previous_plan"`
	Direction             string    `json:"direction,omitempty"`
	EffectiveAt           time.Time `json:"effective_at"`
	BillingRef            string    `json:"billing_ref"`
	BillingSubscriptionID string    `json:"billing_subscription_id,omitempty"`
}

// InboundBillingSubscriptionCancelledEvent is the payload of
// TenantSubscriptionCancelled consumed from billing.events
// (Billing tenant_subscription_cancelled.json).
type InboundBillingSubscriptionCancelledEvent struct {
	TenantID    uuid.UUID `json:"tenant_id"`
	CancelledAt time.Time `json:"cancelled_at"`
	Reason      string    `json:"reason"`
}

// InboundBillingReactivatedEvent is the payload of TenantReactivated consumed
// from billing.events (Billing tenant_reactivated.json; source is always
// "billing"). Not to be confused with RP's TenantReactivated on
// tenant-entitlements-q, which is decoded as InboundTenantEvent.
type InboundBillingReactivatedEvent struct {
	TenantID       uuid.UUID `json:"tenant_id"`
	Source         string    `json:"source"`
	ReactivatedAt  time.Time `json:"reactivated_at"`
	PreviousStatus string    `json:"previous_status,omitempty"`
}

// InboundTenantEvent is the common base for tenant lifecycle events from
// iam-realm-provisioner on iam-tenant-events. Only tenant_id is read by
// all handlers; additional fields vary per event type and are ignored here.
type InboundTenantEvent struct {
	TenantID uuid.UUID `json:"tenant_id"`
}

// InboundCatalogEvent is the payload of PlanCatalogChanged published by iam-catalog-admin.
// Field names match catalog-admin's planCatalogChangedData wire shape exactly.
type InboundCatalogEvent struct {
	PlanCode   string         `json:"code"`
	ChangeType string         `json:"change_type"`
	FeatureSet map[string]any `json:"feature_set"`
}

// InboundMembershipEvent is the payload of TenantMembershipsPurged published by
// iam-org-membership on iam.membership.events. Field names match
// TenantMembershipsPurgedPayload wire shape exactly.
type InboundMembershipEvent struct {
	TenantID uuid.UUID `json:"tenant_id"`
	ActorID  uuid.UUID `json:"actor_id,omitempty"`
}

// InboundTenantStateChangedEvent is the payload of TenantStateChanged emitted by
// iam-org-membership via transactional outbox on iam.membership.events (EVT-16).
// Because it is published after O&M's DB commit, an I-17 read made after receipt
// always reflects the new state — eliminating the read race described in E-3.
type InboundTenantStateChangedEvent struct {
	TenantID       uuid.UUID `json:"tenant_id"`
	Status         string    `json:"status"`
	PreviousStatus string    `json:"previous_status"`
	Plan           string    `json:"plan"`
	PreviousPlan   string    `json:"previous_plan"`
	ChangedAt      time.Time `json:"changed_at"`
	Cause          string    `json:"cause"`
}
