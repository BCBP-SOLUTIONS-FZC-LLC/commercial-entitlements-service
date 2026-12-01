package unit_test

// Audit contract (D-036, D-037): every AL-5 entry the service builds must pass
// platform-audit's structural rules exactly as the Enqueuer applies them
// (auditrecorder.ValidateEntry = toEntry + audit.Validate). An entry that fails
// is logged, counted and DROPPED in production (Strict is off), so this test is
// the guard.

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/auditrecorder"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

// auditCapture keeps every entry it is given.
type auditCapture struct {
	mu      sync.Mutex
	entries []port.AuditEntry
}

func (r *auditCapture) Record(_ context.Context, e port.AuditEntry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, e)
	return nil
}

func (r *auditCapture) RecordBatch(_ context.Context, es []port.AuditEntry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, es...)
	return nil
}

func (r *auditCapture) byType(entryType string) []port.AuditEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []port.AuditEntry
	for _, e := range r.entries {
		if e.EntryType == entryType {
			out = append(out, e)
		}
	}
	return out
}

// requireValidEntry asserts exactly one entry of entryType was recorded, that it
// passes platform-audit validation, and returns it.
func requireValidEntry(t *testing.T, rec *auditCapture, entryType string) port.AuditEntry {
	t.Helper()
	got := rec.byType(entryType)
	require.Len(t, got, 1, "want exactly one %s entry", entryType)
	require.NoError(t, auditrecorder.ValidateEntry(got[0], "commercial-entitlements"), "%s must pass platform-audit validation", entryType)
	return got[0]
}

func overrideServiceWithRecorder(rec port.AuditRecorder) (*service.OverrideService, *fakeOverrideRepo) {
	svc, overrides, tx := newOverrideService()
	tx.rec = rec
	return svc, overrides
}

// ── C2 (D-036): add-on entries ───────────────────────────────────────────

// ── C3 (D-037): override entries ─────────────────────────────────────────

// A 1 MB reason (no request body limit today) must still give a valid entry:
// the reason is truncated inside the audit metadata only.
func TestAuditContract_SetOverride_HugeReason_TruncatedInMetadataOnly(t *testing.T) {
	rec := &auditCapture{}
	svc, overrides := overrideServiceWithRecorder(rec)
	tenant := uuid.New()
	huge := strings.Repeat("r", 1<<20)
	_, err := svc.SetOverride(context.Background(), port.SetOverrideRequest{
		TenantID: tenant, LimitKey: domain.LimitKeyTenderLimit, Value: i64ptr(80), Reason: huge, SetBy: uuid.New(),
	})
	require.NoError(t, err)
	e := requireValidEntry(t, rec, "config.entitlement_override.set")
	reason, _ := e.Metadata["reason"].(string)
	assert.Less(t, len(reason), 8192, "metadata reason must be truncated")
	assert.Equal(t, true, e.Metadata["reason_truncated"])
	assert.EqualValues(t, 1<<20, e.Metadata["reason_length"])

	stored, err := overrides.Get(context.Background(), tenant, domain.LimitKeyTenderLimit)
	require.NoError(t, err)
	assert.Len(t, stored.Reason, 1<<20, "the stored reason is unchanged")
	overrides.mu.Lock()
	defer overrides.mu.Unlock()
	require.NotEmpty(t, overrides.history)
	assert.Len(t, overrides.history[len(overrides.history)-1].Reason, 1<<20, "the history reason is unchanged")
}
