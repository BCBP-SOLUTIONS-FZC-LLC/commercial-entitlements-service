package http

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/service"
)

// LLD rev 1.62 (14): ENT-O5 POST total_tokens missing, 0 or negative
// reaches the REAL AddAddon validation and answers 400 TOKENS_REQUIRED on
// field total_tokens (LLD :1767, :3098); nothing is written. A binding tag
// on the field would answer before the service, without the field code.

// countingAddonRepo fails the test on any write; reads are never reached.
type countingAddonRepo struct {
	port.AddonRepository
	inserts int
}

func (r *countingAddonRepo) Insert(context.Context, *domain.QuotaAddon) error {
	r.inserts++
	return nil
}

type countingTx struct{ runs int }

func (t *countingTx) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	t.runs++
	return fn(ctx)
}

func TestAddAddon_TokensRequired_RealService_MissingZeroNegative_NothingWritten(t *testing.T) {
	repo := &countingAddonRepo{}
	tx := &countingTx{}
	svc := service.NewAddonService(repo, nil, nil, nil, tx).WithLogger(port.NopLogger{})
	h := NewAddonHandler(svc)
	for name, body := range map[string]map[string]any{
		"missing":  {"limit_key": "llm_token_quota_monthly", "reason": "qa"},
		"zero":     {"limit_key": "llm_token_quota_monthly", "total_tokens": 0, "reason": "qa"},
		"negative": {"limit_key": "llm_token_quota_monthly", "total_tokens": -5, "reason": "qa"},
	} {
		tenantID := uuid.New()
		c, w := newHandlerCtx(http.MethodPost, "/", tenantID, body)
		withOperatorRole(c, tenantID, uuid.New().String())
		h.Add(c)
		require.Equal(t, http.StatusBadRequest, w.Code, name+": "+w.Body.String())
		assert.Equal(t, "VALIDATION_FAILED", problemErrorCode(t, w), name)
		ve := firstValidationError(t, w.Body.Bytes())
		assert.Equal(t, "total_tokens", ve["field"], name)
		assert.Equal(t, FieldCodeTokensRequired, ve["code"], name)
		assert.Equal(t, "must be greater than 0", ve["message"], name)
	}
	// The total_tokens cap still runs after the > 0 check and answers INVALID_VALUE.
	tenantID := uuid.New()
	c, w := newHandlerCtx(http.MethodPost, "/", tenantID, map[string]any{
		"limit_key": "llm_token_quota_monthly", "total_tokens": domain.MaxOverrideValue + 1, "reason": "qa",
	})
	withOperatorRole(c, tenantID, uuid.New().String())
	h.Add(c)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	ve := firstValidationError(t, w.Body.Bytes())
	assert.Equal(t, "total_tokens", ve["field"])
	assert.Equal(t, FieldCodeInvalidValue, ve["code"])

	assert.Zero(t, repo.inserts, "nothing may be written")
	assert.Zero(t, tx.runs, "no transaction may start")
}
