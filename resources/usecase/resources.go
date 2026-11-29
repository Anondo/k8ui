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

// List returns the kubectl-get style table for kind matching query.
func (r *Resources) List(ctx context.Context, kind domain.Kind, query domain.Query) (*domain.Table, error) {

	td, err := r.k8sSvc.Table(ctx, kind.Group, kind.Version, kind.Resource, query.Namespace, query.FieldSelector, query.LabelSelector)
	if err != nil {
		return nil, err
	}

	// Across namespaces the server omits NAMESPACE, so add it like `kubectl get -A` does.
	withNamespace := query.Namespace == "" && hasNamespacedRows(td.Rows)

	tbl := &domain.Table{Headers: td.Headers}
	if withNamespace {
		tbl.Headers = append([]string{"NAMESPACE"}, td.Headers...)
	}

	for _, row := range td.Rows {
		cells := row.Cells
		if withNamespace {
			cells = append([]string{row.Namespace}, cells...)
		}
		tbl.Rows = append(tbl.Rows, domain.Row{Namespace: row.Namespace, Name: row.Name, Cells: cells})
	}

	return tbl, nil
}

// hasNamespacedRows reports whether any row belongs to a namespace.
func hasNamespacedRows(rows []service.TableRowData) bool {
	for _, row := range rows {
		if row.Namespace != "" {
			return true
		}
	}
	return false
}

// Describe returns `kubectl describe` output for one object.
func (r *Resources) Describe(ctx context.Context, kind domain.Kind, namespace, name string) (string, error) {
	return r.k8sSvc.Describe(ctx, kind.Group, kind.Kind, namespace, name)
}
