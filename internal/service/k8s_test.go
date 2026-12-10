package service

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientapi "k8s.io/client-go/tools/clientcmd/api"
)

func TestNewK8sResolvesContextAndNamespace(t *testing.T) {

	api := newFakeAPI(t)
	t.Setenv("KUBECONFIG", "")
	path := writeKubeconfig(t, api.URL)

	tests := []struct {
		name    string
		opts    Options
		wantCtx string
		wantNS  string
		wantUsr string
	}{
		{"current-context, default namespace", Options{Kubeconfig: path}, "dev", "default", "dev-user"},
		{"--context uses its namespace", Options{Kubeconfig: path, Context: "prod"}, "prod", "payments", "prod-user"},
		{"--namespace overrides the context's", Options{Kubeconfig: path, Context: "prod", Namespace: "ops"}, "prod", "ops", "prod-user"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			svc, err := NewK8s(tt.opts)
			if err != nil {
				t.Fatalf("NewK8s() error = %v", err)
			}

			info, err := svc.ClusterInfo()
			if err != nil {
				t.Fatalf("ClusterInfo() error = %v", err)
			}

			want := &ClusterData{
				CurrentContext:    tt.wantCtx,
				ClusterName:       tt.wantCtx + "-cluster",
				APIServerURL:      api.URL,
				User:              tt.wantUsr,
				SelectedNamespace: tt.wantNS,
			}
			if !reflect.DeepEqual(info, want) {
				t.Errorf("ClusterInfo() = %+v, want %+v", info, want)
			}
		})
	}
}

func TestNewK8sUsesKUBECONFIG(t *testing.T) {

	api := newFakeAPI(t)
	t.Setenv("KUBECONFIG", writeKubeconfig(t, api.URL))

	svc, err := NewK8s(Options{})
	if err != nil {
		t.Fatalf("NewK8s() error = %v", err)
	}

	if info, _ := svc.ClusterInfo(); info == nil || info.CurrentContext != "dev" {
		t.Errorf("ClusterInfo() = %+v, want the dev context from $KUBECONFIG", info)
	}
}

func TestNewK8sErrors(t *testing.T) {

	api := newFakeAPI(t)
	t.Setenv("KUBECONFIG", "")
	path := writeKubeconfig(t, api.URL)
	empty := writeFile(t, "empty", "apiVersion: v1\nkind: Config\n")
	blank := writeFile(t, "blank", "")
	noCurrent := writeFile(t, "no-current", `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster: {server: "https://127.0.0.1:1"}
users:
- name: u
  user: {token: x}
contexts:
- name: b
  context: {cluster: c, user: u}
- name: a
  context: {cluster: c, user: u}
`)

	tests := []struct {
		name string
		opts Options
		want string
	}{
		{"context with missing cluster", Options{Kubeconfig: path, Context: "no-cluster"}, `context "no-cluster" refers to cluster "gone", which isn't in the kubeconfig`},
		{"context with missing user", Options{Kubeconfig: path, Context: "no-user"}, `context "no-user" refers to user "gone", which isn't in the kubeconfig`},
		{"unknown context", Options{Kubeconfig: path, Context: "nope"}, "nope"},
		{"no contexts", Options{Kubeconfig: empty}, "no contexts in " + empty + ": add one, or point --kubeconfig or $KUBECONFIG at a kubeconfig that has one"},
		{"empty file", Options{Kubeconfig: blank}, "no contexts in " + blank + ":"},
		{"no current context", Options{Kubeconfig: noCurrent}, noCurrent + " sets no current context: pick one with --context <a|b>, or run kubectl config use-context <a|b>"},
		{"missing file", Options{Kubeconfig: "/does/not/exist"}, "failed to load raw kubeconfig"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewK8s(tt.opts)
			mustContain(t, err, tt.want)
		})
	}
}

func TestNewK8sWithoutAnyKubeconfig(t *testing.T) {

	// $KUBECONFIG names only files that don't exist: there's no kubeconfig at all.
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))

	_, err := NewK8s(Options{})
	mustContain(t, err, "no kubeconfig found (looked in $KUBECONFIG and ")
	mustContain(t, err, "create one, e.g. with your cloud's get-credentials command or kind create cluster, or point --kubeconfig at one")
}

func TestNewK8sNamesTheKUBECONFIGFilesWithoutContexts(t *testing.T) {

	empty := writeFile(t, "empty", "apiVersion: v1\nkind: Config\n")
	t.Setenv("KUBECONFIG", empty+string(os.PathListSeparator)+filepath.Join(t.TempDir(), "missing"))

	_, err := NewK8s(Options{})
	mustContain(t, err, "no contexts in "+empty+": ") // only the file that exists
}

func TestContextNamesAreCut(t *testing.T) {

	cfg := clientapi.Config{Contexts: map[string]*clientapi.Context{}}
	for _, n := range []string{"g", "f", "e", "d", "c", "b", "a"} {
		cfg.Contexts[n] = &clientapi.Context{}
	}
	if got := contextNames(cfg); got != "<a|b|c|d|e|…>" {
		t.Errorf("contextNames() = %q, want the first five and …", got)
	}
}

func TestContexts(t *testing.T) {

	api := newFakeAPI(t)
	t.Setenv("KUBECONFIG", "")

	svc, err := NewK8s(Options{Kubeconfig: writeKubeconfig(t, api.URL), Context: "prod"})
	if err != nil {
		t.Fatalf("NewK8s() error = %v", err)
	}

	want := []ContextData{
		{Name: "dev", Cluster: "dev-cluster", User: "dev-user"},
		{Name: "no-cluster", Cluster: "gone", User: "dev-user"},
		{Name: "no-user", Cluster: "dev-cluster", User: "gone"},
		{Name: "prod", Cluster: "prod-cluster", User: "prod-user", Namespace: "payments", Current: true},
	}
	if got := svc.Contexts(); !reflect.DeepEqual(got, want) {
		t.Errorf("Contexts() = %+v, want %+v (sorted, --context marked current)", got, want)
	}
}

func TestServerVersion(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/version", map[string]string{"major": "1", "minor": "31", "gitVersion": "v1.31.2+k3s1"})

	got, err := svc.ServerVersion(context.Background())
	if err != nil || got != "v1.31.2+k3s1" {
		t.Errorf("ServerVersion() = %q, %v; want v1.31.2+k3s1", got, err)
	}

	if auth := api.lastRequest("/version").Header.Get("Authorization"); auth != "Bearer dev-token" {
		t.Errorf("Authorization = %q, want the context's token", auth)
	}
}

func TestServerVersionUnreachable(t *testing.T) {

	svc, api := newTestSvc(t)
	api.Close()

	_, err := svc.ServerVersion(context.Background())
	mustContain(t, err, "failed to get server version")
}

func TestTable(t *testing.T) {

	svc, api := newTestSvc(t)

	obj := func(ns, name string) runtime.RawExtension {
		return runtime.RawExtension{Raw: []byte(`{"kind":"PartialObjectMetadata","apiVersion":"meta.k8s.io/v1","metadata":{"namespace":"` + ns + `","name":"` + name + `"}}`)}
	}

	api.handle("/apis/apps/v1/namespaces/web/deployments", metav1.Table{
		TypeMeta: metav1.TypeMeta{Kind: "Table", APIVersion: "meta.k8s.io/v1"},
		ListMeta: metav1.ListMeta{ResourceVersion: "100"},
		ColumnDefinitions: []metav1.TableColumnDefinition{
			{Name: "Name", Priority: 0},
			{Name: "Ready", Priority: 0},
			{Name: "Containers", Priority: 1}, // -o wide only
			{Name: "Age", Priority: 0},
		},
		Rows: []metav1.TableRow{
			{Cells: []interface{}{"api", "2/2", "app", "5d"}, Object: runtime.RawExtension{Raw: []byte(
				`{"kind":"PartialObjectMetadata","apiVersion":"meta.k8s.io/v1","metadata":{"namespace":"web","name":"api","creationTimestamp":"2026-12-01T10:00:00Z"}}`)}},
			{Cells: []interface{}{"worker", "0/1", "w"}, Object: obj("web", "worker")}, // short row
			{Cells: []interface{}{"no-meta", "1/1", "x", "1h"}},                        // no object metadata
		},
	})

	got, err := svc.Table(context.Background(), "apps", "v1", "deployments", "web", "status.phase=Running", "app=api")
	if err != nil {
		t.Fatalf("Table() error = %v", err)
	}

	want := &TableData{
		Headers: []string{"NAME", "READY", "AGE"},
		Rows: []TableRowData{
			{Namespace: "web", Name: "api", Cells: []string{"api", "2/2", "5d"}, Created: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC).Local()},
			{Namespace: "web", Name: "worker", Cells: []string{"worker", "0/1", ""}},
			{Name: "no-meta", Cells: []string{"no-meta", "1/1", "1h"}},
		},
		ResourceVersion: "100",          // to watch from
		columns:         []int{0, 1, 3}, // the default columns, for watched rows
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Table() =\n%+v\nwant\n%+v", got, want)
	}

	req := api.lastRequest("/apis/apps/v1/namespaces/web/deployments")
	if q := req.URL.Query(); q.Get("fieldSelector") != "status.phase=Running" || q.Get("labelSelector") != "app=api" {
		t.Errorf("query = %v, want the field and label selectors", q)
	}
	if accept := req.Header.Get("Accept"); accept != tableAccept {
		t.Errorf("Accept = %q, want the Table media type", accept)
	}
}

func TestTableErrors(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/api/v1/pods", metav1.Table{TypeMeta: metav1.TypeMeta{Kind: "Table", APIVersion: "meta.k8s.io/v1"}})
	api.handle("/api/v1/nodes", "not json")

	_, err := svc.Table(context.Background(), "", "v1", "pods", "", "", "")
	mustContain(t, err, "server did not return a table for pods")

	_, err = svc.Table(context.Background(), "", "v1", "nodes", "", "", "")
	mustContain(t, err, "failed to decode nodes table")

	_, err = svc.Table(context.Background(), "", "v1", "secrets", "kube-system", "", "")
	mustContain(t, err, "failed to list secrets")
}

func TestGet(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/api/v1/namespaces/web/configmaps/cfg", `{"kind":"ConfigMap"}`)

	got, err := svc.Get(context.Background(), "", "v1", "configmaps", "web", "cfg")
	if err != nil || string(got) != `{"kind":"ConfigMap"}` {
		t.Errorf("Get() = %q, %v", got, err)
	}

	_, err = svc.Get(context.Background(), "", "v1", "configmaps", "web", "missing")
	mustContain(t, err, "failed to get configmaps missing")
	if !apierrors.IsNotFound(err) {
		t.Errorf("Get() error = %v, want it to stay a NotFound for callers", err)
	}
}

func TestDescribeUnknownKind(t *testing.T) {

	svc, _ := newTestSvc(t)

	_, err := svc.Describe(context.Background(), "example.com", "", "", "Widget", "ns", "w")
	mustContain(t, err, "no describer available for Widget")
}

func TestResourcePath(t *testing.T) {

	tests := []struct {
		group, version, resource, namespace string
		want                                string
	}{
		{"", "v1", "pods", "", "/api/v1/pods"},
		{"", "v1", "pods", "web", "/api/v1/namespaces/web/pods"},
		{"apps", "v1", "deployments", "", "/apis/apps/v1/deployments"},
		{"apps", "v1", "deployments", "web", "/apis/apps/v1/namespaces/web/deployments"},
	}

	for _, tt := range tests {
		if got := resourcePath(tt.group, tt.version, tt.resource, tt.namespace); got != tt.want {
			t.Errorf("resourcePath(%q, %q, %q, %q) = %q, want %q", tt.group, tt.version, tt.resource, tt.namespace, got, tt.want)
		}
	}
}

func TestFormatCell(t *testing.T) {

	tests := []struct {
		in   interface{}
		want string
	}{
		{nil, ""},
		{"Running", "Running"},
		{float64(3), "3"},
		{float64(1e6), "1000000"},
		{float64(-2), "-2"},
		{1.5, "1.5"},
		{true, "true"},
		{[]interface{}{"a"}, "[a]"},
	}

	for _, tt := range tests {
		if got := formatCell(tt.in); got != tt.want {
			t.Errorf("formatCell(%#v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestReadsKeepTheAPIMessage(t *testing.T) {

	svc, api := newTestSvc(t)
	forbidden := `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,` +
		`"message":"secrets \"s\" is forbidden: User \"viewer\" cannot get resource \"secrets\" in the namespace \"web\""}`
	answer := func(code int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			_, _ = w.Write([]byte(body))
		}
	}
	api.handle("/api/v1/namespaces/web/secrets/s", answer(http.StatusForbidden, forbidden))
	api.handle("/api/v1/namespaces/web/secrets", answer(http.StatusForbidden, forbidden))
	api.handle("/api/v1/namespaces/web/configmaps/plain", answer(http.StatusInternalServerError, "oops"))

	// The raw client turns a 403 into "unknown"; the API's own message says who may not do what.
	_, getErr := svc.Get(context.Background(), "", "v1", "secrets", "web", "s")
	_, listErr := svc.List(context.Background(), "", "v1", "secrets", "web", "")
	_, tableErr := svc.Table(context.Background(), "", "v1", "secrets", "web", "", "")
	for name, err := range map[string]error{"Get": getErr, "List": listErr, "Table": tableErr} {
		mustContain(t, err, `User "viewer" cannot get resource "secrets"`)
		if !apierrors.IsForbidden(err) {
			t.Errorf("%s: error = %v, want it to stay a Forbidden", name, err)
		}
	}

	// A body that isn't a Status leaves the error as it was.
	_, err := svc.Get(context.Background(), "", "v1", "configmaps", "web", "plain")
	if err == nil || !apierrors.IsInternalError(err) {
		t.Errorf("non-Status body: error = %v, want the original 500", err)
	}
}
