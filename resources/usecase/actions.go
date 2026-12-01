package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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

	raw, err := a.k8sSvc.List(ctx, "autoscaling", "v2", "horizontalpodautoscalers", namespace)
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
	case apierrors.IsNotFound(err):
		return fmt.Errorf("%s/%s is already gone", strings.ToLower(kind.Kind), name)
	}

	return err
}
