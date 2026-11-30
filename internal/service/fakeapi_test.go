package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeAPI is a minimal Kubernetes API server: each route answers one path with a JSON value or a handler.
type fakeAPI struct {
	*httptest.Server

	mu       sync.Mutex
	routes   map[string]interface{} // path -> value to encode, or http.HandlerFunc
	requests []*http.Request        // every request received, in order
}

// newFakeAPI starts a fake API server, stopped when the test ends.
func newFakeAPI(t *testing.T) *fakeAPI {

	t.Helper()

	api := &fakeAPI{routes: map[string]interface{}{}}
	api.Server = httptest.NewTLSServer(http.HandlerFunc(api.serve))
	t.Cleanup(api.Close)

	return api
}

// handle sets the response for path.
func (a *fakeAPI) handle(path string, v interface{}) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.routes[path] = v
}

// lastRequest returns the most recent request to path, or nil.
func (a *fakeAPI) lastRequest(path string) *http.Request {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := len(a.requests) - 1; i >= 0; i-- {
		if a.requests[i].URL.Path == path {
			return a.requests[i]
		}
	}
	return nil
}

func (a *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {

	a.mu.Lock()
	a.requests = append(a.requests, r)
	v, ok := a.routes[r.URL.Path]
	a.mu.Unlock()

	if !ok {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404,"message":"` + r.URL.Path + ` not found"}`))
		return
	}

	if h, ok := v.(http.HandlerFunc); ok {
		h(w, r)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if s, ok := v.(string); ok {
		_, _ = w.Write([]byte(s))
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

// writeKubeconfig writes a kubeconfig whose "dev" (current) and "prod" contexts point at server, plus broken contexts.
func writeKubeconfig(t *testing.T, server string) string {

	t.Helper()

	cfg := `apiVersion: v1
kind: Config
current-context: dev
clusters:
- name: dev-cluster
  cluster:
    server: ` + server + `
    insecure-skip-tls-verify: true
- name: prod-cluster
  cluster:
    server: ` + server + `
    insecure-skip-tls-verify: true
users:
- name: dev-user
  user:
    token: dev-token
- name: prod-user
  user:
    token: prod-token
contexts:
- name: dev
  context:
    cluster: dev-cluster
    user: dev-user
- name: prod
  context:
    cluster: prod-cluster
    user: prod-user
    namespace: payments
- name: no-cluster
  context:
    cluster: gone
    user: dev-user
- name: no-user
  context:
    cluster: dev-cluster
    user: gone
`
	return writeFile(t, "config", cfg)
}

// writeFile writes content to a temp file and returns its path.
func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// newTestSvc returns a K8sSvc for the "dev" context against a fresh fake API server.
func newTestSvc(t *testing.T) (*K8sSvc, *fakeAPI) {

	t.Helper()

	api := newFakeAPI(t)
	t.Setenv("KUBECONFIG", "")

	svc, err := NewK8s(Options{Kubeconfig: writeKubeconfig(t, api.URL)})
	if err != nil {
		t.Fatalf("NewK8s() error = %v", err)
	}

	return svc.(*K8sSvc), api
}

// mustContain fails unless err's message contains want.
func mustContain(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want it to contain %q", err, want)
	}
}
