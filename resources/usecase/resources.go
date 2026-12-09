package usecase

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/cmdlog"
	"github.com/Anondo/k8ui/internal/service"
	"sigs.k8s.io/yaml"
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

	return toTable(td.Headers, td.Rows, query), nil
}

// toTable builds the listing shown for rows. Across namespaces the server omits NAMESPACE, so it's added
// like `kubectl get -A` does.
func toTable(headers []string, rows []service.TableRowData, query domain.Query) *domain.Table {

	withNamespace := query.Namespace == "" && hasNamespacedRows(rows)

	tbl := &domain.Table{Headers: headers}
	if withNamespace {
		tbl.Headers = append([]string{"NAMESPACE"}, headers...)
	}

	for _, row := range rows {
		cells := row.Cells
		if withNamespace {
			cells = append([]string{row.Namespace}, cells...)
		}
		tbl.Rows = append(tbl.Rows, domain.Row{Namespace: row.Namespace, Name: row.Name, Cells: cells, Created: row.Created})
	}

	return tbl
}

// redacted replaces secret values in YAML until the user reveals them.
const redacted = "••••••••"

// lastAppliedAnnotation holds the object as last applied with kubectl apply, which for Secrets includes their data.
const lastAppliedAnnotation = "kubectl.kubernetes.io/last-applied-configuration"

// YAML returns the object as `kubectl get -o yaml` shows it (without managedFields); redactSecretData masks Secret values.
func (r *Resources) YAML(ctx context.Context, kind domain.Kind, namespace, name string, redactSecretData bool) (string, error) {

	ctx, end := cmdlog.Group(ctx, r.k8sSvc, getYAML(kind, namespace, name), false)
	raw, err := r.k8sSvc.Get(ctx, kind.Group, kind.Version, kind.Resource, namespace, name)
	end(err)
	if err != nil {
		return "", err
	}

	return objectYAML(raw, kind, name, redactSecretData)
}

// getYAML is the kubectl command reading one object as YAML.
func getYAML(kind domain.Kind, namespace, name string) string {
	return cmdlog.Kubectl("get", cmdlog.Resource(kind.Group, kind.Resource), name, cmdlog.Namespace(namespace), "-o", "yaml")
}

// objectYAML converts an object from the API (JSON) to YAML, without managedFields; redactSecretData masks
// Secret values.
func objectYAML(raw []byte, kind domain.Kind, name string, redactSecretData bool) (string, error) {

	// UseNumber keeps integers exact (no float64 round trip, no 1e+06).
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	var obj map[string]interface{}
	if err := dec.Decode(&obj); err != nil {
		return "", fmt.Errorf("failed to decode %s %s: %v", kind.Kind, name, err)
	}

	if md, ok := obj["metadata"].(map[string]interface{}); ok {
		delete(md, "managedFields") // hidden by kubectl get -o yaml too; it's noise

		if redactSecretData && kind == domain.KindSecret {
			if ann, ok := md["annotations"].(map[string]interface{}); ok {
				if _, ok := ann[lastAppliedAnnotation]; ok {
					ann[lastAppliedAnnotation] = redacted
				}
			}
		}
	}

	if redactSecretData && kind == domain.KindSecret {
		for _, field := range []string{"data", "stringData"} {
			if m, ok := obj[field].(map[string]interface{}); ok {
				for k := range m {
					m[k] = redacted
				}
			}
		}
	}

	j, err := json.Marshal(obj)
	if err != nil {
		return "", fmt.Errorf("failed to encode %s %s: %v", kind.Kind, name, err)
	}

	y, err := yaml.JSONToYAML(j)
	if err != nil {
		return "", fmt.Errorf("failed to convert %s %s to YAML: %v", kind.Kind, name, err)
	}

	return string(y), nil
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
