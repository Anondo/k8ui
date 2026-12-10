package usecase

import (
	"context"
	"io"

	"github.com/Anondo/k8ui/internal/service"
)

// fakeK8s is a service.K8sService whose methods are set per test; an unset method panics (via the nil embedded interface).
type fakeK8s struct {
	service.K8sService

	table              func(ctx context.Context, group, version, resource, namespace, fieldSelector, labelSelector string) (*service.TableData, error)
	watchTable         func(ctx context.Context, group, version, resource, namespace, fieldSelector, labelSelector string, from *service.TableData, onEvent func(service.TableEvent)) error
	describe           func(ctx context.Context, group, version, resource, kind, namespace, name string) (string, error)
	apiResources       func(ctx context.Context) ([]service.APIResourceData, error)
	podMetrics         func(ctx context.Context, namespace, labelSelector string) (map[string]service.PodMetric, error)
	get                func(ctx context.Context, group, version, resource, namespace, name string) ([]byte, error)
	delete             func(ctx context.Context, group, version, resource, namespace, name string) error
	list               func(ctx context.Context, group, version, resource, namespace, fieldSelector string) ([]byte, error)
	evict              func(ctx context.Context, namespace, pod string) error
	replace            func(ctx context.Context, group, version, resource, namespace, name string, object []byte, dryRun bool) error
	patch              func(ctx context.Context, group, version, resource, namespace, name, subresource string, patch []byte) error
	nodeStats          func(ctx context.Context, name string) (*service.NodeStats, error)
	podContainers      func(ctx context.Context, namespace, pod string) ([]service.ContainerData, error)
	streamLogs         func(ctx context.Context, namespace, pod string, opts service.LogOptions) (io.ReadCloser, error)
	workloadSelector   func(ctx context.Context, group, kind, namespace, name string) (string, error)
	secret             func(ctx context.Context, namespace, name string) (*service.KeyData, error)
	configMap          func(ctx context.Context, namespace, name string) (*service.KeyData, error)
	podPorts           func(ctx context.Context, namespace, pod string) ([]service.PortData, error)
	servicePorts       func(ctx context.Context, namespace, svc string) ([]service.PortData, error)
	resolveServicePort func(ctx context.Context, namespace, svc string, port int32) (string, int, error)
	portForward        func(ctx context.Context, namespace, pod string, local, remote int, ready func()) error
	exec               func(ctx context.Context, namespace, pod, container string, cmd []string, stdin io.Reader, stdout io.Writer, sizes <-chan service.TerminalSize) error
}

func (f *fakeK8s) Table(ctx context.Context, group, version, resource, namespace, fieldSelector, labelSelector string) (*service.TableData, error) {
	return f.table(ctx, group, version, resource, namespace, fieldSelector, labelSelector)
}

func (f *fakeK8s) WatchTable(ctx context.Context, group, version, resource, namespace, fieldSelector, labelSelector string, from *service.TableData, onEvent func(service.TableEvent)) error {
	return f.watchTable(ctx, group, version, resource, namespace, fieldSelector, labelSelector, from, onEvent)
}

func (f *fakeK8s) Describe(ctx context.Context, group, version, resource, kind, namespace, name string) (string, error) {
	return f.describe(ctx, group, version, resource, kind, namespace, name)
}

func (f *fakeK8s) PodMetrics(ctx context.Context, namespace, labelSelector string) (map[string]service.PodMetric, error) {
	return f.podMetrics(ctx, namespace, labelSelector)
}

func (f *fakeK8s) APIResources(ctx context.Context) ([]service.APIResourceData, error) {
	return f.apiResources(ctx)
}

func (f *fakeK8s) Get(ctx context.Context, group, version, resource, namespace, name string) ([]byte, error) {
	return f.get(ctx, group, version, resource, namespace, name)
}

func (f *fakeK8s) Delete(ctx context.Context, group, version, resource, namespace, name string) error {
	return f.delete(ctx, group, version, resource, namespace, name)
}

func (f *fakeK8s) List(ctx context.Context, group, version, resource, namespace, fieldSelector string) ([]byte, error) {
	return f.list(ctx, group, version, resource, namespace, fieldSelector)
}

func (f *fakeK8s) Replace(ctx context.Context, group, version, resource, namespace, name string, object []byte, dryRun bool) error {
	return f.replace(ctx, group, version, resource, namespace, name, object, dryRun)
}

func (f *fakeK8s) Evict(ctx context.Context, namespace, pod string) error {
	return f.evict(ctx, namespace, pod)
}

func (f *fakeK8s) Patch(ctx context.Context, group, version, resource, namespace, name, subresource string, patch []byte) error {
	return f.patch(ctx, group, version, resource, namespace, name, subresource, patch)
}

func (f *fakeK8s) NodeStats(ctx context.Context, name string) (*service.NodeStats, error) {
	return f.nodeStats(ctx, name)
}

func (f *fakeK8s) PodContainers(ctx context.Context, namespace, pod string) ([]service.ContainerData, error) {
	return f.podContainers(ctx, namespace, pod)
}

func (f *fakeK8s) StreamLogs(ctx context.Context, namespace, pod string, opts service.LogOptions) (io.ReadCloser, error) {
	return f.streamLogs(ctx, namespace, pod, opts)
}

func (f *fakeK8s) WorkloadSelector(ctx context.Context, group, kind, namespace, name string) (string, error) {
	return f.workloadSelector(ctx, group, kind, namespace, name)
}

func (f *fakeK8s) Secret(ctx context.Context, namespace, name string) (*service.KeyData, error) {
	return f.secret(ctx, namespace, name)
}

func (f *fakeK8s) ConfigMap(ctx context.Context, namespace, name string) (*service.KeyData, error) {
	return f.configMap(ctx, namespace, name)
}

func (f *fakeK8s) PodPorts(ctx context.Context, namespace, pod string) ([]service.PortData, error) {
	return f.podPorts(ctx, namespace, pod)
}

func (f *fakeK8s) ServicePorts(ctx context.Context, namespace, svc string) ([]service.PortData, error) {
	return f.servicePorts(ctx, namespace, svc)
}

func (f *fakeK8s) ResolveServicePort(ctx context.Context, namespace, svc string, port int32) (string, int, error) {
	return f.resolveServicePort(ctx, namespace, svc, port)
}

func (f *fakeK8s) PortForward(ctx context.Context, namespace, pod string, local, remote int, ready func()) error {
	return f.portForward(ctx, namespace, pod, local, remote, ready)
}

func (f *fakeK8s) Exec(ctx context.Context, namespace, pod, container string, cmd []string, stdin io.Reader, stdout io.Writer, sizes <-chan service.TerminalSize) error {
	return f.exec(ctx, namespace, pod, container, cmd, stdin, stdout, sizes)
}
