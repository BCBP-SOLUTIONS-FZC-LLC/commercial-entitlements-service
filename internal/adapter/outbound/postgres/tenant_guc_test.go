package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// recordingTx records the statements executed on it.
type recordingTx struct {
	stubTx
	execs   []string
	args    [][]any
	execErr error
}

func (r *recordingTx) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	r.execs = append(r.execs, sql)
	r.args = append(r.args, args)
	return pgconn.CommandTag{}, r.execErr
}

func TestTenantGUCProvider(t *testing.T) {
	_, ok := TenantGUCProvider(context.Background())
	assert.False(t, ok, "no tenant recorded: no binding")

	_, ok = TenantGUCProvider(port.WithTenantID(context.Background(), uuid.Nil))
	assert.False(t, ok, "uuid.Nil is ignored")

	id := uuid.New()
	g, ok := TenantGUCProvider(port.WithTenantID(context.Background(), id))
	require.True(t, ok)
	assert.Equal(t, id.String(), g.TenantID)
	assert.Empty(t, g.UserID)
	assert.NoError(t, g.Validate(), "a tenant-only set is valid")
}

// inboxCtx is a context holding tx as the platform-events inbox hands it to a
// consumer: opened with no tenant, with its binding record.
func inboxCtx(tx *recordingTx) context.Context {
	return withTxBinding(port.WithTx(context.Background(), tx))
}

// A transaction joined after it opened (the inbox) is bound transaction-
// locally, once per tenant (EC-1, RLS-6).
func TestRunInTx_JoinMode_BindsTenantOnce(t *testing.T) {
	id := uuid.New()
	tx := &recordingTx{}
	ctx := port.WithTenantID(inboxCtx(tx), id)
	runner := NewTxRunner(nil, nil)

	err := runner.RunInTx(ctx, func(txCtx context.Context) error {
		// A nested join and a repository call do not bind again.
		require.NoError(t, withPool(txCtx, nil, func(pgcommon.Tx) error { return nil }))
		return runner.RunInTx(txCtx, func(context.Context) error { return nil })
	})
	require.NoError(t, err)
	require.Equal(t, []string{setLocalTenantSQL}, tx.execs)
	assert.Equal(t, []any{id.String()}, tx.args[0])
	assert.Contains(t, setLocalTenantSQL, "true)", "transaction-local, never session-scoped")
}

// A transaction bound to one tenant refuses a second: the first tenant's code
// would otherwise run its next queries under the second tenant's RLS.
func TestBindTenant_RefusesSecondTenant(t *testing.T) {
	tx := &recordingTx{}
	base := inboxCtx(tx)
	require.NoError(t, bindTenant(port.WithTenantID(base, uuid.New()), tx))

	err := NewTxRunner(nil, nil).RunInTx(port.WithTenantID(base, uuid.New()), func(context.Context) error {
		t.Fatal("fn must not run")
		return nil
	})
	assert.ErrorIs(t, err, errTenantRebind)
	err = withPool(port.WithTenantID(base, uuid.New()), nil, func(pgcommon.Tx) error { return nil })
	assert.ErrorIs(t, err, errTenantRebind)
	assert.Len(t, tx.execs, 1)
}

// A transaction opened for a tenant (the pool's GUCProvider bound it) needs no
// set_config for that tenant and refuses another.
func TestWithTxBinding_RecordsOpeningTenant(t *testing.T) {
	id := uuid.New()
	tx := &recordingTx{}
	ctx := withTxBinding(port.WithTx(port.WithTenantID(context.Background(), id), tx))
	require.NoError(t, bindTenant(ctx, tx))
	assert.Empty(t, tx.execs)
	assert.ErrorIs(t, bindTenant(port.WithTenantID(ctx, uuid.New()), tx), errTenantRebind)
}

func TestRunInTx_JoinMode_NoTenant_NoBinding(t *testing.T) {
	tx := &recordingTx{}
	err := NewTxRunner(nil, nil).RunInTx(inboxCtx(tx), func(context.Context) error { return nil })
	require.NoError(t, err)
	assert.Empty(t, tx.execs)
}

func TestRunInTx_JoinMode_BindError_FnNotCalled(t *testing.T) {
	tx := &recordingTx{execErr: errors.New("boom")}
	ctx := port.WithTenantID(inboxCtx(tx), uuid.New())
	called := false
	err := NewTxRunner(nil, nil).RunInTx(ctx, func(context.Context) error { called = true; return nil })
	require.Error(t, err)
	assert.False(t, called)
}

// A tx this adapter did not open (no binding record) is bound on every call.
func TestWithPool_JoinMode_NoRecord_BindsEachCall(t *testing.T) {
	id := uuid.New()
	tx := &recordingTx{}
	ctx := port.WithTenantID(port.WithTx(context.Background(), tx), id)
	require.NoError(t, withPool(ctx, nil, func(pgcommon.Tx) error { return nil }))
	require.NoError(t, withPool(ctx, nil, func(pgcommon.Tx) error { return nil }))
	assert.Len(t, tx.execs, 2)

	tx3 := &recordingTx{execErr: errors.New("boom")}
	err := withPool(port.WithTenantID(port.WithTx(context.Background(), tx3), id), nil, func(pgcommon.Tx) error { return nil })
	assert.Error(t, err)
}
