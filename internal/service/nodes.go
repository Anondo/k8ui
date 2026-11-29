package service

import (
	"context"
	"encoding/json"
	"fmt"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	resourcehelper "k8s.io/kubectl/pkg/util/resource"
)

// NodeStats is a node's health plus requested, limited and live resource use.
type NodeStats struct {
	Ready          bool
	Schedulable    bool
	KubeletVersion string
	CPU            ResourceStats // millicores
	Memory         ResourceStats // bytes
	Pods           ResourceStats // pod count
	Disk           ResourceStats // bytes of the node root filesystem
	MetricsErr     error         // live CPU/memory unavailable
	DiskErr        error         // disk usage unavailable
}

// ResourceStats holds one resource's numbers; Used is -1 when unknown.
type ResourceStats struct {
	Total    int64
	Requests int64
	Limits   int64
	Used     int64
}

// NodeStats gathers node health, pod requests/limits (as kubectl describe computes them), live metrics and disk use.
func (ks *K8sSvc) NodeStats(ctx context.Context, name string) (*NodeStats, error) {

	node, err := ks.clientSet.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get node: %v", err)
	}

	// Same pod set kubectl describe node uses for "Allocated resources".
	pods, err := ks.clientSet.CoreV1().Pods("").List(ctx, metav1.ListOptions{
		FieldSelector: "spec.nodeName=" + name + ",status.phase!=Succeeded,status.phase!=Failed",
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list pods on node: %v", err)
	}

	var reqCPU, limCPU, reqMem, limMem int64
	for i := range pods.Items {
		reqs, lims := resourcehelper.PodRequestsAndLimits(&pods.Items[i])
		reqCPU += reqs.Cpu().MilliValue()
		limCPU += lims.Cpu().MilliValue()
		reqMem += reqs.Memory().Value()
		limMem += lims.Memory().Value()
	}

	alloc := node.Status.Allocatable

	st := &NodeStats{
		Ready:          nodeReady(node),
		Schedulable:    !node.Spec.Unschedulable,
		KubeletVersion: node.Status.NodeInfo.KubeletVersion,
		CPU:            ResourceStats{Total: alloc.Cpu().MilliValue(), Requests: reqCPU, Limits: limCPU, Used: -1},
		Memory:         ResourceStats{Total: alloc.Memory().Value(), Requests: reqMem, Limits: limMem, Used: -1},
		Pods:           ResourceStats{Total: alloc.Pods().Value(), Used: int64(len(pods.Items))},
		Disk:           ResourceStats{Total: node.Status.Capacity.StorageEphemeral().Value(), Used: -1},
	}

	if cpu, mem, err := ks.nodeMetrics(ctx, name); err != nil {
		st.MetricsErr = err
	} else {
		st.CPU.Used, st.Memory.Used = cpu, mem
	}

	if capacity, used, err := ks.nodeDisk(ctx, name); err != nil {
		st.DiskErr = err
	} else {
		st.Disk.Total, st.Disk.Used = capacity, used
	}

	return st, nil
}

// nodeMetrics returns live CPU (millicores) and memory (bytes) from metrics-server.
func (ks *K8sSvc) nodeMetrics(ctx context.Context, name string) (int64, int64, error) {

	body, err := ks.clientSet.Discovery().RESTClient().Get().
		AbsPath("/apis/metrics.k8s.io/v1beta1/nodes/" + name).
		Do(ctx).
		Raw()
	if err != nil {
		return 0, 0, fmt.Errorf("metrics-server unavailable: %v", err)
	}

	var m struct {
		Usage map[string]string `json:"usage"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return 0, 0, fmt.Errorf("failed to decode node metrics: %v", err)
	}

	cpu, err := resource.ParseQuantity(m.Usage["cpu"])
	if err != nil {
		return 0, 0, fmt.Errorf("bad cpu metric: %v", err)
	}

	mem, err := resource.ParseQuantity(m.Usage["memory"])
	if err != nil {
		return 0, 0, fmt.Errorf("bad memory metric: %v", err)
	}

	return cpu.MilliValue(), mem.Value(), nil
}

// nodeDisk returns the node root filesystem capacity and used bytes from the kubelet stats summary.
func (ks *K8sSvc) nodeDisk(ctx context.Context, name string) (int64, int64, error) {

	body, err := ks.clientSet.Discovery().RESTClient().Get().
		AbsPath("/api/v1/nodes/" + name + "/proxy/stats/summary").
		Do(ctx).
		Raw()
	if err != nil {
		return 0, 0, fmt.Errorf("kubelet stats unavailable: %v", err)
	}

	var s struct {
		Node struct {
			Fs struct {
				CapacityBytes *int64 `json:"capacityBytes"`
				UsedBytes     *int64 `json:"usedBytes"`
			} `json:"fs"`
		} `json:"node"`
	}
	if err := json.Unmarshal(body, &s); err != nil {
		return 0, 0, fmt.Errorf("failed to decode kubelet stats: %v", err)
	}

	if s.Node.Fs.CapacityBytes == nil || s.Node.Fs.UsedBytes == nil {
		return 0, 0, fmt.Errorf("kubelet reported no filesystem stats")
	}

	return *s.Node.Fs.CapacityBytes, *s.Node.Fs.UsedBytes, nil
}

// nodeReady reports whether the node's Ready condition is True.
func nodeReady(node *v1.Node) bool {
	for _, c := range node.Status.Conditions {
		if c.Type == v1.NodeReady {
			return c.Status == v1.ConditionTrue
		}
	}
	return false
}
