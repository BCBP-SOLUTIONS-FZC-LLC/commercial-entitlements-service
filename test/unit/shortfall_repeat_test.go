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

// QAS-7 / ENT-D12 repeat escalation: a tenant's shortfalls of any status
// (auto-accepted included) in the drawdown's UTC calendar period and the
// previous SHORTFALL_REPEAT_WINDOW_MONTHS-1 periods, plus the current one,
// escalate it at SHORTFALL_REPEAT_COUNT (defaults 2 and 3).

var (
	repeatM   = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	repeatM1  = repeatM.AddDate(0, -1, 0)
	repeatM3  = repeatM.AddDate(0, -3, 0)
	repeatMp1 = repeatM.AddDate(0, 1, 0)
)

type repeatEnv struct {
	svc    *service.AddonService
	addons *fakeAddonRepo
	draws  *fakeDrawdownRepo
	sfs    *fakeShortfallRepo
}

func newRepeatEnv() repeatEnv {
	addons, draws, sfs := newAddonRepo(), newDrawdownRepo(), newShortfallRepo()
	sfs.drawdowns = draws
	tx := newTxRunner()
	effectSvc := buildEffectSvcForAddon(newSnapshotRepo(), newOverrideRepo(), addons, newTrialRepo(), tx)
	svc := service.NewAddonService(addons, draws, sfs, effectSvc, tx).WithLogger(port.NopLogger{})
	return repeatEnv{svc: svc, addons: addons, draws: draws, sfs: sfs}
}

func (e repeatEnv) pack(t *testing.T, tenantID uuid.UUID, tokens int64) {
	t.Helper()
	now := time.Now().UTC()
	require.NoError(t, e.addons.Insert(context.Background(), &domain.QuotaAddon{
		ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: tokens, RemainingTokens: tokens, Status: domain.AddonStatusActive,
		RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}))
}

// small draws 100,000 against a fresh 99,500 pack: shortfall 500 (0.5 %),
// inside both tolerances, so only the repeat rule can escalate it.
func (e repeatEnv) small(t *testing.T, tenantID uuid.UUID, period time.Time, reqID *uuid.UUID) (*domain.QuotaAddonDrawdown, domain.QuotaAddonShortfall) {
	t.Helper()
	e.pack(t, tenantID, 99_500)
	return e.draw(t, tenantID, 100_000, period, reqID)
}

func (e repeatEnv) draw(t *testing.T, tenantID uuid.UUID, requested int64, period time.Time, reqID *uuid.UUID) (*domain.QuotaAddonDrawdown, domain.QuotaAddonShortfall) {
	t.Helper()
	d, err := e.svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: requested, PeriodStart: period, RequestID: reqID,
	})
	require.NoError(t, err)
	sf, err := e.sfs.GetByDrawdownID(context.Background(), d.ID)
	require.NoError(t, err)
	require.NotNil(t, sf)
	return d, *sf
}

func assertAutoAccepted(t *testing.T, sf domain.QuotaAddonShortfall) {
	t.Helper()
	assert.False(t, sf.Escalated, "not escalated")
	assert.True(t, sf.AutoAccepted, "auto-accepted (QAS-5)")
	assert.Equal(t, domain.ShortfallStatusResolved, sf.Status)
}

func assertEscalatedOpen(t *testing.T, sf domain.QuotaAddonShortfall) {
	t.Helper()
	assert.True(t, sf.Escalated, "escalated (QAS-7)")
	assert.False(t, sf.AutoAccepted, "never auto-accepted when escalated (ENT-D12)")
	assert.Equal(t, domain.ShortfallStatusOpen, sf.Status)
}

// (1) Two small shortfalls in one period: the first is auto-accepted, the
// second is escalated and stays open.
func TestRepeat_TwoSmallSamePeriod_SecondEscalated(t *testing.T) {
	e, tenant := newRepeatEnv(), uuid.New()
	d1, sf1 := e.small(t, tenant, repeatM, nil)
	assert.Equal(t, int64(100_000), d1.TokensRequested)
	assert.Equal(t, int64(99_500), d1.TokensConsumed)
	assert.Equal(t, int64(500), sf1.Shortfall)
	assertAutoAccepted(t, sf1)
	_, sf2 := e.small(t, tenant, repeatM.Add(36*time.Hour), nil)
	assert.Equal(t, int64(500), sf2.Shortfall)
	assertEscalatedOpen(t, sf2)
}

// (2) An auto-accepted shortfall in the previous period counts.
func TestRepeat_AutoAcceptedPreviousPeriod_Counts(t *testing.T) {
	e, tenant := newRepeatEnv(), uuid.New()
	_, sf1 := e.small(t, tenant, repeatM1, nil)
	assertAutoAccepted(t, sf1)
	_, sf2 := e.small(t, tenant, repeatM, nil)
	assertEscalatedOpen(t, sf2)
}

// (3) A single small shortfall is auto-accepted as today.
func TestRepeat_SingleShortfall_AutoAccepted(t *testing.T) {
	e, tenant := newRepeatEnv(), uuid.New()
	_, sf := e.small(t, tenant, repeatM, nil)
	assertAutoAccepted(t, sf)
}

// (4) A shortfall three periods back (M-3) is outside the window (M-2..M).
func TestRepeat_ThreePeriodsBack_NotCounted(t *testing.T) {
	e, tenant := newRepeatEnv(), uuid.New()
	_, sf1 := e.small(t, tenant, repeatM3, nil)
	assertAutoAccepted(t, sf1)
	_, sf2 := e.small(t, tenant, repeatM, nil)
	assertAutoAccepted(t, sf2)
}

// (5) Another tenant's shortfalls never count.
func TestRepeat_OtherTenant_NotCounted(t *testing.T) {
	e, a, b := newRepeatEnv(), uuid.New(), uuid.New()
	_, sfB1 := e.small(t, b, repeatM, nil)
	assertAutoAccepted(t, sfB1)
	_, sfB2 := e.small(t, b, repeatM, nil)
	assertEscalatedOpen(t, sfB2)
	_, sfA := e.small(t, a, repeatM, nil)
	assertAutoAccepted(t, sfA)
}

// (6) A replay (same request_id) records nothing and does not recount.
func TestRepeat_Replay_NoRecount(t *testing.T) {
	e, tenant := newRepeatEnv(), uuid.New()
	_, sf1 := e.small(t, tenant, repeatM, nil)
	assertAutoAccepted(t, sf1)
	rid := uuid.New()
	d2, sf2 := e.small(t, tenant, repeatM, &rid)
	assertEscalatedOpen(t, sf2)
	calls := e.sfs.countCalls
	rows, _ := e.sfs.ListByTenant(context.Background(), tenant, nil)

	d3, err := e.svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenant, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 100_000, PeriodStart: repeatM, RequestID: &rid,
	})
	require.NoError(t, err)
	assert.Equal(t, d2.ID, d3.ID, "the replay answers the recorded request")
	assert.Equal(t, calls, e.sfs.countCalls, "no recount on replay")
	after, _ := e.sfs.ListByTenant(context.Background(), tenant, nil)
	assert.Len(t, after, len(rows), "no new shortfall row")
	got, _ := e.sfs.GetByDrawdownID(context.Background(), d2.ID)
	assertEscalatedOpen(t, *got)
}

// (7) High value still escalates a first shortfall on its own.
func TestRepeat_HighValue_StillWins(t *testing.T) {
	e, tenant := newRepeatEnv(), uuid.New()
	e.pack(t, tenant, 99_750_000)
	_, sf := e.draw(t, tenant, 100_000_000, repeatM, nil) // shortfall 250,000 = 0.25 %
	assert.Equal(t, int64(250_000), sf.Shortfall)
	assertEscalatedOpen(t, sf)
}

// (8) Only the drawdown's period and the earlier ones count: a shortfall
// in a later period (M+1) does not count for a late record of period M.
func TestRepeat_LaterPeriod_NotCounted(t *testing.T) {
	e, tenant := newRepeatEnv(), uuid.New()
	_, sf1 := e.small(t, tenant, repeatMp1, nil)
	assertAutoAccepted(t, sf1)
	_, sf2 := e.small(t, tenant, repeatM, nil)
	assertAutoAccepted(t, sf2)
}

// A failed repeat count fails the drawdown with the count's own error as
// the cause (in Postgres the failed statement aborts the transaction, so
// ignoring it would surface as 25P02); no shortfall row is written.
func TestRepeat_CountError_ReturnedAsCause(t *testing.T) {
	e, tenant := newRepeatEnv(), uuid.New()
	boom := errors.New("count failed")
	e.sfs.countFn = func(_ uuid.UUID, _, _ time.Time) (int, error) { return 0, boom }
	e.pack(t, tenant, 99_500)
	_, err := e.svc.RecordDrawdown(context.Background(), port.RecordDrawdownRequest{
		TenantID: tenant, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 100_000, PeriodStart: repeatM,
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, boom)
	assert.Contains(t, err.Error(), "count recent shortfalls")
	rows, _ := e.sfs.ListByTenant(context.Background(), tenant, nil)
	assert.Empty(t, rows, "no shortfall row")
}
