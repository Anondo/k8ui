package cmdlog

import (
	"slices"
	"testing"
)

func TestResource(t *testing.T) {
	cases := map[[2]string]string{
		{"", "pods"}:                       "pods",
		{"apps", "deployments"}:            "deployments",
		{"networking.k8s.io", "ingresses"}: "ingresses",
		{"example.com", "widgets"}:         "widgets.example.com",
	}
	for in, want := range cases {
		if got := Resource(in[0], in[1]); got != want {
			t.Errorf("Resource(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}

func TestScopeAndNamespace(t *testing.T) {

	cases := []struct {
		resource, namespace string
		want                []string
	}{
		{"pods", "default", []string{"-n", "default"}},
		{"pods", "", []string{"-A"}},
		{"nodes", "", nil},
		{"namespaces", "", nil},
	}
	for _, tc := range cases {
		if got := Scope(tc.resource, tc.namespace); !slices.Equal(got, tc.want) {
			t.Errorf("Scope(%q, %q) = %q, want %q", tc.resource, tc.namespace, got, tc.want)
		}
	}

	if got := Namespace("default"); !slices.Equal(got, []string{"-n", "default"}) {
		t.Errorf("Namespace(default) = %q", got)
	}
	if got := Namespace(""); got != nil {
		t.Errorf("Namespace(\"\") = %q, want nothing (a cluster-scoped object)", got)
	}
}

func TestSelectors(t *testing.T) {
	if got := Selectors("", ""); got != nil {
		t.Errorf("no selectors gave %q", got)
	}
	want := []string{"-l", "app=api", "--field-selector", "spec.nodeName=n1"}
	if got := Selectors("app=api", "spec.nodeName=n1"); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestKubectlQuotesWhatAShellWouldSplit(t *testing.T) {

	cases := []struct {
		parts []any
		want  string
	}{
		{[]any{"get", "pods", []string{"-n", "default"}}, "kubectl get pods -n default"},
		{[]any{"get", "pods", "", nil, []string(nil)}, "kubectl get pods"},
		{[]any{"get", "pods", []string{"-l", "app in (a,b),!canary"}}, "kubectl get pods -l 'app in (a,b),!canary'"},
		{[]any{"patch", "node", "n1", "-p", `{"spec":{"unschedulable":true}}`}, `kubectl patch node n1 -p '{"spec":{"unschedulable":true}}'`},
		{[]any{"exec", "it's"}, `kubectl exec 'it'\''s'`},
		{[]any{"port-forward", "pod/api-0", "8080:80", "--tail=500"}, "kubectl port-forward pod/api-0 8080:80 --tail=500"},
	}
	for _, tc := range cases {
		if got := Kubectl(tc.parts...); got != tc.want {
			t.Errorf("Kubectl(%q) = %s, want %s", tc.parts, got, tc.want)
		}
	}
}

func TestClusterScopedFromDiscovery(t *testing.T) {
	if got := Scope("clusterissuers", ""); !slices.Equal(got, []string{"-A"}) {
		t.Fatalf("Scope(clusterissuers) before discovery = %q, want -A", got)
	}
	ClusterScoped("clusterissuers")
	if got := Scope("clusterissuers", ""); got != nil {
		t.Errorf("Scope(clusterissuers) = %q, want nothing once it's known to be cluster-scoped", got)
	}
}
