package service

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/tools/clientcmd/api"
)

func TestClusterInfoErrors(t *testing.T) {

	ks := &K8sSvc{currentContext: "dev", rawCfg: api.Config{
		Contexts: map[string]*api.Context{"other": {Cluster: "c"}},
	}}
	_, err := ks.ClusterInfo()
	mustContain(t, err, `current context "dev" not found in kubeconfig`)

	ks.rawCfg.Contexts["dev"] = &api.Context{Cluster: "gone"}
	_, err = ks.ClusterInfo()
	mustContain(t, err, `cluster "gone" not found in kubeconfig`)
}

func TestServerVersionBadJSON(t *testing.T) {
	svc, api := newTestSvc(t)
	api.handle("/version", "not json")
	_, err := svc.ServerVersion(context.Background())
	mustContain(t, err, "failed to decode server version")
}

func TestDescribePod(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/api/v1/namespaces/web/pods/web-0", v1.Pod{
		TypeMeta:   typeMeta("Pod"),
		ObjectMeta: metav1.ObjectMeta{Name: "web-0", Namespace: "web"},
		Spec:       v1.PodSpec{NodeName: "node-1", Containers: []v1.Container{{Name: "app", Image: "nginx:1.27"}}},
		Status:     v1.PodStatus{Phase: v1.PodRunning},
	})
	api.handle("/api/v1/namespaces/web/events", v1.EventList{TypeMeta: typeMeta("EventList")})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	out, err := svc.Describe(ctx, "", "v1", "pods", "Pod", "web", "web-0")
	if err != nil {
		t.Fatalf("Describe() error = %v", err)
	}
	for _, want := range []string{"Name:", "web-0", "Node:", "node-1", "nginx:1.27"} {
		if !strings.Contains(out, want) {
			t.Errorf("describe output missing %q:\n%s", want, out)
		}
	}
}

func TestDescribeDeadlines(t *testing.T) {

	svc, _ := newTestSvc(t)

	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := svc.Describe(expired, "", "v1", "pods", "Pod", "web", "web-0"); err != context.DeadlineExceeded {
		t.Errorf("Describe(expired) error = %v, want DeadlineExceeded", err)
	}

	// A cancelled request returns at once, without waiting for the describer.
	cancelled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, err := svc.Describe(cancelled, "", "v1", "pods", "Pod", "web", "web-0"); err != context.Canceled {
		t.Errorf("Describe(cancelled) error = %v, want Canceled", err)
	}
}

func TestStreamLogs(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/api/v1/namespaces/web/pods/web-0/log", "line 1\nline 2\n")

	tests := []struct {
		name string
		opts LogOptions
		want map[string]string
	}{
		{"follow the tail", LogOptions{Container: "app", Timestamps: true, TailLines: 500},
			map[string]string{"container": "app", "follow": "true", "timestamps": "true", "tailLines": "500", "previous": ""}},
		{"previous instance doesn't follow", LogOptions{Container: "app", Previous: true},
			map[string]string{"follow": "", "previous": "true", "tailLines": "", "sinceTime": ""}},
		{"carry on from a time", LogOptions{Container: "app", Since: time.Date(2026, 12, 11, 10, 0, 8, 0, time.UTC)},
			map[string]string{"follow": "true", "sinceTime": "2026-12-11T10:00:08Z", "tailLines": ""}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			rc, err := svc.StreamLogs(context.Background(), "web", "web-0", tt.opts)
			if err != nil {
				t.Fatalf("StreamLogs() error = %v", err)
			}
			body, _ := io.ReadAll(rc)
			_ = rc.Close()

			if string(body) != "line 1\nline 2\n" {
				t.Errorf("body = %q", body)
			}

			q := api.lastRequest("/api/v1/namespaces/web/pods/web-0/log").URL.Query()
			for k, v := range tt.want {
				if got := q.Get(k); got != v {
					t.Errorf("query %s = %q, want %q", k, got, v)
				}
			}
		})
	}
}

func TestPodContainersMissingPod(t *testing.T) {
	svc, _ := newTestSvc(t)
	_, err := svc.PodContainers(context.Background(), "web", "gone")
	mustContain(t, err, "failed to get pod")
}

func TestWorkloadSelectorKinds(t *testing.T) {

	svc, api := newTestSvc(t)
	sel := &metav1.LabelSelector{MatchLabels: map[string]string{"app": "x"}}
	apps := metav1.TypeMeta{APIVersion: "apps/v1"}

	api.handle("/apis/apps/v1/namespaces/web/statefulsets/x", appsv1.StatefulSet{TypeMeta: apps, Spec: appsv1.StatefulSetSpec{Selector: sel}})
	api.handle("/apis/apps/v1/namespaces/web/daemonsets/x", appsv1.DaemonSet{TypeMeta: apps, Spec: appsv1.DaemonSetSpec{Selector: sel}})
	api.handle("/apis/apps/v1/namespaces/web/replicasets/x", appsv1.ReplicaSet{TypeMeta: apps, Spec: appsv1.ReplicaSetSpec{Selector: sel}})
	api.handle("/apis/batch/v1/namespaces/web/jobs/x", batchv1.Job{TypeMeta: metav1.TypeMeta{APIVersion: "batch/v1"}, Spec: batchv1.JobSpec{Selector: sel}})

	for _, k := range []struct{ group, kind string }{
		{"apps", "StatefulSet"}, {"apps", "DaemonSet"}, {"apps", "ReplicaSet"}, {"batch", "Job"},
	} {
		got, err := svc.WorkloadSelector(context.Background(), k.group, k.kind, "web", "x")
		if err != nil || got != "app=x" {
			t.Errorf("WorkloadSelector(%s) = %q, %v; want app=x", k.kind, got, err)
		}
	}

	api.handle("/apis/apps/v1/namespaces/web/deployments/bad", appsv1.Deployment{TypeMeta: apps, Spec: appsv1.DeploymentSpec{
		Selector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "app", Operator: "Bogus"}}},
	}})
	_, err := svc.WorkloadSelector(context.Background(), "apps", "Deployment", "web", "bad")
	mustContain(t, err, "invalid selector on Deployment")
}

func TestNodeStatsErrors(t *testing.T) {

	node := v1.Node{TypeMeta: typeMeta("Node")}
	pods := v1.PodList{TypeMeta: typeMeta("PodList")}

	tests := []struct {
		name       string
		pods       interface{}
		metrics    interface{}
		stats      interface{}
		wantErr    string
		wantMetric string
		wantDisk   string
	}{
		{name: "pods can't be listed", pods: nil, wantErr: "failed to list pods on node"},
		{name: "bad metrics JSON", pods: pods, metrics: "nope", stats: "nope", wantMetric: "failed to decode node metrics", wantDisk: "failed to decode kubelet stats"},
		{name: "bad cpu", pods: pods, metrics: `{"usage":{"cpu":"lots","memory":"1Gi"}}`, wantMetric: "bad cpu metric", wantDisk: "kubelet stats unavailable"},
		{name: "bad memory", pods: pods, metrics: `{"usage":{"cpu":"1","memory":"heaps"}}`, wantMetric: "bad memory metric"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			svc, api := newTestSvc(t)
			api.handle("/api/v1/nodes/n1", node)
			if tt.pods != nil {
				api.handle("/api/v1/pods", tt.pods)
			}
			if tt.metrics != nil {
				api.handle("/apis/metrics.k8s.io/v1beta1/nodes/n1", tt.metrics)
			}
			if tt.stats != nil {
				api.handle("/api/v1/nodes/n1/proxy/stats/summary", tt.stats)
			}

			st, err := svc.NodeStats(context.Background(), "n1")
			if tt.wantErr != "" {
				mustContain(t, err, tt.wantErr)
				return
			}
			if err != nil {
				t.Fatalf("NodeStats() error = %v", err)
			}
			if tt.wantMetric != "" {
				mustContain(t, st.MetricsErr, tt.wantMetric)
			}
			if tt.wantDisk != "" {
				mustContain(t, st.DiskErr, tt.wantDisk)
			}
		})
	}
}

func TestResolveServicePortErrors(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/api/v1/namespaces/web/services/api", v1.Service{
		TypeMeta: typeMeta("Service"),
		Spec: v1.ServiceSpec{
			Selector: map[string]string{"app": "api"},
			Ports:    []v1.ServicePort{{Port: 80, TargetPort: intstr.FromString("grpc")}},
		},
	})

	// Pods can't be listed.
	_, _, err := svc.ResolveServicePort(context.Background(), "web", "api", 80)
	mustContain(t, err, "failed to list service pods")

	// The ready pod has no port with the service's target name.
	api.handle("/api/v1/namespaces/web/pods", v1.PodList{TypeMeta: typeMeta("PodList"), Items: []v1.Pod{readyPod("api-0", v1.PodRunning, true)}})
	_, _, err = svc.ResolveServicePort(context.Background(), "web", "api", 80)
	mustContain(t, err, `pod api-0 has no container port named "grpc"`)
}

// freePort returns a local TCP port that is free right now.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

func TestPortForwardUpgradeFails(t *testing.T) {

	// The fake API server can't upgrade the connection, so the forward must fail rather than hang.
	svc, _ := newTestSvc(t)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ready := false
	err := svc.PortForward(ctx, "web", "web-0", freePort(t), 80, func() { ready = true })
	if err == nil {
		t.Fatal("PortForward() error = nil, want an upgrade failure")
	}
	if ready {
		t.Error("ready called although the forward never started")
	}
}

func TestExecUpgradeFails(t *testing.T) {

	svc, _ := newTestSvc(t)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	sizes := make(chan TerminalSize)
	close(sizes)

	err := svc.Exec(ctx, "web", "web-0", "app", []string{"sh"}, strings.NewReader(""), io.Discard, sizes)
	if err == nil {
		t.Fatal("Exec() error = nil, want an upgrade failure")
	}
}
