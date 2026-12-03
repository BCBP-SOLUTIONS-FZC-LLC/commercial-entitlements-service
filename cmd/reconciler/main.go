// Package main is the single-binary reconciler entry point (LLD §13.1).
// Selects a job by --job flag or RECONCILER_JOB env var and dispatches it.
// Each Kubernetes CronJob invokes this binary with a different --job value.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/cmd/reconciler/jobs"
	consumeradapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/inbound/consumer"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/inbound/sqspipeline"
	auditrecorderadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/auditrecorder"
	eventbusadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/eventbus"
	iamclientadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/iamclient"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/metrics"
	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/postgres"
	usagemeteringadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/usagemetering"
	valkeyadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/valkey"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/auditoutbox"
	eventcfg "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/config"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/outbox"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/logger"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgmetrics"
)

// buildVersion is injected at build time.
var buildVersion = "dev"

var registry = map[string]jobs.Func{
	"override-expiry":        jobs.OverrideExpiry,
	"addon-expiry":           jobs.AddonExpiry,
	"outbox-prune":           jobs.OutboxPrune,
	"processed-events-prune": jobs.ProcessedEventsPrune,
	"quota-reset":            jobs.QuotaReset,
	"catalog-refresh":        jobs.CatalogRefresh,
	"shortfall-report":       jobs.ShortfallReport,
}

func main() {
	os.Exit(run())
}

func run() int {
	var jobName string
	flag.StringVar(&jobName, "job", os.Getenv("RECONCILER_JOB"), "reconciler job code")
	flag.Parse()

	appEnv := resolveAppEnv()

	rawLog, err := logger.NewLogger(loggerEnv(appEnv))
	if err != nil {
		fmt.Fprintln(os.Stderr, "init logger: "+err.Error())
		return 1
	}
	log := port.NewSlogStyleLogger(rawLog)

	if jobName == "" {
		log.Error("no job specified — pass --job=<name> or set RECONCILER_JOB", "valid_jobs", registryNames())
		return 1
	}
	fn, ok := registry[jobName]
	if !ok {
		log.Error("unknown reconciler job", "job", jobName, "valid_jobs", registryNames())
		return 1
	}

	serviceName := envOr("APP_NAME", "commercial-entitlements")
	bv := envOr("BUILD_VERSION", buildVersion)

	shutdownTracing, err := gincommon.InitTracingWithConfig(gincommon.TracingConfig{
		ServiceName:  serviceName,
		BuildVersion: bv,
		Domain:       envOr("OBSERVABILITY_DOMAIN", "commercial"),
		Environment:  appEnv,
		Logger:       rawLog,
	})
	if err != nil {
		rawLog.Error("init tracing failed", map[string]interface{}{"error": err.Error()})
		return 1
	}
	sqspipeline.InstallTracingHooks(serviceName)
	defer func() {
		if err := gincommon.Shutdown(rawLog); err != nil {
			log.Error("logger/tracer flush error", "error", err.Error())
		}
	}()
	defer shutdownTracing()

	_ = gincommon.ObservabilityMiddlewares(gincommon.Config{
		Environment:  appEnv,
		Logger:       rawLog,
		ServiceName:  serviceName,
		BuildVersion: bv,
		Domain:       envOr("OBSERVABILITY_DOMAIN", "commercial"),
	})
	metrics.Register(appEnv)
	identity := gincommon.MetricsConstLabels()
	evWarnings, err := events.InitMetrics(events.MetricsIdentityFromLabels(identity), gincommon.MetricsRegisterer())
	for _, w := range evWarnings {
		log.Warn("platform-events metric disabled", "metric", w.Metric, "error", w.Error())
	}
	if err != nil {
		log.Error("init platform-events metrics", "error", err.Error())
		return 1
	}
	pgMetricWarnings, err := pgmetrics.InitWithIdentity(pgmetrics.IdentityFromLabels(identity), gincommon.MetricsRegisterer())
	for _, w := range pgMetricWarnings {
		log.Warn("platform-pgcommon metric disabled", "metric", w.Metric, "error", w.Error())
	}
	if err != nil {
		log.Error("init platform-pgcommon metrics", "error", err.Error())
		return 1
	}

	log.Info("reconciler starting", "job", jobName)

	// Default 15 min — addon-expiry triggers one recompute per pack (IAM call per
	// recompute); at scale 1000 packs × 10 s/IAM = 167 min worst-case, so
	// operators should tune RECONCILER_TIMEOUT for their fleet size.
	// 5 min was too low for mid-sized deployments (LLD gap, reconciler timeout audit).
	// With FEATURE_ADDON_EXPIRY_SETTLEMENT each pack also makes one sequential
	// UM-I2 call (up to USAGE_METERING_TIMEOUT, 30 s); after three consecutive
	// failures the rest of the run is deferred without calling (ENT-D8).
	timeout := 15 * time.Minute
	if s := os.Getenv("RECONCILER_TIMEOUT"); s != "" {
		if d, err := time.ParseDuration(s); err == nil && d > 0 {
			timeout = d
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	ctx, jobSpan := gincommon.NewTracer(serviceName).Start(ctx, "reconciler."+jobName)
	defer jobSpan.End()

	// Use the BYPASSRLS system pool so cross-tenant sweeps (addon-expiry,
	// override-expiry, quota-reset) are not filtered to zero rows by RLS.
	// GUCProvider is nil — the system role does not filter by tenant.
	// The system pool's connection is read by pgcommon (SYSTEM_DATABASE_URL or
	// SYSTEM_PG_*). Outside dev it is required: the app DSN fallback would
	// RLS-filter every cross-tenant sweep to zero rows.
	pgCfg, sysConfigured, pgWarnings := pgadapter.SystemPoolConfigFromEnv(rawLog)
	if !sysConfigured && !isDevLikeEnv(appEnv) {
		log.Error("SYSTEM_DATABASE_URL required outside dev — cross-tenant reconciler sweeps will RLS-filter zero rows without it",
			"app_env", appEnv, "job", jobName)
		return 1
	}
	for _, w := range pgWarnings {
		log.Warn("postgres config warning", "key", w.Key, "reason", w.Reason)
	}
	pgCfg.StatementTimeout = envDuration("RECONCILER_STATEMENT_TIMEOUT", defaultReconcilerStatementTimeout)
	pgCfg.Logger = pgadapter.NewLoggerAdapter(rawLog)
	pgCfg.Tracer = gincommon.NewSpanTracer(serviceName)
	pool, err := pgcommon.NewPool(ctx, pgCfg)
	if err != nil {
		log.Error("connect postgres", "error", err.Error())
		return 1
	}

	var drainOnce sync.Once
	drainPool := func() {
		drainOnce.Do(func() {
			drainCtx, cancelDrain := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancelDrain()
			if err := pool.DrainAndClose(drainCtx); err != nil {
				log.Error("pool drain error", "error", err.Error())
			}
		})
	}
	defer drainPool()

	codec := eventbusadapter.Codec(eventbusadapter.NoopCodec{})
	validCodec, err := eventbusadapter.NewValidatingCodec(codec)
	if err != nil {
		log.Error("init validating codec", "error", err.Error())
		return 1
	}
	outboxPublisher := eventbusadapter.New(eventbusadapter.EventSource, validCodec).WithLogger(rawLog)

	outboxEnv := eventcfg.LoadOutbox()
	eventcfg.LogWarningsTo(rawLog, outboxEnv.Warnings)
	outboxRunner, err := outbox.NewRunner(eventcfg.RunnerConfigFromEnv(outboxEnv, pool, eventbusadapter.NoopPublisher{}, rawLog))
	if err != nil {
		log.Error("create outbox runner", "error", err.Error())
		return 1
	}

	txRunner := pgadapter.NewTxRunner(pool, outboxPublisher)
	overrideRepo := pgadapter.NewOverrideRepository(pool)
	addonRepo := pgadapter.NewAddonRepository(pool)
	shortfallRepo := pgadapter.NewShortfallRepository(pool)

	// Build per-consumer inboxes (platform-events inbox.Store) so the
	// processed-events-prune job can prune each consumer independently.
	mustReconcilerInbox := func(consumer string) *pgadapter.IdempotencyRepository {
		repo, err := pgadapter.NewIdempotencyRepository(pool, outboxPublisher, consumer)
		if err != nil {
			log.Error("init reconciler inbox", "consumer", consumer, "error", err.Error())
			os.Exit(1)
		}
		return repo
	}
	inboxMulti := pgadapter.NewMultiPruneInbox(
		mustReconcilerInbox(consumeradapter.BillingConsumerName),
		mustReconcilerInbox(consumeradapter.TenantConsumerName),
		mustReconcilerInbox(consumeradapter.CatalogConsumerName),
		mustReconcilerInbox(consumeradapter.MembershipConsumerName),
	)

	// Valkey cache — optional for most reconciler jobs but required for quota-reset.
	var cache port.Cache
	if valkeyURL := envOr("VALKEY_URL", ""); valkeyURL != "" {
		c := valkeyadapter.New(valkeyURL).WithLogger(rawLog)
		defer func() {
			if err := c.Close(); err != nil {
				log.Warn("valkey close error", "error", err.Error())
			}
		}()
		cache = c
	} else if jobName == "quota-reset" {
		log.Warn("VALKEY_URL unset — quota-reset will skip cache operations")
	}

	// Recompute wiring (catalog-refresh, override-expiry): the full effective-set
	// service on the system pool. Recomputes run outside any transaction and
	// enqueue TenantEntitlementsChanged through the outbox, published by the
	// server's outbox runner. Before this, EffectSvc was never set, so
	// override-expiry expired overrides without recomputing.
	iamClient := iamclientadapter.New(rawLog)
	snapshotRepo := pgadapter.NewSnapshotRepository(pool)
	catalogCacheRepo := pgadapter.NewCatalogCacheRepository(pool)
	catalogSvc := service.NewCatalogService(iamClient, cache, nil).WithLogger(rawLog)
	ceilingSrc := service.CeilingSources{
		Drawdowns: pgadapter.NewDrawdownRepository(pool),
		Resets:    pgadapter.NewCounterResetRepository(pool),
	}
	effectSvc := service.NewEffectiveSetService(snapshotRepo, overrideRepo, addonRepo,
		pgadapter.NewTrialRepository(pool), catalogSvc, iamClient, cache, txRunner).WithLogger(rawLog).
		WithCeilingSources(ceilingSrc).
		WithRecomputeHook(func(cause domain.EffectiveSetCause, noop, failed bool, d time.Duration) {
			outcome := metrics.OutcomeComputed
			if failed {
				outcome = metrics.OutcomeError
			} else if noop {
				outcome = metrics.OutcomeNoop
			}
			metrics.IncRecompute(cause, outcome)
			metrics.ObserveRecomputeDuration(cause, outcome, d)
		})

	// addon-expiry (ENT-D8, UM-OQ-5): the add-on service expires due packs,
	// settling each through Usage & Metering (UM-I2) first when
	// FEATURE_ADDON_EXPIRY_SETTLEMENT is on. Its billing.token_addon.expired
	// entries are enqueued to pending_audit_entries and delivered by the
	// server's audit runner.
	// addon-expiry and override-expiry write AL-5 entries (expired packs and
	// overrides); wire the audit outbox for them.
	if jobName == "addon-expiry" || jobName == "override-expiry" {
		if !wireAuditRecorder(ctx, pool, txRunner, log, rawLog) {
			log.Warn(jobName + ": audit recorder not wired; expiries run without AL-5 entries")
		}
	}
	var overrideExpirer jobs.OverrideExpirer
	if jobName == "override-expiry" {
		overrideExpirer = service.NewOverrideService(overrideRepo, effectSvc, txRunner).WithLogger(rawLog)
	}
	var addonExpirer jobs.AddonExpirer
	if jobName == "addon-expiry" {
		addonSvc := service.NewAddonService(addonRepo, pgadapter.NewDrawdownRepository(pool), shortfallRepo,
			effectSvc, txRunner).WithLogger(rawLog)
		// AL-5 billing.token_addon.expiry_deferred: on only once iam-audit-log
		// v0.6.0 (which adds the type) is deployed in the environment.
		addonSvc.WithDeferralAudit(envBool("FEATURE_AUDIT_EXPIRY_DEFERRED", false))
		if envBool("FEATURE_ADDON_EXPIRY_SETTLEMENT", false) {
			baseURL := os.Getenv("USAGE_METERING_BASE_URL")
			if baseURL == "" {
				log.Error("FEATURE_ADDON_EXPIRY_SETTLEMENT is true but USAGE_METERING_BASE_URL is empty")
				return 1
			}
			addonSvc.WithSettler(usagemeteringadapter.New(baseURL, envDuration("USAGE_METERING_TIMEOUT", usagemeteringadapter.DefaultTimeout)))
			log.Info("addon-expiry: settling packs through Usage & Metering before expiry (ENT-D8)", "base_url", baseURL)
		}
		addonExpirer = addonSvc
	}

	jctx := &jobs.Context{
		TxRunner:               txRunner,
		Overrides:              overrideRepo,
		Addons:                 addonRepo,
		Shortfalls:             shortfallRepo,
		Inbox:                  inboxMulti,
		OutboxRunner:           outboxRunner,
		Cache:                  cache,
		Snapshots:              snapshotRepo,
		Ceiling:                ceilingSrc,
		EffectSvc:              effectSvc,
		AddonExpirer:           addonExpirer,
		OverrideExpirer:        overrideExpirer,
		Plans:                  iamClient,
		PlanRefresh:            catalogSvc,
		AppliedPlans:           catalogCacheRepo,
		PlanTenants:            snapshotRepo,
		Logger:                 log,
		BatchLimit:             envInt("RECONCILER_BATCH_LIMIT", 500),
		OutboxRetentionDays:    envInt("OUTBOX_RETENTION_DAYS", 8),
		ProcessedEventsTTLDays: envInt("PROCESSED_EVENTS_TTL_DAYS", 8),
		ShortfallReviewDays:    envInt("SHORTFALL_REVIEW_DAYS", jobs.DefaultShortfallReviewDays),
	}

	res, err := fn(ctx, jctx)
	if shouldPushMetrics(jobName, err) {
		pushMetrics(ctx, jobName, log)
	} else {
		log.Warn("pushgateway push skipped: report job failed, keeping its last values", "job", jobName)
	}
	if err != nil {
		log.Error("reconciler job failed", "job", jobName, "error", err.Error())
		return 1
	}
	log.Info("reconciler complete", "job", jobName,
		"attempted", res.Attempted, "succeeded", res.Succeeded, "failed", res.Failed)
	return 0
}

// reportOnlyJobs only publish gauges read from the database. A push replaces
// the job's whole Pushgateway group, so a failed run would publish the gauges
// at zero and clear firing alerts; it keeps the last good values instead (the
// failure itself surfaces through CommercialEntitlementsReconcilerJobFailed).
var reportOnlyJobs = map[string]bool{"shortfall-report": true}

// shouldPushMetrics reports whether a run's metrics are pushed: always, except
// for a report-only job that failed.
func shouldPushMetrics(jobName string, err error) bool {
	return err == nil || !reportOnlyJobs[jobName]
}

func pushMetrics(ctx context.Context, jobName string, log port.SlogStyleLogger) {
	url := os.Getenv("PROMETHEUS_PUSHGATEWAY_URL")
	if url == "" {
		return
	}
	// Detached from the run's context: a run that used up its deadline must
	// still push its metrics (e.g. the ENT-D8 deferral gauges). The push goes
	// through platform-gincommon (v2.9.0, PGC-2 closed) and replaces the
	// job's group.
	if err := gincommon.PushMetrics(context.WithoutCancel(ctx), gincommon.PushConfig{
		URL:      url,
		Job:      "commercial-entitlements-reconciler",
		Grouping: map[string]string{"cronjob": jobName},
		Timeout:  10 * time.Second,
	}); err != nil {
		log.Warn("pushgateway push failed", "job", jobName, "error", err.Error())
	}
}

func registryNames() []string {
	names := make([]string, 0, len(registry))
	for k := range registry {
		names = append(names, k)
	}
	return names
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

const defaultReconcilerStatementTimeout = 2 * time.Minute

func envDuration(key string, def time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
	}
	return def
}

// wireAuditRecorder attaches the AL-5 audit outbox enqueuer to txRunner, as
// the server does. Returns false, leaving txRunner unchanged, when the audit
// configuration or enqueue access is missing, so a misconfigured audit outbox
// cannot stop the job.
func wireAuditRecorder(ctx context.Context, pool *pgcommon.Pool, txRunner *pgadapter.TxRunner, log port.SlogStyleLogger, rawLog port.Logger) bool {
	auditCfg, err := auditrecorderadapter.LoadConfig()
	if err != nil {
		log.Warn("audit config", "error", err.Error())
		return false
	}
	if err := auditoutbox.CheckEnqueueAccess(ctx, pool); err != nil {
		log.Warn("audit enqueue access check", "error", err.Error())
		return false
	}
	enq, err := auditoutbox.NewEnqueuer(auditCfg.EnqueueConfig(rawLog))
	if err != nil {
		log.Warn("audit enqueuer", "error", err.Error())
		return false
	}
	txRunner.WithAuditRecorder(auditrecorderadapter.New(enq))
	return true
}

func envBool(key string, def bool) bool {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}
