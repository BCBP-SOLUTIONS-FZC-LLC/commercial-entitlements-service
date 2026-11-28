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
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/auditrecorder"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

const commercialSystemActorID = "00000000-0000-0000-0000-0000000000c1"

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
	require.NoError(t, auditrecorder.ValidateEntry(got[0]), "%s must pass platform-audit validation", entryType)
	return got[0]
}

func addonServiceWithRecorder(rec port.AuditRecorder) (*service.AddonService, *fakeAddonRepo) {
	addons := newAddonRepo()
	tx := newTxRunnerWithAuditRecorder(rec)
	effectSvc := service.NewEffectiveSetService(newSnapshotRepo(), newOverrideRepo(), addons, newTrialRepo(),
		&fakeCatalogSvc{}, &fakeIAMClient{}, nil, newTxRunner()).WithLogger(port.NopLogger{})
	return service.NewAddonService(addons, newDrawdownRepo(), newShortfallRepo(), effectSvc, tx).WithLogger(port.NopLogger{}), addons
}

func overrideServiceWithRecorder(rec port.AuditRecorder) (*service.OverrideService, *fakeOverrideRepo) {
	svc, overrides, tx := newOverrideService()
	tx.rec = rec
	return svc, overrides
}

// ── C2 (D-036): add-on entries ───────────────────────────────────────────

func TestAuditContract_AddAddon_GrantedEntry(t *testing.T) {
	rec := &auditCapture{}
	svc, _ := addonServiceWithRecorder(rec)
	operator := uuid.New()
	_, err := svc.AddAddon(context.Background(), port.AddAddonRequest{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 1000, GrantedBy: operator, Reason: "audit contract grant",
	})
	require.NoError(t, err)
	e := requireValidEntry(t, rec, "billing.token_addon.granted")
	assert.Equal(t, "create", e.Action)
	assert.Equal(t, "TokenAddonGranted", e.SourceEventType)
	assert.Equal(t, port.AuditActor{Type: "user", ID: operator.String()}, e.Actor)
}

func TestAuditContract_RemoveAddon_RevokedEntry(t *testing.T) {
	rec := &auditCapture{}
	svc, _ := addonServiceWithRecorder(rec)
	tenant, operator := uuid.New(), uuid.New()
	a, err := svc.AddAddon(context.Background(), port.AddAddonRequest{
		TenantID: tenant, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 1000, GrantedBy: uuid.New(), Reason: "audit contract grant",
	})
	require.NoError(t, err)
	require.NoError(t, svc.RemoveAddon(context.Background(), port.RemoveAddonRequest{
		TenantID: tenant, AddonID: a.ID, RemovedBy: operator, Reason: "audit contract revoke",
	}))
	e := requireValidEntry(t, rec, "billing.token_addon.revoked")
	assert.Equal(t, "delete", e.Action)
	assert.Equal(t, "TokenAddonRevoked", e.SourceEventType)
	assert.Equal(t, port.AuditActor{Type: "user", ID: operator.String()}, e.Actor)
}

func TestAuditContract_ExpireAddons_ExpiredEntry(t *testing.T) {
	rec := &auditCapture{}
	svc, addons := addonServiceWithRecorder(rec)
	now := time.Now().UTC()
	pack := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 500, RemainingTokens: 300, Status: domain.AddonStatusActive,
		RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	addons.expiredList = []domain.QuotaAddon{*pack}
	_ = addons.Insert(context.Background(), pack)
	n, err := svc.ExpireAddons(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	e := requireValidEntry(t, rec, "billing.token_addon.expired")
	assert.Equal(t, "expire", e.Action)
	assert.Equal(t, "TokenAddonExpired", e.SourceEventType)
	assert.Equal(t, port.AuditActor{Type: "service_account", ID: commercialSystemActorID}, e.Actor)
}

// E-9 forfeit at purge: Audit LLD row "operator revocation / offboarding
// forfeiture" (TokenAddonRevoked / billing.token_addon.revoked), written by
// the commercial-system actor like the expiry sweep.
func TestAuditContract_ForfeitAddonsAtPurge_RevokedEntry(t *testing.T) {
	rec := &auditCapture{}
	svc, addons := addonServiceWithRecorder(rec)
	now := time.Now().UTC()
	pack := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 500, RemainingTokens: 300, Status: domain.AddonStatusActive,
		RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, addons.Insert(context.Background(), pack))
	n, err := svc.ForfeitAddonsAtPurge(context.Background(), pack.TenantID)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	e := requireValidEntry(t, rec, "billing.token_addon.revoked")
	assert.Equal(t, "delete", e.Action)
	assert.Equal(t, "TokenAddonRevoked", e.SourceEventType)
	assert.Equal(t, port.AuditActor{Type: "service_account", ID: commercialSystemActorID}, e.Actor)
	assert.Equal(t, "tenant_purged", e.Metadata["reason"])
}

// ── C3 (D-037): override entries ─────────────────────────────────────────

func TestAuditContract_SetOverride_NewAndExisting(t *testing.T) {
	rec := &auditCapture{}
	svc, _ := overrideServiceWithRecorder(rec)
	tenant, operator := uuid.New(), uuid.New()
	exp := time.Now().UTC().Add(48 * time.Hour)
	_, err := svc.SetOverride(context.Background(), port.SetOverrideRequest{
		TenantID: tenant, LimitKey: domain.LimitKeyTenderLimit, Value: i64ptr(80),
		Reason: "audit contract set", SetBy: operator, ExpiresAt: &exp,
	})
	require.NoError(t, err)
	e := requireValidEntry(t, rec, "config.entitlement_override.set")
	assert.Equal(t, "create", e.Action)
	assert.Equal(t, "EntitlementOverrideSet", e.SourceEventType)
	assert.Equal(t, port.AuditActor{Type: "user", ID: operator.String()}, e.Actor)
	assert.Equal(t, &port.AuditTarget{Type: "entitlement_override", ID: "tender_limit"}, e.Target)
	assert.Equal(t, "tender_limit", e.Metadata["limit_key"])
	assert.Nil(t, e.Metadata["old_value"])
	assert.EqualValues(t, 80, e.Metadata["new_value"])
	assert.Equal(t, "audit contract set", e.Metadata["reason"])
	assert.Contains(t, e.Metadata, "expires_at")

	// Second set on the same key → action update, old_value = previous value.
	rec2 := &auditCapture{}
	svc2, overrides := overrideServiceWithRecorder(rec2)
	_, err = svc2.SetOverride(context.Background(), port.SetOverrideRequest{
		TenantID: tenant, LimitKey: domain.LimitKeyTenderLimit, Value: i64ptr(80), Reason: "first", SetBy: operator,
	})
	require.NoError(t, err)
	_, err = svc2.SetOverride(context.Background(), port.SetOverrideRequest{
		TenantID: tenant, LimitKey: domain.LimitKeyTenderLimit, Value: i64ptr(90), Reason: "second", SetBy: operator,
		RecordVersion: 1, // D-030: stored version
	})
	require.NoError(t, err)
	sets := rec2.byType("config.entitlement_override.set")
	require.Len(t, sets, 2)
	require.NoError(t, auditrecorder.ValidateEntry(sets[1]))
	assert.Equal(t, "update", sets[1].Action)
	assert.EqualValues(t, 80, sets[1].Metadata["old_value"])
	assert.EqualValues(t, 90, sets[1].Metadata["new_value"])
	assert.NotEqual(t, sets[0].IdempotencyKey, sets[1].IdempotencyKey)
	_ = overrides
}

func TestAuditContract_RemoveOverride_RemovedEntry_KeyDiffersFromSet(t *testing.T) {
	rec := &auditCapture{}
	svc, _ := overrideServiceWithRecorder(rec)
	tenant, operator := uuid.New(), uuid.New()
	_, err := svc.SetOverride(context.Background(), port.SetOverrideRequest{
		TenantID: tenant, LimitKey: domain.LimitKeyTenderLimit, Value: i64ptr(80), Reason: "set", SetBy: operator,
	})
	require.NoError(t, err)
	require.NoError(t, svc.RemoveOverride(context.Background(), port.RemoveOverrideRequest{
		TenantID: tenant, LimitKey: domain.LimitKeyTenderLimit, RemovedBy: operator, Reason: "audit contract remove",
	}))
	set := requireValidEntry(t, rec, "config.entitlement_override.set")
	rm := requireValidEntry(t, rec, "config.entitlement_override.removed")
	assert.Equal(t, "delete", rm.Action)
	assert.Equal(t, "EntitlementOverrideRemoved", rm.SourceEventType)
	assert.Equal(t, port.AuditActor{Type: "user", ID: operator.String()}, rm.Actor)
	assert.Equal(t, &port.AuditTarget{Type: "entitlement_override", ID: "tender_limit"}, rm.Target)
	assert.NotEqual(t, set.IdempotencyKey, rm.IdempotencyKey, "set and removed keys of the same override must differ")
}

func TestAuditContract_ExpireOverrides_ExpiredEntry(t *testing.T) {
	rec := &auditCapture{}
	svc, overrides := overrideServiceWithRecorder(rec)
	past := time.Now().UTC().Add(-time.Hour)
	ov := domain.Override{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyTenderLimit, Value: i64ptr(80),
		Reason: "will expire", SetBy: uuid.New(), ExpiresAt: &past,
		RecordVersion: 3, CreatedAt: past, UpdatedAt: past,
	}
	require.NoError(t, overrides.Upsert(context.Background(), &ov))
	overrides.expiredList = []domain.Override{ov}
	n, err := svc.ExpireOverrides(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	e := requireValidEntry(t, rec, "config.entitlement_override.expired")
	assert.Equal(t, "expire", e.Action)
	assert.Equal(t, port.AuditActor{Type: "service_account", ID: commercialSystemActorID}, e.Actor)
	assert.Equal(t, &port.AuditTarget{Type: "entitlement_override", ID: "tender_limit"}, e.Target)
}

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
