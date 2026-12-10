package usecase

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
)

var deployments = domain.Kind{Title: "Deployments", Group: "apps", Version: "v1", Resource: "deployments", Kind: "Deployment"}

func TestListPassesQuery(t *testing.T) {

	var got []string
	svc := &fakeK8s{table: func(_ context.Context, group, version, resource, namespace, fieldSelector, labelSelector string) (*service.TableData, error) {
		got = []string{group, version, resource, namespace, fieldSelector, labelSelector}
		return &service.TableData{}, nil
	}}

	_, err := NewResources(svc).List(context.Background(), deployments, domain.Query{
		Namespace: "web", FieldSelector: "spec.nodeName=n1", LabelSelector: "app=api",
	})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}

	want := []string{"apps", "v1", "deployments", "web", "spec.nodeName=n1", "app=api"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Table called with %q, want %q", got, want)
	}
}

func TestListNamespaceColumn(t *testing.T) {

	namespaced := &service.TableData{
		Headers: []string{"NAME", "READY"},
		Rows: []service.TableRowData{
			{Namespace: "a", Name: "web", Cells: []string{"web", "1/1"}},
			{Namespace: "b", Name: "api", Cells: []string{"api", "0/1"}},
		},
	}
	clusterScoped := &service.TableData{
		Headers: []string{"NAME", "STATUS"},
		Rows:    []service.TableRowData{{Name: "node-1", Cells: []string{"node-1", "Ready"}}},
	}

	tests := []struct {
		name        string
		data        *service.TableData
		namespace   string
		wantHeaders []string
		wantCells   [][]string
	}{
		{
			name:        "all namespaces adds NAMESPACE like kubectl get -A",
			data:        namespaced,
			wantHeaders: []string{"NAMESPACE", "NAME", "READY"},
			wantCells:   [][]string{{"a", "web", "1/1"}, {"b", "api", "0/1"}},
		},
		{
			name:        "one namespace leaves columns alone",
			data:        namespaced,
			namespace:   "a",
			wantHeaders: []string{"NAME", "READY"},
			wantCells:   [][]string{{"web", "1/1"}, {"api", "0/1"}},
		},
		{
			name:        "cluster-scoped kinds get no NAMESPACE column",
			data:        clusterScoped,
			wantHeaders: []string{"NAME", "STATUS"},
			wantCells:   [][]string{{"node-1", "Ready"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			svc := &fakeK8s{table: func(context.Context, string, string, string, string, string, string) (*service.TableData, error) {
				return tt.data, nil
			}}

			tbl, err := NewResources(svc).List(context.Background(), deployments, domain.Query{Namespace: tt.namespace})
			if err != nil {
				t.Fatalf("List() error = %v", err)
			}

			if !reflect.DeepEqual(tbl.Headers, tt.wantHeaders) {
				t.Errorf("headers = %q, want %q", tbl.Headers, tt.wantHeaders)
			}

			var cells [][]string
			for i, r := range tbl.Rows {
				cells = append(cells, r.Cells)
				if r.Name != tt.data.Rows[i].Name || r.Namespace != tt.data.Rows[i].Namespace {
					t.Errorf("row %d identity = %s/%s, want %s/%s", i, r.Namespace, r.Name, tt.data.Rows[i].Namespace, tt.data.Rows[i].Name)
				}
			}
			if !reflect.DeepEqual(cells, tt.wantCells) {
				t.Errorf("cells = %q, want %q", cells, tt.wantCells)
			}
		})
	}

	// Adding the column must not write into the service's slices (they back the original rows).
	if namespaced.Headers[0] != "NAME" || namespaced.Rows[0].Cells[0] != "web" {
		t.Errorf("List() modified the service data: %+v", namespaced)
	}
}

func TestListKeepsCreationTimes(t *testing.T) {

	created := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	svc := &fakeK8s{table: func(context.Context, string, string, string, string, string, string) (*service.TableData, error) {
		return &service.TableData{Headers: []string{"NAME", "AGE"}, Rows: []service.TableRowData{
			{Namespace: "web", Name: "api", Cells: []string{"api", "5s"}, Created: created},
		}}, nil
	}}

	got, err := NewResources(svc).List(context.Background(), deployments, domain.Query{})
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(got.Rows) != 1 || !got.Rows[0].Created.Equal(created) {
		t.Errorf("rows = %+v, want api created at %v (so AGE can stay current)", got.Rows, created)
	}
}

func TestListError(t *testing.T) {

	boom := errors.New("forbidden")
	svc := &fakeK8s{table: func(context.Context, string, string, string, string, string, string) (*service.TableData, error) {
		return nil, boom
	}}

	if _, err := NewResources(svc).List(context.Background(), deployments, domain.Query{}); !errors.Is(err, boom) {
		t.Errorf("List() error = %v, want %v", err, boom)
	}
}

func TestDescribe(t *testing.T) {

	var got []string
	svc := &fakeK8s{describe: func(_ context.Context, group, version, resource, kind, namespace, name string) (string, error) {
		got = []string{group, version, resource, kind, namespace, name}
		return "Name: web", nil
	}}

	out, err := NewResources(svc).Describe(context.Background(), deployments, "ns", "web")
	if err != nil || out != "Name: web" {
		t.Errorf("Describe() = %q, %v", out, err)
	}
	if want := []string{"apps", "v1", "deployments", "Deployment", "ns", "web"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Describe called with %q, want %q", got, want)
	}
}

const secretJSON = `{
	"apiVersion": "v1",
	"kind": "Secret",
	"metadata": {
		"name": "db",
		"namespace": "web",
		"managedFields": [{"manager": "kubectl"}],
		"annotations": {
			"kubectl.kubernetes.io/last-applied-configuration": "{\"data\":{\"password\":\"aHVudGVyMg==\"}}",
			"team": "core"
		}
	},
	"type": "Opaque",
	"data": {"password": "aHVudGVyMg=="},
	"stringData": {"token": "plain"}
}`

func TestYAMLSecretRedaction(t *testing.T) {

	svc := &fakeK8s{get: func(_ context.Context, group, version, resource, namespace, name string) ([]byte, error) {
		if resource != "secrets" || namespace != "web" || name != "db" {
			t.Errorf("Get called for %s %s/%s", resource, namespace, name)
		}
		return []byte(secretJSON), nil
	}}
	uc := NewResources(svc)

	masked, err := uc.YAML(context.Background(), domain.KindSecret, "web", "db", true)
	if err != nil {
		t.Fatalf("YAML(redact) error = %v", err)
	}

	for _, leak := range []string{"aHVudGVyMg==", "plain", "managedFields"} {
		if strings.Contains(masked, leak) {
			t.Errorf("redacted YAML contains %q:\n%s", leak, masked)
		}
	}
	for _, want := range []string{"password: " + redacted, "token: " + redacted, "kubectl.kubernetes.io/last-applied-configuration: " + redacted, "team: core"} {
		if !strings.Contains(masked, want) {
			t.Errorf("redacted YAML missing %q:\n%s", want, masked)
		}
	}

	revealed, err := uc.YAML(context.Background(), domain.KindSecret, "web", "db", false)
	if err != nil {
		t.Fatalf("YAML(reveal) error = %v", err)
	}
	if !strings.Contains(revealed, "password: aHVudGVyMg==") || strings.Contains(revealed, redacted) {
		t.Errorf("revealed YAML should show values unmasked:\n%s", revealed)
	}
	if strings.Contains(revealed, "managedFields") {
		t.Errorf("managedFields should be hidden even when revealed:\n%s", revealed)
	}
}

func TestYAMLOnlyRedactsSecrets(t *testing.T) {

	cm := `{"kind":"ConfigMap","metadata":{"name":"cfg"},"data":{"password":"visible"}}`
	svc := &fakeK8s{get: func(context.Context, string, string, string, string, string) ([]byte, error) {
		return []byte(cm), nil
	}}

	out, err := NewResources(svc).YAML(context.Background(), domain.KindConfigMap, "web", "cfg", true)
	if err != nil {
		t.Fatalf("YAML() error = %v", err)
	}
	if !strings.Contains(out, "password: visible") {
		t.Errorf("ConfigMap data should never be masked:\n%s", out)
	}
}

func TestYAMLKeepsNumbersExact(t *testing.T) {

	obj := `{"kind":"Deployment","metadata":{"name":"web","generation":9007199254740993},"spec":{"replicas":1000000,"ratio":0.5}}`
	svc := &fakeK8s{get: func(context.Context, string, string, string, string, string) ([]byte, error) {
		return []byte(obj), nil
	}}

	out, err := NewResources(svc).YAML(context.Background(), deployments, "web", "web", false)
	if err != nil {
		t.Fatalf("YAML() error = %v", err)
	}

	for _, want := range []string{"generation: 9007199254740993", "replicas: 1000000", "ratio: 0.5"} {
		if !strings.Contains(out, want) {
			t.Errorf("YAML missing %q (numbers must not round-trip through float64):\n%s", want, out)
		}
	}
	if strings.Contains(out, "e+") {
		t.Errorf("YAML uses exponent notation:\n%s", out)
	}
}

func TestYAMLErrors(t *testing.T) {

	boom := errors.New("not found")
	svc := &fakeK8s{get: func(context.Context, string, string, string, string, string) ([]byte, error) {
		return nil, boom
	}}
	if _, err := NewResources(svc).YAML(context.Background(), deployments, "ns", "x", false); !errors.Is(err, boom) {
		t.Errorf("YAML() error = %v, want %v", err, boom)
	}

	svc = &fakeK8s{get: func(context.Context, string, string, string, string, string) ([]byte, error) {
		return []byte("not json"), nil
	}}
	if _, err := NewResources(svc).YAML(context.Background(), deployments, "ns", "x", false); err == nil || !strings.Contains(err.Error(), "failed to decode") {
		t.Errorf("YAML() with bad JSON error = %v, want a decode error", err)
	}
}
