//go:build helm

package helm_test

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const umPrincipal = "cluster.local/ns/commercial/sa/commercial-usage-metering"

// TestHelmAuthzPolicy_ENTI3DeniedExceptUsageMetering asserts that, where
// Istio is enforced, a DENY policy refuses POST */entitlements/drawdown (ENT-I3)
// from every principal except Usage & Metering's (UM-OQ-3), and that the
// server receives the same principal for its app-side check.
func TestHelmAuthzPolicy_ENTI3DeniedExceptUsageMetering(t *testing.T) {
	for _, env := range []string{"values-staging.yaml", "values-prod.yaml"} {
		docs := renderChart(t, append(append([]string{}, sharedSets...), "-f", filepath.Join(chartDir(), env))...)

		policies := findResource(docs, "AuthorizationPolicy", "ent-i3-caller")
		if len(policies) != 1 {
			t.Fatalf("%s: want 1 ent-i3-caller AuthorizationPolicy, got %d", env, len(policies))
		}
		spec, _ := policies[0]["spec"].(map[string]any)
		if spec["action"] != "DENY" {
			t.Fatalf("%s: action must be DENY, got %v", env, spec["action"])
		}
		rules, _ := spec["rules"].([]any)
		if len(rules) != 1 {
			t.Fatalf("%s: want 1 rule, got %d", env, len(rules))
		}
		rule := rules[0].(map[string]any)
		src := rule["from"].([]any)[0].(map[string]any)["source"].(map[string]any)
		if got := fmt.Sprint(src["notPrincipals"]); got != "["+umPrincipal+"]" {
			t.Fatalf("%s: notPrincipals = %s, want [%s]", env, got, umPrincipal)
		}
		op := rule["to"].([]any)[0].(map[string]any)["operation"].(map[string]any)
		if !reflect.DeepEqual(op["methods"], []any{"POST"}) || !reflect.DeepEqual(op["paths"], []any{"*/entitlements/drawdown"}) {
			t.Fatalf("%s: operation = %v, want POST */entitlements/drawdown", env, op)
		}

		rendered := fmt.Sprint(findResource(docs, "Deployment", ""))
		if !strings.Contains(rendered, "USAGE_METERING_CALLER_PRINCIPAL") || !strings.Contains(rendered, umPrincipal) {
			t.Fatalf("%s: Deployment does not set USAGE_METERING_CALLER_PRINCIPAL=%s", env, umPrincipal)
		}
	}
}

// TestHelm_ENTI3CheckOffWithoutIstio asserts dev (no mesh, so no verified
// principal) renders neither the DENY policy nor the principal env var, which
// would otherwise refuse every drawdown.
func TestHelm_ENTI3CheckOffWithoutIstio(t *testing.T) {
	docs := renderChart(t, append(append([]string{}, sharedSets...), "-f", filepath.Join(chartDir(), "values-dev.yaml"))...)
	if n := len(findResource(docs, "AuthorizationPolicy", "ent-i3-caller")); n != 0 {
		t.Fatalf("dev renders %d ent-i3-caller policies, want 0", n)
	}
	if strings.Contains(fmt.Sprint(findResource(docs, "Deployment", "")), "USAGE_METERING_CALLER_PRINCIPAL") {
		t.Fatal("dev Deployment sets USAGE_METERING_CALLER_PRINCIPAL")
	}
}
