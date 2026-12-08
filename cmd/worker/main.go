// Package main is the Temporal worker for the commercial-entitlements service.
// It registers CatalogFanoutWorkflow and ExpiryFanoutWorkflow.
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	temporalclient "go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/inbound/sqspipeline"
	eventbusadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/eventbus"
	iamclientadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/iamclient"
	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/postgres"
	valkeyadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/valkey"
	temporaladapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/temporal"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/metrics"
	usagemeteringadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/usagemetering"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/logger"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgmetrics"
)

func main() {
	appEnv := strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV")))
	if appEnv == "" {
		appEnv = "dev"
	}
	logEnv := appEnv
	if appEnv == "local" || appEnv == "dev" || appEnv == "test" {
		logEnv = "dev"
	}

	rawLog, err := logger.NewLogger(logEnv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "init logger: "+err.Error())
		os.Exit(1)
	}

	cfg := gincommon.Config{
		Logger:       rawLog,
		ServiceName:  envOr("APP_NAME", "commercial-entitlements-worker"),
		BuildVersion: envOr("BUILD_VERSION", "dev"),
		Domain:       "commercial",
		Environment:  appEnv,
	}
	shutdownTracing, err := gincommon.InitTracingWithConfig(gincommon.TracingConfig{
		ServiceName:  cfg.ServiceName,
		BuildVersion: cfg.BuildVersion,
		Domain:       cfg.Domain,
		Environment:  cfg.Environment,
		Logger:       rawLog,
	})
	if err != nil {
		rawLog.Error("init tracing failed", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	defer shutdownTracing()
	defer func() { _ = gincommon.Shutdown(rawLog) }()

	_ = gincommon.ObservabilityMiddlewares(cfg)
	sqspipeline.InstallTracingHooks(cfg.ServiceName)
	metrics.Register(appEnv)

	identity := gincommon.MetricsConstLabels()
	evWarnings, err := events.InitMetrics(events.MetricsIdentityFromLabels(identity), gincommon.MetricsRegisterer())
	for _, w := range evWarnings {
		rawLog.Warn("platform-events metric disabled", map[string]any{"metric": w.Metric, "error": w.Error()})
	}
	if err != nil {
		panic(fmt.Sprintf("init platform-events metrics: %v", err))
	}
	pgMetricWarnings, err := pgmetrics.InitWithIdentity(pgmetrics.IdentityFromLabels(identity), gincommon.MetricsRegisterer())
	for _, w := range pgMetricWarnings {
		rawLog.Warn("platform-pgcommon metric disabled", map[string]any{"metric": w.Metric, "error": w.Error()})
	}
	if err != nil {
		panic(fmt.Sprintf("init platform-pgcommon metrics: %v", err))
	}

	// The BYPASSRLS system pool, as in the reconciler: this binary lists a plan's tenants and sweeps expired overrides and packs across tenants,
	// which the app role (NOBYPASSRLS) would see as no rows (RLS-1).
	// SYSTEM_DATABASE_URL; when unset it falls back to the app DSN.
	// Outside dev, refuse to start without it, as the reconciler does: the
	// fallback app DSN would list zero tenants, and every fan-out and expiry
	// sweep would succeed while doing nothing.
	pgCfg, sysConfigured, pgWarnings := pgadapter.SystemPoolConfigFromEnv(rawLog)
	if !sysConfigured && appEnv != "dev" && appEnv != "local" && appEnv != "test" {
		rawLog.Error("SYSTEM_DATABASE_URL required outside dev: the worker lists tenants and sweeps expiries across tenants", nil)
		os.Exit(1)
	}
	for _, w := range pgWarnings {
		rawLog.Warn("postgres config warning", map[string]interface{}{"key": w.Key, "reason": w.Reason})
	}
	pgCfg.Logger = pgadapter.NewLoggerAdapter(rawLog)
	pgCfg.Tracer = gincommon.NewSpanTracer(cfg.ServiceName)
	pool, err := pgcommon.NewPool(context.Background(), pgCfg)
	if err != nil {
		rawLog.Error("connect postgres failed", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	defer pool.Close()

	cache := valkeyadapter.New(envOr("VALKEY_URL", "localhost:6379")).WithLogger(rawLog)
	defer func() { _ = cache.Close() }()

	enqueueCodec, _ := eventbusadapter.NewValidatingCodec(eventbusadapter.NoopCodec{})
	outboxPublisher := eventbusadapter.New(eventbusadapter.EventSource, enqueueCodec).WithLogger(rawLog)
	txRunner := pgadapter.NewTxRunner(pool, outboxPublisher)

	snapshotRepo := pgadapter.NewSnapshotRepository(pool)
	overrideRepo := pgadapter.NewOverrideRepository(pool)
	addonRepo := pgadapter.NewAddonRepository(pool)
	drawdownRepo := pgadapter.NewDrawdownRepository(pool)
	shortfallRepo := pgadapter.NewShortfallRepository(pool)
	trialRepo := pgadapter.NewTrialRepository(pool)
	iamClient := iamclientadapter.New(rawLog)
	catalogSvc := service.NewCatalogService(iamClient, cache, nil).WithLogger(rawLog)
	effectSvc := service.NewEffectiveSetService(snapshotRepo, overrideRepo, addonRepo, trialRepo, catalogSvc, iamClient, cache, txRunner).
		WithCeilingSources(service.CeilingSources{
			Drawdowns: drawdownRepo,
			Resets:    pgadapter.NewCounterResetRepository(pool),
		})
	overrideSvc := service.NewOverrideService(overrideRepo, effectSvc, txRunner)
	addonSvc := service.NewAddonService(addonRepo, drawdownRepo, shortfallRepo, effectSvc, txRunner)
	// ENT-D8: the Temporal ExpiryFanoutWorkflow expires add-on packs through
	// the same ExpireDueAddons as the reconciler's addon-expiry job, so it must
	// settle them through Usage & Metering first under the same flag.
	if strings.EqualFold(strings.TrimSpace(os.Getenv("FEATURE_ADDON_EXPIRY_SETTLEMENT")), "true") {
		baseURL := os.Getenv("USAGE_METERING_BASE_URL")
		if baseURL == "" {
			rawLog.Error("FEATURE_ADDON_EXPIRY_SETTLEMENT is true but USAGE_METERING_BASE_URL is empty", nil)
			os.Exit(1)
		}
		timeout, _ := time.ParseDuration(os.Getenv("USAGE_METERING_TIMEOUT"))
		addonSvc.WithSettler(usagemeteringadapter.New(baseURL, timeout))
	}

	tempAddr := envOr("TEMPORAL_HOST_PORT", "localhost:7233")
	tc, err := temporalclient.Dial(temporalclient.Options{HostPort: tempAddr, Logger: temporaladapter.NewLogger(rawLog)})
	if err != nil {
		rawLog.Error("connect temporal failed", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	defer tc.Close()

	acts := temporaladapter.NewActivities(effectSvc, overrideSvc, addonSvc, snapshotRepo)

	// One worker per task queue (LLD §8.6 / §8.7, D-045): CatalogFanoutWorkflow
	// on TEMPORAL_TASK_QUEUE, ExpiryFanoutWorkflow on TEMPORAL_EXPIRY_TASK_QUEUE.
	queues := temporaladapter.QueuesFromEnv(os.Getenv)
	catalogW := worker.New(tc, queues.Catalog, worker.Options{})
	catalogW.RegisterWorkflow(temporaladapter.CatalogFanoutWorkflow)
	catalogW.RegisterActivity(acts)
	expiryW := worker.New(tc, queues.Expiry, worker.Options{})
	expiryW.RegisterWorkflow(temporaladapter.ExpiryFanoutWorkflow)
	expiryW.RegisterActivity(acts)

	rawLog.Info("temporal worker starting", map[string]any{"catalog_queue": queues.Catalog, "expiry_queue": queues.Expiry})
	if err := catalogW.Start(); err != nil {
		rawLog.Error("catalog worker start failed", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	if err := expiryW.Start(); err != nil {
		catalogW.Stop()
		rawLog.Error("expiry worker start failed", map[string]interface{}{"error": err.Error()})
		os.Exit(1)
	}
	<-worker.InterruptCh()
	expiryW.Stop()
	catalogW.Stop()
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
