// Package main is the schema migration entry point for the commercial-entitlements
// service. It applies outbox schema, audit outbox schema, and domain migrations
// exactly once per release via a Kubernetes Job (Helm pre-install/pre-upgrade hook).
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/logger"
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
	log := port.NewSlogStyleLogger(rawLog)

	migrationDSN := pgadapter.MigrationDSNFromEnv()
	if migrationDSN == "" {
		log.Error("no database DSN — set DATABASE_URL or PG_HOST/PG_USER/PG_PASSWORD")
		os.Exit(1)
	}

	ctx := context.Background()
	// MIGRATE_TIMEOUT (Helm migrations.job.timeout, 10m) bounds the run below
	// the Job's activeDeadlineSeconds, so a stuck migration is cancelled and
	// its connection closed before Kubernetes kills the pod. Unset: no bound.
	timeout, err := migrateTimeout(os.Getenv("MIGRATE_TIMEOUT"))
	if err != nil {
		log.Error("invalid MIGRATE_TIMEOUT", "error", err.Error())
		os.Exit(1)
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	log.Info("starting schema migration", "dsn_set", true, "timeout", timeout.String())

	if err := pgadapter.MigrateSchema(ctx, migrationDSN, rawLog); err != nil {
		log.Error("migration failed", "error", err.Error())
		os.Exit(1) //nolint:gocritic // exitAfterDefer: exiting is the failure path
	}
	log.Info("migration completed successfully")
}

// migrateTimeout parses MIGRATE_TIMEOUT: a Go duration, or empty for none.
func migrateTimeout(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, err
	}
	if d < 0 {
		return 0, fmt.Errorf("negative duration %q", v)
	}
	return d, nil
}
