//go:build integration

// Phase 5 · P5-MIG — migrations apply cleanly and idempotently.
package postgres_test

import (
	"context"
	"encoding/json"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/test/dbseed"
	"github.com/google/uuid"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/events"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2/pkg/outbox"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
)

// Test Case ID:      P5-MIG-001
// Module:            commercial-entitlements · Persistence
// Feature:           Schema migration idempotency
// Scenario:          Running MigrateSchema twice on the same database succeeds
// Expected Result:   Second call returns no error
// createRoleForMigration mirrors scripts/init-db.sql: creates both the
// production app role (commercial_entitlements_app) and the legacy placeholder
// role (entitlements_app) before migrations run.
//
// Two roles are needed because migration 000002 (on main, immutable per MIG-1)
// contains an unconditional GRANT to the old name "entitlements_app". Without
// this placeholder role the migration hard-fails on a fresh database.
// Migrations 000003 and 000004 revoke from entitlements_app and re-grant to
// commercial_entitlements_app.
func createRoleForMigration(t *testing.T, ctx context.Context, superDSN string) {
	t.Helper()
	raw, err := dbseedNew(ctx, superDSN)
	require.NoError(t, err)
	t.Cleanup(raw.Close)
	err = raw.Exec(ctx, "CREATE ROLE "+appRole+" LOGIN PASSWORD '"+appRolePassword+"' NOBYPASSRLS")
	require.NoError(t, err, "create "+appRole+" role before migrations")
	err = raw.Exec(ctx, "CREATE ROLE entitlements_app NOLOGIN")
	require.NoError(t, err, "create entitlements_app placeholder before migrations")
}

func TestP5Mig001_MigrateSchemaIdempotent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ctr, err := tcpostgres.Run(ctx, postgresImage,
		tcpostgres.WithDatabase(dbName),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword(migratorPassword),
		tcpostgres.BasicWaitStrategies(),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ctr.Terminate(context.Background()) })

	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	createRoleForMigration(t, ctx, dsn)
	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nil), "first migration must succeed")
	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nil), "second migration must be a no-op")
}

// Test Case ID:      P5-MIG-002
// Module:            commercial-entitlements · Persistence
// Feature:           Schema migration — expected tables exist
// Scenario:          After MigrateSchema all domain tables are present
// Expected Result:   information_schema.tables contains each expected table
func TestP5Mig002_ExpectedTablesExist(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ctr, err := tcpostgres.Run(ctx, postgresImage,
		tcpostgres.WithDatabase(dbName),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword(migratorPassword),
		tcpostgres.BasicWaitStrategies(),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ctr.Terminate(context.Background()) })

	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	createRoleForMigration(t, ctx, dsn)
	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nil))

	seedPool, err := dbseedNew(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(seedPool.Close)

	expected := []string{
		"entitlement_snapshots",
		"quota_addons",
		"quota_addon_drawdowns",
		"quota_addon_shortfalls",
		"entitlement_overrides",
		"entitlement_override_history",
		"tenant_trial_assignments",
		"trial_entitlement_overrides",
		"outbox_events",
		"pending_audit_entries",
	}
	for _, table := range expected {
		var exists bool
		err := seedPool.RunQueryRow(ctx, func(row pgcommon.Row) error {
			return row.Scan(&exists)
		}, `SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_name=$1)`, table)
		require.NoError(t, err, "querying existence of table %s", table)
		assert.True(t, exists, "expected table %s to exist after migration", table)
	}
}

// Test Case ID:      P5-MIG-003
// Module:            commercial-entitlements · Persistence
// Feature:           Schema migration — outbox_events table accessible
// Scenario:          Outbox schema is applied; outbox_events can be inserted into
// Expected Result:   INSERT into outbox_events succeeds
func TestP5Mig003_OutboxTableAccessible(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ctr, err := tcpostgres.Run(ctx, postgresImage,
		tcpostgres.WithDatabase(dbName),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword(migratorPassword),
		tcpostgres.BasicWaitStrategies(),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ctr.Terminate(context.Background()) })

	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	createRoleForMigration(t, ctx, dsn)
	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nil))

	seedPool, err := dbseedNew(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(seedPool.Close)

	// Use outbox.Enqueue (platform-events) rather than raw SQL — this verifies
	// both that the outbox_events table was created by the migration AND that
	// platform-events can write to it, per the platform observability standard
	// (all event writes pass through platform-events only).
	err = seedPool.WithTx(ctx, func(ctx context.Context, tx pgcommon.Tx) error {
		return outbox.Enqueue(ctx, tx, events.NewEnvelope(
			"TestMigration", "commercial-entitlements-test", json.RawMessage(`{}`),
		))
	})
	require.NoError(t, err, "outbox.Enqueue must succeed after migration")
}

// TestMigrateSchema_WithLogger covers the log != nil branch in MigrateSchema
// and the len(log) > 0 && log[0] != nil branch in RunMigrations.
func TestMigrateSchema_WithLogger(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ctr, err := tcpostgres.Run(ctx, postgresImage,
		tcpostgres.WithDatabase(dbName),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword(migratorPassword),
		tcpostgres.BasicWaitStrategies(),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ctr.Terminate(context.Background()) })

	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	createRoleForMigration(t, ctx, dsn)

	// Pass a non-nil logger — this exercises the log != nil branch.
	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nopMigrateLogger{}))
}

type nopMigrateLogger struct{}

func (nopMigrateLogger) Debug(_ string, _ map[string]any) {}
func (nopMigrateLogger) Info(_ string, _ map[string]any)  {}
func (nopMigrateLogger) Warn(_ string, _ map[string]any)  {}
func (nopMigrateLogger) Error(_ string, _ map[string]any) {}

// processedEventsShape reads the column type of event_id, whether event_type
// exists and the primary key's column order.
func processedEventsShape(t *testing.T, ctx context.Context, p *dbseed.Pool) (eventIDType string, hasEventType bool, pk string) {
	t.Helper()
	require.NoError(t, p.RunQueryRow(ctx, func(r pgcommon.Row) error { return r.Scan(&eventIDType) },
		`SELECT data_type FROM information_schema.columns WHERE table_name='processed_events' AND column_name='event_id'`))
	require.NoError(t, p.RunQueryRow(ctx, func(r pgcommon.Row) error { return r.Scan(&hasEventType) },
		`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='processed_events' AND column_name='event_type')`))
	require.NoError(t, p.RunQueryRow(ctx, func(r pgcommon.Row) error { return r.Scan(&pk) },
		`SELECT string_agg(a.attname, ',' ORDER BY array_position(i.indkey, a.attnum))
		   FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
		  WHERE i.indrelid = 'processed_events'::regclass AND i.indisprimary`))
	return
}

// Feature:           processed_events is platform-events' inbox schema (000013)
// Scenario:          Fresh database: MigrateSchema applies inbox.ApplySchema, then 000001..000013
// Expected Result:   The library's shape: event_id uuid, PK (event_id, consumer), no event_type
func TestP5Mig004_ProcessedEventsIsLibraryShape_Fresh(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ctr, err := tcpostgres.Run(ctx, postgresImage, tcpostgres.WithDatabase(dbName), tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword(migratorPassword), tcpostgres.BasicWaitStrategies())
	require.NoError(t, err)
	t.Cleanup(func() { _ = ctr.Terminate(context.Background()) })
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	createRoleForMigration(t, ctx, dsn)
	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nil))

	p, err := dbseedNew(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(p.Close)
	typ, hasType, pk := processedEventsShape(t, ctx, p)
	assert.Equal(t, "uuid", typ)
	assert.False(t, hasType)
	assert.Equal(t, "event_id,consumer", pk)
}

// Feature:           processed_events is platform-events' inbox schema (000013)
// Scenario:          A database with 000001's table (TEXT ids, PK (consumer, event_id),
//
//	event_type) and a recorded event, then MigrateSchema
//
// Expected Result:   Converted to the library's shape; the recorded event is kept and
//
//	still deduplicates through inbox.Store
func TestP5Mig005_ProcessedEventsConvertedFromOldShape(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ctr, err := tcpostgres.Run(ctx, postgresImage, tcpostgres.WithDatabase(dbName), tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword(migratorPassword), tcpostgres.BasicWaitStrategies())
	require.NoError(t, err)
	t.Cleanup(func() { _ = ctr.Terminate(context.Background()) })
	dsn, err := ctr.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)
	createRoleForMigration(t, ctx, dsn)

	p, err := dbseedNew(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(p.Close)
	eventID := uuid.NewString()
	require.NoError(t, p.Exec(ctx, `CREATE TABLE processed_events (
		consumer TEXT NOT NULL, event_id TEXT NOT NULL, event_type TEXT NOT NULL DEFAULT '',
		processed_at TIMESTAMPTZ NOT NULL DEFAULT now(), PRIMARY KEY (consumer, event_id))`))
	require.NoError(t, p.Exec(ctx, `CREATE INDEX idx_processed_events_cleanup ON processed_events (processed_at)`))
	require.NoError(t, p.Exec(ctx, `INSERT INTO processed_events (consumer, event_id, event_type) VALUES ('billing-entitlements-q', $1, 'TenantPlanChanged')`, eventID))

	require.NoError(t, pgadapter.MigrateSchema(ctx, dsn, nil))

	typ, hasType, pk := processedEventsShape(t, ctx, p)
	assert.Equal(t, "uuid", typ)
	assert.False(t, hasType)
	assert.Equal(t, "event_id,consumer", pk)

	store, err := pgadapter.NewIdempotencyRepository(mustPool(t, ctx, dsn), nil, "billing-entitlements-q")
	require.NoError(t, err)
	dup, err := store.ProcessOnce(ctx, eventID, "TenantPlanChanged", func(context.Context) error {
		t.Fatal("an event recorded before the conversion must still be a duplicate")
		return nil
	})
	require.NoError(t, err)
	assert.True(t, dup)
}

// mustPool opens a pgcommon pool on dsn for the test.
func mustPool(t *testing.T, ctx context.Context, dsn string) *pgcommon.Pool {
	t.Helper()
	cfg, _ := pgcommon.ConfigFromEnv()
	cfg.DSN = dsn
	pool, err := pgcommon.NewPool(ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}
