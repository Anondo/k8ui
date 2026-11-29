package usecase

import (
	"context"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
)

// Nodes ...
type Nodes struct {
	k8sSvc service.K8sService
}

// NewNodes ...
func NewNodes(ksvc service.K8sService) domain.NodeUsecase {
	return &Nodes{
		k8sSvc: ksvc,
	}
}

// Usage returns the node's health and resource use.
func (n *Nodes) Usage(ctx context.Context, name string) (*domain.NodeUsage, error) {

	st, err := n.k8sSvc.NodeStats(ctx, name)
	if err != nil {
		return nil, err
	}

	return &domain.NodeUsage{
		Ready:          st.Ready,
		Schedulable:    st.Schedulable,
		KubeletVersion: st.KubeletVersion,
		CPU:            toUsage(st.CPU),
		Memory:         toUsage(st.Memory),
		Pods:           toUsage(st.Pods),
		Disk:           toUsage(st.Disk),
		MetricsErr:     st.MetricsErr,
		DiskErr:        st.DiskErr,
	}, nil
}

// toUsage maps service stats to the domain type.
func toUsage(s service.ResourceStats) domain.ResourceUsage {
	return domain.ResourceUsage{Total: s.Total, Requests: s.Requests, Limits: s.Limits, Used: s.Used}
}
