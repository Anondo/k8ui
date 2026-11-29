package usecase

import (
	"context"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
)

// Resources ...
type Resources struct {
	k8sSvc service.K8sService
}

// NewResources ...
func NewResources(ksvc service.K8sService) domain.ResourceUsecase {
	return &Resources{
		k8sSvc: ksvc,
	}
}

// List returns the kubectl-get style table for kind in namespace ("" for cluster-scoped).
func (r *Resources) List(ctx context.Context, kind domain.Kind, namespace string) (*domain.Table, error) {

	td, err := r.k8sSvc.Table(ctx, kind.Group, kind.Version, kind.Resource, namespace)
	if err != nil {
		return nil, err
	}

	tbl := &domain.Table{Headers: td.Headers}
	for _, row := range td.Rows {
		tbl.Rows = append(tbl.Rows, domain.Row{Namespace: row.Namespace, Name: row.Name, Cells: row.Cells})
	}

	return tbl, nil
}

// Describe returns `kubectl describe` output for one object.
func (r *Resources) Describe(ctx context.Context, kind domain.Kind, namespace, name string) (string, error) {
	return r.k8sSvc.Describe(ctx, kind.Group, kind.Kind, namespace, name)
}
