package usecase

import (
	"context"
	"io"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
)

// Logs ...
type Logs struct {
	k8sSvc service.K8sService
}

// NewLogs ...
func NewLogs(ksvc service.K8sService) domain.LogsUsecase {
	return &Logs{
		k8sSvc: ksvc,
	}
}

// Containers lists the pod's containers (init first) with their state.
func (l *Logs) Containers(ctx context.Context, namespace, pod string) ([]domain.Container, error) {

	cs, err := l.k8sSvc.PodContainers(ctx, namespace, pod)
	if err != nil {
		return nil, err
	}

	out := make([]domain.Container, 0, len(cs))
	for _, c := range cs {
		out = append(out, domain.Container{Name: c.Name, Init: c.Init, State: c.State, Restarts: c.Restarts, Default: c.Default})
	}

	return out, nil
}

// Stream opens a container log stream.
func (l *Logs) Stream(ctx context.Context, namespace, pod string, opts domain.LogOptions) (io.ReadCloser, error) {
	return l.k8sSvc.StreamLogs(ctx, namespace, pod, service.LogOptions{
		Container:  opts.Container,
		Previous:   opts.Previous,
		Timestamps: opts.Timestamps,
		TailLines:  opts.TailLines,
	})
}

// PodSelector returns the label selector matching a workload's pods.
func (l *Logs) PodSelector(ctx context.Context, kind domain.Kind, namespace, name string) (string, error) {
	return l.k8sSvc.WorkloadSelector(ctx, kind.Group, kind.Kind, namespace, name)
}
