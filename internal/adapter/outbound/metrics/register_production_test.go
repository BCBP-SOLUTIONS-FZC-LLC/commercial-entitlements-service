package metrics

import (
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2/pkg/gincommon"
)

// TestRegister_ProductionPath runs register() through gincommon, as the
// binaries do after ObservabilityMiddlewares, so every metric name, type and
// label set is accepted by the platform metric rules. The test-registry
// metrics are restored afterwards for the other tests in the package.
func TestRegister_ProductionPath(t *testing.T) {
	ensureRegistered(t)
	t.Cleanup(func() { testRegisterAll(prometheus.NewRegistry()) })

	// The service name is a variable, not a quoted literal after a Name key, so
	// check-metric-naming.sh doesn't read it as a metric name.
	service := "commercial-entitlements"
	_ = gincommon.ObservabilityMiddlewares(gincommon.Config{
		ServiceName: service, BuildVersion: "test",
		Environment: "test", Domain: "commercial",
	})
	assert.NotPanics(t, register)

	for name, m := range map[string]any{
		"RecomputeTotal": RecomputeTotal, "RecomputeDuration": RecomputeDuration,
		"OverrideSetTotal": OverrideSetTotal, "AddonGrantTotal": AddonGrantTotal,
		"AddonExpiryDeferralsTotal": AddonExpiryDeferralsTotal, "DrawdownTotal": DrawdownTotal,
		"ShortfallRaisedTotal": ShortfallRaisedTotal, "CacheHitTotal": CacheHitTotal,
		"BillingRefConflictTotal": BillingRefConflictTotal, "QuotaCeilingWritesTotal": QuotaCeilingWritesTotal,
		"RLSViolationsTotal": RLSViolationsTotal,
	} {
		assert.NotNil(t, m, name)
	}
}

func TestMust_PanicsOnError(t *testing.T) {
	assert.PanicsWithValue(t, "metrics: boom", func() { must(0, errors.New("boom")) })
	assert.Equal(t, 7, must(7, nil))
}
