package port

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// ── Repository interfaces ──────────────────────────────────────────────────

// SnapshotRepository persists and retrieves entitlement snapshots.
// There is exactly one row per tenant; Upsert replaces it atomically with a
// version guard (optimistic lock).
type SnapshotRepository interface {
	// Upsert writes snap only when snap.Version > stored version (ENT-INV-1).
	// Returns (true, nil) when a row was written, (false, nil) when the stored
	// version is already >= snap.Version (concurrent write won the race).
	Upsert(ctx context.Context, snap *domain.EntitlementSnapshot) (bool, error)
	GetLatest(ctx context.Context, tenantID uuid.UUID) (*domain.EntitlementSnapshot, error)
	// Delete removes the tenant's snapshot (offboarded/purged tenant, F1).
	// Deleting a missing row is not an error.
	Delete(ctx context.Context, tenantID uuid.UUID) error
}

// OverrideRepository persists and retrieves operator overrides.
type OverrideRepository interface {
	Upsert(ctx context.Context, o *domain.Override) error
	// Delete returns ErrOverrideNotFound when no row was deleted.
	Delete(ctx context.Context, tenantID uuid.UUID, key domain.LimitKey) error
	// DeleteAllForTenant deletes every override of the tenant and returns the
	// rows this call deleted (DELETE … RETURNING). A concurrent caller that
	// lost the race gets none, so it writes no duplicate history (§15.2).
	DeleteAllForTenant(ctx context.Context, tenantID uuid.UUID) ([]domain.Override, error)
	Get(ctx context.Context, tenantID uuid.UUID, key domain.LimitKey) (*domain.Override, error)
	ListByTenant(ctx context.Context, tenantID uuid.UUID) ([]domain.Override, error)
	ListExpired(ctx context.Context, before time.Time) ([]domain.Override, error)
	InsertHistory(ctx context.Context, h *domain.OverrideHistory) error
	ListHistory(ctx context.Context, tenantID uuid.UUID, key domain.LimitKey) ([]domain.OverrideHistory, error)
}

// AddonRepository persists and retrieves quota addon packs.
type AddonRepository interface {
	Insert(ctx context.Context, a *domain.QuotaAddon) error
	Update(ctx context.Context, a *domain.QuotaAddon) error
	GetByID(ctx context.Context, id uuid.UUID) (*domain.QuotaAddon, error)
	// GetByBillingRef returns the addon pack created for a Billing purchase,
	// identified by billing_ref (= purchase_id). Returns ErrAddonNotFound when
	// no such pack exists. Used for idempotency in ApplyBillingPurchase (E-1).
	GetByBillingRef(ctx context.Context, tenantID uuid.UUID, billingRef string) (*domain.QuotaAddon, error)
	ListByTenant(ctx context.Context, tenantID uuid.UUID, limitKey *domain.LimitKey) ([]domain.QuotaAddon, error)
	ListExpired(ctx context.Context, before time.Time) ([]domain.QuotaAddon, error)
	ListActiveByTenantAndKey(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey) ([]domain.QuotaAddon, error)
	SumRemainingByTenantAndKey(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey) (int64, error)
	// RecordExpiryDeferral records a failed pre-expiry settlement of a due,
	// active pack (ENT-D8). first is true on the pack's first deferral.
	// ErrAddonNotFound when the pack is no longer active.
	RecordExpiryDeferral(ctx context.Context, id, tenantID uuid.UUID, at time.Time) (first bool, attempts int, err error)
	// DeferredExpiryStats counts active packs whose expiry is deferred and
	// returns the oldest deferral start (nil when none), for the ENT-D8 gauges.
	DeferredExpiryStats(ctx context.Context) (packs int, oldest *time.Time, err error)
}

// RefundRepository is the append-only ledger of applied Billing add-on
// refunds (quota_addon_refunds, F-3). It makes ApplyBillingRefund idempotent
// on Billing's refund_id independently of the processed_events TTL.
type RefundRepository interface {
	// Claim records the refund. It returns false, with no error and without
	// aborting the caller's transaction, when the billing_ref is already
	// recorded (ON CONFLICT DO NOTHING) — for this tenant or, invisibly under
	// RLS, for another.
	Claim(ctx context.Context, r *domain.QuotaAddonRefund) (bool, error)
	// GetForTenant returns the refund recorded for (tenantID, billingRef), or
	// nil with no error when this tenant has none (under RLS another
	// tenant's row is invisible).
	GetForTenant(ctx context.Context, tenantID, billingRef uuid.UUID) (*domain.QuotaAddonRefund, error)
	// SumByAddon returns the total refunded tokens per addon for the given
	// packs of tenantID; packs with no refund are absent from the map.
	SumByAddon(ctx context.Context, tenantID uuid.UUID, addonIDs []uuid.UUID) (map[uuid.UUID]int64, error)
}

// DrawdownRepository persists quota addon drawdown records.
type DrawdownRepository interface {
	Insert(ctx context.Context, d *domain.QuotaAddonDrawdown) error
	GetByRequestID(ctx context.Context, tenantID uuid.UUID, requestID uuid.UUID) (*domain.QuotaAddonDrawdown, error)
	ListByTenantAndKey(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey) ([]domain.QuotaAddonDrawdown, error)
	// SumCoveredInWindow returns Σ tokens_consumed (the covered amount; a
	// shortfall is recorded separately) of the tenant's drawdowns for limitKey
	// whose period_start is in [from, to). It is the Sc of the ENT-D13a ceiling.
	SumCoveredInWindow(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey, from, to time.Time) (int64, error)
}

// CounterResetRepository records conversion counter resets (ENT-D13e,
// quota_counter_resets). After a reset the ceiling adds back only drawdowns
// from the reset onwards (domain.CeilingSegment).
type CounterResetRepository interface {
	// Record stores the reset for (tenant, limitKey, month of resetAt). A
	// repeat for the same month keeps the latest reset time.
	Record(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey, resetAt time.Time) error
	// GetForMonth returns the reset recorded in the month starting at
	// monthStart, or nil with no error when there is none.
	GetForMonth(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey, monthStart time.Time) (*time.Time, error)
}

// ShortfallRepository persists and retrieves shortfall records.
type ShortfallRepository interface {
	Insert(ctx context.Context, s *domain.QuotaAddonShortfall) error
	Update(ctx context.Context, s *domain.QuotaAddonShortfall) error
	GetByDrawdownID(ctx context.Context, drawdownID uuid.UUID) (*domain.QuotaAddonShortfall, error)
	GetByID(ctx context.Context, id uuid.UUID) (*domain.QuotaAddonShortfall, error)
	ListByTenant(ctx context.Context, tenantID uuid.UUID, statusFilter []domain.ShortfallStatus) ([]domain.QuotaAddonShortfall, error)
	// ListAllTenants lists shortfalls across tenants (ENT-O6) through the
	// list_shortfalls_all_tenants SECURITY DEFINER function: the app role's
	// only cross-tenant read (BacklogStats is the system pool's).
	ListAllTenants(ctx context.Context, f ShortfallListFilter) ([]domain.QuotaAddonShortfall, error)
	// CountRecentForTenant counts the tenant's shortfalls of any status and
	// limit key whose drawdown period_start is in [from, to) (QAS-7 repeat).
	CountRecentForTenant(ctx context.Context, tenantID uuid.UUID, from, to time.Time) (int, error)
	// BacklogStats counts unresolved shortfalls across all tenants: by status,
	// escalated, created before overdueBefore, and the distinct tenants with a
	// shortfall (not auto-accepted) created at or after periodStart. Reconciler
	// system pool (BYPASSRLS) only, like ListAllTenants is the app role's only
	// cross-tenant read: on the app pool RLS filters it to the bound tenant.
	BacklogStats(ctx context.Context, overdueBefore, periodStart time.Time) (domain.ShortfallStats, error)
}

// TrialRepository persists and retrieves trial assignments and trial overrides.
type TrialRepository interface {
	UpsertAssignment(ctx context.Context, a *domain.TenantTrialAssignment) error
	GetAssignment(ctx context.Context, tenantID uuid.UUID) (*domain.TenantTrialAssignment, error)
	DeleteAssignment(ctx context.Context, tenantID uuid.UUID) error

	UpsertOverride(ctx context.Context, o *domain.TrialEntitlementOverride) error
	GetOverride(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey) (*domain.TrialEntitlementOverride, error)
	ListOverrides(ctx context.Context, tenantID uuid.UUID) ([]domain.TrialEntitlementOverride, error)
	DeleteOverride(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey) error
	DeleteAllOverrides(ctx context.Context, tenantID uuid.UUID) error
}

// CatalogCacheRepository caches plan definitions fetched from IAM catalog admin.
type CatalogCacheRepository interface {
	GetPlan(ctx context.Context, planCode string) (*domain.Plan, error)
	SetPlan(ctx context.Context, plan *domain.Plan) error
	InvalidatePlan(ctx context.Context, planCode string) error
	ListPlanCodes(ctx context.Context) ([]string, error)
}

// ── Outbound client interfaces ─────────────────────────────────────────────

// AddonSettler asks Usage & Metering to settle a pack's unsettled add-on
// consumption before the pack is expired (UM-I2, ENT-D8). Usage & Metering
// records the settlement through ENT-I3 and answers only after it is recorded.
// A nil error means the pack may be expired: either tokens were settled, or
// there was nothing to settle (including a tenant Usage & Metering does not
// meter yet). Any error means the expiry must be deferred and retried.
//
// attemptAt identifies the attempt (the expiry run's start time). Usage &
// Metering replays a stored answer for a repeated Idempotency-Key for 24 h,
// so each run must send a new key, or tokens used since the previous run's
// settlement would not be settled; a retry inside one run reuses it.
type AddonSettler interface {
	SettleBeforeExpiry(ctx context.Context, tenantID, addonID uuid.UUID, expiresAt, attemptAt time.Time) (tokensSettled int64, err error)
}

// IAMClient fetches plan and subscription data from the IAM services.
// FetchPlan and FetchAllPlans target iam-catalog-admin (IAM_CATALOG_BASE_URL).
// FetchTenantSubscription targets iam-org-membership (IAM_ORG_BASE_URL).
type IAMClient interface {
	FetchPlan(ctx context.Context, planCode string) (*domain.Plan, error)
	FetchAllPlans(ctx context.Context) ([]*domain.Plan, error)
	FetchTenantSubscription(ctx context.Context, tenantID uuid.UUID) (*TenantSubscription, error)
}

// TenantSubscription is the upstream subscription record for a tenant,
// decoded from iam-org-membership's I-17 plan-context response.
// JSON tags match the I-17 wire shape exactly.
//
// Note: trial_profile is NOT included here. commercial-entitlements is the
// system of record for trial profile assignments (tenant_trial_assignments
// table, managed via ENT-O3). TrialRepository.GetAssignment reads it
// directly — there is no need to fetch it from org-membership.
type TenantSubscription struct {
	TenantID uuid.UUID `json:"tenant_id"`
	PlanCode string    `json:"plan"`
	State    string    `json:"status"`
	// FeatureFlags is Core's per-tenant override delta (T-9): flag name → value,
	// a JSON object (D-039). Missing, null or {} = no overrides.
	FeatureFlags  map[string]any `json:"feature_flags,omitempty"`
	TrialEndsAt   *time.Time     `json:"trial_ends_at,omitempty"`
	RecordVersion int64          `json:"record_version"`
}

// TemporalStarter triggers Temporal workflows for async fanout (LLD §8.6, §8.7).
type TemporalStarter interface {
	// StartCatalogFanout starts CatalogFanoutWorkflow with workflow ID
	// ent-catalog-fanout:{planCode}:{triggerID}; triggerID is the
	// PlanCatalogChanged event id or refresh-{catalog_record_version}.
	StartCatalogFanout(ctx context.Context, planCode, triggerID string) error
	// StartExpiryFanout starts the expiry fan-out for the hour window that
	// contains scheduledAt (workflow ID ent-expiry-fanout:{window_end}).
	StartExpiryFanout(ctx context.Context, scheduledAt time.Time) error
}

// ── Cache interface ────────────────────────────────────────────────────────

// Cache is the Valkey/Redis cache for the entitlements service. The ent:*
// keys are advisory (CACHE-1): callers ignore their errors. The ENT-D13 token
// ceiling is not a cache but the authoritative enforced value (ENT-INV-8,
// UM-OQ-1): its writes are retried and measured by the adapter (ENT-D13d) and
// their errors are logged by the caller.
type Cache interface {
	GetEffectiveSet(ctx context.Context, tenantID uuid.UUID) (*domain.EffectiveSet, error)
	SetEffectiveSet(ctx context.Context, tenantID uuid.UUID, es *domain.EffectiveSet) error
	InvalidateEffectiveSet(ctx context.Context, tenantID uuid.UUID) error

	// SetQuotaCeiling writes (SET, replacing any value) the ENT-D13 token
	// ceiling. A nil ceiling is written as domain.QuotaCeilingUnlimited, never
	// as a deleted key (ENT-D13c).
	SetQuotaCeiling(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey, ceiling *int64) error
	// RefreshQuotaCeiling restores a missing ceiling key with the given value
	// and extends the TTL of an existing one WITHOUT replacing its value
	// (R-1): a refresh from an older snapshot must never overwrite a newer
	// ceiling a concurrent recompute wrote. A nil ceiling restores the
	// unlimited sentinel (ENT-D13c).
	RefreshQuotaCeiling(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey, ceiling *int64) error
	// DeleteQuotaCeiling removes the ceiling key. Only for a tenant Core no
	// longer knows (ForgetTenant, F1): the Rate Limit Service then refuses it.
	DeleteQuotaCeiling(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey) error
	// DeleteUsageCounter deletes one tenant's usage counter for a period
	// (conversion counter reset, ENT-D13e).
	DeleteUsageCounter(ctx context.Context, tenantID uuid.UUID, limitKey domain.LimitKey, period string) error
	// DeleteUsageCounters deletes all quota:usage:*:{limitKey}:{period} keys via
	// SCAN+DEL so the reconciler can flush stale counters without enumerating tenants.
	DeleteUsageCounters(ctx context.Context, limitKey domain.LimitKey, period string) (int64, error)

	GetPlan(ctx context.Context, planCode string) (*domain.Plan, error)
	SetPlan(ctx context.Context, plan *domain.Plan) error
	InvalidatePlan(ctx context.Context, planCode string) error

	Health(ctx context.Context) error
	Close() error
}

// ── TxRunner ──────────────────────────────────────────────────────────────

// TxRunner is the seam services use to run business writes and event enqueues
// atomically (EVT-10, CONS-1..4). The concrete implementation opens a
// transaction, attaches it plus event publisher and audit recorder to ctx,
// and commits all three together.
type TxRunner interface {
	RunInTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// ── EventPublisher ────────────────────────────────────────────────────────

// EventPublisher enqueues events into the transactional outbox. The insert
// MUST share the same transaction as the business write so state and event
// commit atomically (EVT-10, CONS-1..4).
//
// Callers never pass a pgx.Tx. TxRunner.RunInTx stores the open transaction
// on ctx; the eventbus adapter reads it via port.TxFromContext.
type EventPublisher interface {
	Enqueue(ctx context.Context, event *domain.DomainEvent) error
}

// ── AuditRecorder ─────────────────────────────────────────────────────────

// AuditActor identifies who performed an auditable action.
type AuditActor struct {
	Type string
	ID   string
}

// AuditTarget is the resource that was acted upon.
type AuditTarget struct {
	Type string
	ID   string
}

// AuditEntry describes a single auditable action. Field names follow the
// platform-audit schema so toEntry in the adapter can copy without renaming.
type AuditEntry struct {
	TenantID        *uuid.UUID
	EntryType       string
	Action          string
	Actor           AuditActor
	OccurredAt      time.Time
	SourceEventType string
	IPAddress       string
	UserAgent       string
	Target          *AuditTarget
	Metadata        map[string]any
	IdempotencyKey  string
}

// AL-5 actor vocabulary (platform-audit / Audit Log LLD §10.3). Audit Log
// accepts only these actor types, each with a UUID id; an entry with any other
// actor is rejected by platform-audit at enqueue and dropped (PA-INV-1).
const (
	// AuditActorUser is a human: an operator, id = the operator's Keycloak sub.
	AuditActorUser = "user"
	// AuditActorServiceAccount is an automated actor: for Commercial services,
	// id = CommercialSystemActorID.
	AuditActorServiceAccount = "service_account"
	// CommercialSystemActorID is the reserved commercial-system principal
	// (…00c1, Audit Log D-25), shared by every Commercial service's automated
	// entries (Billing uses it too).
	CommercialSystemActorID = "00000000-0000-0000-0000-0000000000c1"
)

// CommercialSystemActor is the actor of automated Entitlements entries
// (expiry, deferral, purge forfeiture).
var CommercialSystemActor = AuditActor{Type: AuditActorServiceAccount, ID: CommercialSystemActorID}

// OperatorActor is the actor of an operator action.
func OperatorActor(operatorSub fmt.Stringer) AuditActor {
	return AuditActor{Type: AuditActorUser, ID: operatorSub.String()}
}

// AuditRecorder enqueues audit entries into the platform-audit outbox inside
// the same transaction as the business write.
type AuditRecorder interface {
	Record(ctx context.Context, entry AuditEntry) error
	RecordBatch(ctx context.Context, entries []AuditEntry) error
}

// ── Inbox (processed_events dedup) ────────────────────────────────────────

// Inbox provides at-most-once delivery semantics using a processed_events table
// backed by platform-events inbox.Store. The consumer name is baked in at
// construction time (NewIdempotencyRepository), not at call time.
// The claim, fn's writes, and the outbox enqueue all commit in one transaction
// (IDEMP-1..4, EVT-10).
type Inbox interface {
	ProcessOnce(ctx context.Context, eventID, eventType string, fn func(txCtx context.Context) error) (duplicate bool, err error)
}

// IdempotencyRepository combines Inbox with pruning for the reconciler job.
type IdempotencyRepository interface {
	Inbox
	Prune(ctx context.Context, olderThan time.Duration, batchLimit int) (int64, error)
}
