package service

import (
	"context"
	"net/http"
	"testing"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestPodTablesCarryRequestsAndLimits(t *testing.T) {

	svc, api := newTestSvc(t)

	pod := `{"kind":"Pod","apiVersion":"v1","metadata":{"namespace":"web","name":"web-0"},"spec":{"containers":[` +
		`{"name":"a","resources":{"requests":{"cpu":"100m","memory":"64Mi"},"limits":{"cpu":"300m","memory":"256Mi"}}},` +
		`{"name":"b","resources":{"requests":{"cpu":"50m"}}}]}}`
	api.handle("/api/v1/namespaces/web/pods", metav1.Table{
		TypeMeta:          metav1.TypeMeta{Kind: "Table", APIVersion: "meta.k8s.io/v1"},
		ColumnDefinitions: []metav1.TableColumnDefinition{{Name: "Name"}},
		Rows:              []metav1.TableRow{{Cells: []interface{}{"web-0"}, Object: runtime.RawExtension{Raw: []byte(pod)}}},
	})

	got, err := svc.Table(context.Background(), "", "v1", "pods", "web", "", "")
	if err != nil {
		t.Fatalf("Table() error = %v", err)
	}
	want := PodResources{CPURequest: 150, CPULimit: 300, MemRequest: 64 << 20, MemLimit: 256 << 20}
	if r := got.Rows[0].Resources; r == nil || *r != want {
		t.Errorf("Resources = %+v, want %+v", r, want)
	}

	// Whole objects are asked for pods only.
	if q := api.lastRequest("/api/v1/namespaces/web/pods").URL.Query().Get("includeObject"); q != "Object" {
		t.Errorf("pods includeObject = %q, want Object", q)
	}
	if got := includeObject("apps", "deployments"); got != "Metadata" {
		t.Errorf("deployments includeObject = %q, want Metadata", got)
	}
	if podResources([]byte("{")) != nil || podResources(nil) != nil {
		t.Error("podResources of bad JSON isn't nil")
	}
}

func TestPodMetrics(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/apis/metrics.k8s.io/v1beta1/namespaces/web/pods", map[string]interface{}{
		"kind": "PodMetricsList", "apiVersion": "metrics.k8s.io/v1beta1",
		"items": []map[string]interface{}{{
			"metadata": map[string]string{"namespace": "web", "name": "web-0"},
			"containers": []map[string]interface{}{
				{"name": "a", "usage": v1.ResourceList{"cpu": resource.MustParse("250m"), "memory": resource.MustParse("100Mi")}},
				{"name": "b", "usage": map[string]string{"cpu": "12345678n", "memory": "bad"}},
			},
		}},
	})

	got, err := svc.PodMetrics(context.Background(), "web", "app=web")
	if err != nil {
		t.Fatalf("PodMetrics() error = %v", err)
	}
	if m := got["web/web-0"]; m.CPU != 263 || m.Memory != 100<<20 {
		t.Errorf("web/web-0 = %+v, want 263m (250m + 12.3m rounded up) and 100Mi", m)
	}
	if sel := api.lastRequest("/apis/metrics.k8s.io/v1beta1/namespaces/web/pods").URL.Query().Get("labelSelector"); sel != "app=web" {
		t.Errorf("labelSelector = %q", sel)
	}

	// No metrics-server, or a reply that isn't metrics.
	_, err = svc.PodMetrics(context.Background(), "", "")
	mustContain(t, err, "metrics-server unavailable")
	api.handle("/apis/metrics.k8s.io/v1beta1/pods", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("[")) }))
	_, err = svc.PodMetrics(context.Background(), "", "")
	mustContain(t, err, "failed to decode pod metrics")
}
