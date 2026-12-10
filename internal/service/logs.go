package service

import (
	"context"
	"fmt"
	"io"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// defaultContainerAnnotation names the container kubectl logs/exec pick by default.
const defaultContainerAnnotation = "kubectl.kubernetes.io/default-container"

// ContainerData is one container of a pod with its current state.
type ContainerData struct {
	Name     string
	Init     bool
	State    string
	Restarts int32
	Default  bool
}

// LogOptions selects which log stream to open.
type LogOptions struct {
	Container  string
	Previous   bool
	Timestamps bool
	TailLines  int64
	Since      time.Time // only lines from then on; zero for no limit
}

// PodContainers lists a pod's init and regular containers, marking kubectl's default one.
func (ks *K8sSvc) PodContainers(ctx context.Context, namespace, pod string) ([]ContainerData, error) {

	p, err := ks.clientSet.CoreV1().Pods(namespace).Get(ctx, pod, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get pod: %v", err)
	}

	statuses := map[string]v1.ContainerStatus{}
	for _, cs := range append(p.Status.InitContainerStatuses, p.Status.ContainerStatuses...) {
		statuses[cs.Name] = cs
	}

	// Default: the annotated container, else the first regular one (as kubectl does).
	def := p.Annotations[defaultContainerAnnotation]
	if def == "" && len(p.Spec.Containers) > 0 {
		def = p.Spec.Containers[0].Name
	}

	var out []ContainerData
	add := func(c v1.Container, init bool) {
		cs := statuses[c.Name]
		out = append(out, ContainerData{
			Name:     c.Name,
			Init:     init,
			State:    containerState(cs.State),
			Restarts: cs.RestartCount,
			Default:  c.Name == def,
		})
	}

	for _, c := range p.Spec.InitContainers {
		add(c, true)
	}
	for _, c := range p.Spec.Containers {
		add(c, false)
	}

	return out, nil
}

// StreamLogs opens a container log stream; it follows new output unless Previous is set.
func (ks *K8sSvc) StreamLogs(ctx context.Context, namespace, pod string, opts LogOptions) (io.ReadCloser, error) {

	plo := &v1.PodLogOptions{
		Container:  opts.Container,
		Follow:     !opts.Previous, // a previous instance has terminated, so there's nothing to follow
		Previous:   opts.Previous,
		Timestamps: opts.Timestamps,
	}
	if opts.TailLines > 0 {
		plo.TailLines = &opts.TailLines
	}
	if !opts.Since.IsZero() {
		since := metav1.NewTime(opts.Since)
		plo.SinceTime = &since
	}

	return ks.clientSet.CoreV1().Pods(namespace).GetLogs(pod, plo).Stream(ctx)
}

// WorkloadSelector returns the label selector a workload uses to own its pods.
func (ks *K8sSvc) WorkloadSelector(ctx context.Context, group, kind, namespace, name string) (string, error) {

	var (
		sel *metav1.LabelSelector
		err error
	)

	apps, batch := ks.clientSet.AppsV1(), ks.clientSet.BatchV1()

	switch group + "/" + kind {
	case "apps/Deployment":
		d, e := apps.Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		err = e
		if err == nil {
			sel = d.Spec.Selector
		}
	case "apps/StatefulSet":
		s, e := apps.StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
		err = e
		if err == nil {
			sel = s.Spec.Selector
		}
	case "apps/DaemonSet":
		d, e := apps.DaemonSets(namespace).Get(ctx, name, metav1.GetOptions{})
		err = e
		if err == nil {
			sel = d.Spec.Selector
		}
	case "apps/ReplicaSet":
		r, e := apps.ReplicaSets(namespace).Get(ctx, name, metav1.GetOptions{})
		err = e
		if err == nil {
			sel = r.Spec.Selector
		}
	case "batch/Job":
		j, e := batch.Jobs(namespace).Get(ctx, name, metav1.GetOptions{})
		err = e
		if err == nil {
			sel = j.Spec.Selector
		}
	default:
		return "", fmt.Errorf("%s does not own pods", kind)
	}

	if err != nil {
		return "", fmt.Errorf("failed to get %s: %v", kind, err)
	}

	selector, err := metav1.LabelSelectorAsSelector(sel)
	if err != nil {
		return "", fmt.Errorf("invalid selector on %s: %v", kind, err)
	}

	return selector.String(), nil
}

// containerState renders a container state like kubectl: Running, Waiting: <reason>, Terminated: <reason> (exit N).
func containerState(s v1.ContainerState) string {
	switch {
	case s.Running != nil:
		return "Running"
	case s.Waiting != nil:
		return "Waiting: " + s.Waiting.Reason
	case s.Terminated != nil:
		return fmt.Sprintf("Terminated: %s (exit %d)", s.Terminated.Reason, s.Terminated.ExitCode)
	default:
		return "Unknown"
	}
}
