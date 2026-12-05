package domain

import (
	"time"

	"github.com/google/uuid"
)

// ShortfallStatus tracks the resolution lifecycle of a shortfall (ENT-D9,
// QAS-3): open → under_review → resolved, or open → resolved. A resolved
// shortfall is never reopened.
type ShortfallStatus string

const (
	ShortfallStatusOpen        ShortfallStatus = "open"
	ShortfallStatusUnderReview ShortfallStatus = "under_review"
	ShortfallStatusResolved    ShortfallStatus = "resolved"
)

// ValidShortfallStatuses is the vocabulary of the ENT-O6 status filter.
var ValidShortfallStatuses = map[ShortfallStatus]struct{}{
	ShortfallStatusOpen:        {},
	ShortfallStatusUnderReview: {},
	ShortfallStatusResolved:    {},
}

// ShortfallResolution is the formal disposition of a resolved shortfall
// (ENT-D11).
type ShortfallResolution string

const (
	// ResolutionAcceptedLoss: Commercial accepts the uncovered tokens as a
	// loss. Also the auto-acceptance within tolerance (QAS-5).
	ResolutionAcceptedLoss ShortfallResolution = "accepted_loss"
	// ResolutionEntitlementCorrection: Entitlements corrected the balance
	// with ENT-O5; disposition_ref is that correction.
	ResolutionEntitlementCorrection ShortfallResolution = "entitlement_correction"
	// ResolutionMeteringCorrection: Usage & Metering corrected the period
	// with UM-O4; disposition_ref is its correction_id.
	ResolutionMeteringCorrection ShortfallResolution = "metering_correction"
	// ResolutionBillingEscalation: Commercial escalated to Billing;
	// disposition_ref is the Billing case or adjustment.
	ResolutionBillingEscalation ShortfallResolution = "billing_escalation"
)

// ShortfallDispositionOwner is who owns a resolution (ENT-D11, QAS-6).
type ShortfallDispositionOwner string

const (
	OwnerCommercial    ShortfallDispositionOwner = "commercial"
	OwnerEntitlements  ShortfallDispositionOwner = "entitlements"
	OwnerUsageMetering ShortfallDispositionOwner = "usage_metering"
)

// resolutionOwners derives the owner from the resolution (QAS-6).
var resolutionOwners = map[ShortfallResolution]ShortfallDispositionOwner{
	ResolutionAcceptedLoss:          OwnerCommercial,
	ResolutionEntitlementCorrection: OwnerEntitlements,
	ResolutionMeteringCorrection:    OwnerUsageMetering,
	ResolutionBillingEscalation:     OwnerCommercial,
}

// Owner returns the resolution's owner and whether the resolution is known.
func (r ShortfallResolution) Owner() (ShortfallDispositionOwner, bool) {
	o, ok := resolutionOwners[r]
	return o, ok
}

// RequiresRef reports whether the resolution must link the record it rests
// on (QAS-6): every resolution but accepted_loss.
func (r ShortfallResolution) RequiresRef() bool {
	return r != ResolutionAcceptedLoss
}

// QuotaAddonShortfall is raised when an ENT-I3 drawdown asks for more add-on
// tokens than the tenant's packs hold (ENT-D9). It always receives a formal
// disposition (ENT-D11).
type QuotaAddonShortfall struct {
	ID               uuid.UUID
	TenantID         uuid.UUID
	DrawdownID       uuid.UUID
	LimitKey         LimitKey
	Requested        int64
	Available        int64
	Shortfall        int64
	Status           ShortfallStatus
	Resolution       *ShortfallResolution
	DispositionOwner *ShortfallDispositionOwner
	DispositionBy    *uuid.UUID
	DispositionRef   *string
	Reason           *string
	AutoAccepted     bool
	Escalated        bool
	RecordVersion    int64
	CreatedAt        time.Time
	UpdatedAt        time.Time
	ResolvedAt       *time.Time
}

// ShortfallStats is the shortfall backlog across all tenants at one moment,
// reported as gauges by the shortfall-report job (ENT-D11, QAS-3).
type ShortfallStats struct {
	Open                 int // status open
	UnderReview          int // status under_review
	EscalatedUnresolved  int // escalated and not resolved
	Overdue              int // not resolved and created before the review cut-off
	TenantsCurrentPeriod int // distinct tenants with a shortfall created this UTC month
}
