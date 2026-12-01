package usecase

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
)

// fakeK8s implements the cluster-related part of service.K8sService; other methods panic if called.
type fakeK8s struct {
	service.K8sService

	info     *service.ClusterData
	infoErr  error
	contexts []service.ContextData
	version  string
	verErr   error
	verCtx   context.Context
}

func (f *fakeK8s) ClusterInfo() (*service.ClusterData, error) { return f.info, f.infoErr }
func (f *fakeK8s) Contexts() []service.ContextData            { return f.contexts }
func (f *fakeK8s) ServerVersion(ctx context.Context) (string, error) {
	f.verCtx = ctx
	return f.version, f.verErr
}

func TestInfo(t *testing.T) {

	svc := &fakeK8s{info: &service.ClusterData{
		CurrentContext:    "prod",
		ClusterName:       "prod-cluster",
		APIServerURL:      "https://10.0.0.1:6443",
		User:              "admin",
		SelectedNamespace: "web",
	}}

	got, err := NewCluster(svc).Info()
	if err != nil {
		t.Fatalf("Info() error = %v", err)
	}

	want := &domain.ClusterInfo{
		CurrentContext:    "prod",
		ClusterName:       "prod-cluster",
		APIServerURL:      "https://10.0.0.1:6443",
		User:              "admin",
		SelectedNamespace: "web",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Info() = %+v, want %+v", got, want)
	}
}

func TestInfoError(t *testing.T) {

	boom := errors.New("boom")

	got, err := NewCluster(&fakeK8s{infoErr: boom}).Info()
	if !errors.Is(err, boom) {
		t.Errorf("Info() error = %v, want %v", err, boom)
	}
	if got != nil {
		t.Errorf("Info() = %+v, want nil on error", got)
	}
}

func TestContexts(t *testing.T) {

	svc := &fakeK8s{contexts: []service.ContextData{
		{Name: "a", Cluster: "ca", User: "ua", Namespace: "na"},
		{Name: "b", Cluster: "cb", User: "ub", Current: true},
	}}

	got := NewCluster(svc).Contexts()
	want := []domain.ContextInfo{
		{Name: "a", Cluster: "ca", User: "ua", Namespace: "na"},
		{Name: "b", Cluster: "cb", User: "ub", Current: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Contexts() = %+v, want %+v", got, want)
	}

	if got := NewCluster(&fakeK8s{}).Contexts(); got == nil || len(got) != 0 {
		t.Errorf("Contexts() with none = %#v, want empty non-nil slice", got)
	}
}

func TestVersion(t *testing.T) {

	svc := &fakeK8s{version: "v1.31.2"}
	type markerKey struct{}
	ctx := context.WithValue(context.Background(), markerKey{}, "marker")

	got, err := NewCluster(svc).Version(ctx)
	if err != nil || got != "v1.31.2" {
		t.Errorf("Version() = %q, %v; want v1.31.2, nil", got, err)
	}
	if svc.verCtx != ctx {
		t.Error("Version() did not pass its context to the service")
	}

	boom := errors.New("unreachable")
	if _, err := NewCluster(&fakeK8s{verErr: boom}).Version(ctx); !errors.Is(err, boom) {
		t.Errorf("Version() error = %v, want %v", err, boom)
	}
}
