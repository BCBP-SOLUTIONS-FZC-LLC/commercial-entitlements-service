package unit_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

// ENT-D8 / UM-OQ-5 (LLD §8.8): a due pack is settled through Usage & Metering
// (UM-I2) before it is expired; when that fails the expiry is deferred.

// fakeSettler stands in for Usage & Metering's UM-I2. onSettle, when set, runs
// on a successful call (e.g. to apply the ENT-I3 drawdown UM-I2 triggers).
type fakeSettler struct {
	err      error
	settled  int64
	onSettle func(addonID uuid.UUID)
	calls    []uuid.UUID
	attempts []time.Time
}

func (f *fakeSettler) SettleBeforeExpiry(_ context.Context, _, addonID uuid.UUID, _, attemptAt time.Time) (int64, error) {
	f.calls = append(f.calls, addonID)
	f.attempts = append(f.attempts, attemptAt)
	if f.err != nil {
		return 0, f.err
	}
	if f.onSettle != nil {
		f.onSettle(addonID)
	}
	return f.settled, nil
}

var _ port.AddonSettler = (*fakeSettler)(nil)

type expiryFixture struct {
	svc    *service.AddonService
	addons *fakeAddonRepo
	audit  *capturingAuditRecorder
	pack   *domain.QuotaAddon
}

func newExpiryFixture(t *testing.T, settler port.AddonSettler) *expiryFixture {
	t.Helper()
	addons := newAddonRepo()
	audit := &capturingAuditRecorder{}
	tx := newTxRunnerWithAuditRecorder(audit)
	effectSvc := buildEffectSvcForAddon(newSnapshotRepo(), newOverrideRepo(), addons, newTrialRepo(), tx)
	svc := service.NewAddonService(addons, newDrawdownRepo(), newShortfallRepo(), effectSvc, tx).WithLogger(port.NopLogger{})
	if settler != nil {
		svc.WithSettler(settler)
	}
	now := time.Now().UTC()
	expires := now.Add(-time.Hour)
	pack := &domain.QuotaAddon{
		ID: uuid.New(), TenantID: uuid.New(),
		LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TotalTokens: 1_000, RemainingTokens: 600,
		Status: domain.AddonStatusActive, ExpiresAt: &expires, RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, addons.Insert(context.Background(), pack))
	addons.expiredList = []domain.QuotaAddon{*pack}
	return &expiryFixture{svc: svc, addons: addons, audit: audit, pack: pack}
}

func (f *expiryFixture) stored(t *testing.T) *domain.QuotaAddon {
	t.Helper()
	a, err := f.addons.GetByID(context.Background(), f.pack.ID)
	require.NoError(t, err)
	return a
}

// Settlement succeeds: the pack is re-read after UM-I2's drawdown, then
// expired with the post-settlement balance forfeited and audited.
func TestExpireDueAddons_SettlesThenExpiresCurrentRow(t *testing.T) {
	var f *expiryFixture
	settler := &fakeSettler{settled: 250, onSettle: func(id uuid.UUID) {
		// UM-I2 → ENT-I3 drawdown: balance down, record_version bumped.
		a, _ := f.addons.GetByID(context.Background(), id)
		a.RemainingTokens -= 250
		a.RecordVersion++
		require.NoError(t, f.addons.Update(context.Background(), a))
	}}
	f = newExpiryFixture(t, settler)

	res, err := f.svc.ExpireDueAddons(context.Background())
	require.NoError(t, err)
	assert.Equal(t, domain.AddonExpiryResult{Due: 1, Expired: 1}, res)
	assert.Equal(t, []uuid.UUID{f.pack.ID}, settler.calls)

	got := f.stored(t)
	assert.Equal(t, domain.AddonStatusExpired, got.Status)
	assert.Equal(t, int64(0), got.RemainingTokens)
	assert.Equal(t, int64(3), got.RecordVersion, "expired from the re-read row (v2), not the listed one (v1)")

	require.Len(t, f.audit.entries, 1)
	e := f.audit.entries[0]
	assert.Equal(t, "billing.token_addon.expired", e.EntryType)
	// D-036/D-042: the fields platform-audit requires (an entry without action
	// is rejected at delivery), actor commercial-system.
	assert.Equal(t, "expire", e.Action)
	assert.Equal(t, "TokenAddonExpired", e.SourceEventType)
	assert.Equal(t, port.AuditActor{Type: "service_account", ID: commercialSystemActorID}, e.Actor)
	assert.Equal(t, string(domain.LimitKeyLLMTokenQuotaMonthly), e.Metadata["limit_key"])
	assert.Equal(t, int64(350), e.Metadata["forfeited_tokens"], "remaining after the settlement")
	assert.Equal(t, int64(250), e.Metadata["tokens_settled"])
	assert.NotContains(t, e.Metadata, "expiry_deferred_since")
}

// Settlement fails: the pack stays active with its tokens, the deferral is
// recorded, nothing is audited, and the run continues.
func TestExpireDueAddons_SettlementFailureDefers(t *testing.T) {
	f := newExpiryFixture(t, &fakeSettler{err: errors.New("503 INGEST_BEHIND")})

	res, err := f.svc.ExpireDueAddons(context.Background())
	require.NoError(t, err)
	assert.Equal(t, domain.AddonExpiryResult{Due: 1, Deferred: 1}, res)

	got := f.stored(t)
	assert.Equal(t, domain.AddonStatusActive, got.Status)
	assert.Equal(t, int64(600), got.RemainingTokens, "the tenant keeps the pack's tokens while deferred")
	require.NotNil(t, got.ExpiryDeferredSince)
	assert.Equal(t, 1, got.ExpiryAttempts)
	assert.Empty(t, f.audit.entries)
}

// A second failure keeps the first deferral time and counts the attempt; the
// eventual expiry clears the deferral and records its history on the audit
// entry (Audit Log has no expiry_deferred type yet).
func TestExpireDueAddons_DeferredThenExpiredRecordsHistory(t *testing.T) {
	settler := &fakeSettler{err: errors.New("unreachable")}
	f := newExpiryFixture(t, settler)
	ctx := context.Background()

	_, err := f.svc.ExpireDueAddons(ctx)
	require.NoError(t, err)
	first := *f.stored(t).ExpiryDeferredSince
	f.addons.expiredList = []domain.QuotaAddon{*f.stored(t)}
	_, err = f.svc.ExpireDueAddons(ctx)
	require.NoError(t, err)
	got := f.stored(t)
	assert.Equal(t, first, *got.ExpiryDeferredSince, "deferral start is kept")
	assert.Equal(t, 2, got.ExpiryAttempts)

	settler.err = nil
	f.addons.expiredList = []domain.QuotaAddon{*got}
	res, err := f.svc.ExpireDueAddons(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, res.Expired)

	got = f.stored(t)
	assert.Equal(t, domain.AddonStatusExpired, got.Status)
	assert.Nil(t, got.ExpiryDeferredSince)
	assert.Equal(t, 0, got.ExpiryAttempts)
	require.Len(t, f.audit.entries, 1)
	assert.Equal(t, first.UTC().Format(time.RFC3339), f.audit.entries[0].Metadata["expiry_deferred_since"])
	assert.Equal(t, 2, f.audit.entries[0].Metadata["expiry_attempts"])
}

// Recording the deferral itself fails: counted as Failed, pack untouched.
func TestExpireDueAddons_DeferralWriteFailureCountsFailed(t *testing.T) {
	f := newExpiryFixture(t, &fakeSettler{err: errors.New("unreachable")})
	f.addons.deferErr = errors.New("db down")

	res, err := f.svc.ExpireDueAddons(context.Background())
	require.NoError(t, err)
	assert.Equal(t, domain.AddonExpiryResult{Due: 1, Failed: 1}, res)
	assert.Equal(t, domain.AddonStatusActive, f.stored(t).Status)
}

// The pack was expired, revoked or forfeited between the listing and the
// deferral: the deferral finds no active row and nothing else happens.
func TestExpireDueAddons_DeferralOnInactivePackIsHandled(t *testing.T) {
	f := newExpiryFixture(t, &fakeSettler{err: errors.New("unreachable")})
	a := f.stored(t)
	a.Status = domain.AddonStatusRevoked
	a.RecordVersion++
	require.NoError(t, f.addons.Update(context.Background(), a))

	res, err := f.svc.ExpireDueAddons(context.Background())
	require.NoError(t, err)
	assert.Equal(t, domain.AddonExpiryResult{Due: 1, Skipped: 1}, res, "not counted as a deferral")
	assert.Equal(t, domain.AddonStatusRevoked, f.stored(t).Status)
}

// The settlement succeeded but the pack is no longer active on re-read (e.g.
// a concurrent run expired it): skipped, not expired twice.
func TestExpireDueAddons_InactiveAfterSettlementSkipped(t *testing.T) {
	var f *expiryFixture
	f = newExpiryFixture(t, &fakeSettler{onSettle: func(id uuid.UUID) {
		a, _ := f.addons.GetByID(context.Background(), id)
		a.Status = domain.AddonStatusExpired
		a.RecordVersion++
		require.NoError(t, f.addons.Update(context.Background(), a))
	}})

	res, err := f.svc.ExpireDueAddons(context.Background())
	require.NoError(t, err)
	assert.Equal(t, domain.AddonExpiryResult{Due: 1, Skipped: 1}, res)
	assert.Empty(t, f.audit.entries)
}

// Re-reading the pack after a successful settlement fails: Failed, retried
// next run (UM-I2 is idempotent on the same key).
func TestExpireDueAddons_ReReadFailureCountsFailed(t *testing.T) {
	var f *expiryFixture
	f = newExpiryFixture(t, &fakeSettler{onSettle: func(uuid.UUID) { f.addons.getErr = errors.New("db down") }})

	res, err := f.svc.ExpireDueAddons(context.Background())
	require.NoError(t, err)
	assert.Equal(t, domain.AddonExpiryResult{Due: 1, Failed: 1}, res)
}

// Without a settler (FEATURE_ADDON_EXPIRY_SETTLEMENT off) the pack expires
// directly, as before ENT-D8.
func TestExpireDueAddons_NoSettlerExpiresDirectly(t *testing.T) {
	f := newExpiryFixture(t, nil)

	res, err := f.svc.ExpireDueAddons(context.Background())
	require.NoError(t, err)
	assert.Equal(t, domain.AddonExpiryResult{Due: 1, Expired: 1}, res)
	require.Len(t, f.audit.entries, 1)
	assert.Equal(t, int64(600), f.audit.entries[0].Metadata["forfeited_tokens"])
	assert.NotContains(t, f.audit.entries[0].Metadata, "tokens_settled")
}

// One pack deferred does not stop the next from expiring.
func TestExpireDueAddons_DeferralDoesNotBlockOtherPacks(t *testing.T) {
	f := newExpiryFixture(t, nil)
	other := *f.pack
	other.ID = uuid.New()
	require.NoError(t, f.addons.Insert(context.Background(), &other))
	f.addons.expiredList = append(f.addons.expiredList, other)
	f.svc.WithSettler(&failFirstSettler{fail: f.pack.ID})

	res, err := f.svc.ExpireDueAddons(context.Background())
	require.NoError(t, err)
	assert.Equal(t, domain.AddonExpiryResult{Due: 2, Expired: 1, Deferred: 1}, res)
}

type failFirstSettler struct{ fail uuid.UUID }

func (s *failFirstSettler) SettleBeforeExpiry(_ context.Context, _, addonID uuid.UUID, _, attemptAt time.Time) (int64, error) {
	if addonID == s.fail {
		return 0, errors.New("unreachable")
	}
	return 0, nil
}

// After three consecutive UM-I2 failures the rest of the run's packs are
// deferred without calling Usage & Metering (a hanging dependency must not use
// up the run's deadline).
func TestExpireDueAddons_BreakerDefersRestWithoutCalling(t *testing.T) {
	settler := &fakeSettler{err: errors.New("timeout")}
	f := newExpiryFixture(t, settler)
	ctx := context.Background()
	for range 4 {
		p := *f.pack
		p.ID = uuid.New()
		require.NoError(t, f.addons.Insert(ctx, &p))
		f.addons.expiredList = append(f.addons.expiredList, p)
	}

	res, err := f.svc.ExpireDueAddons(ctx)
	require.NoError(t, err)
	assert.Equal(t, domain.AddonExpiryResult{Due: 5, Deferred: 5}, res)
	assert.Len(t, settler.calls, 3, "UM-I2 is not called after the third consecutive failure")
	for _, p := range f.addons.expiredList {
		got, err := f.addons.GetByID(ctx, p.ID)
		require.NoError(t, err)
		assert.NotNil(t, got.ExpiryDeferredSince, "every pack's deferral is recorded")
	}
}

// A cancelled run context still records the deferral (detached write) and
// does not call Usage & Metering.
func TestExpireDueAddons_CancelledRunStillRecordsDeferral(t *testing.T) {
	settler := &fakeSettler{}
	f := newExpiryFixture(t, settler)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res, err := f.svc.ExpireDueAddons(ctx)
	require.NoError(t, err)
	assert.Equal(t, domain.AddonExpiryResult{Due: 1, Deferred: 1}, res)
	assert.Empty(t, settler.calls)
	assert.NotNil(t, f.stored(t).ExpiryDeferredSince)
}

// A version conflict on the expiry (a concurrent drawdown) re-reads and
// retries in the same run, so the expiry follows the settlement just made.
func TestExpireDueAddons_ConflictAfterSettlementRetries(t *testing.T) {
	f := newExpiryFixture(t, &fakeSettler{})
	f.addons.conflictOnce = true

	res, err := f.svc.ExpireDueAddons(context.Background())
	require.NoError(t, err)
	assert.Equal(t, domain.AddonExpiryResult{Due: 1, Expired: 1}, res)
	assert.Equal(t, domain.AddonStatusExpired, f.stored(t).Status)
}

// Persistent conflicts give up after the retries and count as Failed.
func TestExpireDueAddons_PersistentConflictFails(t *testing.T) {
	f := newExpiryFixture(t, &fakeSettler{})
	f.addons.updateErr = domain.ErrOptimisticLockConflict

	res, err := f.svc.ExpireDueAddons(context.Background())
	require.NoError(t, err)
	assert.Equal(t, domain.AddonExpiryResult{Due: 1, Failed: 1}, res)
}

// Each run passes its own attempt time, so the UM-I2 key differs between the
// run that deferred and the run that retries.
func TestExpireDueAddons_EachRunIsANewAttempt(t *testing.T) {
	settler := &fakeSettler{err: errors.New("unreachable")}
	f := newExpiryFixture(t, settler)
	ctx := context.Background()

	_, err := f.svc.ExpireDueAddons(ctx)
	require.NoError(t, err)
	f.addons.expiredList = []domain.QuotaAddon{*f.stored(t)}
	_, err = f.svc.ExpireDueAddons(ctx)
	require.NoError(t, err)

	require.Len(t, settler.attempts, 2)
	assert.True(t, settler.attempts[1].After(settler.attempts[0]))
}
