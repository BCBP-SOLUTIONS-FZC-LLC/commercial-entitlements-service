//go:build helm

package helm_test

import (
	"fmt"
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
