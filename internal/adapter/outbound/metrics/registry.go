// Package metrics registers business-level Prometheus metrics for the
// Commercial Entitlements service.
//
// # Metric Tier Classification (Enterprise Platform Observability Standard)
//
// Tier 1 — Platform Shared (platform_*):
//
//	Emitted automatically by the platform-events library when SQS consumers
//	run (platform_messages_received_total, platform_messages_processed_total,
//	platform_messages_failed_total, platform_retry_total,
//	platform_duplicate_messages_total, etc.).  This service does NOT define
//	these; they are registered via events.InitMetrics() in cmd/*/main.go.
//
// Tier 2 — Domain Shared (commercial_*):
//
//	No cross-service commercial metrics are defined yet.
//
// Tier 3 — Service-Specific (commercial_entitlements_*):
//
//	All metrics in this file. Pattern: <domain>_<service>_<metric>.
//	Labels are injected via gincommon.MetricsRegisterer() (a
//	prometheus.WrapRegistererWith wrapper that adds the const labels
//	service, domain, and environment to every sample — Rule 8 of the
//	naming rules). The registerer is established by calling
//	gincommon.ObservabilityMiddlewares before Register.
//
// # Label Vocabulary (Tier 3)
//
//	cause       : domain.EffectiveSetCause string values
//	outcome     : "computed" | "noop" | "error"
//	limit_key   : bounded set of domain.LimitKey values
//	disposition : domain.ShortfallResolution string values, or "under_review"
//	status      : shortfall outcome at ENT-I3: "auto_accepted" | "open"
//	shortfall   : "yes" | "no"
//	kind        : "effective_set" | "plan"
//	consumer        : stable SQS consumer queue-name string
//	event_type      : platform event type string
//	reason          : rejection reason ("schema_violation")
//	violation_type  : RLS violation category ("cross_tenant_access")
//	dependency      : outbound HTTP dependency, global registry vocabulary:
//	                  "iam-org-membership" (I-17) | "iam-catalog-admin" (CAT-I2) |
//	                  "commercial-usage-metering" (UM-I2)
//	operation       : "plan_context" | "get_plan" | "list_plans" | "settle_addon"
//	outcome (dependency metric only, global registry vocabulary):
//	                  "success" (2xx) | "failure" (4xx: rejected, e.g. tenant not
//	                  found) | "error" (5xx, timeout, transport fault)
//
// Consumer lag is not a service metric: platform-events emits the Tier 1
// platform_event_propagation_seconds{queue,event_type} for every consumed
// event (creation to first receipt), and CommercialEntitlementsConsumerLag
// alerts on it. Outbound HTTP calls use the Tier 3
// commercial_entitlements_dependency_request_seconds, shaped like the Tier 1
// platform_dependency_request_seconds (registry-proposed) so it can move there
// once the registry ratifies HTTP dependency and operation values; today that
// metric's operation vocabulary is platform-events' SNS/SQS set only.
//
// High-cardinality identifiers (tenant_id, user_id, request_id, event_id,
// session_id) are explicitly prohibited by the standard and are absent here.
package metrics

import (
	"sync"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
)

// Metric instances — each registration is guarded by Once so Register is
// idempotent and safe to call from both cmd/server/main.go and
// cmd/reconciler/main.go.
var (
	once sync.Once

	// ── Tier 3: Recompute ─────────────────────────────────────────────────
	// Labels: cause, outcome
	// outcome ∈ {"computed", "noop", "error"}
	// "noop" reflects ENT-INV-6: effective set unchanged, write skipped.
	RecomputeTotal    *gincommon.CounterVec
	RecomputeDuration *gincommon.HistogramVec

	// ── Tier 3: Override operations ───────────────────────────────────────
	// Labels: limit_key
	OverrideSetTotal    *gincommon.CounterVec
	OverrideRemoveTotal *gincommon.CounterVec
	// No labels — overrides are not keyed by limit_key at reconciler sweep time.
	OverrideExpireTotal gincommon.Counter

	// ── Tier 3: Addon / drawdown / shortfall ──────────────────────────────
	// AddonGrantTotal:       limit_key
	// AddonRemoveTotal:      no labels (addonId → limit_key resolution would need extra DB round-trip)
	// DrawdownTotal:         limit_key, shortfall ∈ {"yes","no"}
	// ShortfallRaisedTotal:  limit_key, status
	// ShortfallResolveTotal: disposition
	AddonGrantTotal  *gincommon.CounterVec
	AddonRemoveTotal gincommon.Counter
	AddonExpireTotal gincommon.Counter
	// ENT-D8 deferred pack expiry (reconciler addon-expiry job).
	AddonExpiryDeferralsTotal     gincommon.Counter
	AddonExpiryDeferredPacks      gincommon.Gauge
	AddonExpiryDeferredMaxAgeSecs gincommon.Gauge
	DrawdownTotal                 *gincommon.CounterVec
	ShortfallRaisedTotal          *gincommon.CounterVec
	ShortfallResolveTotal         *gincommon.CounterVec

	// ── Tier 3: Trial assignment ───────────────────────────────────────────
	// profile ∈ {"trial_specific","reduced_plan","full_plan","custom"}
	TrialAssignmentTotal *gincommon.CounterVec

	// ── Tier 3: Advisory Valkey cache ─────────────────────────────────────
	// kind ∈ {"effective_set", "plan"}
	CacheHitTotal  *gincommon.CounterVec
	CacheMissTotal *gincommon.CounterVec

	// ── Tier 3: Consumer dedup (service-specific signal) ──────────────────
	// Name aligns with the platform naming convention for
	// platform_duplicate_messages_total (Tier 1, Registry-Proposed) but is
	// scoped to this service and carries a consumer label for per-queue
	// visibility that the platform metric does not expose at this granularity.
	DuplicateTotal *gincommon.CounterVec

	// ── Tier 3: Forward-compat unknown events ─────────────────────────────
	UnknownEventAcknowledged *gincommon.CounterVec

	// ── Tier 3: Consumed-event schema rejection ────────────────────────────
	// Labels: consumer, event_type, reason
	// reason ∈ {"schema_violation"}
	// Emitted in sqspipeline.Handler when the ValidatingCodec rejects a
	// payload before it reaches the domain handler.
	ConsumedEventRejectedTotal *gincommon.CounterVec

	// ── Tier 3: RLS policy violations ─────────────────────────────────────
	// Labels: violation_type ∈ {"cross_tenant_access"}
	// Emitted by the postgres adapter when PostgreSQL returns SQLSTATE 42501
	// with "row-level security" in the message, indicating that RLS blocked
	// a cross-tenant row access. Any non-zero value is a critical compliance
	// signal (see CommercialEntitlementsRLSCrossTenantAccess alert).
	RLSViolationsTotal *gincommon.CounterVec

	// ── Tier 3: Billing add-on conflicts (B-8, F-3) ───────────────────────
	// Labels: event_type ∈ {"TenantQuotaAddOnChanged"},
	// reason ∈ {"purchase", "refund_ref_other_tenant", "refund_ref_other_purchase"}.
	// A Billing add-on event whose billing_ref is already held by another
	// tenant; nothing is changed (see CommercialEntitlementsBillingRefConflict).
	BillingRefConflictTotal *gincommon.CounterVec

	// ── Tier 3: ENT-D13 token ceiling writes (ENT-D13d) ───────────────────
	// Labels: op ∈ {"set", "refresh", "delete"}, outcome ∈ {"ok", "retried", "failed"}.
	// The ceiling is the value the Rate Limit Service enforces, so a failed
	// write leaves it stale or missing (see EntitlementsQuotaCeilingWriteFailing).
	QuotaCeilingWritesTotal *gincommon.CounterVec

	// ── Tier 3: outbound HTTP dependencies ────────────────────────────────
	// Labels: dependency, operation, outcome (see the vocabulary above).
	// Drives CommercialEntitlementsUpstreamErrors.
	DependencyRequestSeconds *gincommon.HistogramVec

	// ── Tier 3: shortfall backlog (ENT-D11, QAS-3) ────────────────────────
	// Set from the database by each shortfall-report run (pushed to the
	// Pushgateway); drive the CommercialEntitlementsAddonShortfall* alerts.
	ShortfallsUnresolved          *gincommon.GaugeVec // status ∈ {"open","under_review"}
	ShortfallsEscalatedUnresolved gincommon.Gauge
	ShortfallsOverdue             gincommon.Gauge
	ShortfallTenantsCurrentPeriod gincommon.Gauge
)

// must panics if err is non-nil, otherwise returns v. Used for metric
// construction where a panic at startup surfaces misconfiguration early
// (same contract as the previous prometheus.MustRegister pattern).
func must[T any](v T, err error) T {
	if err != nil {
		panic("metrics: " + err.Error())
	}
	return v
}

// Register initialises all Tier 3 metrics on gincommon's registerer (which
// wraps prometheus.DefaultRegisterer with ConstLabels for service, domain,
// and environment — Rule 8). It is a no-op on subsequent calls so both
// server and reconciler binaries may call it safely.
//
// Must be called after gincommon.ObservabilityMiddlewares so that the
// registerer wrapper carries the correct const labels.
//
// appEnv is accepted for caller compatibility; the environment label is
// already injected centrally by gincommon.MetricsRegisterer().
func Register(_ string) {
	once.Do(func() {
		register()
	})
}

func register() {
	// Recompute: single counter with cause + outcome labels (instead of two
	// separate counters) so rate(recompute_total[5m]) yields the full picture
	// and noop/error/computed are individually filterable without joining.
	RecomputeTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_recompute_total",
		"Total entitlement recomputations, by cause and outcome "+
			"(computed=new snapshot written, noop=ENT-INV-6 skipped, error=failed).",
		"cause", "outcome"))

	// Buckets calibrated to a service that reads from IAM over HTTP, Postgres
	// (3-5 queries) and Valkey: p50≈50ms, p99≈500ms, tail up to 5s.
	RecomputeDuration = must(gincommon.NewHistogramVec(nil,
		"commercial_entitlements_recompute_duration_seconds",
		"Wall-clock time for one Recompute call, by cause and outcome.",
		[]float64{.01, .025, .05, .1, .25, .5, 1, 2.5, 5},
		"cause", "outcome"))

	OverrideSetTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_override_set_total",
		"Override set (create/update) operations, by limit_key.",
		"limit_key"))

	OverrideRemoveTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_override_remove_total",
		"Override remove operations, by limit_key.",
		"limit_key"))

	OverrideExpireTotal = must(gincommon.NewCounter(nil,
		"commercial_entitlements_override_expire_total",
		"Overrides swept by the reconciler expiry job."))

	AddonGrantTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_addon_grant_total",
		"Quota addon packs granted, by limit_key.",
		"limit_key"))

	AddonRemoveTotal = must(gincommon.NewCounter(nil,
		"commercial_entitlements_addon_remove_total",
		"Quota addon packs removed by operator (ENT-O5 DELETE)."))

	AddonExpireTotal = must(gincommon.NewCounter(nil,
		"commercial_entitlements_addon_expire_total",
		"Addon packs swept by the reconciler addon-expiry job."))

	AddonExpiryDeferralsTotal = must(gincommon.NewCounter(nil,
		"commercial_entitlements_addon_expiry_deferrals_total",
		"Due add-on pack expiries deferred because Usage & Metering could not settle "+
			"the pack (UM-I2); the next addon-expiry run retries (ENT-D8)."))

	AddonExpiryDeferredPacks = must(gincommon.NewGauge(nil,
		"commercial_entitlements_addon_expiry_deferred_packs",
		"Add-on packs past expires_at still active because their settlement has not "+
			"succeeded (ENT-D8). Set by each addon-expiry run."))

	AddonExpiryDeferredMaxAgeSecs = must(gincommon.NewGauge(nil,
		"commercial_entitlements_addon_expiry_deferred_max_age_seconds",
		"Age in seconds of the oldest deferred add-on pack expiry, 0 when none (ENT-D8). "+
			"Set by each addon-expiry run."))

	DrawdownTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_drawdown_total",
		"Quota drawdown requests recorded, by limit_key and whether a "+
			"shortfall occurred (shortfall=yes|no).",
		"limit_key", "shortfall"))

	ShortfallRaisedTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_shortfall_raised_total",
		"Quota shortfalls raised, by limit_key and status "+
			"(auto_accepted|open).",
		"limit_key", "status"))

	ShortfallResolveTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_shortfall_resolve_total",
		"Shortfall changes by operators (ENT-O7), by disposition: the resolution "+
			"(accepted_loss|entitlement_correction|metering_correction|billing_escalation) or under_review.",
		"disposition"))

	CacheHitTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_cache_hit_total",
		"Valkey advisory cache hits, by kind (effective_set|plan).",
		"kind"))

	CacheMissTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_cache_miss_total",
		"Valkey advisory cache misses (fell through to Postgres/IAM), by kind.",
		"kind"))

	// Name aligns with platform_duplicate_messages_total (Tier 1,
	// Registry-Proposed) so dashboards and operators share vocabulary, while
	// the consumer label enables per-queue drill-down not available on the
	// platform metric.
	DuplicateTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_duplicate_messages_total",
		"Duplicate events detected and skipped by the inbox dedup layer, "+
			"by consumer and event_type. Complements platform_duplicate_messages_total "+
			"(Tier 1) with per-consumer granularity.",
		"consumer", "event_type"))

	UnknownEventAcknowledged = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_unknown_event_acknowledged_total",
		"Events with no registered handler acknowledged for forward "+
			"compatibility (safe no-op), by consumer and event_type.",
		"consumer", "event_type"))

	TrialAssignmentTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_trial_assignment_total",
		"Trial profile assignments or updates, by profile.",
		"profile"))

	ConsumedEventRejectedTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_consumed_event_rejected_total",
		"Inbound SQS events rejected before reaching the domain handler, "+
			"by consumer, event_type, and reason. reason=schema_violation means "+
			"the payload failed the ValidatingCodec check and was forwarded to DLQ.",
		"consumer", "event_type", "reason"))

	BillingRefConflictTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_billing_ref_conflict_total",
		"Billing add-on events dropped because their billing_ref is already "+
			"held by another tenant: reason=purchase (pack, B-8) or "+
			"reason=refund_ref_other_tenant|refund_ref_other_purchase (refund ledger, F-3). Nothing changes and the "+
			"event is acked. Any non-zero value is a money signal — drives the "+
			"CommercialEntitlementsBillingRefConflict alert.",
		"event_type", "reason"))

	QuotaCeilingWritesTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_quota_ceiling_writes_total",
		"Writes of the ENT-D13 Gateway token ceiling (quota:tenant:{id}:llm_token_quota_monthly) "+
			"by kind (set|refresh|delete) and outcome (ok|retried|failed). The ceiling is the value the "+
			"Rate Limit Service enforces and a missing key is refused (fail-closed), so any "+
			"outcome=failed drives the EntitlementsQuotaCeilingWriteFailing alert (ENT-D13d).",
		"kind", "outcome"))

	DependencyRequestSeconds = must(gincommon.NewHistogramVec(nil,
		"commercial_entitlements_dependency_request_seconds",
		"Client-observed wall time of one outbound HTTP call to a dependency (I-17 plan-context, "+
			"CAT-I2 plans, UM-I2 settlement), by dependency, operation and outcome "+
			"(success=2xx, failure=4xx rejected, error=5xx/timeout/transport). The _count series "+
			"counts calls; error ratio drives CommercialEntitlementsUpstreamErrors.",
		// Up to 30 s: USAGE_METERING_TIMEOUT is 30 s, IAM_CATALOG_TIMEOUT 10 s.
		[]float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
		"dependency", "operation", "outcome"))

	ShortfallsUnresolved = must(gincommon.NewGaugeVec(nil,
		"commercial_entitlements_addon_shortfalls_unresolved",
		"Add-on shortfalls awaiting a disposition (ENT-D11), by status (open|under_review). "+
			"Set from the database by each shortfall-report run.",
		"status"))

	ShortfallsEscalatedUnresolved = must(gincommon.NewGauge(nil,
		"commercial_entitlements_addon_shortfalls_escalated_unresolved",
		"Unresolved add-on shortfalls flagged escalated (high value or repeated, QAS-7); "+
			"never auto-accepted. Set by each shortfall-report run."))

	ShortfallsOverdue = must(gincommon.NewGauge(nil,
		"commercial_entitlements_addon_shortfalls_overdue",
		"Unresolved add-on shortfalls older than SHORTFALL_REVIEW_DAYS. "+
			"Set by each shortfall-report run."))

	ShortfallTenantsCurrentPeriod = must(gincommon.NewGauge(nil,
		"commercial_entitlements_addon_shortfall_tenants_current_period",
		"Distinct tenants with at least one add-on shortfall (not auto-accepted) raised in the "+
			"current UTC calendar month (CD-12 quota period). Set by each shortfall-report run."))

	RLSViolationsTotal = must(gincommon.NewCounterVec(nil,
		"commercial_entitlements_rls_violations_total",
		"PostgreSQL row-level security policy violations (SQLSTATE 42501 + "+
			"'row-level security' message) detected by the postgres adapter. "+
			"violation_type=cross_tenant_access. Any non-zero value is a critical "+
			"compliance signal — investigate rls_violation_log immediately.",
		"violation_type"))
}

// IncDuplicate increments the service-specific duplicate counter.
func IncDuplicate(consumer, eventType string) {
	if DuplicateTotal != nil {
		DuplicateTotal.WithLabelValues(consumer, eventType).Inc()
	}
}
