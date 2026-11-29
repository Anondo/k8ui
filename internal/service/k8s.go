package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	coordv1 "k8s.io/api/coordination/v1"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/version"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"
)

// ResourceName ...
type ResourceName string

// Resources ...
const (
	K8sResourcePods ResourceName = "pods"
)

// K8sSvc ...
type K8sSvc struct {
	rawCfg         api.Config
	currentContext string
	namespace      string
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

// NodeData ...
type NodeData struct {
	Name    string
	IsReady bool
	Roles   string
	Age     string
}

// NamespaceData ...
type NamespaceData struct {
	Name string
}

// PodOnNode ...
type PodOnNode struct {
	Namespace    string            `json:"namespace"`
	Name         string            `json:"name"`
	CPURequests  resource.Quantity `json:"cpu_requests"`
	CPULimits    resource.Quantity `json:"cpu_limits"`
	MemRequests  resource.Quantity `json:"mem_requests"`
	MemLimits    resource.Quantity `json:"mem_limits"`
	EpheRequests resource.Quantity `json:"ephe_requests"`
	EpheLimits   resource.Quantity `json:"ephe_limits"`
	Age          time.Duration     `json:"age"`
}

// AggregatedResources ...
type AggregatedResources struct {
	TotalRequests v1.ResourceList `json:"total_requests"`
	TotalLimits   v1.ResourceList `json:"total_limits"`
}

// NodeDescribe ...
type NodeDescribe struct {
	Node       *v1.Node            `json:"node"`
	Roles      []string            `json:"roles"`
	Lease      *coordv1.Lease      `json:"lease"`
	Pods       []PodOnNode         `json:"pods"`
	Aggregated AggregatedResources `json:"aggregated"`
	Events     []v1.Event          `json:"events"`
}

// NamespaceDescribe ...
type NamespaceDescribe struct {
	Namespace      *v1.Namespace
	ResourceQuotas []v1.ResourceQuota
	LimitRanges    []v1.LimitRange
}

// K8sService ...
type K8sService interface {
	ClusterInfo() (*ClusterData, error)
	ServerVersion(context.Context) (string, error)
	Nodes(context.Context) ([]NodeData, error)
	Namespaces(context.Context) ([]NamespaceData, error)
	DescribeNode(context.Context, string) (*NodeDescribe, error)
	DescribeNamespace(context.Context, string) (*NamespaceDescribe, error)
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
		return nil, fmt.Errorf("no kubeconfig contexts found (looked in --kubeconfig, $KUBECONFIG, %s)", clientcmd.RecommendedHomeFile)
	}

	ks.rawCfg = rawCfg

	// Effective context: --context override, else current-context.
	ks.currentContext = rawCfg.CurrentContext
	if opts.Context != "" {
		ks.currentContext = opts.Context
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

// Nodes ...
func (ks *K8sSvc) Nodes(ctx context.Context) ([]NodeData, error) {

	nds := []NodeData{}

	nodes, err := ks.clientSet.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to list nodes: %v", err)
	}

	for _, n := range nodes.Items {
		node := NodeData{
			Name:    n.Name,
			IsReady: ks.isNodeReady(&n),
			Roles:   ks.nodeRoles(&n),
			Age:     ks.nodeAge(&n),
		}

		nds = append(nds, node)
	}

	return nds, nil
}

func (ks *K8sSvc) isNodeReady(node *v1.Node) bool {
	for _, cond := range node.Status.Conditions {
		if cond.Type == v1.NodeReady && cond.Status == v1.ConditionTrue {
			return true
		}
	}
	return false
}

func (ks *K8sSvc) nodeRoles(n *v1.Node) string {
	roles := ""
	for k := range n.Labels {
		const prefix = "node-role.kubernetes.io/"
		if len(k) > len(prefix) && k[:len(prefix)] == prefix {
			if roles != "" {
				roles += ","
			}
			roles += k[len(prefix):]
		}
	}
	if roles == "" {
		return "<none>"
	}
	return roles
}

func (ks *K8sSvc) nodeAge(n *v1.Node) string {
	d := time.Since(n.CreationTimestamp.Time)
	if d.Hours() >= 24 {
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
	if d.Hours() >= 1 {
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dm", int(d.Minutes()))
}

// Namespaces ...
func (ks *K8sSvc) Namespaces(ctx context.Context) ([]NamespaceData, error) {

	nss := []NamespaceData{}

	namespaces, err := ks.clientSet.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to list namespaces: %v", err)
	}

	for _, n := range namespaces.Items {
		ns := NamespaceData{
			Name: n.Name,
		}

		nss = append(nss, ns)
	}

	return nss, nil
}

// DescribeNode ...
func (ks *K8sSvc) DescribeNode(ctx context.Context, nodeName string) (*NodeDescribe, error) {

	node, err := ks.clientSet.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get node: %w", err)
	}

	roles := ks.extractNodeRoles(node)

	var lease *coordv1.Lease
	leaseObj, err := ks.clientSet.CoordinationV1().
		Leases("kube-node-lease").
		Get(ctx, nodeName, metav1.GetOptions{})
	if err == nil {
		lease = leaseObj
	}

	podList, err := ks.clientSet.CoreV1().Pods("").
		List(ctx, metav1.ListOptions{
			FieldSelector: fmt.Sprintf("spec.nodeName=%s", nodeName),
		})
	if err != nil {
		return nil, fmt.Errorf("list pods on node: %w", err)
	}

	var podsOnNode []PodOnNode
	totalReq := v1.ResourceList{}
	totalLim := v1.ResourceList{}

	for _, p := range podList.Items {
		if p.Status.Phase == v1.PodSucceeded || p.Status.Phase == v1.PodFailed {
			continue
		}

		podInfo, reqs, lims := ks.summarizePod(&p)
		podsOnNode = append(podsOnNode, podInfo)

		ks.addResourceList(totalReq, reqs)
		ks.addResourceList(totalLim, lims)
	}

	evtList, err := ks.clientSet.CoreV1().Events("").
		List(ctx, metav1.ListOptions{
			FieldSelector: fmt.Sprintf("involvedObject.kind=Node,involvedObject.name=%s", nodeName),
		})
	if err != nil {
		evtList = &v1.EventList{}
	}

	desc := &NodeDescribe{
		Node:  node,
		Roles: roles,
		Lease: lease,
		Pods:  podsOnNode,
		Aggregated: AggregatedResources{
			TotalRequests: totalReq,
			TotalLimits:   totalLim,
		},
		Events: evtList.Items,
	}

	return desc, nil
}

func (ks *K8sSvc) extractNodeRoles(n *v1.Node) []string {
	var roles []string
	for k := range n.Labels {
		const prefix = "node-role.kubernetes.io/"
		if len(k) > len(prefix) && k[:len(prefix)] == prefix {
			roles = append(roles, k[len(prefix):])
		}
	}

	if r, ok := n.Labels["kubernetes.io/role"]; ok && r != "" {
		roles = append(roles, r)
	}

	if len(roles) == 0 {
		roles = []string{"<none>"}
	}
	return roles
}

func (ks *K8sSvc) summarizePod(pod *v1.Pod) (PodOnNode, v1.ResourceList, v1.ResourceList) {
	reqs := v1.ResourceList{}
	lims := v1.ResourceList{}

	for _, c := range pod.Spec.Containers {
		ks.addResourceList(reqs, c.Resources.Requests)
		ks.addResourceList(lims, c.Resources.Limits)
	}

	age := time.Since(pod.CreationTimestamp.Time)

	info := PodOnNode{
		Namespace:    pod.Namespace,
		Name:         pod.Name,
		CPURequests:  reqs[v1.ResourceCPU],
		CPULimits:    lims[v1.ResourceCPU],
		MemRequests:  reqs[v1.ResourceMemory],
		MemLimits:    lims[v1.ResourceMemory],
		EpheRequests: reqs[v1.ResourceEphemeralStorage],
		EpheLimits:   lims[v1.ResourceEphemeralStorage],
		Age:          age,
	}

	return info, reqs, lims
}

func (ks *K8sSvc) addResourceList(target v1.ResourceList, src v1.ResourceList) {
	if target == nil {
		return
	}
	for name, qty := range src {
		if existing, ok := target[name]; ok {
			existing.Add(qty)
			target[name] = existing
		} else {
			target[name] = qty.DeepCopy()
		}
	}
}

// DescribeNamespace ...
func (ks *K8sSvc) DescribeNamespace(ctx context.Context, nsName string) (*NamespaceDescribe, error) {

	ns, err := ks.clientSet.CoreV1().Namespaces().Get(ctx, nsName, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}

	rqList, err := ks.clientSet.CoreV1().ResourceQuotas(nsName).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	lrList, err := ks.clientSet.CoreV1().LimitRanges(nsName).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	desc := &NamespaceDescribe{
		Namespace:      ns,
		ResourceQuotas: rqList.Items,
		LimitRanges:    lrList.Items,
	}

	return desc, nil
}
