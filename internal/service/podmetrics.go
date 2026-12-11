package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	resourcehelper "k8s.io/kubectl/pkg/util/resource"
)

// PodMetric is a pod's live use from metrics-server: millicores and bytes, summed over its containers.
type PodMetric struct {
	CPU, Memory int64
}

// podResources sums a pod's requests and limits from its JSON; nil if it can't be read.
func podResources(raw []byte) *PodResources {
	var obj rowObject
	if len(raw) == 0 || json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	return podResourcesOf(obj.Spec, obj.Status)
}

// podSpec is the part of a pod's spec its requests and limits come from.
type podSpec struct {
	Containers     []containerResources `json:"containers"`
	InitContainers []containerResources `json:"initContainers"`
	Overhead       v1.ResourceList      `json:"overhead"`
}

// podStatus is the part of a pod's status a resized pod's requests come from.
type podStatus struct {
	Conditions []struct {
		Type   v1.PodConditionType `json:"type"`
		Status v1.ConditionStatus  `json:"status"`
		Reason string              `json:"reason"`
	} `json:"conditions"`
	ContainerStatuses     []statusResources `json:"containerStatuses"`
	InitContainerStatuses []statusResources `json:"initContainerStatuses"`
}

// containerResources is the part of a container's spec its pod's requests and limits come from.
type containerResources struct {
	Name          string                     `json:"name"`
	Resources     v1.ResourceRequirements    `json:"resources"`
	RestartPolicy *v1.ContainerRestartPolicy `json:"restartPolicy"`
}

// statusResources is the part of a container's status a resized pod's requests come from.
type statusResources struct {
	Name               string                   `json:"name"`
	Resources          *v1.ResourceRequirements `json:"resources"`
	AllocatedResources v1.ResourceList          `json:"allocatedResources"`
}

// podResourcesOf sums the requests and limits of a pod's spec and status as kubectl describe does; nil without a spec.
func podResourcesOf(s *podSpec, st *podStatus) *PodResources {

	if s == nil {
		return nil
	}
	if st == nil {
		st = &podStatus{}
	}

	pod := v1.Pod{
		Spec: v1.PodSpec{Overhead: s.Overhead},
	}
	for _, c := range st.Conditions {
		pod.Status.Conditions = append(pod.Status.Conditions, v1.PodCondition{Type: c.Type, Status: c.Status, Reason: c.Reason})
	}
	for _, c := range s.Containers {
		pod.Spec.Containers = append(pod.Spec.Containers, v1.Container{Name: c.Name, Resources: c.Resources})
	}
	for _, c := range s.InitContainers {
		pod.Spec.InitContainers = append(pod.Spec.InitContainers, v1.Container{Name: c.Name, Resources: c.Resources, RestartPolicy: c.RestartPolicy})
	}
	toStatuses := func(in []statusResources) []v1.ContainerStatus {
		var out []v1.ContainerStatus
		for _, c := range in {
			out = append(out, v1.ContainerStatus{Name: c.Name, Resources: c.Resources, AllocatedResources: c.AllocatedResources})
		}
		return out
	}
	pod.Status.ContainerStatuses, pod.Status.InitContainerStatuses = toStatuses(st.ContainerStatuses), toStatuses(st.InitContainerStatuses)

	reqs, lims := resourcehelper.PodRequestsAndLimits(&pod)
	return &PodResources{
		CPURequest: reqs.Cpu().MilliValue(), CPULimit: lims.Cpu().MilliValue(),
		MemRequest: reqs.Memory().Value(), MemLimit: lims.Memory().Value(),
	}
}

// PodMetrics returns the live use of the pods in namespace ("" for all) matching labelSelector, by "namespace/name".
func (ks *K8sSvc) PodMetrics(ctx context.Context, namespace, labelSelector string) (map[string]PodMetric, error) {

	req := ks.clientSet.Discovery().RESTClient().Get().
		AbsPath(resourcePath("metrics.k8s.io", "v1beta1", "pods", namespace))
	if labelSelector != "" {
		req = req.Param("labelSelector", labelSelector)
	}

	body, err := req.Do(ctx).Raw()
	if err != nil {
		return nil, metricsError(statusError(body, err))
	}

	var list struct {
		Items []struct {
			Metadata struct {
				Namespace string `json:"namespace"`
				Name      string `json:"name"`
			} `json:"metadata"`
			Containers []struct {
				Usage map[string]string `json:"usage"`
			} `json:"containers"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to decode pod metrics: %v", err)
	}

	out := make(map[string]PodMetric, len(list.Items))
	for _, item := range list.Items {
		var m PodMetric
		for _, c := range item.Containers {
			if q, err := resource.ParseQuantity(c.Usage["cpu"]); err == nil {
				m.CPU += q.MilliValue()
			}
			if q, err := resource.ParseQuantity(c.Usage["memory"]); err == nil {
				m.Memory += q.Value()
			}
		}
		out[item.Metadata.Namespace+"/"+item.Metadata.Name] = m
	}

	return out, nil
}

// metricsError says why metrics couldn't be read: not allowed, metrics-server missing or down, or the API server out of reach.
func metricsError(err error) error {
	var status apierrors.APIStatus
	switch {
	case apierrors.IsForbidden(err), apierrors.IsUnauthorized(err):
		return fmt.Errorf("not allowed: %w", err)
	case apierrors.IsNotFound(err):
		return fmt.Errorf("metrics-server not installed: %w", err)
	case errors.As(err, &status):
		return fmt.Errorf("metrics-server unavailable: %w", err)
	}
	return fmt.Errorf("can't reach the API server: %w", err)
}
