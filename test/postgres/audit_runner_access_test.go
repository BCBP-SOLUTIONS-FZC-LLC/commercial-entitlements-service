//go:build integration

package postgres_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/auditoutbox"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/auditrecorder"
)

// nopLog satisfies port.Logger for the audit adapter.
type nopLog struct{}

func (nopLog) Debug(string, map[string]any) {}
func (nopLog) Info(string, map[string]any)  {}
func (nopLog) Warn(string, map[string]any)  {}
func (nopLog) Error(string, map[string]any) {}

// The server builds the AL-5 runner on the app pool. NewRunner checks the
// role's grants on pending_audit_entries from the catalog and refuses to start
// without SELECT, INSERT, UPDATE and DELETE (000012).
func TestAuditRunner_StartsOnAppRole(t *testing.T) {
	appPool, _, _, _ := setupTestDB(t)

	cfg := auditrecorder.Config{BaseURL: "http://iam-audit-log.iam.svc.cluster.local:8080", TimeoutMS: 1000}
	client, err := cfg.NewClient(nopLog{})
	require.NoError(t, err, "client config must be complete (SourceService, CallerDomain)")
	require.NotNil(t, client)

	enq, err := auditoutbox.NewEnqueuer(cfg.EnqueueConfig(nopLog{}))
	require.NoError(t, err)

	r, err := auditoutbox.NewRunner(cfg.RunnerConfig(appPool, client, enq, nopLog{}))
	require.NoError(t, err, "the app role must be able to drain pending_audit_entries")
	// NewRunner holds a process-wide runner slot; release it.
	t.Cleanup(func() { _ = r.Stop(context.Background()) })
}

// The server runs both library runners on the app pool, so the app role needs
// what they do on their tables (000012): the outbox runner dead-letters a
// record at MaxAttempts (INSERT outbox_dead_letters, DELETE outbox_events),
// and ForgetTenant deletes a snapshot.
func TestAppRole_LibraryRunnerGrants(t *testing.T) {
	appPool, _, _, _ := setupTestDB(t)
	want := []struct{ table, priv string }{
		{"outbox_events", "SELECT"}, {"outbox_events", "INSERT"}, {"outbox_events", "UPDATE"}, {"outbox_events", "DELETE"},
		{"outbox_dead_letters", "SELECT"}, {"outbox_dead_letters", "INSERT"}, {"outbox_dead_letters", "UPDATE"},
		{"pending_audit_entries", "SELECT"}, {"pending_audit_entries", "INSERT"}, {"pending_audit_entries", "UPDATE"}, {"pending_audit_entries", "DELETE"},
		{"entitlement_snapshots", "DELETE"},
	}
	for _, w := range want {
		var ok bool
		err := appPool.WithConn(context.Background(), func(ctx context.Context, c *pgcommon.Conn) error {
			return c.QueryRow(ctx, `SELECT has_table_privilege(current_user, $1, $2)`, w.table, w.priv).Scan(&ok)
		})
		require.NoError(t, err)
		require.Truef(t, ok, "app role lacks %s on %s", w.priv, w.table)
	}
}
