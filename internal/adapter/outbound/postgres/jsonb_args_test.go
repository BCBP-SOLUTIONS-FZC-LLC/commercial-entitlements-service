package postgres

// D-040: jsonb parameters under PgBouncer mode. With PGBouncerMode pgcommon
// runs pgx in QueryExecModeSimpleProtocol (pgcommon pool.go), so pgx encodes
// each argument client-side by Go type (see encodeSimpleProtocol in
// refund_args_test.go). A []byte is encoded as bytea text (\x…), which a jsonb
// column rejects with 22P02 "invalid input syntax for type json" — the live QA
// failure of the snapshot upsert. A string is sent as the JSON text itself.

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
)

// The failure itself, offline: []byte does not encode as JSON text in the
// simple protocol, a string does.
func TestSimpleProtocol_JSONB_BytesRejected_StringAccepted(t *testing.T) {
	doc := `{"tender_limit":{"value":7}}`

	asBytes, err := encodeSimpleProtocol([]byte(doc))
	require.NoError(t, err)
	assert.False(t, json.Valid([]byte(asBytes)), "[]byte is sent as %q, which jsonb rejects (22P02)", asBytes)
	assert.True(t, strings.HasPrefix(asBytes, `\x`), "bytea hex text, got %q", asBytes)

	asString, err := encodeSimpleProtocol(doc)
	require.NoError(t, err)
	assert.Equal(t, doc, asString, "a string is sent as the JSON text itself")
}

// requireJSONArg asserts the argument is a string that the simple protocol
// sends as valid JSON equal to want.
func requireJSONArg(t *testing.T, arg any, want string, name string) {
	t.Helper()
	_, isString := arg.(string)
	require.True(t, isString, "%s must be passed as string, got %T", name, arg)
	text, err := encodeSimpleProtocol(arg)
	require.NoError(t, err, "%s cannot be encoded for the simple protocol", name)
	require.True(t, json.Valid([]byte(text)), "%s is sent as %q, not JSON", name, text)
	assert.JSONEq(t, want, text, name)
}

func TestSnapshotUpsertArgs_JSONBEncodableInSimpleProtocol(t *testing.T) {
	v := int64(7)
	profile := "trial_specific"
	snap := &domain.EntitlementSnapshot{
		TenantID: uuid.New(), Version: 2, SourceRecordVersion: 5, Plan: "starter",
		State: domain.EntitlementStateTrial, FeatureFlags: []string{"ai_drafting", "sso"},
		ModelTier: "basic", Limits: map[domain.LimitKey]domain.LimitValue{domain.LimitKeyTenderLimit: {Value: &v}},
		TrialProfile: &profile, Cause: domain.CauseOverrideChange, ComputedAt: time.Now().UTC(),
		CustomBranding: "basic",
	}
	args, err := snapshotUpsertArgs(snap)
	require.NoError(t, err)
	require.Len(t, args, 12)

	// custom_branding ($12, TEXT, migration 000014) is a plain string.
	branding, isString := args[11].(string)
	require.True(t, isString, "custom_branding ($12) must be passed as string, got %T", args[11])
	assert.Equal(t, "basic", branding)

	wantFlags, _ := json.Marshal(snap.FeatureFlags)
	wantLimits, _ := json.Marshal(snap.Limits)
	requireJSONArg(t, args[5], string(wantFlags), "feature_flags ($6)")
	requireJSONArg(t, args[7], string(wantLimits), "limits ($8)")

	for i, a := range args {
		_, err := encodeSimpleProtocol(a)
		require.NoError(t, err, "argument $%d (%T) cannot be encoded for the simple protocol", i+1, a)
	}
	assert.Contains(t, snapshotUpsertSQL, "$6::jsonb")
	assert.Contains(t, snapshotUpsertSQL, "$8::jsonb")
}

func TestSetPlanArgs_JSONBEncodableInSimpleProtocol(t *testing.T) {
	plan := &domain.Plan{Code: "pro", DisplayName: "Pro", RecordVersion: 3,
		FeatureSet: map[string]interface{}{"sso": true}}
	args, err := setPlanArgs(plan)
	require.NoError(t, err)
	require.Len(t, args, 4)

	want, _ := json.Marshal(plan)
	requireJSONArg(t, args[3], string(want), "definition ($4)")
	for i, a := range args {
		_, err := encodeSimpleProtocol(a)
		require.NoError(t, err, "argument $%d (%T) cannot be encoded for the simple protocol", i+1, a)
	}
	assert.Contains(t, setPlanSQL, "$4::jsonb")
}
