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

// Info ...
func (c *Cluster) Info(ctx context.Context) (*domain.ClusterInfo, error) {

	clusterInfo, err := c.k8sSvc.ClusterInfo(context.Background())
	if err != nil {
		return nil, err
	}

	ci := &domain.ClusterInfo{
		CurrentContext:    clusterInfo.CurrentContext,
		ClusterName:       clusterInfo.ClusterName,
		APIServerURL:      clusterInfo.APIServerURL,
		K8sVersion:        clusterInfo.K8sVersion,
		User:              clusterInfo.User,
		SelectedNamespace: clusterInfo.SelectedNamespace,
	}

	return ci, nil
}
