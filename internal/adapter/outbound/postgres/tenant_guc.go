package postgres

import (
	"context"
	"errors"
	"fmt"
	"sync"

	pgdomain "github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/google/uuid"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// TenantGUCProvider is the application pool's pgcommon Config.GUCProvider. It
// binds the tenant recorded by port.WithTenantID as app.tenant_id on every
// transaction the pool opens (SET LOCAL behind PgBouncer, RLS-6), so the
// tenant_isolation policies admit that tenant's rows (RLS-1). A call with no
// tenant gets no binding and no tenant-scoped row: an empty result on a fresh
// connection, or an error (the policy's ::uuid cast of ”) on one that served a
// tenant earlier. Either way it fails closed.
func TenantGUCProvider(ctx context.Context) (pgdomain.GUCSet, bool) {
	if id, ok := port.TenantIDFromContext(ctx); ok {
		return pgdomain.GUCSet{TenantID: id.String()}, true
	}
	return pgdomain.GUCSet{}, false
}

// txBindingKey holds the *txBinding of the transaction in a context.
type txBindingKey struct{}

// txBinding records the tenant a transaction is bound to. It is created once
// per transaction (RunInTx, the inbox) and shared by every context derived
// from it, so a nested call sees what an outer or earlier one bound.
type txBinding struct {
	mu     sync.Mutex
	tenant uuid.UUID
}

// errTenantRebind refuses to bind a transaction to a second tenant: queries
// that follow in the first tenant's code would run under the second's RLS.
var errTenantRebind = errors.New("transaction is already bound to another tenant")

// withTxBinding starts the binding record of a new transaction. The tenant in
// ctx, if any, is the one the pool's GUCProvider bound when it opened.
func withTxBinding(ctx context.Context) context.Context {
	b := &txBinding{}
	if id, ok := port.TenantIDFromContext(ctx); ok {
		b.tenant = id
	}
	return context.WithValue(ctx, txBindingKey{}, b)
}

// setLocalTenantSQL binds app.tenant_id for the rest of the transaction only
// (is_local=true), never for the session (RLS-6).
const setLocalTenantSQL = "SELECT set_config('app.tenant_id', $1, true)"

// bindTenant binds the tenant in ctx to tx when tx was opened before the
// tenant was known: the platform-events inbox opens its transaction before a
// consumer decodes the event's tenant. It is a no-op when ctx has no tenant or
// tx is already bound to it, and fails closed when tx is bound to another
// tenant. A tx with no binding record (one this adapter did not open) is
// bound on every call.
func bindTenant(ctx context.Context, tx pgcommon.Tx) error {
	id, ok := port.TenantIDFromContext(ctx)
	if !ok {
		return nil
	}
	b, _ := ctx.Value(txBindingKey{}).(*txBinding)
	if b != nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		switch b.tenant {
		case id:
			return nil
		case uuid.Nil:
		default:
			return fmt.Errorf("bind tenant %s: %w", id, errTenantRebind)
		}
	}
	if _, err := tx.Exec(ctx, setLocalTenantSQL, id.String()); err != nil {
		return fmt.Errorf("bind tenant to transaction: %w", err)
	}
	if b != nil {
		b.tenant = id
	}
	return nil
}
