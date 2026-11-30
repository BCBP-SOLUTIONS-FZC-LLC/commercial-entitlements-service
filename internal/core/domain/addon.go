package domain

import (
	"time"

	"github.com/google/uuid"
)

// QuotaAddonStatus tracks the lifecycle of a quota addon pack.
type QuotaAddonStatus string

const (
	AddonStatusActive   QuotaAddonStatus = "active"
	AddonStatusExpired  QuotaAddonStatus = "expired"
	AddonStatusConsumed QuotaAddonStatus = "consumed"
	AddonStatusRevoked  QuotaAddonStatus = "revoked"
	// AddonStatusRefunded: Billing refunded the whole purchased quantity
	// (refunded tokens == TotalTokens); zero effective balance (ENT-D16).
	AddonStatusRefunded QuotaAddonStatus = "refunded"
	// AddonStatusForfeited: the tenant was purged and the unused balance was
	// forfeited without refund (CD-55; HLD v0.69 P-5a for an unconverted
	// trial). The row is kept for the drawdown/refund ledgers (E-9).
	AddonStatusForfeited QuotaAddonStatus = "forfeited"
)

// QuotaAddon represents an additional quota allocation added on top of the plan.
//
// Quantities (ENT-D16):
//   - TotalTokens is the original purchased or granted quantity. It is
//     immutable: refunds never reduce it.
//   - RemainingTokens is the effective, still-usable balance; drawdowns and
//     refunds both reduce it.
//   - RefundedTokens is the sum of applied refunds, read from the
//     quota_addon_refunds ledger (the system of record). It is not a column
//     and is populated only where a caller needs it (listings, removal).
//   - Consumed (drawn) = TotalTokens − RemainingTokens − RefundedTokens.
type QuotaAddon struct {
	ID              uuid.UUID
	TenantID        uuid.UUID
	LimitKey        LimitKey
	TotalTokens     int64
	RemainingTokens int64
	RefundedTokens  int64
	GrantedBy       uuid.UUID
	Reason          string
	// BillingRef is the Billing-side idempotency key set only for packs created
	// from TenantQuotaAddOnChanged {reason: "purchase"} (E-1 / BL-OQ-4).
	// Nil for operator-created packs.
	BillingRef    *string
	Status        QuotaAddonStatus
	ExpiresAt     *time.Time
	RecordVersion int64
	CreatedAt     time.Time
	UpdatedAt     time.Time
	// ExpiryDeferredSince is when expiry was first deferred because Usage &
	// Metering could not settle the pack (ENT-D8); nil when not deferred.
	// ExpiryAttempts counts failed settlements since then. Both are cleared
	// when the pack is expired.
	ExpiryDeferredSince *time.Time
	ExpiryAttempts      int
}

// ConsumedTokens is the quantity drawn by usage. It is meaningful while the
// pack is active or refunded; expiry, revocation and purge forfeiture zero
// RemainingTokens, so for expired, revoked and forfeited packs it also includes
// the forfeited balance.
func (a *QuotaAddon) ConsumedTokens() int64 {
	c := a.TotalTokens - a.RemainingTokens - a.RefundedTokens
	if c < 0 {
		return 0
	}
	return c
}

// Removable reports whether an operator may revoke the pack (ENT-O5 DELETE):
// it must be active and nothing may have been drawn from it. Refunded tokens
// do not count as use, so a partly refunded, undrawn pack is removable.
// Requires RefundedTokens to be populated.
func (a *QuotaAddon) Removable() bool {
	return a.Status == AddonStatusActive && a.ConsumedTokens() == 0
}

// QuotaAddonRefund records one applied Billing add-on refund (F-3,
// BL-OQ-20 W-5). BillingRef is Billing's refund_id and is the idempotency key:
// a refund is applied at most once, however often it is delivered.
// TokensRemoved is the actual reduction, 0 when nothing was left unused.
type QuotaAddonRefund struct {
	BillingRef    uuid.UUID
	TenantID      uuid.UUID
	AddonID       uuid.UUID
	PurchaseRef   uuid.UUID
	TokensRemoved int64
	AppliedAt     time.Time
}

// QuotaAddonDrawdown is one ENT-I3 drawdown request
// (quota_addon_drawdown_requests) with the packs it drew from
// (quota_addon_drawdowns, one ledger row per pack). Usage & Metering sends
// several per tenant and period (UM-OQ-2), each idempotent on RequestID.
type QuotaAddonDrawdown struct {
	// ID is the request's id; shortfalls reference it.
	ID       uuid.UUID
	TenantID uuid.UUID
	LimitKey LimitKey
	// TokensRequested is what Usage & Metering reported. When zero on Insert
	// it is taken as TokensConsumed + ShortfallTokens.
	TokensRequested int64
	// TokensConsumed is the covered part, drawn from Packs.
	TokensConsumed int64
	// ShortfallTokens is the part no pack covered (ENT-D9).
	ShortfallTokens int64
	PeriodStart     time.Time
	RequestID       *uuid.UUID // idempotency key
	RecordedAt      time.Time
	// Packs are the per-pack ledger rows; their Drawn sums to TokensConsumed.
	Packs []PackDraw
}

// PackDraw is how much one drawdown request drew from one add-on pack: one
// quota_addon_drawdowns ledger row.
type PackDraw struct {
	AddonID uuid.UUID
	Drawn   int64
}

// AddonExpiryResult summarises one run of add-on pack expiry (ENT-D8).
type AddonExpiryResult struct {
	// Due is the number of active packs past expires_at at the start of the run.
	Due int
	// Expired packs were settled (or needed no settlement) and expired.
	Expired int
	// Deferred packs stay active because Usage & Metering could not settle
	// them (UM-I2); the next run retries.
	Deferred int
	// Skipped packs were no longer active when expiry reached them (consumed
	// by the settlement, or expired, revoked or forfeited meanwhile).
	Skipped int
	// Failed packs hit an error in this service (listing excepted) and are
	// retried next run.
	Failed int
	// RecomputeFailed counts expired packs whose tenant recompute failed; the
	// limit stays stale until the tenant's next recompute.
	RecomputeFailed int
}
