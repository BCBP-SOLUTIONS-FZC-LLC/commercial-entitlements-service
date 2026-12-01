package unit_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

// asyncDrawdownFixture is an AddonService whose post-drawdown recompute
// blocks on IAM until released, and reports the context it ran with.
type asyncDrawdownFixture struct {
	svc      *service.AddonService
	tenantID uuid.UUID
	entered  chan context.Context
	release  chan struct{}
}

func newAsyncDrawdownFixture(t *testing.T, async bool) *asyncDrawdownFixture {
	t.Helper()
	f := &asyncDrawdownFixture{tenantID: uuid.New(), entered: make(chan context.Context, 1), release: make(chan struct{})}
	addons, tx := newAddonRepo(), newTxRunner()
	iam := &fakeIAMClient{fetchSubFn: func(ctx context.Context, id uuid.UUID) (*port.TenantSubscription, error) {
		f.entered <- ctx
		<-f.release
		return sampleSub(id, "starter", "active"), nil
	}}
	effectSvc := service.NewEffectiveSetService(newSnapshotRepo(), newOverrideRepo(), addons, newTrialRepo(), &fakeCatalogSvc{}, iam, nil, tx).
		WithLogger(port.NopLogger{})
	f.svc = service.NewAddonService(addons, newDrawdownRepo(), newShortfallRepo(), effectSvc, tx).
		WithLogger(port.NopLogger{}).WithAsyncDrawdownRecompute(async)
	now := time.Now().UTC()
	require.NoError(t, addons.Insert(context.Background(), &domain.QuotaAddon{
		ID: uuid.New(), TenantID: f.tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TotalTokens: 10_000, RemainingTokens: 10_000, Status: domain.AddonStatusActive,
		RecordVersion: 1, CreatedAt: now, UpdatedAt: now,
	}))
	return f
}

func (f *asyncDrawdownFixture) req() port.RecordDrawdownRequest {
	return port.RecordDrawdownRequest{
		TenantID: f.tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 1_000, PeriodStart: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	}
}

// UM U-3: with the async recompute on, ENT-I3 answers once the drawdown has
// committed, while the recompute is still waiting on IAM. The recompute
// outlives the caller's cancelled context and keeps the tenant binding.
func TestRecordDrawdown_AsyncRecompute_AnswersBeforeIAM(t *testing.T) {
	f := newAsyncDrawdownFixture(t, true)
	ctx, cancel := context.WithCancel(context.Background())

	d, err := f.svc.RecordDrawdown(ctx, f.req())
	require.NoError(t, err)
	assert.Equal(t, int64(1_000), d.TokensConsumed)
	cancel() // the HTTP request ends

	var rctx context.Context
	select {
	case rctx = <-f.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("background recompute never reached IAM")
	}
	assert.NoError(t, rctx.Err(), "detached from the request")
	_, hasDeadline := rctx.Deadline()
	assert.True(t, hasDeadline, "bounded")
	id, ok := port.TenantIDFromContext(rctx)
	assert.True(t, ok)
	assert.Equal(t, f.tenantID, id, "tenant still bound (RLS-1)")
	close(f.release)
}

// Off (the default, and tests): the recompute runs before the answer.
func TestRecordDrawdown_SyncRecompute_RunsInline(t *testing.T) {
	f := newAsyncDrawdownFixture(t, false)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := f.svc.RecordDrawdown(context.Background(), f.req())
		assert.NoError(t, err)
	}()
	<-f.entered
	select {
	case <-done:
		t.Fatal("answered before the recompute finished")
	case <-time.After(50 * time.Millisecond):
	}
	close(f.release)
	<-done
}

// Inside a caller's transaction (an inbox) the recompute stays inline even
// when async is on: the transaction is not usable after the caller returns.
func TestRecordDrawdown_AsyncRecompute_InlineInsideTx(t *testing.T) {
	f := newAsyncDrawdownFixture(t, true)
	ctx := port.WithTx(context.Background(), markerTx{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = f.svc.RecordDrawdown(ctx, f.req())
	}()
	select {
	case <-f.entered:
	case <-done:
		t.Fatal("returned without recomputing")
	}
	select {
	case <-done:
		t.Fatal("answered before the inline recompute finished")
	case <-time.After(50 * time.Millisecond):
	}
	close(f.release)
	<-done
}
