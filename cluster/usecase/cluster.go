package usecase

import (
	"context"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
)

// Cluster ...
type Cluster struct {
	k8sSvc service.K8sService
}

// NewCluster ...
func NewCluster(ksvc service.K8sService) domain.ClusterUsecase {
	return &Cluster{
		k8sSvc: ksvc,
	}
}

// Info returns cluster details from the local kubeconfig.
func (c *Cluster) Info() (*domain.ClusterInfo, error) {

	clusterInfo, err := c.k8sSvc.ClusterInfo()
	if err != nil {
		return nil, err
	}

	ci := &domain.ClusterInfo{
		CurrentContext:    clusterInfo.CurrentContext,
		ClusterName:       clusterInfo.ClusterName,
		APIServerURL:      clusterInfo.APIServerURL,
		User:              clusterInfo.User,
		SelectedNamespace: clusterInfo.SelectedNamespace,
	}

	return ci, nil
}

// Contexts lists the kubeconfig's contexts, marking the one in use.
func (c *Cluster) Contexts() []domain.ContextInfo {

	cs := c.k8sSvc.Contexts()

	out := make([]domain.ContextInfo, 0, len(cs))
	for _, x := range cs {
		out = append(out, domain.ContextInfo{Name: x.Name, Cluster: x.Cluster, User: x.User, Namespace: x.Namespace, Current: x.Current})
	}

	return out
}

// Version returns the API server version.
func (c *Cluster) Version(ctx context.Context) (string, error) {
	return c.k8sSvc.ServerVersion(ctx)
}
