package domain

import "context"

// NodeUsage summarises a node's health and resource use.
type NodeUsage struct {
	Ready          bool
	Schedulable    bool
	KubeletVersion string
	CPU            ResourceUsage // millicores
	Memory         ResourceUsage // bytes
	Pods           ResourceUsage // pod count (Used = non-terminated pods)
	Disk           ResourceUsage // bytes of the node root filesystem
	MetricsErr     error         // live CPU/memory unavailable (e.g. no metrics-server)
	DiskErr        error         // disk usage unavailable (e.g. no nodes/proxy access)
}

// ResourceUsage holds one resource's numbers; Used is -1 when unknown.
type ResourceUsage struct {
	Total    int64 // allocatable (capacity for disk)
	Requests int64
	Limits   int64
	Used     int64
}

// NodeUsecase reports per-node usage.
type NodeUsecase interface {
	Usage(ctx context.Context, name string) (*NodeUsage, error)
}
