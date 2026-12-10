package service

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// serveDiscovery makes api offer pods and configmaps (core), widgets and gadgets (example.com) and, failing, metrics.k8s.io.
func serveDiscovery(api *fakeAPI) {

	api.handle("/api", metav1.APIVersions{TypeMeta: metav1.TypeMeta{Kind: "APIVersions"}, Versions: []string{"v1"}})
	api.handle("/api/v1", metav1.APIResourceList{TypeMeta: metav1.TypeMeta{Kind: "APIResourceList"}, GroupVersion: "v1", APIResources: []metav1.APIResource{
		{Name: "pods", Kind: "Pod", Namespaced: true, ShortNames: []string{"po"}, Verbs: []string{"get", "list", "watch", "delete"}},
		{Name: "pods/log", Kind: "Pod", Namespaced: true, Verbs: []string{"get"}},
		{Name: "bindings", Kind: "Binding", Namespaced: true, Verbs: []string{"create"}},
		{Name: "configmaps", Kind: "ConfigMap", Namespaced: true, Verbs: []string{"list", "delete"}},
	}})

	version := func(v string) metav1.GroupVersionForDiscovery {
		return metav1.GroupVersionForDiscovery{GroupVersion: v, Version: strings.SplitN(v, "/", 2)[1]}
	}
	api.handle("/apis", metav1.APIGroupList{TypeMeta: metav1.TypeMeta{Kind: "APIGroupList"}, Groups: []metav1.APIGroup{
		{Name: "example.com", Versions: []metav1.GroupVersionForDiscovery{version("example.com/v1")}, PreferredVersion: version("example.com/v1")},
		{Name: "metrics.k8s.io", Versions: []metav1.GroupVersionForDiscovery{version("metrics.k8s.io/v1beta1")}, PreferredVersion: version("metrics.k8s.io/v1beta1")},
	}})
	api.handle("/apis/example.com/v1", metav1.APIResourceList{TypeMeta: metav1.TypeMeta{Kind: "APIResourceList"}, GroupVersion: "example.com/v1", APIResources: []metav1.APIResource{
		{Name: "widgets", Kind: "Widget", Namespaced: true, ShortNames: []string{"wd"}, Verbs: []string{"get", "list", "delete"}},
		{Name: "gadgets", Kind: "Gadget", Verbs: []string{"get", "list"}},
	}})
	api.handle("/apis/metrics.k8s.io/v1beta1", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
}

func TestAPIResources(t *testing.T) {

	svc, api := newTestSvc(t)
	serveDiscovery(api)

	got, err := svc.APIResources(context.Background())
	mustContain(t, err, "couldn't list metrics.k8s.io/v1beta1")

	byName := map[string]APIResourceData{}
	for _, r := range got {
		byName[r.Resource] = r
	}
	if len(got) != 4 {
		t.Errorf("APIResources() = %+v, want pods, configmaps, widgets and gadgets", got)
	}
	if w := byName["widgets"]; w.Group != "example.com" || w.Version != "v1" || w.Kind != "Widget" || !w.Namespaced || w.ShortNames[0] != "wd" {
		t.Errorf("widgets = %+v", w)
	}
	if g := byName["gadgets"]; g.Namespaced || hasVerb(g.Verbs, "delete") {
		t.Errorf("gadgets = %+v, want cluster-wide without delete", g)
	}
	if p := byName["pods"]; p.Group != "" || p.Version != "v1" {
		t.Errorf("pods = %+v", p)
	}
}

func TestAPIResourcesFailures(t *testing.T) {

	svc, _ := newTestSvc(t)
	_, err := svc.APIResources(context.Background())
	mustContain(t, err, "failed to list resource types")

	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := svc.APIResources(expired); err != context.DeadlineExceeded {
		t.Errorf("APIResources(expired) error = %v, want DeadlineExceeded", err)
	}
}

func TestDescribeCustomObject(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/apis/example.com/v1/namespaces/web/widgets/w1", map[string]interface{}{
		"apiVersion": "example.com/v1", "kind": "Widget",
		"metadata": map[string]interface{}{"name": "w1", "namespace": "web", "uid": "u1"},
		"spec":     map[string]interface{}{"colour": "blue"},
	})
	api.handle("/api/v1/namespaces/web/events", v1.EventList{TypeMeta: typeMeta("EventList")})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	out, err := svc.Describe(ctx, "example.com", "v1", "widgets", "Widget", "web", "w1")
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	for _, want := range []string{"Name:", "w1", "Colour:", "blue"} {
		if !strings.Contains(out, want) {
			t.Errorf("describe output missing %q:\n%s", want, out)
		}
	}
}

func TestPartialDiscoveryErrorPassesOthersOn(t *testing.T) {
	err := context.Canceled
	if got := partialDiscoveryError(err); got != err {
		t.Errorf("partialDiscoveryError(%v) = %v", err, got)
	}
}
