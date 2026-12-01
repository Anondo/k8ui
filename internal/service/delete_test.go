package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestDelete(t *testing.T) {

	svc, api := newTestSvc(t)

	var method string
	var opts struct {
		PropagationPolicy string `json:"propagationPolicy"`
	}
	api.handle("/apis/apps/v1/namespaces/web/deployments/api", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		_ = json.NewDecoder(r.Body).Decode(&opts)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Success"}`))
	}))

	if err := svc.Delete(context.Background(), "apps", "v1", "deployments", "web", "api"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if method != http.MethodDelete {
		t.Errorf("method = %s, want DELETE", method)
	}
	// Like kubectl delete: dependents are garbage-collected, not orphaned.
	if opts.PropagationPolicy != "Background" {
		t.Errorf("propagationPolicy = %q, want Background", opts.PropagationPolicy)
	}
}

func TestDeleteErrorsKeepTheAPIError(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/api/v1/namespaces/web/pods/web-0", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"pods \"web-0\" is forbidden"}`))
	}))

	err := svc.Delete(context.Background(), "", "v1", "pods", "web", "web-0")
	mustContain(t, err, "failed to delete pods web-0")
	if !apierrors.IsForbidden(err) {
		t.Errorf("IsForbidden(%v) = false; the usecase needs the API error to explain it", err)
	}

	err = svc.Delete(context.Background(), "", "v1", "pods", "web", "gone")
	if !apierrors.IsNotFound(err) {
		t.Errorf("IsNotFound(%v) = false", err)
	}
	var status apierrors.APIStatus
	if !errors.As(err, &status) {
		t.Errorf("error %v doesn't wrap an API status", err)
	}
}

func TestList(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/apis/autoscaling/v2/namespaces/web/horizontalpodautoscalers", `{"items":[]}`)

	got, err := svc.List(context.Background(), "autoscaling", "v2", "horizontalpodautoscalers", "web", "")
	if err != nil || strings.TrimSpace(string(got)) != `{"items":[]}` {
		t.Errorf("List() = %q, %v", got, err)
	}

	_, err = svc.List(context.Background(), "autoscaling", "v2", "horizontalpodautoscalers", "other", "")
	mustContain(t, err, "failed to list horizontalpodautoscalers")
	if !apierrors.IsNotFound(err) {
		t.Errorf("IsNotFound(%v) = false", err)
	}
}

func TestPatch(t *testing.T) {

	svc, api := newTestSvc(t)

	var method, contentType string
	var body map[string]interface{}
	api.handle("/apis/apps/v1/namespaces/web/deployments/api/scale", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, contentType = r.Method, r.Header.Get("Content-Type")
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"Scale"}`))
	}))

	// A subresource is patched at its own path.
	err := svc.Patch(context.Background(), "apps", "v1", "deployments", "web", "api", "scale", []byte(`{"spec":{"replicas":5}}`))
	if err != nil {
		t.Fatalf("Patch() error = %v", err)
	}
	if method != http.MethodPatch || contentType != "application/merge-patch+json" {
		t.Errorf("request = %s %s, want PATCH application/merge-patch+json", method, contentType)
	}
	if spec, _ := body["spec"].(map[string]interface{}); spec["replicas"] != float64(5) {
		t.Errorf("body = %v, want spec.replicas 5", body)
	}

	// Without a subresource, the object itself; errors keep the API error.
	err = svc.Patch(context.Background(), "apps", "v1", "deployments", "web", "api", "", []byte(`{}`))
	mustContain(t, err, "failed to patch deployments api")
	if !apierrors.IsNotFound(err) || api.lastRequest("/apis/apps/v1/namespaces/web/deployments/api") == nil {
		t.Errorf("want a not-found from the object's own path, got %v", err)
	}
}

func TestListWithFieldSelector(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/api/v1/pods", `{"items":[]}`)

	if _, err := svc.List(context.Background(), "", "v1", "pods", "", "spec.nodeName=node-1"); err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if got := api.lastRequest("/api/v1/pods").URL.Query().Get("fieldSelector"); got != "spec.nodeName=node-1" {
		t.Errorf("fieldSelector = %q", got)
	}
}

func TestEvict(t *testing.T) {

	svc, api := newTestSvc(t)

	var method string
	var body struct {
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
		Metadata   struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
	}
	api.handle("/api/v1/namespaces/web/pods/api-0/eviction", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Success"}`))
	}))

	if err := svc.Evict(context.Background(), "web", "api-0"); err != nil {
		t.Fatalf("Evict() error = %v", err)
	}
	if method != http.MethodPost || body.APIVersion != "policy/v1" || body.Kind != "Eviction" ||
		body.Metadata.Name != "api-0" || body.Metadata.Namespace != "web" {
		t.Errorf("request = %s %+v, want a POST of a policy/v1 Eviction for web/api-0", method, body)
	}

	// A PodDisruptionBudget refusing it comes back as 429, which the drain needs to recognise.
	api.handle("/api/v1/namespaces/web/pods/guarded/eviction", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"TooManyRequests","code":429,"message":"Cannot evict pod as it would violate the pod's disruption budget."}`))
	}))
	err := svc.Evict(context.Background(), "web", "guarded")
	mustContain(t, err, "failed to evict pod guarded")
	if !apierrors.IsTooManyRequests(err) {
		t.Errorf("IsTooManyRequests(%v) = false", err)
	}
}

func TestReplace(t *testing.T) {

	svc, api := newTestSvc(t)

	var method, dryRun, contentType string
	var body map[string]interface{}
	api.handle("/apis/apps/v1/namespaces/web/deployments/api", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, dryRun, contentType = r.Method, r.URL.Query().Get("dryRun"), r.Header.Get("Content-Type")
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"Deployment"}`))
	}))

	obj := []byte(`{"kind":"Deployment","metadata":{"name":"api","resourceVersion":"7"}}`)

	if err := svc.Replace(context.Background(), "apps", "v1", "deployments", "web", "api", obj, true); err != nil {
		t.Fatalf("Replace() error = %v", err)
	}
	if method != http.MethodPut || dryRun != "All" || contentType != "application/json" || body["kind"] != "Deployment" {
		t.Errorf("request = %s dryRun=%q %s %v, want a PUT dry run of the object", method, dryRun, contentType, body)
	}

	if err := svc.Replace(context.Background(), "apps", "v1", "deployments", "web", "api", obj, false); err != nil || dryRun != "" {
		t.Errorf("real save: error %v, dryRun %q; want a plain PUT", err, dryRun)
	}

	// A conflict keeps the API error, so the edit flow can offer the latest version.
	api.handle("/apis/apps/v1/namespaces/web/deployments/old", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Conflict","code":409,"message":"the object has been modified"}`))
	}))
	err := svc.Replace(context.Background(), "apps", "v1", "deployments", "web", "old", obj, false)
	mustContain(t, err, "failed to save deployments old")
	if !apierrors.IsConflict(err) {
		t.Errorf("IsConflict(%v) = false", err)
	}
}
