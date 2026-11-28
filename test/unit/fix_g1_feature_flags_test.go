package unit_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/commercial-entitlements/internal/core/port"
)

// D-039: Core's I-17 sends feature_flags as the per-tenant override delta, a
// JSON object (iam-org-membership internal_handler.go:741, domain/tenant.go:86,
// column jsonb NOT NULL DEFAULT '{}'). Effective flags follow Core's own rule
// (authz_service.go:137-166): plan values first, tenant keys override per key,
// then the sorted names whose value is true (bool) or any other non-nil value.
//
// samplePlan's feature_set is {"feature_a": true, "feature_b": false}.

// i17Body is an I-17 plan-context response in Core's wire shape; flagsField is
// the raw `"feature_flags": …,` member (empty string = field absent).
func i17Body(tenantID uuid.UUID, flagsField string, recordVersion int) string {
	return fmt.Sprintf(`{"tenant_id":%q,"plan":"pro","status":"active","licensed_seats":10,%s"residency_mode":"standard","record_version":%d}`,
		tenantID, flagsField, recordVersion)
}

func g1Service(sub *port.TenantSubscription) (*fakeSnapshotRepo, func() (*domain.EffectiveSet, error)) {
	snaps := newSnapshotRepo()
	current := sub
	iam := &fakeIAMClient{fetchSubFn: func(_ context.Context, _ uuid.UUID) (*port.TenantSubscription, error) {
		cp := *current
		return &cp, nil
	}}
	svc := newEffectSvc(snaps, newOverrideRepo(), newAddonRepo(), newTrialRepo(), &fakeCatalogSvc{}, iam, nil, newTxRunner()).
		WithLogger(port.NopLogger{})
	return snaps, func() (*domain.EffectiveSet, error) {
		return svc.Recompute(context.Background(), sub.TenantID, domain.CauseManualRecompute)
	}
}

func decodeI17(t *testing.T, body string) *port.TenantSubscription {
	t.Helper()
	var sub port.TenantSubscription
	require.NoError(t, json.Unmarshal([]byte(body), &sub), "Core's I-17 body must decode: %s", body)
	return &sub
}

func TestG1_EffectiveFlags_FollowCoreMergeRule(t *testing.T) {
	cases := []struct {
		name  string
		flags string
		want  []string
	}{
		{"tenant false removes a plan-enabled flag", `"feature_flags":{"feature_a":false},`, []string{}},
		{"tenant true adds a flag", `"feature_flags":{"sso_enabled":true},`, []string{"feature_a", "sso_enabled"}},
		{"tenant true overrides a plan false", `"feature_flags":{"feature_b":true},`, []string{"feature_a", "feature_b"}},
		{"string value counts as set", `"feature_flags":{"custom_branding":"logo"},`, []string{"custom_branding", "feature_a"}},
		{"Core LLD O-4 sample (:1565)", `"feature_flags":{"sso_enabled":true,"custom_branding":"logo"},`, []string{"custom_branding", "feature_a", "sso_enabled"}},
		{"mixed true, false and string", `"feature_flags":{"sso_enabled":true,"feature_a":false,"custom_branding":"logo"},`, []string{"custom_branding", "sso_enabled"}},
		{"null value is not set", `"feature_flags":{"sso_enabled":null},`, []string{"feature_a"}},
		{"tenant true on a plan-enabled flag: no duplicate", `"feature_flags":{"feature_a":true},`, []string{"feature_a"}},
		{"empty object changes nothing", `"feature_flags":{},`, []string{"feature_a"}},
		{"null changes nothing", `"feature_flags":null,`, []string{"feature_a"}},
		{"missing changes nothing", ``, []string{"feature_a"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sub := decodeI17(t, i17Body(uuid.New(), tc.flags, 5))
			_, recompute := g1Service(sub)
			es, err := recompute()
			require.NoError(t, err)
			assert.Equal(t, tc.want, append([]string{}, es.FeatureFlags...), "sorted, de-duplicated effective flags")
		})
	}
}

// ENT-INV-6 still holds: the same delta (in any key order) is a no-op; a
// changed delta writes a new version.
func TestG1_UnchangedCheck_WithObjectFlags(t *testing.T) {
	tenant := uuid.New()
	sub := decodeI17(t, i17Body(tenant, `"feature_flags":{"sso_enabled":true,"custom_branding":"logo"},`, 5))
	_, recompute := g1Service(sub)
	first, err := recompute()
	require.NoError(t, err)

	*sub = *decodeI17(t, i17Body(tenant, `"feature_flags":{"custom_branding":"logo","sso_enabled":true},`, 5))
	second, err := recompute()
	require.NoError(t, err)
	assert.Equal(t, first.Version, second.Version, "same delta must be a no-op (ENT-INV-6)")

	*sub = *decodeI17(t, i17Body(tenant, `"feature_flags":{"sso_enabled":false,"custom_branding":"logo"},`, 6))
	third, err := recompute()
	require.NoError(t, err)
	assert.Equal(t, first.Version+1, third.Version, "a changed delta must write a new version")
	assert.Equal(t, []string{"custom_branding", "feature_a"}, third.FeatureFlags)
}
