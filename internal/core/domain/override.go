package domain

import (
	"time"

	"github.com/google/uuid"
)

// OverrideAction records the mutation that created a history row.
type OverrideAction string

const (
	ActionSet     OverrideAction = "set"
	ActionRemoved OverrideAction = "removed"
	ActionExpired OverrideAction = "expired"
)

// Override is an operator-managed manual limit for a single tenant+key.
// A nil Value means unlimited for that key.
type Override struct {
	TenantID      uuid.UUID
	LimitKey      LimitKey
	Value         *int64 // nil = unlimited
	Reason        string
	SetBy         uuid.UUID
	ExpiresAt     *time.Time
	RecordVersion int64
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// OverrideHistory records every mutation to an Override row for audit purposes.
type OverrideHistory struct {
	ID        int64
	TenantID  uuid.UUID
	LimitKey  LimitKey
	OldValue  *int64
	NewValue  *int64
	Action    OverrideAction
	Reason    string
	ActorID   uuid.UUID
	CreatedAt time.Time
}

// MaxOverrideValue is the largest numeric override (2^53-1, the largest
// integer every JSON client reads exactly). It leaves room for the add-on
// balance, so base + balance cannot overflow int64 in practice.
const MaxOverrideValue int64 = 1<<53 - 1

// OverrideExpiryResult summarises one run of subscription-override expiry.
type OverrideExpiryResult struct {
	// Due is the number of overrides past expires_at at the start of the run.
	Due int
	// Expired overrides were removed (history and AL-5 entry written).
	Expired int
	// Failed overrides hit an error and are retried next run.
	Failed int
	// RecomputeFailed counts expired overrides whose tenant recompute
	// failed; the limit stays stale until the tenant's next recompute.
	RecomputeFailed int
}
