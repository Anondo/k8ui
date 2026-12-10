package usecase

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/cmdlog"
	"github.com/Anondo/k8ui/internal/service"
	"sigs.k8s.io/yaml"
)

// Resources ...
type Resources struct {
	k8sSvc service.K8sService

	mu    sync.Mutex
	types []domain.APIResource // the last APIResources result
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
		r := domain.Row{Namespace: row.Namespace, Name: row.Name, Cells: cells, Created: row.Created}
		if res := row.Resources; res != nil {
			r.Resources = &domain.PodResources{CPURequest: res.CPURequest, CPULimit: res.CPULimit, MemRequest: res.MemRequest, MemLimit: res.MemLimit}
		}
		if e := row.Event; e != nil {
			o := e.Object
			r.Event = &domain.Event{
				Type: e.Type, Reason: e.Reason, Message: e.Message,
				Object: domain.EventObject{Kind: o.Kind, APIVersion: o.APIVersion, Namespace: o.Namespace, Name: o.Name, FieldPath: o.FieldPath},
				Count:  e.Count, First: e.First, Last: e.Last, Source: e.Source,
			}
		}
		tbl.Rows = append(tbl.Rows, r)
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
	return r.k8sSvc.Describe(ctx, kind.Group, kind.Version, kind.Resource, kind.Kind, namespace, name)
}

// APIResources lists the cluster's resource types; built-in ones k8ui already knows come back as those kinds.
func (r *Resources) APIResources(ctx context.Context) ([]domain.APIResource, error) {

	data, err := r.k8sSvc.APIResources(ctx)
	if len(data) == 0 {
		return nil, err
	}

	out := make([]domain.APIResource, 0, len(data))
	for _, d := range data {
		out = append(out, domain.APIResource{Kind: kindOf(d), Namespaced: d.Namespaced, ShortNames: d.ShortNames})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Kind, out[j].Kind
		if at, bt := strings.ToLower(a.Title), strings.ToLower(b.Title); at != bt {
			return at < bt
		}
		return a.Group < b.Group
	})

	r.mu.Lock()
	r.types = out
	r.mu.Unlock()

	return out, err
}

// PodMetrics returns live pod use from metrics-server; field selectors can't narrow it, so they're left out.
func (r *Resources) PodMetrics(ctx context.Context, query domain.Query) (map[string]domain.PodMetric, error) {
	m, err := r.k8sSvc.PodMetrics(ctx, query.Namespace, query.LabelSelector)
	if err != nil {
		return nil, err
	}
	out := make(map[string]domain.PodMetric, len(m))
	for k, v := range m {
		out[k] = domain.PodMetric{CPU: v.CPU, Memory: v.Memory}
	}
	return out, nil
}

// LastAPIResources returns the last APIResources result.
func (r *Resources) LastAPIResources() []domain.APIResource {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.types
}

// knownKinds are the kinds screens compare against, so a discovered one is replaced by its known value.
var knownKinds = append([]domain.Kind{domain.KindNode, domain.KindNamespace}, domain.NamespacedKinds...)

// kindOf makes a Kind of a discovered resource type.
func kindOf(d service.APIResourceData) domain.Kind {
	for _, k := range knownKinds {
		if k.Group == d.Group && k.Resource == d.Resource {
			return k
		}
	}
	return domain.Kind{
		Title: plural(d.Kind, d.Resource), Group: d.Group, Version: d.Version, Resource: d.Resource, Kind: d.Kind,
		NoDelete: !slices.Contains(d.Verbs, "delete"),
	}
}

// plural titles a resource like "NetworkPolicies" from its kind and plural name, else uses the plural name.
func plural(kind, resource string) string {
	lower := strings.ToLower(kind)
	switch {
	case resource == lower:
		return kind
	case resource == lower+"s", resource == lower+"es":
		return kind + resource[len(lower):]
	case strings.HasSuffix(lower, "y") && resource == lower[:len(lower)-1]+"ies":
		return kind[:len(kind)-1] + "ies"
	}
	return resource
}
