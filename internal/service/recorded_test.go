package service

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/internal/cmdlog"
)

// stubK8s answers every call with err (and a log stream for StreamLogs), so a recorded wrapper can be checked call by call.
type stubK8s struct {
	K8sService
	err        error
	metricsErr error
	logs       io.ReadCloser
}

func (s *stubK8s) ServerVersion(context.Context) (string, error) { return "v1.31.2", s.err }
func (s *stubK8s) Table(context.Context, string, string, string, string, string, string) (*TableData, error) {
	return &TableData{}, s.err
}
func (s *stubK8s) WatchTable(context.Context, string, string, string, string, string, string, *TableData, func(TableEvent)) error {
	return s.err
}
func (s *stubK8s) Describe(context.Context, string, string, string, string, string, string) (string, error) {
	return "", s.err
}
func (s *stubK8s) PodMetrics(context.Context, string, string) (map[string]PodMetric, error) {
	return nil, s.err
}
func (s *stubK8s) APIResources(context.Context) ([]APIResourceData, error) {
	return []APIResourceData{
		{Group: "example.com", Version: "v1", Resource: "widgets", Kind: "Widget", Namespaced: true},
		{Group: "example.com", Version: "v1", Resource: "gadgets", Kind: "Gadget"},
	}, s.err
}
func (s *stubK8s) Get(context.Context, string, string, string, string, string) ([]byte, error) {
	return nil, s.err
}
func (s *stubK8s) List(context.Context, string, string, string, string, string) ([]byte, error) {
	return nil, s.err
}
func (s *stubK8s) Delete(context.Context, string, string, string, string, string) error { return s.err }
func (s *stubK8s) Patch(context.Context, string, string, string, string, string, string, []byte) error {
	return s.err
}
func (s *stubK8s) Evict(context.Context, string, string) error { return s.err }
func (s *stubK8s) Replace(context.Context, string, string, string, string, string, []byte, bool) error {
	return s.err
}
func (s *stubK8s) NodeStats(context.Context, string) (*NodeStats, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &NodeStats{MetricsErr: s.metricsErr}, nil
}
func (s *stubK8s) PodContainers(context.Context, string, string) ([]ContainerData, error) {
	return nil, s.err
}
func (s *stubK8s) StreamLogs(context.Context, string, string, LogOptions) (io.ReadCloser, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.logs, nil
}
func (s *stubK8s) WorkloadSelector(context.Context, string, string, string, string) (string, error) {
	return "", s.err
}
func (s *stubK8s) Secret(context.Context, string, string) (*KeyData, error)    { return nil, s.err }
func (s *stubK8s) ConfigMap(context.Context, string, string) (*KeyData, error) { return nil, s.err }
func (s *stubK8s) PodPorts(context.Context, string, string) ([]PortData, error) {
	return nil, s.err
}
func (s *stubK8s) ServicePorts(context.Context, string, string) ([]PortData, error) {
	return nil, s.err
}
func (s *stubK8s) ResolveServicePort(context.Context, string, string, int32) (string, int, error) {
	return "", 0, s.err
}
func (s *stubK8s) PortForward(context.Context, string, string, int, int, func()) error { return s.err }
func (s *stubK8s) Exec(context.Context, string, string, string, []string, io.Reader, io.Writer, <-chan TerminalSize) error {
	return s.err
}

// commands returns the recorded command lines.
func commands(rec *cmdlog.Recorder) []string {
	var out []string
	for _, e := range rec.Entries() {
		out = append(out, e.Command)
	}
	return out
}

func TestRecordedCommands(t *testing.T) {

	ctx := context.Background()

	cases := []struct {
		call func(K8sService)
		want []string
	}{
		{func(s K8sService) { _, _ = s.ServerVersion(ctx) }, []string{"kubectl version"}},
		{func(s K8sService) { _, _ = s.Table(ctx, "apps", "v1", "deployments", "shop", "", "app=api") }, []string{"kubectl get deployments -n shop -l app=api"}},
		{func(s K8sService) { _, _ = s.Table(ctx, "", "v1", "pods", "", "spec.nodeName=n1", "") }, []string{"kubectl get pods -A --field-selector spec.nodeName=n1"}},
		{func(s K8sService) { _, _ = s.Table(ctx, "", "v1", "nodes", "", "", "") }, []string{"kubectl get nodes"}},
		{func(s K8sService) { _ = s.WatchTable(ctx, "", "v1", "pods", "shop", "", "", &TableData{}, nil) }, []string{"kubectl get pods -n shop --watch-only"}},
		{func(s K8sService) { _, _ = s.Describe(ctx, "apps", "v1", "deployments", "Deployment", "shop", "api") }, []string{"kubectl describe deployment api -n shop"}},
		{func(s K8sService) { _, _ = s.Describe(ctx, "", "v1", "nodes", "Node", "", "n1") }, []string{"kubectl describe node n1"}},
		{func(s K8sService) { _, _ = s.Describe(ctx, "example.com", "v1", "widgets", "Widget", "shop", "w1") }, []string{"kubectl describe widget.example.com w1 -n shop"}},
		{func(s K8sService) { _, _ = s.APIResources(ctx) }, []string{"kubectl api-resources"}},
		{func(s K8sService) { _, _ = s.PodMetrics(ctx, "shop", "") }, []string{"kubectl top pods -n shop"}},
		{func(s K8sService) { _, _ = s.PodMetrics(ctx, "", "app=api") }, []string{"kubectl top pods -A -l app=api"}},
		{func(s K8sService) { _, _ = s.Get(ctx, "example.com", "v1", "widgets", "shop", "w") }, []string{"kubectl get widgets.example.com w -n shop -o json"}},
		{func(s K8sService) { _, _ = s.List(ctx, "autoscaling", "v2", "horizontalpodautoscalers", "shop", "") }, []string{"kubectl get horizontalpodautoscalers -n shop -o json"}},
		{func(s K8sService) { _ = s.Delete(ctx, "", "v1", "pods", "shop", "api-0") }, []string{"kubectl delete pods api-0 -n shop"}},
		{func(s K8sService) {
			_ = s.Patch(ctx, "apps", "v1", "deployments", "shop", "api", "scale", []byte(`{"spec":{"replicas":2}}`))
		}, []string{`kubectl patch deployments api -n shop --subresource scale --type merge -p '{"spec":{"replicas":2}}'`}},
		{func(s K8sService) { _ = s.Evict(ctx, "shop", "api-0") }, []string{"kubectl create --raw /api/v1/namespaces/shop/pods/api-0/eviction -f -"}},
		{func(s K8sService) { _ = s.Replace(ctx, "", "v1", "configmaps", "shop", "cfg", nil, true) }, []string{"kubectl replace -f - --dry-run=server"}},
		{func(s K8sService) { _ = s.Replace(ctx, "", "v1", "configmaps", "shop", "cfg", nil, false) }, []string{"kubectl replace -f -"}},
		{func(s K8sService) { _, _ = s.NodeStats(ctx, "n1") }, []string{"kubectl describe node n1", "kubectl top node n1"}},
		{func(s K8sService) { _, _ = s.PodContainers(ctx, "shop", "api-0") }, []string{"kubectl get pod api-0 -n shop"}},
		{func(s K8sService) { _, _ = s.WorkloadSelector(ctx, "apps", "StatefulSet", "shop", "db") }, []string{"kubectl get statefulset db -n shop"}},
		{func(s K8sService) { _, _ = s.Secret(ctx, "shop", "creds") }, []string{"kubectl get secret creds -n shop -o yaml"}},
		{func(s K8sService) { _, _ = s.ConfigMap(ctx, "shop", "cfg") }, []string{"kubectl get configmap cfg -n shop -o yaml"}},
		{func(s K8sService) { _, _ = s.PodPorts(ctx, "shop", "api-0") }, []string{"kubectl get pod api-0 -n shop"}},
		{func(s K8sService) { _, _ = s.ServicePorts(ctx, "shop", "api") }, []string{"kubectl get service api -n shop"}},
		{func(s K8sService) { _, _, _ = s.ResolveServicePort(ctx, "shop", "api", 80) }, []string{"kubectl get service api -n shop"}},
		{func(s K8sService) { _ = s.PortForward(ctx, "shop", "api-0", 8080, 80, nil) }, []string{"kubectl port-forward pod/api-0 8080:80 -n shop"}},
		{func(s K8sService) {
			_ = s.Exec(ctx, "shop", "api-0", "app", []string{"/bin/sh", "-c", "exec bash"}, nil, nil, nil)
		}, []string{"kubectl exec -it api-0 -n shop -c app -- /bin/sh -c 'exec bash'"}},
		{func(s K8sService) { _ = s.Exec(ctx, "shop", "api-0", "", []string{"sh"}, nil, nil, nil) }, []string{"kubectl exec -it api-0 -n shop -- sh"}},
	}

	for _, tc := range cases {
		rec := cmdlog.New(10)
		tc.call(Recorded(&stubK8s{}, rec))
		if got := commands(rec); strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
			t.Errorf("recorded %q, want %q", got, tc.want)
		}
		for _, e := range rec.Entries() {
			if e.Status == cmdlog.Running {
				t.Errorf("%q is still running after the call returned", e.Command)
			}
		}
	}
}

func TestRecordedFailuresAndGroups(t *testing.T) {

	rec := cmdlog.New(10)
	svc := Recorded(&stubK8s{err: errors.New("pods is forbidden")}, rec)

	_, _ = svc.Table(context.Background(), "", "v1", "pods", "shop", "", "")
	e := rec.Entries()[0]
	if e.Status != cmdlog.Failed || e.Err != "pods is forbidden" {
		t.Fatalf("got %+v, want a failure with the API's message", e)
	}

	// Calls made for a grouped step are covered by its command.
	ctx, end := cmdlog.Group(context.Background(), svc, "kubectl rollout restart deployments api -n shop", false)
	_, _ = svc.Get(ctx, "apps", "v1", "deployments", "shop", "api")
	_ = svc.Patch(ctx, "apps", "v1", "deployments", "shop", "api", "", []byte(`{}`))
	end(nil)

	if got := commands(rec); len(got) != 2 || got[1] != "kubectl rollout restart deployments api -n shop" {
		t.Fatalf("got %q, want only the grouped command after the list", got)
	}
}

func TestRecordedNodeStatsWithoutMetrics(t *testing.T) {

	rec := cmdlog.New(10)
	_, _ = Recorded(&stubK8s{metricsErr: errors.New("metrics-server not installed")}, rec).NodeStats(context.Background(), "n1")

	es := rec.Entries()
	if es[0].Status != cmdlog.Done || es[1].Status != cmdlog.Failed || es[1].Err != "metrics-server not installed" {
		t.Fatalf("describe should succeed and top fail without metrics; got %+v", es)
	}

	rec = cmdlog.New(10)
	_, _ = Recorded(&stubK8s{err: errors.New("down")}, rec).NodeStats(context.Background(), "n1")
	for _, e := range rec.Entries() {
		if e.Status != cmdlog.Failed {
			t.Errorf("got %+v, want both failed", e)
		}
	}
}

// logStream is a log stream that notes being closed.
type logStream struct {
	io.Reader
	closed bool
}

func (l *logStream) Close() error { l.closed = true; return nil }

func TestRecordedLogStream(t *testing.T) {

	ctx := context.Background()

	// A followed stream runs until it ends; a closed one stops.
	rec := cmdlog.New(10)
	stream := &logStream{Reader: strings.NewReader("line\n")}
	rc, err := Recorded(&stubK8s{logs: stream}, rec).StreamLogs(ctx, "shop", "api-0", LogOptions{Container: "app", Timestamps: true, TailLines: 500})
	if err != nil {
		t.Fatal(err)
	}

	e := rec.Entries()[0]
	if e.Command != "kubectl logs api-0 -n shop -c app -f --timestamps --tail=500" || e.Status != cmdlog.Running || !e.Long {
		t.Fatalf("got %+v", e)
	}

	b, _ := io.ReadAll(rc)
	if string(b) != "line\n" {
		t.Fatalf("read %q through the wrapper", b)
	}
	if e := rec.Entries()[0]; e.Status != cmdlog.Stopped {
		t.Fatalf("after the stream ended got %+v, want stopped", e)
	}
	_ = rc.Close()
	if !stream.closed {
		t.Error("Close didn't reach the stream")
	}

	// Closed while open: stopped.
	rec = cmdlog.New(10)
	rc, _ = Recorded(&stubK8s{logs: &logStream{Reader: strings.NewReader("")}}, rec).StreamLogs(ctx, "shop", "api-0", LogOptions{Previous: true})
	if got := rec.Entries()[0].Command; got != "kubectl logs api-0 -n shop --previous" {
		t.Fatalf("got %q", got)
	}
	_ = rc.Close()
	if e := rec.Entries()[0]; e.Status != cmdlog.Stopped {
		t.Fatalf("got %+v, want stopped", e)
	}

	// Carrying on from a time.
	rec = cmdlog.New(10)
	rc, _ = Recorded(&stubK8s{logs: &logStream{Reader: strings.NewReader("")}}, rec).StreamLogs(ctx, "shop", "api-0",
		LogOptions{Container: "app", Since: time.Date(2026, 12, 11, 11, 0, 8, 0, time.FixedZone("CET", 3600))})
	if got := rec.Entries()[0].Command; got != "kubectl logs api-0 -n shop -c app -f --since-time=2026-12-11T10:00:08Z" {
		t.Fatalf("got %q", got)
	}
	_ = rc.Close()

	// Failing to open: failed.
	rec = cmdlog.New(10)
	if _, err := Recorded(&stubK8s{err: errors.New("container not found")}, rec).StreamLogs(ctx, "shop", "api-0", LogOptions{}); err == nil {
		t.Fatal("want the error")
	}
	if e := rec.Entries()[0]; e.Status != cmdlog.Failed {
		t.Fatalf("got %+v, want failed", e)
	}
}

func TestRecordedExposesItsRecorder(t *testing.T) {
	rec := cmdlog.New(1)
	src, ok := Recorded(&stubK8s{}, rec).(cmdlog.Source)
	if !ok || src.CommandRecorder() != rec {
		t.Fatal("the recorded service should be a cmdlog.Source for its recorder")
	}
}

func TestRecordedAPIResourcesLearnsClusterScope(t *testing.T) {
	rec := cmdlog.New(10)
	svc := Recorded(&stubK8s{}, rec)
	_, _ = svc.APIResources(context.Background())
	_, _ = svc.Table(context.Background(), "example.com", "v1", "gadgets", "", "", "")
	_, _ = svc.Table(context.Background(), "example.com", "v1", "widgets", "", "", "")
	want := []string{"kubectl api-resources", "kubectl get gadgets.example.com", "kubectl get widgets.example.com -A"}
	if got := commands(rec); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("recorded %q, want %q", got, want)
	}
}
