package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	resourcehelper "k8s.io/kubectl/pkg/util/resource"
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
	mustContain(t, err, "metrics-server not installed")
	api.handle("/apis/metrics.k8s.io/v1beta1/pods", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("[")) }))
	_, err = svc.PodMetrics(context.Background(), "", "")
	mustContain(t, err, "failed to decode pod metrics")
}

func TestPodResourcesMatchAFullDecode(t *testing.T) {

	pods := []string{
		// Plain, with limits and requests in two containers.
		`{"kind":"Pod","spec":{"containers":[{"name":"a","resources":{"requests":{"cpu":"100m","memory":"64Mi"},"limits":{"cpu":"300m","memory":"256Mi"}}},{"name":"b","resources":{"requests":{"cpu":"50m"}}}]}}`,
		// A big init container, a sidecar (restartable init container) and pod overhead.
		`{"kind":"Pod","spec":{"initContainers":[{"name":"setup","resources":{"requests":{"cpu":"2","memory":"1Gi"},"limits":{"cpu":"2"}}},` +
			`{"name":"proxy","restartPolicy":"Always","resources":{"requests":{"cpu":"100m","memory":"32Mi"},"limits":{"cpu":"200m","memory":"64Mi"}}}],` +
			`"containers":[{"name":"app","resources":{"requests":{"cpu":"500m","memory":"128Mi"},"limits":{"cpu":"1","memory":"512Mi"}}}],` +
			`"overhead":{"cpu":"10m","memory":"8Mi"}}}`,
		// Resized in place: the status's resources count.
		`{"kind":"Pod","spec":{"containers":[{"name":"app","resources":{"requests":{"cpu":"100m"}}}]},` +
			`"status":{"containerStatuses":[{"name":"app","resources":{"requests":{"cpu":"300m"}},"allocatedResources":{"cpu":"200m"}}]}}`,
		// Resize infeasible: only what the status says.
		`{"kind":"Pod","spec":{"containers":[{"name":"app","resources":{"requests":{"cpu":"900m"}}}]},` +
			`"status":{"conditions":[{"type":"PodResizePending","status":"True","reason":"Infeasible"}],` +
			`"containerStatuses":[{"name":"app","resources":{"requests":{"cpu":"300m"}},"allocatedResources":{"cpu":"200m"}}]}}`,
	}

	for i, raw := range pods {
		var pod v1.Pod
		if err := json.Unmarshal([]byte(raw), &pod); err != nil {
			t.Fatal(err)
		}
		reqs, lims := resourcehelper.PodRequestsAndLimits(&pod)
		want := PodResources{
			CPURequest: reqs.Cpu().MilliValue(), CPULimit: lims.Cpu().MilliValue(),
			MemRequest: reqs.Memory().Value(), MemLimit: lims.Memory().Value(),
		}
		if got := podResources([]byte(raw)); got == nil || *got != want {
			t.Errorf("pod %d: %+v, want %+v", i, got, want)
		}
	}

	for _, raw := range []string{``, `{"kind":"Pod"}`, `{"kind":"Pod","spec":{"containers":"x"}}`, `{"kind":"Pod","spec":{},"status":{"conditions":"x"}}`} {
		if got := podResources([]byte(raw)); got != nil {
			t.Errorf("podResources(%q) = %+v, want nil", raw, got)
		}
	}
}

func TestTableRowKeepsMetadataOfOddObjects(t *testing.T) {
	// A spec that isn't a pod's shape doesn't cost the row its name.
	raw := `{"kind":"Widget","metadata":{"namespace":"web","name":"w1","resourceVersion":"7"},"spec":"odd"}`
	row, rv := tableRow(metav1.TableRow{Cells: []interface{}{"x"}, Object: runtime.RawExtension{Raw: []byte(raw)}}, []int{0})
	if row.Namespace != "web" || row.Name != "w1" || rv != "7" || row.Resources != nil {
		t.Errorf("row = %+v, version %q", row, rv)
	}
}

func TestMetricsErrorSaysWhy(t *testing.T) {

	gr := schema.GroupResource{Group: "metrics.k8s.io", Resource: "pods"}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{apierrors.NewForbidden(gr, "", errors.New("rbac")), "not allowed: "},
		{apierrors.NewUnauthorized("bad token"), "not allowed: "},
		{apierrors.NewNotFound(gr, ""), "metrics-server not installed: "},
		{apierrors.NewServiceUnavailable("no endpoints"), "metrics-server unavailable: "},
		{errors.New("dial tcp 127.0.0.1:6443: connect: connection refused"), "can't reach the API server: dial tcp"},
	} {
		if got := metricsError(tc.err).Error(); !strings.HasPrefix(got, tc.want) {
			t.Errorf("metricsError(%v) = %q, want it to start with %q", tc.err, got, tc.want)
		}
	}
}
