package service

import (
	"context"
	"encoding/json"
	"fmt"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	resourcehelper "k8s.io/kubectl/pkg/util/resource"
)

// PodMetric is a pod's live use from metrics-server: millicores and bytes, summed over its containers.
type PodMetric struct {
	CPU, Memory int64
}

// podResources sums a pod's requests and limits from its JSON; nil if it can't be read.
func podResources(raw []byte) *PodResources {
	var pod v1.Pod
	if len(raw) == 0 || json.Unmarshal(raw, &pod) != nil {
		return nil
	}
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
		return nil, fmt.Errorf("metrics-server unavailable: %w", statusError(body, err))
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
