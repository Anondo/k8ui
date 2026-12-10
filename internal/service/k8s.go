package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/version"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/kubectl/pkg/describe"
)

// tableAccept asks the API server for kubectl-get style tables, falling back to plain JSON.
const tableAccept = "application/json;as=Table;v=v1;g=meta.k8s.io,application/json;as=Table;v=v1beta1;g=meta.k8s.io,application/json"

// K8sSvc ...
type K8sSvc struct {
	rawCfg         api.Config
	currentContext string
	namespace      string
	restCfg        *rest.Config
	clientSet      *kubernetes.Clientset
}

// Options overrides kubeconfig resolution; empty fields use kubectl defaults.
type Options struct {
	Kubeconfig string
	Context    string
	Namespace  string
}

// ClusterData ...
type ClusterData struct {
	CurrentContext    string
	ClusterName       string
	APIServerURL      string
	User              string
	SelectedNamespace string
}

// TableData is a kubectl-get style listing (default columns only).
type TableData struct {
	Headers         []string
	Rows            []TableRowData
	ResourceVersion string // the list's version: WatchTable follows changes from here

	columns []int // which of the server's columns are shown, for rows that come later from a watch
}

// TableEvent is one change to a watched listing.
type TableEvent struct {
	Type            string // "ADDED", "MODIFIED" or "DELETED"
	Row             TableRowData
	ResourceVersion string // the object's version after the change
}

// TableRowData is one listed object with its display cells.
type TableRowData struct {
	Namespace string
	Name      string
	Cells     []string
	Created   time.Time     // the object's creationTimestamp, zero if the row didn't carry it
	Resources *PodResources // a pod's summed requests and limits; nil for other kinds
	Event     *EventData    // what an event says; nil for other kinds
}

// PodResources are a pod's requests and limits as kubectl describe sums them: millicores and bytes, 0 when unset.
type PodResources struct {
	CPURequest, CPULimit, MemRequest, MemLimit int64
}

// K8sService ...
type K8sService interface {
	ClusterInfo() (*ClusterData, error)
	Contexts() []ContextData
	ServerVersion(context.Context) (string, error)
	Table(ctx context.Context, group, version, resource, namespace, fieldSelector, labelSelector string) (*TableData, error)
	WatchTable(ctx context.Context, group, version, resource, namespace, fieldSelector, labelSelector string, from *TableData, onEvent func(TableEvent)) error
	Describe(ctx context.Context, group, version, resource, kind, namespace, name string) (string, error)
	APIResources(ctx context.Context) ([]APIResourceData, error)
	PodMetrics(ctx context.Context, namespace, labelSelector string) (map[string]PodMetric, error)
	Get(ctx context.Context, group, version, resource, namespace, name string) ([]byte, error)
	List(ctx context.Context, group, version, resource, namespace, fieldSelector string) ([]byte, error)
	Delete(ctx context.Context, group, version, resource, namespace, name string) error
	Patch(ctx context.Context, group, version, resource, namespace, name, subresource string, patch []byte) error
	Evict(ctx context.Context, namespace, pod string) error
	Replace(ctx context.Context, group, version, resource, namespace, name string, object []byte, dryRun bool) error
	NodeStats(ctx context.Context, name string) (*NodeStats, error)
	PodContainers(ctx context.Context, namespace, pod string) ([]ContainerData, error)
	StreamLogs(ctx context.Context, namespace, pod string, opts LogOptions) (io.ReadCloser, error)
	WorkloadSelector(ctx context.Context, group, kind, namespace, name string) (string, error)
	Secret(ctx context.Context, namespace, name string) (*KeyData, error)
	ConfigMap(ctx context.Context, namespace, name string) (*KeyData, error)
	PodPorts(ctx context.Context, namespace, pod string) ([]PortData, error)
	ServicePorts(ctx context.Context, namespace, service string) ([]PortData, error)
	ResolveServicePort(ctx context.Context, namespace, service string, servicePort int32) (string, int, error)
	PortForward(ctx context.Context, namespace, pod string, local, remote int, ready func()) error
	Exec(ctx context.Context, namespace, pod, container string, cmd []string, stdin io.Reader, stdout io.Writer, sizes <-chan TerminalSize) error
}

// kubeconfigFiles lists the kubeconfig files that were read: --kubeconfig, else those of $KUBECONFIG or ~/.kube/config that exist.
func kubeconfigFiles(rules *clientcmd.ClientConfigLoadingRules) []string {

	if rules.ExplicitPath != "" {
		return []string{rules.ExplicitPath}
	}

	var found []string
	for _, f := range rules.Precedence {
		if _, err := os.Stat(f); err == nil {
			found = append(found, f)
		}
	}
	return found
}

// noContextsError says that no context was found: in which files, or that there's no kubeconfig at all and how to get one.
func noContextsError(rules *clientcmd.ClientConfigLoadingRules) error {

	if files := kubeconfigFiles(rules); len(files) > 0 {
		return fmt.Errorf("no contexts in %s: add one, or point --kubeconfig or $KUBECONFIG at a kubeconfig that has one", strings.Join(files, ", "))
	}

	return fmt.Errorf("no kubeconfig found (looked in $KUBECONFIG and %s): create one, e.g. with your cloud's get-credentials command or kind create cluster, or point --kubeconfig at one", clientcmd.RecommendedHomeFile)
}

// contextNames is the kubeconfig's context names for a hint, e.g. "<dev|prod>"; long lists are cut.
func contextNames(cfg api.Config) string {

	names := make([]string, 0, len(cfg.Contexts))
	for name := range cfg.Contexts {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) > 5 {
		names = append(names[:5], "…")
	}
	return "<" + strings.Join(names, "|") + ">"
}

// NewK8s ...
func NewK8s(opts Options) (K8sService, error) {

	ks := &K8sSvc{}

	// Resolve like kubectl: --kubeconfig, else $KUBECONFIG (merged), else ~/.kube/config.
	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	if opts.Kubeconfig != "" {
		loadingRules.ExplicitPath = opts.Kubeconfig
	}

	overrides := &clientcmd.ConfigOverrides{CurrentContext: opts.Context}
	if opts.Namespace != "" {
		overrides.Context.Namespace = opts.Namespace
	}

	clientConfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, overrides)

	rawCfg, err := clientConfig.RawConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to load raw kubeconfig: %v", err)
	}

	if len(rawCfg.Contexts) == 0 {
		return nil, noContextsError(loadingRules)
	}

	ks.rawCfg = rawCfg

	// Effective context: --context override, else current-context.
	ks.currentContext = rawCfg.CurrentContext
	if opts.Context != "" {
		ks.currentContext = opts.Context
	}
	if ks.currentContext == "" {
		return nil, fmt.Errorf("%s sets no current context: pick one with --context %s, or run kubectl config use-context %s",
			strings.Join(kubeconfigFiles(loadingRules), ", "), contextNames(rawCfg), contextNames(rawCfg))
	}

	// client-go reports a context with a missing cluster/user only as "no configuration has been provided";
	// say what's actually wrong.
	if c, ok := rawCfg.Contexts[ks.currentContext]; ok {
		if _, ok := rawCfg.Clusters[c.Cluster]; !ok {
			return nil, fmt.Errorf("context %q refers to cluster %q, which isn't in the kubeconfig", ks.currentContext, c.Cluster)
		}
		if _, ok := rawCfg.AuthInfos[c.AuthInfo]; c.AuthInfo != "" && !ok {
			return nil, fmt.Errorf("context %q refers to user %q, which isn't in the kubeconfig", ks.currentContext, c.AuthInfo)
		}
	}

	// Effective namespace: --namespace, else context's namespace, else "default".
	ns, _, err := clientConfig.Namespace()
	if err != nil {
		return nil, fmt.Errorf("failed to resolve namespace: %v", err)
	}
	ks.namespace = ns

	restCfg, err := clientConfig.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to build rest config: %v", err)
	}

	// API deprecation warnings are printed to stderr, which would corrupt the TUI.
	restCfg.WarningHandler = rest.NoWarnings{}

	// client-go allows 5 requests a second by default; a screen opening its lists and watches makes ~20.
	// These are kubectl's limits.
	if restCfg.QPS == 0 {
		restCfg.QPS, restCfg.Burst = 50, 300
	}

	ks.restCfg = restCfg

	clientset, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create clientset: %v", err)
	}

	ks.clientSet = clientset

	return ks, nil
}

// ClusterInfo returns cluster details from the local kubeconfig (no network call).
func (ks *K8sSvc) ClusterInfo() (*ClusterData, error) {

	currentCtxName := ks.currentContext
	ctxCfg, ok := ks.rawCfg.Contexts[currentCtxName]
	if !ok {
		return nil, fmt.Errorf("current context %q not found in kubeconfig", currentCtxName)
	}

	clusterCfg, ok := ks.rawCfg.Clusters[ctxCfg.Cluster]
	if !ok {
		return nil, fmt.Errorf("cluster %q not found in kubeconfig", ctxCfg.Cluster)
	}

	cd := &ClusterData{
		CurrentContext:    currentCtxName,
		ClusterName:       ctxCfg.Cluster,
		APIServerURL:      clusterCfg.Server,
		User:              ctxCfg.AuthInfo,
		SelectedNamespace: ks.namespace,
	}

	return cd, nil
}

// ContextData is one kubeconfig context.
type ContextData struct {
	Name      string
	Cluster   string
	User      string
	Namespace string
	Current   bool // the context k8ui is using
}

// Contexts lists the kubeconfig's contexts by name, marking the one in use (no network call).
func (ks *K8sSvc) Contexts() []ContextData {

	names := make([]string, 0, len(ks.rawCfg.Contexts))
	for name := range ks.rawCfg.Contexts {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]ContextData, 0, len(names))
	for _, name := range names {
		c := ks.rawCfg.Contexts[name]
		out = append(out, ContextData{
			Name:      name,
			Cluster:   c.Cluster,
			User:      c.AuthInfo,
			Namespace: c.Namespace,
			Current:   name == ks.currentContext,
		})
	}

	return out
}

// ServerVersion fetches the API server version, honouring ctx deadlines.
func (ks *K8sSvc) ServerVersion(ctx context.Context) (string, error) {

	body, err := ks.clientSet.Discovery().RESTClient().Get().AbsPath("/version").Do(ctx).Raw()
	if err != nil {
		return "", fmt.Errorf("failed to get server version: %v", err)
	}

	var info version.Info
	if err := json.Unmarshal(body, &info); err != nil {
		return "", fmt.Errorf("failed to decode server version: %v", err)
	}

	return info.String(), nil
}

// Table lists a resource as the server-side table `kubectl get` shows; namespace "" means all/cluster-scoped.
func (ks *K8sSvc) Table(ctx context.Context, group, version, resource, namespace, fieldSelector, labelSelector string) (*TableData, error) {

	req := ks.clientSet.Discovery().RESTClient().Get().
		AbsPath(resourcePath(group, version, resource, namespace)).
		SetHeader("Accept", tableAccept).
		Param("includeObject", includeObject(group, resource))

	if fieldSelector != "" {
		req = req.Param("fieldSelector", fieldSelector)
	}
	if labelSelector != "" {
		req = req.Param("labelSelector", labelSelector)
	}

	body, err := req.Do(ctx).Raw()
	if err != nil {
		return nil, fmt.Errorf("failed to list %s: %w", resource, statusError(body, err))
	}

	var tbl metav1.Table
	if err := json.Unmarshal(body, &tbl); err != nil {
		return nil, fmt.Errorf("failed to decode %s table: %v", resource, err)
	}

	if len(tbl.ColumnDefinitions) == 0 {
		return nil, fmt.Errorf("server did not return a table for %s", resource)
	}

	td := &TableData{ResourceVersion: tbl.ResourceVersion}
	td.columns, td.Headers = defaultColumns(tbl.ColumnDefinitions)

	for _, r := range tbl.Rows {
		row, _ := tableRow(r, td.columns)
		td.Rows = append(td.Rows, row)
	}

	return td, nil
}

// includeObject asks for whole pods in table rows, for their requests and limits; other kinds need only metadata.
func includeObject(group, resource string) string {
	if group == "" && (resource == "pods" || resource == "events") {
		return "Object"
	}
	return "Metadata"
}

// defaultColumns picks kubectl's default (non -o wide) columns, the priority-0 ones, returning their
// positions and headers.
func defaultColumns(defs []metav1.TableColumnDefinition) ([]int, []string) {

	var cols []int
	var headers []string
	for i, c := range defs {
		if c.Priority == 0 {
			cols = append(cols, i)
			headers = append(headers, strings.ToUpper(c.Name))
		}
	}

	return cols, headers
}

// tableRow converts one server table row, keeping the columns cols; it also returns the object's version.
func tableRow(r metav1.TableRow, cols []int) (TableRowData, string) {

	cells := make([]string, 0, len(cols))
	for _, i := range cols {
		cell := ""
		if i < len(r.Cells) {
			cell = formatCell(r.Cells[i])
		}
		cells = append(cells, cell)
	}

	// Rows carry object metadata by default; fall back to the first cell for the name.
	var obj rowObject
	if json.Unmarshal(r.Object.Raw, &obj) != nil {
		obj = rowObject{} // an object whose spec isn't a pod's shape: its metadata alone
		var m struct {
			Kind     string  `json:"kind"`
			Metadata rowMeta `json:"metadata"`
		}
		_ = json.Unmarshal(r.Object.Raw, &m)
		obj.Kind, obj.Metadata = m.Kind, m.Metadata
	}
	meta := obj.Metadata
	if meta.Name == "" && len(cells) > 0 {
		meta.Name = cells[0]
	}

	row := TableRowData{Namespace: meta.Namespace, Name: meta.Name, Cells: cells, Created: meta.CreationTimestamp.Time}
	switch obj.Kind {
	case "Pod":
		row.Resources = podResourcesOf(obj.Spec, obj.Status)
	case "Event":
		row.Event = eventData(r.Object.Raw)
	}
	return row, meta.ResourceVersion
}

// rowObject is the part of a row's object a table uses, read in one pass: the rest (e.g. managedFields) is skipped.
type rowObject struct {
	Kind     string     `json:"kind"`
	Metadata rowMeta    `json:"metadata"`
	Spec     *podSpec   `json:"spec"`   // a pod's resources; only Metadata objects, pods and events are asked for
	Status   *podStatus `json:"status"` // likewise
}

// rowMeta is the metadata a table row keeps.
type rowMeta struct {
	Namespace         string      `json:"namespace"`
	Name              string      `json:"name"`
	CreationTimestamp metav1.Time `json:"creationTimestamp"`
	ResourceVersion   string      `json:"resourceVersion"`
}

// WatchTable follows changes to a listing made by Table, from its version, calling onEvent with each
// changed row in the same columns (as kubectl get -w does). It returns nil when ctx ends or the server
// closes the watch (it does every half hour or so: watch again from the last version). Errors wrap the
// API error; a version too old to watch from is apierrors.IsResourceExpired or IsGone: list again.
func (ks *K8sSvc) WatchTable(ctx context.Context, group, version, resource, namespace, fieldSelector, labelSelector string, from *TableData, onEvent func(TableEvent)) error {

	req := ks.clientSet.Discovery().RESTClient().Get().
		AbsPath(resourcePath(group, version, resource, namespace)).
		SetHeader("Accept", tableAccept).
		Param("includeObject", includeObject(group, resource)).
		Param("watch", "true").
		Param("resourceVersion", from.ResourceVersion)
	if fieldSelector != "" {
		req = req.Param("fieldSelector", fieldSelector)
	}
	if labelSelector != "" {
		req = req.Param("labelSelector", labelSelector)
	}

	stream, err := req.Stream(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("failed to watch %s: %w", resource, err)
	}
	defer func() { _ = stream.Close() }()

	cols := from.columns
	dec := json.NewDecoder(stream)

	for {
		var ev struct {
			Type   string          `json:"type"`
			Object json.RawMessage `json:"object"`
		}
		if err := dec.Decode(&ev); err != nil {
			if err == io.EOF || ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("watch of %s broke off: %w", resource, err)
		}

		switch ev.Type {
		case "ERROR":
			var status metav1.Status
			if err := json.Unmarshal(ev.Object, &status); err != nil {
				return fmt.Errorf("watch of %s failed: %s", resource, ev.Object)
			}
			return fmt.Errorf("watch of %s failed: %w", resource, apierrors.FromObject(&status))

		case "ADDED", "MODIFIED", "DELETED":
			var tbl metav1.Table
			if err := json.Unmarshal(ev.Object, &tbl); err != nil {
				return fmt.Errorf("failed to decode a %s change: %v", resource, err)
			}
			// Only the first event may repeat the column definitions.
			if len(tbl.ColumnDefinitions) > 0 {
				cols, _ = defaultColumns(tbl.ColumnDefinitions)
			}
			for _, r := range tbl.Rows {
				row, rv := tableRow(r, cols)
				onEvent(TableEvent{Type: ev.Type, Row: row, ResourceVersion: rv})
			}
		}
	}
}

// Describe returns `kubectl describe` output, bounded by ctx; kinds without a describer of their own (CRDs) get kubectl's generic one.
func (ks *K8sSvc) Describe(ctx context.Context, group, version, resource, kind, namespace, name string) (string, error) {

	cfg, err := deadlineConfig(ctx, ks.restCfg)
	if err != nil {
		return "", err
	}

	d, ok := describe.DescriberFor(schema.GroupKind{Group: group, Kind: kind}, cfg)
	if !ok && version != "" && resource != "" {
		scope := meta.RESTScopeRoot
		if namespace != "" {
			scope = meta.RESTScopeNamespace
		}
		d, ok = describe.GenericDescriberFor(&meta.RESTMapping{
			Resource:         schema.GroupVersionResource{Group: group, Version: version, Resource: resource},
			GroupVersionKind: schema.GroupVersionKind{Group: group, Version: version, Kind: kind},
			Scope:            scope,
		}, cfg)
	}
	if !ok {
		return "", fmt.Errorf("no describer available for %s", kind)
	}

	return inBackground(ctx, func() (string, error) {
		return d.Describe(namespace, name, describe.DescriberSettings{ShowEvents: true, ChunkSize: 500})
	})
}

// deadlineConfig copies cfg with ctx's deadline as its HTTP timeout, for clients that take no context.
func deadlineConfig(ctx context.Context, cfg *rest.Config) (*rest.Config, error) {
	cfg = rest.CopyConfig(cfg)
	if deadline, ok := ctx.Deadline(); ok {
		cfg.Timeout = time.Until(deadline)
		if cfg.Timeout <= 0 {
			return nil, ctx.Err()
		}
	}
	return cfg, nil
}

// inBackground runs f in the background so cancelling ctx (e.g. the user moved on) returns at once.
func inBackground[T any](ctx context.Context, f func() (T, error)) (T, error) {

	type result struct {
		v   T
		err error
	}

	done := make(chan result, 1)
	go func() {
		v, err := f()
		done <- result{v, err}
	}()

	select {
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	case r := <-done:
		return r.v, r.err
	}
}

// APIResourceData is one resource type the server offers, as `kubectl api-resources` lists it.
type APIResourceData struct {
	Group, Version, Resource, Kind string
	Namespaced                     bool
	ShortNames                     []string
	Verbs                          []string
}

// APIResources lists the listable resource types at their preferred versions; when some API groups fail, it returns the rest with an error naming them.
func (ks *K8sSvc) APIResources(ctx context.Context) ([]APIResourceData, error) {

	cfg, err := deadlineConfig(ctx, ks.restCfg)
	if err != nil {
		return nil, err
	}

	dc, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create discovery client: %v", err)
	}

	lists, err := inBackground(ctx, dc.ServerPreferredResources)

	var out []APIResourceData
	for _, list := range lists {
		gv, perr := schema.ParseGroupVersion(list.GroupVersion)
		if perr != nil {
			continue
		}
		for _, r := range list.APIResources {
			if strings.Contains(r.Name, "/") || !hasVerb(r.Verbs, "list") {
				continue // subresources, and what can't be listed
			}
			out = append(out, APIResourceData{
				Group: gv.Group, Version: gv.Version, Resource: r.Name, Kind: r.Kind,
				Namespaced: r.Namespaced, ShortNames: r.ShortNames, Verbs: r.Verbs,
			})
		}
	}

	switch {
	case err == nil:
		return out, nil
	case discovery.IsGroupDiscoveryFailedError(err) && len(out) > 0:
		return out, partialDiscoveryError(err)
	default:
		return nil, fmt.Errorf("failed to list resource types: %w", err)
	}
}

// partialDiscoveryError names the API groups that couldn't be listed, e.g. "metrics.k8s.io/v1beta1".
func partialDiscoveryError(err error) error {
	var failed *discovery.ErrGroupDiscoveryFailed
	if !errors.As(err, &failed) {
		return err
	}
	var groups []string
	for gv := range failed.Groups {
		groups = append(groups, gv.String())
	}
	sort.Strings(groups)
	return fmt.Errorf("couldn't list %s", strings.Join(groups, ", "))
}

// hasVerb reports whether verbs includes verb.
func hasVerb(verbs []string, verb string) bool {
	for _, v := range verbs {
		if v == verb {
			return true
		}
	}
	return false
}

// Get fetches one object as JSON; namespace "" for cluster-scoped kinds.
func (ks *K8sSvc) Get(ctx context.Context, group, version, resource, namespace, name string) ([]byte, error) {

	body, err := ks.clientSet.Discovery().RESTClient().Get().
		AbsPath(resourcePath(group, version, resource, namespace), name).
		Do(ctx).
		Raw()
	if err != nil {
		return nil, fmt.Errorf("failed to get %s %s: %w", resource, name, statusError(body, err))
	}

	return body, nil
}

// statusError rebuilds err from the API's Status in body, whose message (e.g. who may not do what) the raw client drops.
func statusError(body []byte, err error) error {
	var status metav1.Status
	if json.Unmarshal(body, &status) != nil || status.Kind != "Status" || status.Message == "" {
		return err
	}
	return &apierrors.StatusError{ErrStatus: status}
}

// List fetches every object of a resource as one JSON list (namespace "" for all namespaces), optionally
// narrowed by a field selector such as "spec.nodeName=node-1".
func (ks *K8sSvc) List(ctx context.Context, group, version, resource, namespace, fieldSelector string) ([]byte, error) {

	req := ks.clientSet.Discovery().RESTClient().Get().
		AbsPath(resourcePath(group, version, resource, namespace))
	if fieldSelector != "" {
		req = req.Param("fieldSelector", fieldSelector)
	}

	body, err := req.Do(ctx).Raw()
	if err != nil {
		return nil, fmt.Errorf("failed to list %s: %w", resource, statusError(body, err))
	}

	return body, nil
}

// Patch applies a JSON merge patch to an object, or to one of its subresources (e.g. "scale") when
// subresource is set. Errors wrap the API error, like Delete's.
func (ks *K8sSvc) Patch(ctx context.Context, group, version, resource, namespace, name, subresource string, patch []byte) error {

	err := ks.clientSet.Discovery().RESTClient().Patch(types.MergePatchType).
		AbsPath(resourcePath(group, version, resource, namespace), name, subresource).
		Body(patch).
		Do(ctx).
		Error()
	if err != nil {
		return fmt.Errorf("failed to patch %s %s: %w", resource, name, err)
	}

	return nil
}

// Evict asks the API server to evict a pod, as kubectl drain does: unlike deleting, an eviction is refused
// (429 Too Many Requests) while it would break a PodDisruptionBudget. Errors wrap the API error.
func (ks *K8sSvc) Evict(ctx context.Context, namespace, pod string) error {

	body, err := json.Marshal(map[string]interface{}{
		"apiVersion": "policy/v1",
		"kind":       "Eviction",
		"metadata":   map[string]string{"name": pod, "namespace": namespace},
	})
	if err != nil {
		return fmt.Errorf("failed to encode eviction: %v", err)
	}

	err = ks.clientSet.Discovery().RESTClient().Post().
		AbsPath(resourcePath("", "v1", "pods", namespace), pod, "eviction").
		SetHeader("Content-Type", "application/json").
		Body(body).
		Do(ctx).
		Error()
	if err != nil {
		return fmt.Errorf("failed to evict pod %s: %w", pod, err)
	}

	return nil
}

// Replace saves a whole object (JSON), like kubectl replace. The object's metadata.resourceVersion makes it
// fail with a conflict if the object changed since it was read. dryRun only validates it on the server
// (including admission webhooks) without saving. Errors wrap the API error.
func (ks *K8sSvc) Replace(ctx context.Context, group, version, resource, namespace, name string, object []byte, dryRun bool) error {

	req := ks.clientSet.Discovery().RESTClient().Put().
		AbsPath(resourcePath(group, version, resource, namespace), name).
		SetHeader("Content-Type", "application/json").
		Body(object)
	if dryRun {
		req = req.Param("dryRun", "All")
	}

	if err := req.Do(ctx).Error(); err != nil {
		return fmt.Errorf("failed to save %s %s: %w", resource, name, err)
	}

	return nil
}

// Delete deletes one object like kubectl delete: dependents (a Deployment's ReplicaSets and pods, a Job's
// pods) are garbage-collected in the background. Errors wrap the API error, so apierrors.IsForbidden etc. work.
func (ks *K8sSvc) Delete(ctx context.Context, group, version, resource, namespace, name string) error {

	policy := metav1.DeletePropagationBackground
	body, err := json.Marshal(metav1.DeleteOptions{PropagationPolicy: &policy})
	if err != nil {
		return fmt.Errorf("failed to encode delete options: %v", err)
	}

	err = ks.clientSet.Discovery().RESTClient().Delete().
		AbsPath(resourcePath(group, version, resource, namespace), name).
		SetHeader("Content-Type", "application/json").
		Body(body).
		Do(ctx).
		Error()
	if err != nil {
		return fmt.Errorf("failed to delete %s %s: %w", resource, name, err)
	}

	return nil
}

// resourcePath builds the REST path for a resource list.
func resourcePath(group, version, resource, namespace string) string {

	p := "/api/" + version
	if group != "" {
		p = "/apis/" + group + "/" + version
	}

	if namespace != "" {
		p += "/namespaces/" + namespace
	}

	return p + "/" + resource
}

// formatCell renders a table cell value; JSON numbers decode as float64, so print integers without decimals.
func formatCell(v interface{}) string {

	switch val := v.(type) {
	case nil:
		return ""
	case string:
		return val
	case float64:
		if val == math.Trunc(val) {
			return strconv.FormatInt(int64(val), 10)
		}
		return strconv.FormatFloat(val, 'f', -1, 64)
	default:
		return fmt.Sprint(val)
	}
}
