// Package jobs contains the reconciler job implementations for the
// commercial-entitlements service. Each job is a pure function dispatched by
// cmd/reconciler/main.go.
package jobs

import (
	"context"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/outbox"
	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// Func is the signature for all reconciler job functions.
type Func func(ctx context.Context, jctx *Context) (Result, error)

// Result summarises the outcome of a reconciler run.
type Result struct {
	Attempted int
	Succeeded int
	Failed    int
	Skipped   int
}

// PruneableInbox can prune processed_events rows.
type PruneableInbox interface {
	port.Inbox
	Prune(ctx context.Context, olderThan time.Duration, batchLimit int) (int64, error)
}

// SnapshotLister pages through every tenant's latest snapshot (reconciler
// BYPASSRLS pool). Used by quota-reset to refresh ENT-D13 ceilings (R-1).
type SnapshotLister interface {
	ListLimitsAfter(ctx context.Context, after uuid.UUID, limit int) ([]domain.EntitlementSnapshot, error)
}

// CeilingComputer computes a tenant's ENT-D13a token ceiling (V + Sc) from its
// effective limits. ok is false when the limits carry no token key; a nil
// value with ok = true means unlimited. service.CeilingSources implements it;
// cmd/reconciler wires it, so jobs do not import core/service (arch-lint).
type CeilingComputer interface {
	TokenCeiling(ctx context.Context, tenantID uuid.UUID, limits map[domain.LimitKey]domain.LimitValue, now time.Time) (value *int64, ok bool, err error)
}

// Context carries all infrastructure dependencies for a reconciler job run.
type Context struct {
	TxRunner   port.TxRunner
	Overrides  port.OverrideRepository
	Addons     port.AddonRepository
	Shortfalls port.ShortfallRepository
	EffectSvc  port.EffectiveSetService
	// AddonExpirer runs addon-expiry (ENT-D8); service.AddonService.
	AddonExpirer AddonExpirer
	TrialSvc     port.TrialService
	Cache        port.Cache
	Snapshots    SnapshotLister
	// Ceiling supplies the ENT-D13a add-back for quota-reset's ceiling rewrite.
	// Nil means V alone (no add-back).
	Ceiling CeilingComputer
	// catalog-refresh (option A, ENT-RISK-4).
	Plans        PlanSource
	PlanRefresh  PlanRefresher
	AppliedPlans AppliedPlanStore
	PlanTenants  PlanTenantLister
	Inbox        PruneableInbox
	// ExpiryAudit builds the override-expiry AL-5 entry (D-042). Add-on
	// expiry is audited by AddonExpirer (AddonService.ExpireDueAddons).
	ExpiryAudit OverrideExpiredAudit

	OutboxRunner *outbox.Runner
	Logger       port.SlogStyleLogger
	Metrics      interface{}

	BatchLimit             int
	OutboxRetentionDays    int
	ProcessedEventsTTLDays int
	InboxConsumers         []string
}

// recordExpiryAudit writes an expiry AL-5 entry in the job's transaction
// (D-042), as service.recordAudit does: no recorder in ctx is skipped and a
// recorder error is only logged, so audit never blocks the expiry write
// (AUDIT-CALLER-1).
func recordExpiryAudit(txCtx context.Context, jctx *Context, entry port.AuditEntry) {
	rec, ok := port.AuditRecorderFromContext(txCtx)
	if !ok {
		jctx.Logger.Warn("expiry audit: recorder not in context, skipping", "entry_type", entry.EntryType)
		return
	}
	if err := rec.Record(txCtx, entry); err != nil {
		jctx.Logger.Warn("expiry audit: record failed", "entry_type", entry.EntryType, "error", err.Error())
	}
}
