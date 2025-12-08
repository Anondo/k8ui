package usecase

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
	coordv1 "k8s.io/api/coordination/v1"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Node ...
type Node struct {
	k8sSvc service.K8sService
}

// NewNode ...
func NewNode(ksvc service.K8sService) domain.ResourceUsecase {
	return &Node{
		k8sSvc: ksvc,
	}
}

// List ...
func (n *Node) List(ctx context.Context) ([]domain.Resource, error) {

	nodes, err := n.k8sSvc.Nodes(ctx)
	if err != nil {
		return nil, err
	}

	resources := []domain.Resource{}

	for _, node := range nodes {
		resources = append(resources, domain.Resource{
			Name:    node.Name,
			IsReady: node.IsReady,
			Roles:   node.Roles,
			Age:     node.Age,
		})
	}

	return resources, nil
}

// Describe ...
func (n *Node) Describe(ctx context.Context, nodeName string) (*string, error) {

	nd, err := n.k8sSvc.DescribeNode(ctx, nodeName)
	if err != nil {
		return nil, err
	}

	description := n.printNodeDescribe(nd)

	return &description, nil
}

func (n *Node) printNodeDescribe(d *service.NodeDescribe) string {
	var b strings.Builder

	node := d.Node

	fmt.Fprintf(&b, "Name:\t%s\n", node.Name)
	fmt.Fprintf(&b, "Roles:\t%s\n", strings.Join(d.Roles, ","))
	fmt.Fprintf(&b, "Labels:\t")
	n.printMapIndented(node.Labels, &b)

	fmt.Fprintf(&b, "Annotations:\t")
	n.printMapIndented(node.Annotations, &b)

	fmt.Fprintf(&b, "CreationTimestamp:\t%s\n", n.formatTime(&node.CreationTimestamp))

	if len(node.Spec.Taints) == 0 {
		fmt.Fprintf(&b, "Taints:\t<none>\n")
	} else {
		fmt.Fprintf(&b, "Taints:\n")
		for _, t := range node.Spec.Taints {
			fmt.Fprintf(&b, "  %s=%s:%s\n", t.Key, t.Value, t.Effect)
		}
	}

	fmt.Fprintf(&b, "Unschedulable:\t%t\n", node.Spec.Unschedulable)

	n.printLease(d.Lease, &b)

	n.printConditions(node.Status.Conditions, &b)

	fmt.Fprintln(&b, "Addresses:")
	for _, a := range node.Status.Addresses {
		fmt.Fprintf(&b, "  %s:\t%s\n", a.Type, a.Address)
	}

	fmt.Fprintln(&b, "Capacity:")
	n.printResourceListIndented(node.Status.Capacity, &b)

	fmt.Fprintln(&b, "Allocatable:")
	n.printResourceListIndented(node.Status.Allocatable, &b)

	n.printSystemInfo(&node.Status.NodeInfo, &b)

	if node.Spec.PodCIDR != "" {
		fmt.Fprintf(&b, "PodCIDR:\t%s\n", node.Spec.PodCIDR)
	}
	if len(node.Spec.PodCIDRs) > 0 {
		fmt.Fprintf(&b, "PodCIDRs:\t%s\n", strings.Join(node.Spec.PodCIDRs, ","))
	}
	if node.Spec.ProviderID != "" {
		fmt.Fprintf(&b, "ProviderID:\t%s\n", node.Spec.ProviderID)
	}

	n.printPodsOnNode(d, node, &b)

	n.printAllocatedResources(d, node, &b)

	n.printEvents(d.Events, &b)

	return b.String()
}

// --- helpers ---

func (n *Node) printMapIndented(m map[string]string, b *strings.Builder) {
	if len(m) == 0 {
		fmt.Fprintf(b, "<none>\n")
		return
	}

	// Sort keys for stable output
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	first := true
	for _, k := range keys {
		if first {
			fmt.Fprintf(b, "%s=%s\n", k, m[k])
			first = false
		} else {
			fmt.Fprintf(b, "\t%s=%s\n", k, m[k])
		}
	}
}

func (n *Node) formatTime(t *metav1.Time) string {
	if t == nil || t.IsZero() {
		return "<unset>"
	}

	return t.Time.Format(time.RFC1123Z)
}

func (n *Node) formatMicroTime(t *metav1.MicroTime) string {
	if t == nil || t.IsZero() {
		return "<unset>"
	}
	return t.Time.Format(time.RFC1123Z)
}

func (n *Node) printLease(lease *coordv1.Lease, b *strings.Builder) {
	fmt.Fprintln(b, "Lease:")
	if lease == nil {
		fmt.Fprintln(b, "  <none>")
		return
	}

	holder := "<unset>"
	if lease.Spec.HolderIdentity != nil {
		holder = *lease.Spec.HolderIdentity
	}

	acquire := "<unset>"
	if lease.Spec.AcquireTime != nil {
		acquire = n.formatMicroTime(lease.Spec.AcquireTime)
	}

	renew := "<unset>"
	if lease.Spec.RenewTime != nil {
		renew = n.formatMicroTime(lease.Spec.RenewTime)
	}

	fmt.Fprintf(b, "  HolderIdentity:\t%s\n", holder)
	fmt.Fprintf(b, "  AcquireTime:\t%s\n", acquire)
	fmt.Fprintf(b, "  RenewTime:\t%s\n", renew)
}

func (n *Node) printConditions(conds []v1.NodeCondition, b *strings.Builder) {
	fmt.Fprintln(b, "Conditions:")
	fmt.Fprintf(b, "  Type\tStatus\tLastHeartbeatTime\t\tLastTransitionTime\t\tReason\t\t\tMessage\n")
	fmt.Fprintf(b, "  ----\t------\t-----------------\t\t------------------\t\t------\t\t\t-------\n")
	for _, c := range conds {
		fmt.Fprintf(b, "  %s\t%s\t%s\t%s\t%s\t%s\n",
			c.Type,
			c.Status,
			n.formatTime(&c.LastHeartbeatTime),
			n.formatTime(&c.LastTransitionTime),
			c.Reason,
			c.Message,
		)
	}
}

func (n *Node) printResourceListIndented(rl v1.ResourceList, b *strings.Builder) {
	// sort keys for stable output
	keys := make([]string, 0, len(rl))
	for k := range rl {
		keys = append(keys, string(k))
	}
	sort.Strings(keys)

	for _, k := range keys {
		rn := v1.ResourceName(k)
		qty := rl[rn]
		fmt.Fprintf(b, "  %s:\t%s\n", k, qty.String())
	}
}

func (n *Node) printSystemInfo(info *v1.NodeSystemInfo, b *strings.Builder) {
	fmt.Fprintln(b, "System Info:")
	fmt.Fprintf(b, "  Machine ID:\t\t\t%s\n", info.MachineID)
	fmt.Fprintf(b, "  System UUID:\t\t\t%s\n", info.SystemUUID)
	fmt.Fprintf(b, "  Boot ID:\t\t\t%s\n", info.BootID)
	fmt.Fprintf(b, "  Kernel Version:\t\t%s\n", info.KernelVersion)
	fmt.Fprintf(b, "  OS Image:\t\t\t%s\n", info.OSImage)
	fmt.Fprintf(b, "  Operating System:\t\t%s\n", info.OperatingSystem)
	fmt.Fprintf(b, "  Architecture:\t\t\t%s\n", info.Architecture)
	fmt.Fprintf(b, "  Container Runtime Version:\t%s\n", info.ContainerRuntimeVersion)
	fmt.Fprintf(b, "  Kubelet Version:\t\t%s\n", info.KubeletVersion)
	fmt.Fprintf(b, "  Kube-Proxy Version:\t\t%s\n", info.KubeProxyVersion)
}

func (n *Node) printPodsOnNode(d *service.NodeDescribe, node *v1.Node, b *strings.Builder) {
	pods := d.Pods
	fmt.Fprintf(b, "Non-terminated Pods:\t\t(%d in total)\n", len(pods))
	fmt.Fprintln(b, "  Namespace\tName\tCPU Requests  CPU Limits   Memory Requests  Memory Limits  Age")
	fmt.Fprintln(b, "  ---------\t----\t------------  ----------   ---------------  -------------  ---")

	for _, p := range pods {

		cpuReqPct := n.percentOf(p.CPURequests, node.Status.Allocatable[v1.ResourceCPU])
		cpuLimPct := n.percentOf(p.CPULimits, node.Status.Allocatable[v1.ResourceCPU])
		memReqPct := n.percentOf(p.MemRequests, node.Status.Allocatable[v1.ResourceMemory])
		memLimPct := n.percentOf(p.MemLimits, node.Status.Allocatable[v1.ResourceMemory])

		fmt.Fprintf(b, "  %s\t%s\t%s (%s%%)\t%s (%s%%)\t%s (%s%%)\t%s (%s%%)\t%s\n",
			p.Namespace,
			p.Name,
			p.CPURequests.String(), cpuReqPct,
			p.CPULimits.String(), cpuLimPct,
			p.MemRequests.String(), memReqPct,
			p.MemLimits.String(), memLimPct,
			n.translateTimestampSince(p.Age),
		)
	}
}

func (n *Node) printAllocatedResources(d *service.NodeDescribe, node *v1.Node, b *strings.Builder) {
	fmt.Fprintln(b, "Allocated resources:")
	fmt.Fprintln(b, "  (Total limits may be over 100 percent, i.e., overcommitted.)")
	fmt.Fprintln(b, "  Resource\t\tRequests\tLimits")
	fmt.Fprintln(b, "  --------\t\t--------\t------")

	alloc := node.Status.Allocatable
	req := d.Aggregated.TotalRequests
	lim := d.Aggregated.TotalLimits

	// define the order we care about
	resources := []v1.ResourceName{
		v1.ResourceCPU,
		v1.ResourceMemory,
		v1.ResourceEphemeralStorage,
		v1.ResourceHugePagesPrefix + "1Gi",
		v1.ResourceHugePagesPrefix + "2Mi",
	}

	for _, r := range resources {
		reqQty := req[r]
		limQty := lim[r]
		allocQty := alloc[r]

		reqPct := n.percentOf(reqQty, allocQty)
		limPct := n.percentOf(limQty, allocQty)

		name := string(r)
		if name == string(v1.ResourceCPU) {
			name = "cpu"
		} else if name == string(v1.ResourceMemory) {
			name = "memory"
		} else if name == string(v1.ResourceEphemeralStorage) {
			name = "ephemeral-storage"
		}

		rqty := n.zeroIfEmpty(reqQty)
		lqty := n.zeroIfEmpty(limQty)

		fmt.Fprintf(b, "  %-16s %s (%s%%)\t%s (%s%%)\n",
			name,
			rqty.String(), reqPct,
			lqty.String(), limPct,
		)
	}
}

func (n *Node) printEvents(evts []v1.Event, b *strings.Builder) {
	fmt.Fprintln(b, "Events:")
	if len(evts) == 0 {
		fmt.Fprintln(b, "  <none>")
		return
	}

	// Sort by LastTimestamp (or EventTime if you prefer)
	sort.Slice(evts, func(i, j int) bool {
		ti := evts[i].LastTimestamp.Time
		tj := evts[j].LastTimestamp.Time
		return ti.Before(tj)
	})

	fmt.Fprintln(b, "  Type\tReason\tAge\tFrom\tMessage")
	fmt.Fprintln(b, "  ----\t------\t---\t----\t-------")

	now := time.Now()
	for _, e := range evts {
		age := n.translateTimestampSince(now.Sub(e.LastTimestamp.Time))
		from := e.Source.Component
		if e.Source.Host != "" {
			from = fmt.Sprintf("%s %s", from, e.Source.Host)
		}
		fmt.Fprintf(b, "  %s\t%s\t%s\t%s\t%s\n",
			e.Type,
			e.Reason,
			age,
			from,
			e.Message,
		)
	}
}

// percentOf returns integer percentage (as string) of a/b.
func (n *Node) percentOf(a, b resource.Quantity) string {
	if b.IsZero() {
		return "0"
	}
	// Convert to milli units to keep some precision
	af := float64(a.MilliValue())
	bf := float64(b.MilliValue())
	if bf == 0 {
		return "0"
	}
	return fmt.Sprintf("%d", int((af/bf)*100+0.5))
}

func (n *Node) zeroIfEmpty(q resource.Quantity) resource.Quantity {
	if q.IsZero() {
		return resource.MustParse("0")
	}
	return q
}

func (n *Node) translateTimestampSince(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := int64(d.Seconds())
	switch {
	case sec >= 60*60*24:
		return fmt.Sprintf("%dd", sec/(60*60*24))
	case sec >= 60*60:
		return fmt.Sprintf("%dh", sec/(60*60))
	case sec >= 60:
		return fmt.Sprintf("%dm", sec/60)
	default:
		return fmt.Sprintf("%ds", sec)
	}
}
