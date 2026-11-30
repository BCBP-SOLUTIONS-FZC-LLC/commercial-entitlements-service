//go:build helm

package helm_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// Option A (ENT-RISK-4): the catalog-refresh reconciler job is scheduled
// hourly with no Temporal dependency.
func TestHelmCronJob_CatalogRefreshReconcilerJob(t *testing.T) {
	cj := findResource(renderChart(t), "CronJob", "catalog-refresh")
	if len(cj) != 1 {
		t.Fatalf("want 1 catalog-refresh CronJob, got %d", len(cj))
	}
	s := fmt.Sprint(cj[0])
	for _, want := range []string{"schedule:15 * * * *", "command:[/reconciler]", "args:[--job=catalog-refresh]",
		"concurrencyPolicy:Forbid", "SYSTEM_DATABASE_URL"} {
		if !strings.Contains(s, want) {
			t.Errorf("catalog-refresh CronJob missing %q", want)
		}
	}
}

// Every recompute reads I-17 from Org & Membership: the server and the
// reconciler must both get IAM_ORG_BASE_URL and IAM_CATALOG_BASE_URL.
func TestHelm_IAMBaseURLsSet(t *testing.T) {
	docs := renderChart(t)
	for _, d := range append(findResource(docs, "Deployment", ""), findResource(docs, "CronJob", "catalog-refresh")...) {
		s := fmt.Sprint(d)
		for _, want := range []string{"IAM_ORG_BASE_URL value:http://iam-org-membership.iam.svc.cluster.local:8080",
			"IAM_CATALOG_BASE_URL value:http://iam-catalog-admin.iam.svc.cluster.local:8081"} {
			if !strings.Contains(s, want) {
				t.Errorf("missing %q", want)
			}
		}
	}
}

// The Kubernetes deadline must exceed RECONCILER_TIMEOUT (15m) so a job can
// log and push metrics after its context deadline.
func TestHelmCronJobs_DeadlineExceedsReconcilerTimeout(t *testing.T) {
	for _, cj := range findResource(renderChart(t), "CronJob", "") {
		if !strings.Contains(fmt.Sprint(cj), "activeDeadlineSeconds:1200") {
			meta, _ := cj["metadata"].(map[string]any)
			t.Errorf("%v: activeDeadlineSeconds is not 1200", meta["name"])
		}
	}
}

// Callee NetworkPolicies (Catalog, Org & Membership) admit the reconciler by
// pod label; the Job pods must carry app.kubernetes.io/name=
// commercial-entitlements-reconciler and must not match the Service selector.
func TestHelmCronJobs_PodLabelsForCalleeNetworkPolicies(t *testing.T) {
	docs := renderChart(t)
	selector, _ := findResource(docs, "Service", "")[0]["spec"].(map[string]any)["selector"].(map[string]any)
	for _, cj := range findResource(docs, "CronJob", "") {
		meta, _ := cj["metadata"].(map[string]any)
		tmpl := cj["spec"].(map[string]any)["jobTemplate"].(map[string]any)["spec"].(map[string]any)["template"].(map[string]any)
		md, _ := tmpl["metadata"].(map[string]any)
		labels, _ := md["labels"].(map[string]any)
		if labels["app.kubernetes.io/name"] != "commercial-entitlements-reconciler" || labels["app.kubernetes.io/component"] != "reconciler" {
			t.Errorf("%v: pod labels %v", meta["name"], labels)
		}
		matches := true
		for k, v := range selector {
			if labels[k] != v {
				matches = false
			}
		}
		if matches {
			t.Errorf("%v: Job pod labels match the Service selector %v", meta["name"], selector)
		}
	}
}

// Every reconciler CronJob pushes its metrics to the platform Pushgateway, in
// every environment; without it the ENT-D8 deferral alert cannot fire.
func TestHelmCronJobs_PushgatewayURLSet(t *testing.T) {
	const want = "PROMETHEUS_PUSHGATEWAY_URL value:http://pushgateway.observability.svc.cluster.local:9091"
	for _, env := range []string{"values-dev.yaml", "values-staging.yaml", "values-prod.yaml"} {
		docs := renderChart(t, append(append([]string{}, sharedSets...), "-f", filepath.Join(chartDir(), env))...)
		cjs := findResource(docs, "CronJob", "")
		if len(cjs) == 0 {
			t.Fatalf("%s: no CronJobs rendered", env)
		}
		for _, cj := range cjs {
			if !strings.Contains(fmt.Sprint(cj), want) {
				t.Errorf("%s: CronJob %v does not set %s", env, cj["metadata"].(map[string]any)["name"], want)
			}
		}
	}
}
