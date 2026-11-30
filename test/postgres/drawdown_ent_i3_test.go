//go:build integration

// ENT-I3 (RecordDrawdown) against real Postgres. Usage & Metering sends
// several drawdowns per tenant and period (UM-OQ-2: mid-month settlement,
// close, late re-close), each with its own request_id.
package postgres_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pgadapter "github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/adapter/outbound/postgres"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

func drawdownReq(tenantID uuid.UUID, tokens int64) port.RecordDrawdownRequest {
	id := uuid.New()
	return port.RecordDrawdownRequest{
		TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly, TokensConsumed: tokens,
		PeriodStart: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), RequestID: &id,
	}
}

func TestENTI3_DrawdownFromPack(t *testing.T) {
	t.Parallel()
	e, tenantID := newRefundEnv(t)
	ctx := withTenant(context.Background(), tenantID)
	packID, _ := e.grantPack(t, ctx, tenantID, 50_000)

	d, err := e.svc.RecordDrawdown(ctx, drawdownReq(tenantID, 20_000))
	require.NoError(t, err)
	assert.Equal(t, int64(20_000), d.TokensConsumed)
	assert.Equal(t, int64(30_000), e.remaining(t, ctx, packID))
}

// UM-OQ-2: a second drawdown in the same period with a new request_id is
// recorded; a replayed request_id is not drawn twice (ENT-INV-3).
func TestENTI3_SeveralDrawdownsPerPeriod(t *testing.T) {
	t.Parallel()
	e, tenantID := newRefundEnv(t)
	ctx := withTenant(context.Background(), tenantID)
	packID, _ := e.grantPack(t, ctx, tenantID, 50_000)

	first := drawdownReq(tenantID, 10_000)
	_, err := e.svc.RecordDrawdown(ctx, first)
	require.NoError(t, err)
	_, err = e.svc.RecordDrawdown(ctx, drawdownReq(tenantID, 5_000))
	require.NoError(t, err)
	_, err = e.svc.RecordDrawdown(ctx, first) // replay
	require.NoError(t, err)
	assert.Equal(t, int64(35_000), e.remaining(t, ctx, packID))
}

// No balance at all: the whole amount is a shortfall. The request row is
// recorded with no ledger rows, and the shortfall references the request.
func TestENTI3_ShortfallWithoutPacks(t *testing.T) {
	t.Parallel()
	e, tenantID := newRefundEnv(t)
	ctx := withTenant(context.Background(), tenantID)

	d, err := e.svc.RecordDrawdown(ctx, drawdownReq(tenantID, 7_000))
	require.NoError(t, err)
	assert.Zero(t, d.TokensConsumed)
	assert.Equal(t, int64(7_000), d.ShortfallTokens)
	assert.Zero(t, e.count(t, `SELECT count(*) FROM quota_addon_drawdowns WHERE drawdown_request_id = $1`, d.ID))
	assert.Equal(t, 1, e.count(t, `SELECT count(*) FROM quota_addon_drawdown_requests
		WHERE id = $1 AND tokens_requested = 7000 AND tokens_covered = 0 AND shortfall_tokens = 7000`, d.ID))
	assert.Equal(t, 1, e.count(t, `SELECT count(*) FROM quota_addon_shortfalls WHERE drawdown_id = $1 AND shortfall = 7000`, d.ID))
}

// A request larger than one pack draws the soonest-expiring pack first and
// writes one ledger row per pack; the replay returns the same request.
func TestENTI3_SpansPacksOneLedgerRowEach(t *testing.T) {
	t.Parallel()
	e, tenantID := newRefundEnv(t)
	ctx := withTenant(context.Background(), tenantID)
	soon := time.Now().UTC().Add(24 * time.Hour)
	later := soon.Add(30 * 24 * time.Hour)
	first, second := e.packExpiring(t, ctx, tenantID, 30_000, soon), e.packExpiring(t, ctx, tenantID, 50_000, later)

	req := drawdownReq(tenantID, 45_000)
	d, err := e.svc.RecordDrawdown(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, int64(45_000), d.TokensConsumed)
	assert.Zero(t, d.ShortfallTokens)
	assert.Equal(t, int64(0), e.remaining(t, ctx, first))
	assert.Equal(t, int64(35_000), e.remaining(t, ctx, second))
	assert.Equal(t, 1, e.count(t, `SELECT count(*) FROM quota_addon_drawdowns
		WHERE drawdown_request_id = $1 AND addon_id = $2 AND tokens_consumed = 30000`, d.ID, first))
	assert.Equal(t, 1, e.count(t, `SELECT count(*) FROM quota_addon_drawdowns
		WHERE drawdown_request_id = $1 AND addon_id = $2 AND tokens_consumed = 15000`, d.ID, second))

	again, err := e.svc.RecordDrawdown(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, d.ID, again.ID, "replay returns the recorded request (ENT-INV-3)")
	assert.Equal(t, []domain.PackDraw{{AddonID: first, Drawn: 30_000}, {AddonID: second, Drawn: 15_000}}, again.Packs, "FIFO order (seq)")
	assert.Equal(t, int64(35_000), e.remaining(t, ctx, second), "not drawn twice")
}

// The request_id is unique per tenant at the request level.
func TestENTI3_RequestIDUniquePerTenant(t *testing.T) {
	t.Parallel()
	e, tenantID := newRefundEnv(t)
	reqID := uuid.New()
	err := e.seed.Exec(context.Background(), `
		INSERT INTO quota_addon_drawdown_requests (tenant_id, limit_key, period_start, request_id, tokens_requested, tokens_covered, shortfall_tokens)
		VALUES ($1, 'llm_token_quota_monthly', now(), $2, 10, 0, 10)`, tenantID, reqID)
	require.NoError(t, err)
	err = e.seed.Exec(context.Background(), `
		INSERT INTO quota_addon_drawdown_requests (tenant_id, limit_key, period_start, request_id, tokens_requested, tokens_covered, shortfall_tokens)
		VALUES ($1, 'llm_token_quota_monthly', now(), $2, 10, 0, 10)`, tenantID, reqID)
	assert.Error(t, err)
}

func (e *refundEnv) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, e.seed.RunQueryRow(context.Background(), func(r pgcommon.Row) error { return r.Scan(&n) }, sql, args...))
	return n
}

func (e *refundEnv) packExpiring(t *testing.T, ctx context.Context, tenantID uuid.UUID, tokens int64, expires time.Time) uuid.UUID {
	t.Helper()
	a := sampleAddon(tenantID, domain.LimitKeyLLMTokenQuotaMonthly)
	a.TotalTokens, a.RemainingTokens, a.ExpiresAt = tokens, tokens, &expires
	require.NoError(t, e.addons.Insert(ctx, a))
	return a.ID
}

// Two concurrent calls with the same request_id (a client retry while the
// first is in flight): both pass the read check; the second's insert hits the
// unique index, rolls back and returns the recorded request instead of a 500.
// One request row, one shortfall.
func TestENTI3_ConcurrentReplayReturnsRecorded(t *testing.T) {
	t.Parallel()
	e, tenantID := newRefundEnv(t)
	ctx := withTenant(context.Background(), tenantID)
	req := drawdownReq(tenantID, 9_000) // no packs: shortfall only

	var wg sync.WaitGroup
	results := make([]*domain.QuotaAddonDrawdown, 4)
	errs := make([]error, 4)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = e.svc.RecordDrawdown(ctx, req)
		}()
	}
	wg.Wait()
	for i := range results {
		require.NoError(t, errs[i])
		assert.Equal(t, results[0].ID, results[i].ID)
	}
	assert.Equal(t, 1, e.count(t, `SELECT count(*) FROM quota_addon_drawdown_requests WHERE tenant_id = $1`, tenantID))
	assert.Equal(t, 1, e.count(t, `SELECT count(*) FROM quota_addon_shortfalls WHERE tenant_id = $1`, tenantID))
}

// Zero-token pack entries are not written to the ledger (CHECK > 0).
func TestENTI3_ZeroPackEntrySkipped(t *testing.T) {
	t.Parallel()
	e, tenantID := newRefundEnv(t)
	ctx := withTenant(context.Background(), tenantID)
	packID, _ := e.grantPack(t, ctx, tenantID, 50_000)
	repo := pgadapter.NewDrawdownRepository(e.appPool)
	d := &domain.QuotaAddonDrawdown{
		ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 100, PeriodStart: time.Now().UTC(), RecordedAt: time.Now().UTC(),
		Packs: []domain.PackDraw{{AddonID: packID, Drawn: 0}, {AddonID: packID, Drawn: 100}},
	}
	require.NoError(t, repo.Insert(ctx, d))
	assert.Equal(t, 1, e.count(t, `SELECT count(*) FROM quota_addon_drawdowns WHERE drawdown_request_id = $1`, d.ID))
}

// 000010's down migration runs after a request has drawn from several packs:
// the ledger rows share one request_id, so it must clear the duplicates before
// recreating the old unique index.
func TestENTI3_DownMigrationWithMultiPackRequest(t *testing.T) {
	t.Parallel()
	e, tenantID := newRefundEnv(t)
	ctx := withTenant(context.Background(), tenantID)
	soon := time.Now().UTC().Add(time.Hour)
	e.packExpiring(t, ctx, tenantID, 10_000, soon)
	e.packExpiring(t, ctx, tenantID, 10_000, soon.Add(time.Hour))
	_, err := e.svc.RecordDrawdown(ctx, drawdownReq(tenantID, 15_000))
	require.NoError(t, err)

	down, err := os.ReadFile(filepath.Join("..", "..", "internal", "adapter", "outbound", "postgres",
		"migrations", "000010_quota_addon_drawdown_requests.down.sql"))
	require.NoError(t, err)
	require.NoError(t, e.seed.Exec(context.Background(), string(down)))

	assert.Equal(t, 2, e.count(t, `SELECT count(*) FROM quota_addon_drawdowns WHERE tenant_id = $1`, tenantID), "ledger rows kept")
	assert.Equal(t, 1, e.count(t, `SELECT count(*) FROM quota_addon_drawdowns WHERE tenant_id = $1 AND request_id IS NOT NULL`, tenantID))
	assert.Zero(t, e.count(t, `SELECT count(*) FROM pg_tables WHERE tablename = 'quota_addon_drawdown_requests'`))
}

// Insert is all-or-nothing: an invalid request row, or a ledger row for a pack
// that does not exist, fails and leaves no request behind.
func TestENTI3_InsertFailuresRollBack(t *testing.T) {
	t.Parallel()
	e, tenantID := newRefundEnv(t)
	ctx := withTenant(context.Background(), tenantID)
	repo := pgadapter.NewDrawdownRepository(e.appPool)
	now := time.Now().UTC()

	badSplit := &domain.QuotaAddonDrawdown{ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensRequested: 10, TokensConsumed: 50, PeriodStart: now, RecordedAt: now}
	require.Error(t, repo.Insert(ctx, badSplit), "covered + shortfall must equal requested")

	unknownPack := &domain.QuotaAddonDrawdown{ID: uuid.New(), TenantID: tenantID, LimitKey: domain.LimitKeyLLMTokenQuotaMonthly,
		TokensConsumed: 10, PeriodStart: now, RecordedAt: now,
		Packs: []domain.PackDraw{{AddonID: uuid.New(), Drawn: 10}}}
	require.Error(t, repo.Insert(ctx, unknownPack), "ledger FK to quota_addons")

	assert.Zero(t, e.count(t, `SELECT count(*) FROM quota_addon_drawdown_requests WHERE tenant_id = $1`, tenantID))
}
