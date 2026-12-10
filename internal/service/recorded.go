package service

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Anondo/k8ui/internal/cmdlog"
)

// recorded wraps a K8sService, recording the kubectl command equivalent to each cluster call.
type recorded struct {
	K8sService
	rec *cmdlog.Recorder
}

// Recorded returns svc recording its cluster calls as kubectl commands in rec; local reads (kubeconfig) aren't recorded.
func Recorded(svc K8sService, rec *cmdlog.Recorder) K8sService {
	return &recorded{K8sService: svc, rec: rec}
}

// CommandRecorder returns the recorder, for cmdlog.Group.
func (r *recorded) CommandRecorder() *cmdlog.Recorder {
	return r.rec
}

// begin records cmd unless ctx is covered by a grouped command.
func (r *recorded) begin(ctx context.Context, cmd string, long bool) func(error) {
	if cmdlog.Grouped(ctx) {
		return func(error) {}
	}
	return r.rec.Begin(cmd, long)
}

// kind lowercases a Kind for describe and friends, e.g. "deployment".
func kind(k string) string {
	return strings.ToLower(k)
}

func (r *recorded) ServerVersion(ctx context.Context) (string, error) {
	end := r.begin(ctx, cmdlog.Kubectl("version"), false)
	v, err := r.K8sService.ServerVersion(ctx)
	end(err)
	return v, err
}

func (r *recorded) Table(ctx context.Context, group, version, resource, namespace, fieldSelector, labelSelector string) (*TableData, error) {
	end := r.begin(ctx, cmdlog.Kubectl("get", cmdlog.Resource(group, resource), cmdlog.Scope(resource, namespace), cmdlog.Selectors(labelSelector, fieldSelector)), false)
	td, err := r.K8sService.Table(ctx, group, version, resource, namespace, fieldSelector, labelSelector)
	end(err)
	return td, err
}

func (r *recorded) WatchTable(ctx context.Context, group, version, resource, namespace, fieldSelector, labelSelector string, from *TableData, onEvent func(TableEvent)) error {
	end := r.begin(ctx, cmdlog.Kubectl("get", cmdlog.Resource(group, resource), cmdlog.Scope(resource, namespace), cmdlog.Selectors(labelSelector, fieldSelector), "--watch-only"), true)
	err := r.K8sService.WatchTable(ctx, group, version, resource, namespace, fieldSelector, labelSelector, from, onEvent)
	end(err)
	return err
}

func (r *recorded) Describe(ctx context.Context, group, version, resource, k, namespace, name string) (string, error) {
	end := r.begin(ctx, cmdlog.Kubectl("describe", cmdlog.Resource(group, kind(k)), name, cmdlog.Namespace(namespace)), false)
	out, err := r.K8sService.Describe(ctx, group, version, resource, k, namespace, name)
	end(err)
	return out, err
}

func (r *recorded) APIResources(ctx context.Context) ([]APIResourceData, error) {
	end := r.begin(ctx, cmdlog.Kubectl("api-resources"), false)
	rs, err := r.K8sService.APIResources(ctx)
	end(err)
	for _, res := range rs {
		if !res.Namespaced {
			cmdlog.ClusterScoped(res.Resource)
		}
	}
	return rs, err
}

func (r *recorded) PodMetrics(ctx context.Context, namespace, labelSelector string) (map[string]PodMetric, error) {
	end := r.begin(ctx, cmdlog.Kubectl("top", "pods", cmdlog.Scope("pods", namespace), cmdlog.Selectors(labelSelector, "")), false)
	m, err := r.K8sService.PodMetrics(ctx, namespace, labelSelector)
	end(err)
	return m, err
}

func (r *recorded) Get(ctx context.Context, group, version, resource, namespace, name string) ([]byte, error) {
	end := r.begin(ctx, cmdlog.Kubectl("get", cmdlog.Resource(group, resource), name, cmdlog.Namespace(namespace), "-o", "json"), false)
	b, err := r.K8sService.Get(ctx, group, version, resource, namespace, name)
	end(err)
	return b, err
}

func (r *recorded) List(ctx context.Context, group, version, resource, namespace, fieldSelector string) ([]byte, error) {
	end := r.begin(ctx, cmdlog.Kubectl("get", cmdlog.Resource(group, resource), cmdlog.Scope(resource, namespace), cmdlog.Selectors("", fieldSelector), "-o", "json"), false)
	b, err := r.K8sService.List(ctx, group, version, resource, namespace, fieldSelector)
	end(err)
	return b, err
}

func (r *recorded) Delete(ctx context.Context, group, version, resource, namespace, name string) error {
	end := r.begin(ctx, cmdlog.Kubectl("delete", cmdlog.Resource(group, resource), name, cmdlog.Namespace(namespace)), false)
	err := r.K8sService.Delete(ctx, group, version, resource, namespace, name)
	end(err)
	return err
}

func (r *recorded) Patch(ctx context.Context, group, version, resource, namespace, name, subresource string, patch []byte) error {
	var sub []string
	if subresource != "" {
		sub = []string{"--subresource", subresource}
	}
	end := r.begin(ctx, cmdlog.Kubectl("patch", cmdlog.Resource(group, resource), name, cmdlog.Namespace(namespace), sub, "--type", "merge", "-p", string(patch)), false)
	err := r.K8sService.Patch(ctx, group, version, resource, namespace, name, subresource, patch)
	end(err)
	return err
}

func (r *recorded) Evict(ctx context.Context, namespace, pod string) error {
	end := r.begin(ctx, cmdlog.Kubectl("create", "--raw", resourcePath("", "v1", "pods", namespace)+"/"+pod+"/eviction", "-f", "-"), false)
	err := r.K8sService.Evict(ctx, namespace, pod)
	end(err)
	return err
}

func (r *recorded) Replace(ctx context.Context, group, version, resource, namespace, name string, object []byte, dryRun bool) error {
	var dry string
	if dryRun {
		dry = "--dry-run=server"
	}
	end := r.begin(ctx, cmdlog.Kubectl("replace", "-f", "-", dry), false)
	err := r.K8sService.Replace(ctx, group, version, resource, namespace, name, object, dryRun)
	end(err)
	return err
}

func (r *recorded) NodeStats(ctx context.Context, name string) (*NodeStats, error) {
	endDescribe := r.begin(ctx, cmdlog.Kubectl("describe", "node", name), false)
	endTop := r.begin(ctx, cmdlog.Kubectl("top", "node", name), false)
	st, err := r.K8sService.NodeStats(ctx, name)
	endDescribe(err)
	switch {
	case err != nil:
		endTop(err)
	default:
		endTop(st.MetricsErr)
	}
	return st, err
}

func (r *recorded) PodContainers(ctx context.Context, namespace, pod string) ([]ContainerData, error) {
	end := r.begin(ctx, cmdlog.Kubectl("get", "pod", pod, "-n", namespace), false)
	cs, err := r.K8sService.PodContainers(ctx, namespace, pod)
	end(err)
	return cs, err
}

func (r *recorded) StreamLogs(ctx context.Context, namespace, pod string, opts LogOptions) (io.ReadCloser, error) {

	args := []string{"logs", pod, "-n", namespace}
	if opts.Container != "" {
		args = append(args, "-c", opts.Container)
	}
	if opts.Previous {
		args = append(args, "--previous")
	} else {
		args = append(args, "-f")
	}
	if opts.Timestamps {
		args = append(args, "--timestamps")
	}
	if opts.TailLines > 0 {
		args = append(args, "--tail="+strconv.FormatInt(opts.TailLines, 10))
	}
	if !opts.Since.IsZero() {
		args = append(args, "--since-time="+opts.Since.UTC().Format(time.RFC3339))
	}

	end := r.begin(ctx, cmdlog.Kubectl(args), true)
	rc, err := r.K8sService.StreamLogs(ctx, namespace, pod, opts)
	if err != nil {
		end(err)
		return nil, err
	}
	return &recordedStream{ReadCloser: rc, end: end}, nil
}

// recordedStream ends a recorded log command when the stream ends or is closed.
type recordedStream struct {
	io.ReadCloser
	end  func(error)
	once sync.Once
}

func (s *recordedStream) Read(p []byte) (int, error) {
	n, err := s.ReadCloser.Read(p)
	if err != nil {
		s.once.Do(func() { s.end(err) })
	}
	return n, err
}

func (s *recordedStream) Close() error {
	err := s.ReadCloser.Close()
	s.once.Do(func() { s.end(nil) })
	return err
}

func (r *recorded) WorkloadSelector(ctx context.Context, group, k, namespace, name string) (string, error) {
	end := r.begin(ctx, cmdlog.Kubectl("get", kind(k), name, "-n", namespace), false)
	sel, err := r.K8sService.WorkloadSelector(ctx, group, k, namespace, name)
	end(err)
	return sel, err
}

func (r *recorded) Secret(ctx context.Context, namespace, name string) (*KeyData, error) {
	end := r.begin(ctx, cmdlog.Kubectl("get", "secret", name, "-n", namespace, "-o", "yaml"), false)
	kd, err := r.K8sService.Secret(ctx, namespace, name)
	end(err)
	return kd, err
}

func (r *recorded) ConfigMap(ctx context.Context, namespace, name string) (*KeyData, error) {
	end := r.begin(ctx, cmdlog.Kubectl("get", "configmap", name, "-n", namespace, "-o", "yaml"), false)
	kd, err := r.K8sService.ConfigMap(ctx, namespace, name)
	end(err)
	return kd, err
}

func (r *recorded) PodPorts(ctx context.Context, namespace, pod string) ([]PortData, error) {
	end := r.begin(ctx, cmdlog.Kubectl("get", "pod", pod, "-n", namespace), false)
	ps, err := r.K8sService.PodPorts(ctx, namespace, pod)
	end(err)
	return ps, err
}

func (r *recorded) ServicePorts(ctx context.Context, namespace, svc string) ([]PortData, error) {
	end := r.begin(ctx, cmdlog.Kubectl("get", "service", svc, "-n", namespace), false)
	ps, err := r.K8sService.ServicePorts(ctx, namespace, svc)
	end(err)
	return ps, err
}

func (r *recorded) ResolveServicePort(ctx context.Context, namespace, svc string, servicePort int32) (string, int, error) {
	end := r.begin(ctx, cmdlog.Kubectl("get", "service", svc, "-n", namespace), false)
	pod, port, err := r.K8sService.ResolveServicePort(ctx, namespace, svc, servicePort)
	end(err)
	return pod, port, err
}

func (r *recorded) PortForward(ctx context.Context, namespace, pod string, local, remote int, ready func()) error {
	end := r.begin(ctx, cmdlog.Kubectl("port-forward", "pod/"+pod, fmt.Sprintf("%d:%d", local, remote), "-n", namespace), true)
	err := r.K8sService.PortForward(ctx, namespace, pod, local, remote, ready)
	end(err)
	return err
}

func (r *recorded) Exec(ctx context.Context, namespace, pod, container string, cmd []string, stdin io.Reader, stdout io.Writer, sizes <-chan TerminalSize) error {
	var c []string
	if container != "" {
		c = []string{"-c", container}
	}
	end := r.begin(ctx, cmdlog.Kubectl("exec", "-it", pod, "-n", namespace, c, "--", cmd), true)
	err := r.K8sService.Exec(ctx, namespace, pod, container, cmd, stdin, stdout, sizes)
	end(err)
	return err
}
