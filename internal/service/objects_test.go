package service

import (
	"context"
	"reflect"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func typeMeta(kind string) metav1.TypeMeta { return metav1.TypeMeta{Kind: kind, APIVersion: "v1"} }

func TestSecret(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/api/v1/namespaces/web/secrets/db", v1.Secret{
		TypeMeta: typeMeta("Secret"),
		Type:     v1.SecretTypeOpaque,
		Data:     map[string][]byte{"user": []byte("admin"), "password": []byte("hunter2")},
	})

	got, err := svc.Secret(context.Background(), "web", "db")
	if err != nil {
		t.Fatalf("Secret() error = %v", err)
	}

	want := &KeyData{Type: "Opaque", Entries: []KeyDataEntry{
		{Key: "password", Value: []byte("hunter2")}, // base64-decoded, sorted by key
		{Key: "user", Value: []byte("admin")},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Secret() = %+v, want %+v", got, want)
	}

	_, err = svc.Secret(context.Background(), "web", "missing")
	mustContain(t, err, "failed to get secret")
	if !apierrors.IsNotFound(err) {
		t.Errorf("Secret(missing) error = %v, want it to stay a NotFound", err)
	}
}

func TestConfigMapMergesBinaryData(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/api/v1/namespaces/web/configmaps/cfg", v1.ConfigMap{
		TypeMeta:   typeMeta("ConfigMap"),
		Data:       map[string]string{"z.conf": "z", "a.conf": "a"},
		BinaryData: map[string][]byte{"m.bin": {0, 1, 2}},
	})

	got, err := svc.ConfigMap(context.Background(), "web", "cfg")
	if err != nil {
		t.Fatalf("ConfigMap() error = %v", err)
	}

	want := &KeyData{Entries: []KeyDataEntry{
		{Key: "a.conf", Value: []byte("a")},
		{Key: "m.bin", Value: []byte{0, 1, 2}},
		{Key: "z.conf", Value: []byte("z")},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ConfigMap() = %+v, want %+v", got, want)
	}

	_, err = svc.ConfigMap(context.Background(), "web", "missing")
	mustContain(t, err, "failed to get configmap")
	if !apierrors.IsNotFound(err) {
		t.Errorf("ConfigMap(missing) error = %v, want it to stay a NotFound", err)
	}
}

func TestPodContainers(t *testing.T) {

	pod := v1.Pod{
		TypeMeta:   typeMeta("Pod"),
		ObjectMeta: metav1.ObjectMeta{Name: "web-0"},
		Spec: v1.PodSpec{
			InitContainers: []v1.Container{{Name: "migrate"}},
			Containers:     []v1.Container{{Name: "app"}, {Name: "sidecar"}},
		},
		Status: v1.PodStatus{
			InitContainerStatuses: []v1.ContainerStatus{
				{Name: "migrate", State: v1.ContainerState{Terminated: &v1.ContainerStateTerminated{Reason: "Completed", ExitCode: 0}}},
			},
			ContainerStatuses: []v1.ContainerStatus{
				{Name: "app", RestartCount: 4, State: v1.ContainerState{Waiting: &v1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}},
				{Name: "sidecar", State: v1.ContainerState{Running: &v1.ContainerStateRunning{}}},
			},
		},
	}

	tests := []struct {
		name        string
		annotations map[string]string
		wantDefault string
	}{
		{"first regular container by default", nil, "app"},
		{"annotation picks the default", map[string]string{defaultContainerAnnotation: "sidecar"}, "sidecar"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			svc, api := newTestSvc(t)
			p := pod
			p.Annotations = tt.annotations
			api.handle("/api/v1/namespaces/web/pods/web-0", p)

			got, err := svc.PodContainers(context.Background(), "web", "web-0")
			if err != nil {
				t.Fatalf("PodContainers() error = %v", err)
			}

			want := []ContainerData{
				{Name: "migrate", Init: true, State: "Terminated: Completed (exit 0)"},
				{Name: "app", State: "Waiting: CrashLoopBackOff", Restarts: 4},
				{Name: "sidecar", State: "Running"},
			}
			for i := range want {
				want[i].Default = want[i].Name == tt.wantDefault
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("PodContainers() =\n%+v\nwant\n%+v", got, want)
			}
		})
	}
}

func TestContainerState(t *testing.T) {

	tests := []struct {
		state v1.ContainerState
		want  string
	}{
		{v1.ContainerState{Running: &v1.ContainerStateRunning{}}, "Running"},
		{v1.ContainerState{Waiting: &v1.ContainerStateWaiting{Reason: "ImagePullBackOff"}}, "Waiting: ImagePullBackOff"},
		{v1.ContainerState{Terminated: &v1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137}}, "Terminated: OOMKilled (exit 137)"},
		{v1.ContainerState{}, "Unknown"},
	}

	for _, tt := range tests {
		if got := containerState(tt.state); got != tt.want {
			t.Errorf("containerState(%+v) = %q, want %q", tt.state, got, tt.want)
		}
	}
}

func TestWorkloadSelector(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/apis/apps/v1/namespaces/web/deployments/api", appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{Kind: "Deployment", APIVersion: "apps/v1"},
		Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{
			MatchLabels: map[string]string{"tier": "backend", "app": "api"},
			MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: "track", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"canary"}},
			},
		}},
	})

	got, err := svc.WorkloadSelector(context.Background(), "apps", "Deployment", "web", "api")
	if err != nil || got != "app=api,tier=backend,track notin (canary)" {
		t.Errorf("WorkloadSelector() = %q, %v", got, err)
	}

	_, err = svc.WorkloadSelector(context.Background(), "apps", "StatefulSet", "web", "missing")
	mustContain(t, err, "failed to get StatefulSet")

	_, err = svc.WorkloadSelector(context.Background(), "batch", "CronJob", "web", "nightly")
	mustContain(t, err, "CronJob does not own pods")
}

func TestPodAndServicePorts(t *testing.T) {

	svc, api := newTestSvc(t)
	api.handle("/api/v1/namespaces/web/pods/web-0", v1.Pod{
		TypeMeta: typeMeta("Pod"),
		Spec: v1.PodSpec{Containers: []v1.Container{
			{Name: "app", Ports: []v1.ContainerPort{
				{Name: "http", ContainerPort: 8080}, // protocol defaults to TCP
				{Name: "dns", ContainerPort: 53, Protocol: v1.ProtocolUDP},
			}},
			{Name: "metrics", Ports: []v1.ContainerPort{{ContainerPort: 9090, Protocol: v1.ProtocolTCP}}},
		}},
	})
	api.handle("/api/v1/namespaces/web/services/api", v1.Service{
		TypeMeta: typeMeta("Service"),
		Spec: v1.ServiceSpec{Ports: []v1.ServicePort{
			{Name: "http", Port: 80, TargetPort: intstr.FromString("http")},
			{Name: "grpc", Port: 9000, TargetPort: intstr.FromInt32(9000), Protocol: v1.ProtocolTCP},
			{Name: "sctp", Port: 7, Protocol: v1.ProtocolSCTP},
		}},
	})

	pods, err := svc.PodPorts(context.Background(), "web", "web-0")
	wantPods := []PortData{{Name: "http", Port: 8080, Container: "app"}, {Port: 9090, Container: "metrics"}}
	if err != nil || !reflect.DeepEqual(pods, wantPods) {
		t.Errorf("PodPorts() = %+v, %v; want %+v (TCP only)", pods, err, wantPods)
	}

	svcs, err := svc.ServicePorts(context.Background(), "web", "api")
	wantSvcs := []PortData{{Name: "http", Port: 80, Target: "http"}, {Name: "grpc", Port: 9000, Target: "9000"}}
	if err != nil || !reflect.DeepEqual(svcs, wantSvcs) {
		t.Errorf("ServicePorts() = %+v, %v; want %+v (TCP only)", svcs, err, wantSvcs)
	}

	_, err = svc.PodPorts(context.Background(), "web", "missing")
	mustContain(t, err, "failed to get pod")
	_, err = svc.ServicePorts(context.Background(), "web", "missing")
	mustContain(t, err, "failed to get service")
}

// readyPod returns a pod with the given readiness and a named container port.
func readyPod(name string, phase v1.PodPhase, ready bool) v1.Pod {
	status := v1.ConditionFalse
	if ready {
		status = v1.ConditionTrue
	}
	return v1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       v1.PodSpec{Containers: []v1.Container{{Name: "app", Ports: []v1.ContainerPort{{Name: "http", ContainerPort: 8080}}}}},
		Status:     v1.PodStatus{Phase: phase, Conditions: []v1.PodCondition{{Type: v1.PodReady, Status: status}}},
	}
}

func TestResolveServicePort(t *testing.T) {

	svc, api := newTestSvc(t)

	api.handle("/api/v1/namespaces/web/services/api", v1.Service{
		TypeMeta: typeMeta("Service"),
		Spec: v1.ServiceSpec{
			Selector: map[string]string{"app": "api"},
			Ports: []v1.ServicePort{
				{Name: "http", Port: 80, TargetPort: intstr.FromString("http")},
				{Name: "raw", Port: 81},
			},
		},
	})
	api.handle("/api/v1/namespaces/web/services/headless", v1.Service{
		TypeMeta: typeMeta("Service"),
		Spec:     v1.ServiceSpec{Ports: []v1.ServicePort{{Port: 80}}},
	})

	podList := func(pods ...v1.Pod) v1.PodList {
		return v1.PodList{TypeMeta: typeMeta("PodList"), Items: pods}
	}

	// Unordered on purpose: the first ready pod by name wins.
	api.handle("/api/v1/namespaces/web/pods", podList(
		readyPod("api-c", v1.PodRunning, true),
		readyPod("api-a", v1.PodRunning, false),
		readyPod("api-b", v1.PodRunning, true),
	))

	pod, port, err := svc.ResolveServicePort(context.Background(), "web", "api", 80)
	if err != nil || pod != "api-b" || port != 8080 {
		t.Errorf("ResolveServicePort(80) = %s, %d, %v; want api-b, 8080", pod, port, err)
	}
	if sel := api.lastRequest("/api/v1/namespaces/web/pods").URL.Query().Get("labelSelector"); sel != "app=api" {
		t.Errorf("pods listed with labelSelector %q, want app=api", sel)
	}

	// No targetPort: it defaults to the service port.
	if _, port, err := svc.ResolveServicePort(context.Background(), "web", "api", 81); err != nil || port != 81 {
		t.Errorf("ResolveServicePort(81) port = %d, %v; want 81", port, err)
	}

	_, _, err = svc.ResolveServicePort(context.Background(), "web", "api", 443)
	mustContain(t, err, "service api has no port 443")

	_, _, err = svc.ResolveServicePort(context.Background(), "web", "headless", 80)
	mustContain(t, err, "has no selector")

	_, _, err = svc.ResolveServicePort(context.Background(), "web", "missing", 80)
	mustContain(t, err, "failed to get service")

	api.handle("/api/v1/namespaces/web/pods", podList(readyPod("api-a", v1.PodPending, false)))
	_, _, err = svc.ResolveServicePort(context.Background(), "web", "api", 80)
	mustContain(t, err, "service api has no ready pods")
}

func TestContainerPortFor(t *testing.T) {

	pod := &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "web-0"},
		Spec: v1.PodSpec{Containers: []v1.Container{
			{Name: "a", Ports: []v1.ContainerPort{{Name: "http", ContainerPort: 8080}}},
			{Name: "b", Ports: []v1.ContainerPort{{Name: "metrics", ContainerPort: 9090}}},
		}},
	}

	tests := []struct {
		name    string
		sp      v1.ServicePort
		want    int
		wantErr string
	}{
		{"numeric target", v1.ServicePort{Port: 80, TargetPort: intstr.FromInt32(3000)}, 3000, ""},
		{"unset target defaults to port", v1.ServicePort{Port: 80}, 80, ""},
		{"named target in second container", v1.ServicePort{Port: 80, TargetPort: intstr.FromString("metrics")}, 9090, ""},
		{"unknown name", v1.ServicePort{Port: 80, TargetPort: intstr.FromString("grpc")}, 0, `pod web-0 has no container port named "grpc"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := containerPortFor(pod, &tt.sp)
			if tt.wantErr != "" {
				mustContain(t, err, tt.wantErr)
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("containerPortFor() = %d, %v; want %d", got, err, tt.want)
			}
		})
	}
}

func TestPodReady(t *testing.T) {

	terminating := readyPod("x", v1.PodRunning, true)
	now := metav1.Now()
	terminating.DeletionTimestamp = &now

	noCondition := readyPod("x", v1.PodRunning, true)
	noCondition.Status.Conditions = nil

	tests := []struct {
		name string
		pod  v1.Pod
		want bool
	}{
		{"running and ready", readyPod("x", v1.PodRunning, true), true},
		{"running, not ready", readyPod("x", v1.PodRunning, false), false},
		{"pending", readyPod("x", v1.PodPending, true), false},
		{"terminating", terminating, false},
		{"no Ready condition", noCondition, false},
	}

	for _, tt := range tests {
		if got := podReady(&tt.pod); got != tt.want {
			t.Errorf("%s: podReady() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestIsTCP(t *testing.T) {
	for p, want := range map[v1.Protocol]bool{"": true, v1.ProtocolTCP: true, v1.ProtocolUDP: false, v1.ProtocolSCTP: false} {
		if got := isTCP(p); got != want {
			t.Errorf("isTCP(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestNodeStats(t *testing.T) {

	svc, api := newTestSvc(t)

	api.handle("/api/v1/nodes/node-1", v1.Node{
		TypeMeta: typeMeta("Node"),
		Spec:     v1.NodeSpec{Unschedulable: true},
		Status: v1.NodeStatus{
			Conditions: []v1.NodeCondition{{Type: v1.NodeReady, Status: v1.ConditionTrue}},
			NodeInfo:   v1.NodeSystemInfo{KubeletVersion: "v1.31.2"},
			Allocatable: v1.ResourceList{
				v1.ResourceCPU:    resource.MustParse("4"),
				v1.ResourceMemory: resource.MustParse("8Gi"),
				v1.ResourcePods:   resource.MustParse("110"),
			},
			Capacity: v1.ResourceList{v1.ResourceEphemeralStorage: resource.MustParse("50Gi")},
		},
	})

	container := func(req, lim string) v1.Container {
		return v1.Container{Name: "c", Resources: v1.ResourceRequirements{
			Requests: v1.ResourceList{v1.ResourceCPU: resource.MustParse(req), v1.ResourceMemory: resource.MustParse("256Mi")},
			Limits:   v1.ResourceList{v1.ResourceCPU: resource.MustParse(lim), v1.ResourceMemory: resource.MustParse("512Mi")},
		}}
	}
	api.handle("/api/v1/pods", v1.PodList{TypeMeta: typeMeta("PodList"), Items: []v1.Pod{
		{Spec: v1.PodSpec{Containers: []v1.Container{container("250m", "500m")}}},
		{Spec: v1.PodSpec{Containers: []v1.Container{container("750m", "1")}}},
	}})

	api.handle("/apis/metrics.k8s.io/v1beta1/nodes/node-1", map[string]interface{}{
		"usage": map[string]string{"cpu": "1500m", "memory": "2Gi"},
	})
	api.handle("/api/v1/nodes/node-1/proxy/stats/summary", `{"node":{"fs":{"capacityBytes":1000,"usedBytes":250}}}`)

	got, err := svc.NodeStats(context.Background(), "node-1")
	if err != nil {
		t.Fatalf("NodeStats() error = %v", err)
	}

	want := &NodeStats{
		Ready:          true,
		Schedulable:    false,
		KubeletVersion: "v1.31.2",
		CPU:            ResourceStats{Total: 4000, Requests: 1000, Limits: 1500, Used: 1500},
		Memory:         ResourceStats{Total: 8 << 30, Requests: 512 << 20, Limits: 1 << 30, Used: 2 << 30},
		Pods:           ResourceStats{Total: 110, Used: 2},
		Disk:           ResourceStats{Total: 1000, Used: 250}, // the kubelet's numbers replace capacity
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("NodeStats() =\n%+v\nwant\n%+v", got, want)
	}

	sel := api.lastRequest("/api/v1/pods").URL.Query().Get("fieldSelector")
	if sel != "spec.nodeName=node-1,status.phase!=Succeeded,status.phase!=Failed" {
		t.Errorf("pods listed with fieldSelector %q", sel)
	}
}

func TestNodeStatsWithoutMetricsOrDisk(t *testing.T) {

	svc, api := newTestSvc(t)

	api.handle("/api/v1/nodes/node-1", v1.Node{
		TypeMeta: typeMeta("Node"),
		Status: v1.NodeStatus{
			Conditions: []v1.NodeCondition{{Type: v1.NodeReady, Status: v1.ConditionFalse}},
			Capacity:   v1.ResourceList{v1.ResourceEphemeralStorage: resource.MustParse("1Ki")},
		},
	})
	api.handle("/api/v1/pods", v1.PodList{TypeMeta: typeMeta("PodList")})
	api.handle("/api/v1/nodes/node-1/proxy/stats/summary", `{"node":{"fs":{}}}`)
	// No metrics-server route: it 404s.

	got, err := svc.NodeStats(context.Background(), "node-1")
	if err != nil {
		t.Fatalf("NodeStats() error = %v", err)
	}

	if got.Ready || !got.Schedulable {
		t.Errorf("Ready, Schedulable = %v, %v; want false, true", got.Ready, got.Schedulable)
	}
	if got.CPU.Used != -1 || got.Memory.Used != -1 {
		t.Errorf("CPU/Memory Used = %d/%d, want -1 when metrics are unavailable", got.CPU.Used, got.Memory.Used)
	}
	mustContain(t, got.MetricsErr, "metrics-server not installed")

	if got.Disk.Total != 1024 || got.Disk.Used != -1 {
		t.Errorf("Disk = %+v, want capacity from the node and Used -1", got.Disk)
	}
	mustContain(t, got.DiskErr, "kubelet reported no filesystem stats")
}

func TestNodeStatsMissingNode(t *testing.T) {
	svc, _ := newTestSvc(t)
	_, err := svc.NodeStats(context.Background(), "gone")
	mustContain(t, err, "failed to get node")
}

func TestNodeReady(t *testing.T) {

	cond := func(typ v1.NodeConditionType, s v1.ConditionStatus) *v1.Node {
		return &v1.Node{Status: v1.NodeStatus{Conditions: []v1.NodeCondition{
			{Type: v1.NodeMemoryPressure, Status: v1.ConditionFalse},
			{Type: typ, Status: s},
		}}}
	}

	if !nodeReady(cond(v1.NodeReady, v1.ConditionTrue)) {
		t.Error("Ready=True should be ready")
	}
	if nodeReady(cond(v1.NodeReady, v1.ConditionUnknown)) {
		t.Error("Ready=Unknown should not be ready")
	}
	if nodeReady(cond(v1.NodeDiskPressure, v1.ConditionTrue)) {
		t.Error("a node without a Ready condition should not be ready")
	}
}
