package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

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
