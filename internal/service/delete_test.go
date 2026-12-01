package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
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
