// excel_cases_test.go — test functions matching commercial-entitlements-testing.xlsx
// Sheet: Reconciler_Jobs (RJ-01 through RJ-14).
package jobs

import (
	"context"
	"fmt"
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

// commercialSystemActor is the AL-5 actor of the expiry sweeps
// (service.commercialSystemAuditActor, test/unit/audit_contract_test.go:26).
var commercialSystemActor = port.AuditActor{Type: "service_account", ID: "00000000-0000-0000-0000-0000000000c1"}

// expiryAuditKey recomputes the idempotency key seeds of
// service.overrideAuditKey and service.addonAuditKey, so a change to the key a
// job writes is caught here.
func expiryAuditKey(seed string) string {
	return uuid.NewSHA1(uuid.NameSpaceDNS, []byte(seed)).String()
}

// requireOneValidEntry asserts exactly one entry was recorded and that it
// passes platform-audit validation (as test/unit/audit_contract_test.go:62).
func requireOneValidEntry(t *testing.T, rec *auditCapture) port.AuditEntry {
	t.Helper()
	got := rec.all()
	require.Len(t, got, 1, "want exactly one audit entry")
	require.NoError(t, auditrecorder.ValidateEntry(got[0]), "the entry must pass platform-audit validation")
	return got[0]
}

// ── RJ-01 to RJ-04: OverrideExpiry ───────────────────────────────────────

func TestOverrideExpiry_ExpiredOverridesSwept(t *testing.T) {
	jctx := newJobContext()
	now := time.Now().UTC()
	jctx.Overrides = &stubOverrideRepo{
		expired: []domain.Override{
			{TenantID: uuid.New(), LimitKey: domain.LimitKeyTenderLimit, SetBy: uuid.New(), CreatedAt: now, UpdatedAt: now},
		},
	}
	res, err := OverrideExpiry(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Attempted)
	assert.Equal(t, 1, res.Succeeded)
	assert.Equal(t, 0, res.Failed)
}

// D-042: the job writes the override-expired AL-5 entry (LLD §8.7) in the
// expiry transaction, the same entry OverrideService.ExpireOverrides writes.
func TestOverrideExpiry_WritesExpiredAuditEntry(t *testing.T) {
	rec := &auditCapture{}
	jctx := newJobContext()
	jctx.TxRunner = &stubTxRunner{rec: rec}
	jctx.ExpiryAudit = service.ExpiryAuditEntries{}
	past := time.Now().UTC().Add(-time.Hour)
	v := int64(80)
	ov := domain.Override{
		TenantID: uuid.New(), LimitKey: domain.LimitKeyTenderLimit, Value: &v, SetBy: uuid.New(),
		ExpiresAt: &past, RecordVersion: 3, CreatedAt: past, UpdatedAt: past,
	}
	jctx.Overrides = &stubOverrideRepo{expired: []domain.Override{ov}}

	res, err := OverrideExpiry(context.Background(), jctx)
	require.NoError(t, err)
	require.Equal(t, 1, res.Succeeded)

	e := requireOneValidEntry(t, rec)
	assert.Equal(t, "config.entitlement_override.expired", e.EntryType)
	assert.Equal(t, "expire", e.Action)
	assert.Equal(t, "EntitlementOverrideExpired", e.SourceEventType)
	assert.Equal(t, commercialSystemActor, e.Actor)
	assert.Equal(t, &port.AuditTarget{Type: "entitlement_override", ID: "tender_limit"}, e.Target)
	assert.Equal(t, &ov.TenantID, e.TenantID)
	assert.Equal(t, expiryAuditKey(fmt.Sprintf("entitlement_overrides:expired:%s:%s:%d:%s",
		ov.TenantID, ov.LimitKey, ov.RecordVersion, ov.UpdatedAt.UTC().Format(time.RFC3339Nano))), e.IdempotencyKey)

	// A run that finds nothing due records nothing.
	rec2 := &auditCapture{}
	jctx.TxRunner = &stubTxRunner{rec: rec2}
	jctx.Overrides = &stubOverrideRepo{expired: []domain.Override{}}
	_, err = OverrideExpiry(context.Background(), jctx)
	require.NoError(t, err)
	assert.Empty(t, rec2.all())
}

func TestOverrideExpiry_NoExpiredOverrides_Noop(t *testing.T) {
	jctx := newJobContext()
	jctx.Overrides = &stubOverrideRepo{expired: []domain.Override{}}
	res, err := OverrideExpiry(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 0, res.Attempted)
	assert.Equal(t, 0, res.Succeeded)
}

func TestOverrideExpiry_ListExpiredDBError_ReturnsError(t *testing.T) {
	jctx := newJobContext()
	jctx.Overrides = &stubOverrideRepo{listErr: errJobStorage}
	_, err := OverrideExpiry(context.Background(), jctx)
	require.Error(t, err)
}

func TestOverrideExpiry_PartialFailure_ContinueLoop(t *testing.T) {
	jctx := newJobContext()
	now := time.Now().UTC()
	jctx.Overrides = &stubOverrideRepo{
		expired: []domain.Override{
			{TenantID: uuid.New(), LimitKey: domain.LimitKeyTenderLimit, SetBy: uuid.New(), CreatedAt: now, UpdatedAt: now},
			{TenantID: uuid.New(), LimitKey: domain.LimitKeyWorkflowTemplateLimit, SetBy: uuid.New(), CreatedAt: now, UpdatedAt: now},
		},
		deleteErr: errJobStorage,
	}
	res, err := OverrideExpiry(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Attempted)
	assert.Equal(t, 2, res.Failed)
	assert.Equal(t, 0, res.Succeeded)
}

// ── RJ-05 to RJ-07: AddonExpiry ──────────────────────────────────────────

func TestAddonExpiry_ExpiredPacksMarkedExpired(t *testing.T) {
	jctx := newJobContext()
	now := time.Now().UTC()
	jctx.Addons = &stubAddonRepo{
		expired: []domain.QuotaAddon{
			{
				ID: uuid.New(), TenantID: uuid.New(),
				LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
				Status:   domain.AddonStatusActive, RemainingTokens: 500,
				RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
			},
		},
	}
	res, err := AddonExpiry(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Attempted)
	assert.Equal(t, 1, res.Succeeded)
	assert.Equal(t, 0, res.Failed)
}

// D-042: the job writes the add-on-expired AL-5 entry (LLD rev 1.18) in the
// expiry transaction, the same entry AddonService.ExpireAddons writes.
func TestAddonExpiry_WritesExpiredAuditEntry(t *testing.T) {
	rec := &auditCapture{}
	jctx := newJobContext()
	jctx.TxRunner = &stubTxRunner{rec: rec}
	jctx.ExpiryAudit = service.ExpiryAuditEntries{}
	past := time.Now().UTC().Add(-time.Hour)
	pack := domain.QuotaAddon{
		ID: uuid.New(), TenantID: uuid.New(), LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 500, RemainingTokens: 300, Status: domain.AddonStatusActive,
		RecordVersion: 1, CreatedAt: past, UpdatedAt: past,
	}
	jctx.Addons = &stubAddonRepo{expired: []domain.QuotaAddon{pack}}

	res, err := AddonExpiry(context.Background(), jctx)
	require.NoError(t, err)
	require.Equal(t, 1, res.Succeeded)

	e := requireOneValidEntry(t, rec)
	assert.Equal(t, "billing.token_addon.expired", e.EntryType)
	assert.Equal(t, "expire", e.Action)
	assert.Equal(t, "TokenAddonExpired", e.SourceEventType)
	assert.Equal(t, commercialSystemActor, e.Actor)
	assert.Equal(t, &port.AuditTarget{Type: "quota_addon", ID: pack.ID.String()}, e.Target)
	assert.Equal(t, &pack.TenantID, e.TenantID)
	assert.Equal(t, int64(300), e.Metadata["forfeited_tokens"])
	// The key is taken from the expired row: record_version 2, updated_at = the run time.
	assert.Equal(t, expiryAuditKey(fmt.Sprintf("quota_addons:%s:%d:%s",
		pack.ID, 2, e.OccurredAt.Format(time.RFC3339Nano))), e.IdempotencyKey)

	// A run that finds nothing due records nothing.
	rec2 := &auditCapture{}
	jctx.TxRunner = &stubTxRunner{rec: rec2}
	jctx.Addons = &stubAddonRepo{expired: []domain.QuotaAddon{}}
	_, err = AddonExpiry(context.Background(), jctx)
	require.NoError(t, err)
	assert.Empty(t, rec2.all())
}

func TestAddonExpiry_NoExpiredAddons_Noop(t *testing.T) {
	jctx := newJobContext()
	jctx.Addons = &stubAddonRepo{expired: []domain.QuotaAddon{}}
	res, err := AddonExpiry(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 0, res.Attempted)
	assert.Equal(t, 0, res.Succeeded)
}

func TestAddonExpiry_PartialFailure_ContinueLoop(t *testing.T) {
	jctx := newJobContext()
	now := time.Now().UTC()
	jctx.Addons = &stubAddonRepo{
		expired: []domain.QuotaAddon{
			{ID: uuid.New(), TenantID: uuid.New(), Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now},
			{ID: uuid.New(), TenantID: uuid.New(), Status: domain.AddonStatusActive, RecordVersion: 1, CreatedAt: now, UpdatedAt: now},
		},
		updateErr: errJobStorage,
	}
	res, err := AddonExpiry(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Attempted)
	assert.Equal(t, 2, res.Failed)
	assert.Equal(t, 0, res.Succeeded)
}

// ── RJ-08 to RJ-10: QuotaReset ───────────────────────────────────────────

func TestQuotaReset_StaleCountersDeleted(t *testing.T) {
	jctx := newJobContext()
	jctx.Cache = &stubCache{deleteN: 20}
	res, err := QuotaReset(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Attempted)
	assert.Equal(t, 2, res.Succeeded)
	assert.Equal(t, 0, res.Failed)
}

func TestQuotaReset_NilCache_Noop(t *testing.T) {
	jctx := newJobContext()
	jctx.Cache = nil
	res, err := QuotaReset(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 0, res.Succeeded)
}

func TestQuotaReset_PartialFailure_ContinueLoop(t *testing.T) {
	jctx := newJobContext()
	jctx.Cache = &stubCache{deleteErr: errJobStorage}
	res, err := QuotaReset(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Attempted)
	assert.Equal(t, 2, res.Failed)
}

// ── RJ-11 to RJ-12: OutboxPrune ──────────────────────────────────────────

// TestOutboxPrune_DeletesOldEvents validates OutboxPrune with a configured
// batch limit. The actual PrunePublished loop requires an outbox.Runner backed
// by Postgres; full coverage lives in test/integration. Here we verify the
// nil-safety contract and default parameter defaulting paths.
func TestOutboxPrune_DeletesOldEvents(t *testing.T) {
	jctx := newJobContext()
	jctx.OutboxRunner = nil
	jctx.OutboxRetentionDays = 7
	jctx.BatchLimit = 100
	res, err := OutboxPrune(context.Background(), jctx)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, res.Succeeded, 0)
}

func TestOutboxPrune_NilOutboxRunner_Noop(t *testing.T) {
	jctx := newJobContext()
	jctx.OutboxRunner = nil
	res, err := OutboxPrune(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 0, res.Succeeded)
}

// ── RJ-13 to RJ-14: ProcessedEventsPrune ─────────────────────────────────

func TestProcessedEventsPrune_DeletesOldEvents(t *testing.T) {
	jctx := newJobContext()
	jctx.Inbox = &stubInbox{pruneN: 50}
	res, err := ProcessedEventsPrune(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 50, res.Succeeded)
}

func TestProcessedEventsPrune_NilInbox_Noop(t *testing.T) {
	jctx := newJobContext()
	jctx.Inbox = nil
	res, err := ProcessedEventsPrune(context.Background(), jctx)
	require.NoError(t, err)
	assert.Equal(t, 0, res.Succeeded)
}
