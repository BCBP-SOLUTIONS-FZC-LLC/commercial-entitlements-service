//go:build helm

package helm_test

// ENT-I1 read callers (readCallers): each enabled caller is admitted like
// Billing — its own pods on the API port, its principal to GET on the
// internal tenant prefix, and its principal in ENT_I1_READ_PRINCIPALS — and
// never by its namespace alone.

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// aiNamespace is the AI team's proposed namespace (pending Platform, PL-11).
const (
	aiNamespace = "llm-rag"
	aiPrincipal = "cluster.local/ns/" + aiNamespace + "/sa/llm-retrieval-generation"
)

// principalRules returns the methods and paths of the ALLOW rules for principal.
func principalRules(t *testing.T, docs []map[string]any, principal string) (methods, paths []string) {
	t.Helper()
	for _, p := range findResource(docs, "AuthorizationPolicy", "callers") {
		spec, _ := p["spec"].(map[string]any)
		rules, _ := spec["rules"].([]any)
		for _, r := range rules {
			rule := r.(map[string]any)
			froms, _ := rule["from"].([]any)
			if len(froms) == 0 {
				continue
			}
			src, _ := froms[0].(map[string]any)["source"].(map[string]any)
			ps, _ := src["principals"].([]any)
			if len(ps) == 0 || ps[0] != principal {
				continue
			}
			tos, _ := rule["to"].([]any)
			for _, to := range tos {
				op, _ := to.(map[string]any)["operation"].(map[string]any)
				for _, m := range op["methods"].([]any) {
					methods = append(methods, m.(string))
				}
				for _, pa := range op["paths"].([]any) {
					paths = append(paths, pa.(string))
				}
			}
		}
	}
	return methods, paths
}

func TestHelmReadCallers_AIAdmittedToENTI1ReadOnly(t *testing.T) {
	docs := renderChart(t, stagingSets...)
	methods, paths := principalRules(t, docs, aiPrincipal)
	if !reflect.DeepEqual(methods, []string{"GET"}) || !reflect.DeepEqual(paths, []string{"/api/v1/internal/tenants/*"}) {
		t.Fatalf("AI team rule: methods %v paths %v, want [GET] [/api/v1/internal/tenants/*]", methods, paths)
	}
	// The shared namespace is never admitted wholesale.
	for _, p := range findResource(docs, "AuthorizationPolicy", "callers") {
		if strings.Contains(fmt.Sprint(p["spec"]), "namespaces:["+aiNamespace) {
			t.Fatal(aiNamespace + " is in a namespace-wide ALLOW rule")
		}
	}
}

func TestHelmReadCallers_NetworkPolicyMatchesPodsNotNamespace(t *testing.T) {
	docs := renderChart(t, stagingSets...)
	nps := findResource(docs, "NetworkPolicy", "")
	if len(nps) == 0 {
		t.Fatal("no NetworkPolicy rendered")
	}
	spec, _ := nps[0]["spec"].(map[string]any)
	found := false
	for _, ing := range spec["ingress"].([]any) {
		ingress := ing.(map[string]any)
		for _, from := range ingress["from"].([]any) {
			f := from.(map[string]any)
			ns, _ := f["namespaceSelector"].(map[string]any)
			nsLabels, _ := ns["matchLabels"].(map[string]any)
			if nsLabels["kubernetes.io/metadata.name"] != aiNamespace {
				continue
			}
			found = true
			pod, _ := f["podSelector"].(map[string]any)
			podLabels, _ := pod["matchLabels"].(map[string]any)
			if podLabels["app.kubernetes.io/name"] != "llm-retrieval-generation" {
				t.Fatalf(aiNamespace+" rule must match the API pods by label, got podSelector %v", pod)
			}
			ports, _ := ingress["ports"].([]any)
			if len(ports) != 1 || fmt.Sprint(ports[0].(map[string]any)["port"]) != fmt.Sprint(apiPort) {
				t.Fatalf(aiNamespace+" rule must admit the API port only, got %v", ports)
			}
		}
	}
	if !found {
		t.Fatal("no NetworkPolicy rule for the AI team's pods")
	}
}

func TestHelmReadCallers_PrincipalsEnv(t *testing.T) {
	rendered := fmt.Sprint(findResource(renderChart(t, stagingSets...), "Deployment", ""))
	if !strings.Contains(rendered, "ENT_I1_READ_PRINCIPALS") || !strings.Contains(rendered, aiPrincipal) {
		t.Fatalf("Deployment does not set ENT_I1_READ_PRINCIPALS with %s", aiPrincipal)
	}
	for _, p := range []string{
		"cluster.local/ns/workflow-app/sa/workflow-definition-service",
		"cluster.local/ns/workflow-app/sa/workflow-execution-service-api",
	} {
		if !strings.Contains(rendered, p) {
			t.Fatalf("ENT_I1_READ_PRINCIPALS is missing Workflow's %s (CD-29)", p)
		}
	}
}

func TestHelmReadCallers_Workflow(t *testing.T) {
	docs := renderChart(t, stagingSets...)
	for _, sa := range []string{"workflow-execution-service-api", "workflow-definition-service"} {
		methods, paths := principalRules(t, docs, "cluster.local/ns/workflow-app/sa/"+sa)
		if !reflect.DeepEqual(methods, []string{"GET"}) || !reflect.DeepEqual(paths, []string{"/api/v1/internal/tenants/*"}) {
			t.Fatalf("%s rule: methods %v paths %v", sa, methods, paths)
		}
	}
	rendered := fmt.Sprint(findResource(docs, "Deployment", ""))
	want := aiPrincipal + ",cluster.local/ns/notification/sa/notification-dispatcher,cluster.local/ns/notification/sa/notification-router,cluster.local/ns/workflow-app/sa/workflow-definition-service,cluster.local/ns/workflow-app/sa/workflow-execution-service-api"
	if !strings.Contains(rendered, want) {
		t.Fatalf("ENT_I1_READ_PRINCIPALS should be %s", want)
	}
}

func TestHelmReadCallers_Notification(t *testing.T) {
	docs := renderChart(t, stagingSets...)
	if strings.Contains(fmt.Sprint(docs), "ns/tender-app/sa/notification") {
		t.Fatal("Notification runs in the notification namespace; the tender-app principals must not render")
	}
	if !strings.Contains(fmt.Sprint(findResource(docs, "NetworkPolicy", "")), "notification") {
		t.Fatal("NetworkPolicy has no rule for the notification namespace")
	}
	for _, sa := range []string{"notification-router", "notification-dispatcher"} {
		methods, paths := principalRules(t, docs, "cluster.local/ns/notification/sa/"+sa)
		if !reflect.DeepEqual(methods, []string{"GET"}) || !reflect.DeepEqual(paths, []string{"/api/v1/internal/tenants/*"}) {
			t.Fatalf("%s rule: methods %v paths %v", sa, methods, paths)
		}
	}
}

// Dev has no mesh, so there is no verified principal to confine a read caller
// by: neither the NetworkPolicy rule nor the principal list renders, and the
// AI pods can't reach the API port at all.
func TestHelmReadCallers_NotRenderedWithoutIstio(t *testing.T) {
	devSets := append(append([]string{}, sharedSets...), "-f", filepath.Join(chartDir(), "values-dev.yaml"))
	docs := renderChart(t, devSets...)
	if strings.Contains(fmt.Sprint(findResource(docs, "Deployment", "")), "ENT_I1_READ_PRINCIPALS") {
		t.Fatal("ENT_I1_READ_PRINCIPALS must not render without Istio")
	}
	if strings.Contains(fmt.Sprint(findResource(docs, "NetworkPolicy", "")), aiNamespace) {
		t.Fatal("the read callers' NetworkPolicy rule must not render without Istio")
	}
}

func TestHelmReadCallers_EmptyPodSelectorFails(t *testing.T) {
	args := []string{"template", releaseName, chartDir(), "--namespace", namespace}
	args = append(args, stagingSets...)
	args = append(args, "--set", "readCallers.llm-retrieval-generation.podSelector=null")
	out, err := exec.CommandContext(context.Background(), "helm", args...).CombinedOutput() //nolint:noctx
	if err == nil || !strings.Contains(string(out), "podSelector is required") {
		t.Fatalf("an enabled read caller without podSelector must fail rendering; err=%v out=%s", err, out)
	}
}
