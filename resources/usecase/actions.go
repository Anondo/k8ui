package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"
)

// Actions changes cluster state: the delete, restart, scale and node actions.
type Actions struct {
	k8sSvc service.K8sService
}

// NewActions ...
func NewActions(ksvc service.K8sService) domain.ActionsUsecase {
	return &Actions{k8sSvc: ksvc}
}

// PodController returns the controller owning the pod, from its ownerReferences.
func (a *Actions) PodController(ctx context.Context, namespace, pod string) (string, string, error) {

	k := domain.KindPod
	raw, err := a.k8sSvc.Get(ctx, k.Group, k.Version, k.Resource, namespace, pod)
	if err != nil {
		return "", "", err
	}

	var meta metav1.PartialObjectMetadata
	if err := json.Unmarshal(raw, &meta); err != nil {
		return "", "", fmt.Errorf("failed to decode pod %s: %v", pod, err)
	}

	if ref := metav1.GetControllerOfNoCopy(&meta); ref != nil {
		return ref.Kind, ref.Name, nil
	}

	return "", "", nil
}

// Delete deletes one object, explaining the common failures in plain words.
func (a *Actions) Delete(ctx context.Context, kind domain.Kind, namespace, name string) error {
	err := a.k8sSvc.Delete(ctx, kind.Group, kind.Version, kind.Resource, namespace, name)
	return actionError("delete", kind, namespace, name, err)
}

// restartedAtAnnotation is the pod template annotation kubectl rollout restart sets; changing it rolls the pods.
const restartedAtAnnotation = "kubectl.kubernetes.io/restartedAt"

// now is the clock for restart timestamps (a var so tests can fix it).
var now = time.Now

// RolloutRestart stamps the pod template like kubectl rollout restart, so the controller replaces the pods
// following its update strategy. A paused Deployment wouldn't roll, so that's an error, as in kubectl.
func (a *Actions) RolloutRestart(ctx context.Context, kind domain.Kind, namespace, name string) error {

	raw, err := a.k8sSvc.Get(ctx, kind.Group, kind.Version, kind.Resource, namespace, name)
	if err != nil {
		return actionError("restart", kind, namespace, name, err)
	}

	var obj struct {
		Spec struct {
			Paused bool `json:"paused"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("failed to decode %s %s: %v", kind.Kind, name, err)
	}
	if obj.Spec.Paused {
		return fmt.Errorf("%s/%s is paused: resume its rollout first", strings.ToLower(kind.Kind), name)
	}

	patch, err := json.Marshal(map[string]interface{}{
		"spec": map[string]interface{}{
			"template": map[string]interface{}{
				"metadata": map[string]interface{}{
					"annotations": map[string]string{restartedAtAnnotation: now().Format(time.RFC3339)},
				},
			},
		},
	})
	if err != nil {
		return err
	}

	err = a.k8sSvc.Patch(ctx, kind.Group, kind.Version, kind.Resource, namespace, name, "", patch)
	return actionError("restart", kind, namespace, name, err)
}

// Replicas reads spec.replicas (the API's default of 1 when unset) and looks for an HPA scaling the workload.
func (a *Actions) Replicas(ctx context.Context, kind domain.Kind, namespace, name string) (int32, string, error) {

	raw, err := a.k8sSvc.Get(ctx, kind.Group, kind.Version, kind.Resource, namespace, name)
	if err != nil {
		return 0, "", err
	}

	var obj struct {
		Spec struct {
			Replicas *int32 `json:"replicas"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return 0, "", fmt.Errorf("failed to decode %s %s: %v", kind.Kind, name, err)
	}

	replicas := int32(1)
	if obj.Spec.Replicas != nil {
		replicas = *obj.Spec.Replicas
	}

	return replicas, a.hpaFor(ctx, kind, namespace, name), nil
}

// hpaFor returns the HorizontalPodAutoscaler targeting the workload, or "". It's only a warning, so a
// failed lookup (no access, an old cluster) counts as none.
func (a *Actions) hpaFor(ctx context.Context, kind domain.Kind, namespace, name string) string {

	raw, err := a.k8sSvc.List(ctx, "autoscaling", "v2", "horizontalpodautoscalers", namespace, "")
	if err != nil {
		return ""
	}

	var list struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				ScaleTargetRef struct {
					Kind string `json:"kind"`
					Name string `json:"name"`
				} `json:"scaleTargetRef"`
			} `json:"spec"`
		} `json:"items"`
	}
	if json.Unmarshal(raw, &list) != nil {
		return ""
	}

	for _, h := range list.Items {
		if h.Spec.ScaleTargetRef.Kind == kind.Kind && h.Spec.ScaleTargetRef.Name == name {
			return h.Metadata.Name
		}
	}

	return ""
}

// Scale sets the replica count through the scale subresource, like kubectl scale.
func (a *Actions) Scale(ctx context.Context, kind domain.Kind, namespace, name string, replicas int32) error {

	if replicas < 0 {
		return fmt.Errorf("replicas can't be negative")
	}

	patch := []byte(fmt.Sprintf(`{"spec":{"replicas":%d}}`, replicas))
	err := a.k8sSvc.Patch(ctx, kind.Group, kind.Version, kind.Resource, namespace, name, "scale", patch)
	return actionError("scale", kind, namespace, name, err)
}

// mirrorAnnotation marks the API's mirror of a static pod, which the kubelet runs from a file on the node.
const mirrorAnnotation = "kubernetes.io/config.mirror"

// NodeCordoned reads spec.unschedulable.
func (a *Actions) NodeCordoned(ctx context.Context, node string) (bool, error) {

	k := domain.KindNode
	raw, err := a.k8sSvc.Get(ctx, k.Group, k.Version, k.Resource, "", node)
	if err != nil {
		return false, err
	}

	var obj struct {
		Spec struct {
			Unschedulable bool `json:"unschedulable"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return false, fmt.Errorf("failed to decode node %s: %v", node, err)
	}

	return obj.Spec.Unschedulable, nil
}

// Cordon sets spec.unschedulable, like kubectl cordon and uncordon (which removes the field).
func (a *Actions) Cordon(ctx context.Context, node string, on bool) error {

	patch := `{"spec":{"unschedulable":null}}`
	verb := "uncordon"
	if on {
		patch, verb = `{"spec":{"unschedulable":true}}`, "cordon"
	}

	k := domain.KindNode
	err := a.k8sSvc.Patch(ctx, k.Group, k.Version, k.Resource, "", node, "", []byte(patch))
	return actionError(verb, k, "", node, err)
}

// PlanDrain lists the node's pods the way kubectl drain sorts them: DaemonSet pods and static pods stay
// (their controllers would put them straight back), everything else is evicted. It also checks whether any
// other node could take the pods.
func (a *Actions) PlanDrain(ctx context.Context, node string) (*domain.DrainPlan, error) {

	raw, err := a.k8sSvc.List(ctx, "", "v1", "pods", "", "spec.nodeName="+node)
	if err != nil {
		return nil, actionError("list", domain.KindPod, "", "", err)
	}

	var pods struct {
		Items []struct {
			Metadata metav1.ObjectMeta `json:"metadata"`
			Spec     struct {
				Volumes []struct {
					EmptyDir *struct{} `json:"emptyDir"`
				} `json:"volumes"`
			} `json:"spec"`
			Status struct {
				Phase string `json:"phase"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &pods); err != nil {
		return nil, fmt.Errorf("failed to decode the pods on %s: %v", node, err)
	}

	plan := &domain.DrainPlan{}
	for _, p := range pods.Items {

		dp := domain.DrainPod{Namespace: p.Metadata.Namespace, Name: p.Metadata.Name}
		owner := metav1.GetControllerOfNoCopy(&p.Metadata)

		switch {
		case p.Metadata.Annotations[mirrorAnnotation] != "":
			dp.Skip = "static"
		case owner != nil && owner.Kind == "DaemonSet":
			dp.Skip = "DaemonSet"
		default:
			finished := p.Status.Phase == "Succeeded" || p.Status.Phase == "Failed"
			dp.Unmanaged = owner == nil && !finished // a finished pod has nothing left to lose
			for _, v := range p.Spec.Volumes {
				dp.EmptyDir = dp.EmptyDir || v.EmptyDir != nil
			}
		}

		plan.Pods = append(plan.Pods, dp)
	}

	others, err := a.schedulableNodes(ctx, node)
	if err != nil {
		return nil, err
	}
	plan.OnlyNode = others == 0

	return plan, nil
}

// schedulableNodes counts the nodes other than node that are Ready and not cordoned.
func (a *Actions) schedulableNodes(ctx context.Context, node string) (int, error) {

	raw, err := a.k8sSvc.List(ctx, "", "v1", "nodes", "", "")
	if err != nil {
		return 0, actionError("list", domain.KindNode, "", "", err)
	}

	var nodes struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				Unschedulable bool `json:"unschedulable"`
			} `json:"spec"`
			Status struct {
				Conditions []struct {
					Type   string `json:"type"`
					Status string `json:"status"`
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &nodes); err != nil {
		return 0, fmt.Errorf("failed to decode nodes: %v", err)
	}

	count := 0
	for _, n := range nodes.Items {
		if n.Metadata.Name == node || n.Spec.Unschedulable {
			continue
		}
		for _, c := range n.Status.Conditions {
			if c.Type == "Ready" && c.Status == "True" {
				count++
			}
		}
	}

	return count, nil
}

// Drain cordons the node, then evicts the pods one by one. Evictions respect PodDisruptionBudgets: a pod
// one protects is skipped and returned, rather than waited for. Pods already gone count as evicted. The
// node stays cordoned whatever happens, so nothing new lands on it.
func (a *Actions) Drain(ctx context.Context, node string, pods []domain.DrainPod, progress func(evicted, total int)) ([]string, error) {

	if err := a.Cordon(ctx, node, true); err != nil {
		return nil, err
	}

	var evict []domain.DrainPod
	for _, p := range pods {
		if p.Skip == "" {
			evict = append(evict, p)
		}
	}

	var blocked []string
	evicted := 0
	for _, p := range evict {

		err := a.k8sSvc.Evict(ctx, p.Namespace, p.Name)
		switch {
		case err == nil || apierrors.IsNotFound(err):
			evicted++
		case apierrors.IsTooManyRequests(err):
			blocked = append(blocked, p.Namespace+"/"+p.Name)
		default:
			return blocked, fmt.Errorf("couldn't evict %s/%s: %v", p.Namespace, p.Name,
				actionError("evict", domain.KindPod, p.Namespace, p.Name, err))
		}

		if progress != nil {
			progress(evicted, len(evict))
		}
	}

	return blocked, nil
}

// EditYAML fetches the object and renders it as on the YAML screen, but with Secret values unmasked.
func (a *Actions) EditYAML(ctx context.Context, kind domain.Kind, namespace, name string) (string, error) {

	raw, err := a.k8sSvc.Get(ctx, kind.Group, kind.Version, kind.Resource, namespace, name)
	if err != nil {
		return "", actionError("read", kind, namespace, name, err)
	}

	return objectYAML(raw, kind, name, false)
}

// ApplyYAML checks the edit is still the same object, then replaces it. The edit keeps the
// metadata.resourceVersion it was read at, so the server refuses it if the object changed since.
func (a *Actions) ApplyYAML(ctx context.Context, kind domain.Kind, namespace, name, edited string, dryRun bool) error {

	j, err := yaml.YAMLToJSON([]byte(edited))
	if err != nil {
		return fmt.Errorf("the YAML doesn't parse: %v", err)
	}

	var obj struct {
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
		Metadata   struct {
			Name      string `json:"name"`
			Namespace string `json:"namespace"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(j, &obj); err != nil {
		return fmt.Errorf("the file must hold one object: %v", err)
	}

	apiVersion := kind.Version
	if kind.Group != "" {
		apiVersion = kind.Group + "/" + kind.Version
	}

	switch {
	case obj.APIVersion != apiVersion:
		return fmt.Errorf("apiVersion must stay %s", apiVersion)
	case obj.Kind != kind.Kind:
		return fmt.Errorf("kind must stay %s", kind.Kind)
	case obj.Metadata.Name != name:
		return fmt.Errorf("metadata.name must stay %s", name)
	case obj.Metadata.Namespace != namespace:
		if namespace == "" {
			return fmt.Errorf("a %s has no namespace", kind.Kind)
		}
		return fmt.Errorf("metadata.namespace must stay %s", namespace)
	}

	err = a.k8sSvc.Replace(ctx, kind.Group, kind.Version, kind.Resource, namespace, name, j, dryRun)
	if apierrors.IsConflict(err) {
		return fmt.Errorf("%s/%s %w", strings.ToLower(kind.Kind), name, domain.ErrConflict)
	}

	return apiMessage(actionError("edit", kind, namespace, name, err))
}

// apiMessage shortens an API error to the server's own message (e.g. which field is invalid), dropping
// k8ui's "failed to ..." wrapping; other errors pass through.
func apiMessage(err error) error {

	var status apierrors.APIStatus
	if errors.As(err, &status) && status.Status().Message != "" {
		return errors.New(status.Status().Message)
	}

	return err
}

// actionError rewords permission and not-found errors from an action; other errors pass through.
func actionError(verb string, kind domain.Kind, namespace, name string, err error) error {

	where := "in this cluster"
	if namespace != "" {
		where = "in " + namespace
	}

	switch {
	case err == nil:
		return nil
	case apierrors.IsForbidden(err):
		return fmt.Errorf("not allowed: you can't %s %s %s", verb, strings.ToLower(kind.Title), where)
	case apierrors.IsNotFound(err) && name != "":
		return fmt.Errorf("%s/%s is already gone", strings.ToLower(kind.Kind), name)
	}

	return err
}
