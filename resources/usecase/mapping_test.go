package usecase

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
)

func TestDataSecretAndConfigMap(t *testing.T) {

	kd := &service.KeyData{Type: "Opaque", Entries: []service.KeyDataEntry{
		{Key: "a", Value: []byte("1")},
		{Key: "b", Value: []byte{0, 1}},
	}}
	want := &domain.KeyData{Type: "Opaque", Entries: []domain.DataEntry{
		{Key: "a", Value: []byte("1")},
		{Key: "b", Value: []byte{0, 1}},
	}}

	svc := &fakeK8s{
		secret:    func(context.Context, string, string) (*service.KeyData, error) { return kd, nil },
		configMap: func(context.Context, string, string) (*service.KeyData, error) { return kd, nil },
	}
	uc := NewData(svc)

	got, err := uc.Secret(context.Background(), "ns", "s")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Secret() = %+v, %v; want %+v", got, err, want)
	}

	got, err = uc.ConfigMap(context.Background(), "ns", "c")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ConfigMap() = %+v, %v; want %+v", got, err, want)
	}
}

func TestDataError(t *testing.T) {

	boom := errors.New("forbidden")
	svc := &fakeK8s{secret: func(context.Context, string, string) (*service.KeyData, error) { return nil, boom }}

	got, err := NewData(svc).Secret(context.Background(), "ns", "s")
	if !errors.Is(err, boom) || got != nil {
		t.Errorf("Secret() = %+v, %v; want nil, %v", got, err, boom)
	}
}

func TestNodesUsage(t *testing.T) {

	metricsErr := errors.New("no metrics-server")
	svc := &fakeK8s{nodeStats: func(_ context.Context, name string) (*service.NodeStats, error) {
		if name != "node-1" {
			t.Errorf("NodeStats called for %q", name)
		}
		return &service.NodeStats{
			Ready:          true,
			Schedulable:    false,
			KubeletVersion: "v1.31.0",
			CPU:            service.ResourceStats{Total: 4000, Requests: 1000, Limits: 2000, Used: -1},
			Memory:         service.ResourceStats{Total: 8 << 30, Requests: 1 << 30, Limits: 2 << 30, Used: -1},
			Pods:           service.ResourceStats{Total: 110, Used: 12},
			Disk:           service.ResourceStats{Total: 100, Used: 40},
			MetricsErr:     metricsErr,
		}, nil
	}}

	got, err := NewNodes(svc).Usage(context.Background(), "node-1")
	if err != nil {
		t.Fatalf("Usage() error = %v", err)
	}

	want := &domain.NodeUsage{
		Ready:          true,
		Schedulable:    false,
		KubeletVersion: "v1.31.0",
		CPU:            domain.ResourceUsage{Total: 4000, Requests: 1000, Limits: 2000, Used: -1},
		Memory:         domain.ResourceUsage{Total: 8 << 30, Requests: 1 << 30, Limits: 2 << 30, Used: -1},
		Pods:           domain.ResourceUsage{Total: 110, Used: 12},
		Disk:           domain.ResourceUsage{Total: 100, Used: 40},
		MetricsErr:     metricsErr,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Usage() = %+v, want %+v", got, want)
	}

	boom := errors.New("not found")
	svc = &fakeK8s{nodeStats: func(context.Context, string) (*service.NodeStats, error) { return nil, boom }}
	if _, err := NewNodes(svc).Usage(context.Background(), "x"); !errors.Is(err, boom) {
		t.Errorf("Usage() error = %v, want %v", err, boom)
	}
}

func TestLogsContainers(t *testing.T) {

	svc := &fakeK8s{podContainers: func(context.Context, string, string) ([]service.ContainerData, error) {
		return []service.ContainerData{
			{Name: "init", Init: true, State: "Terminated: Completed (exit 0)"},
			{Name: "app", State: "Running", Restarts: 3, Default: true},
		}, nil
	}}

	got, err := NewLogs(svc).Containers(context.Background(), "ns", "pod")
	want := []domain.Container{
		{Name: "init", Init: true, State: "Terminated: Completed (exit 0)"},
		{Name: "app", State: "Running", Restarts: 3, Default: true},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Containers() = %+v, %v; want %+v", got, err, want)
	}
}

func TestLogsStream(t *testing.T) {

	var gotOpts service.LogOptions
	svc := &fakeK8s{streamLogs: func(_ context.Context, namespace, pod string, opts service.LogOptions) (io.ReadCloser, error) {
		gotOpts = opts
		return io.NopCloser(strings.NewReader("line\n")), nil
	}}

	rc, err := NewLogs(svc).Stream(context.Background(), "ns", "pod", domain.LogOptions{
		Container: "app", Previous: true, Timestamps: true, TailLines: 500, Since: time.Unix(100, 0),
	})
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	defer func() { _ = rc.Close() }()

	want := service.LogOptions{Container: "app", Previous: true, Timestamps: true, TailLines: 500, Since: time.Unix(100, 0)}
	if gotOpts != want {
		t.Errorf("StreamLogs options = %+v, want %+v", gotOpts, want)
	}
}

func TestLogsPodSelector(t *testing.T) {

	var got []string
	svc := &fakeK8s{workloadSelector: func(_ context.Context, group, kind, namespace, name string) (string, error) {
		got = []string{group, kind, namespace, name}
		return "app=web", nil
	}}

	sel, err := NewLogs(svc).PodSelector(context.Background(), deployments, "ns", "web")
	if err != nil || sel != "app=web" {
		t.Errorf("PodSelector() = %q, %v", sel, err)
	}
	if want := []string{"apps", "Deployment", "ns", "web"}; !reflect.DeepEqual(got, want) {
		t.Errorf("WorkloadSelector called with %q, want %q", got, want)
	}
}
