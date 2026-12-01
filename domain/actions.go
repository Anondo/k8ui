package domain

import "context"

// ActionsUsecase changes cluster state. The screens get none (nil) when k8ui runs with --read-only.
type ActionsUsecase interface {
	// PodController returns the kind and name of the controller that owns a pod, e.g. ("ReplicaSet",
	// "web-7d4f"), or empty strings when nothing does.
	PodController(ctx context.Context, namespace, pod string) (kind, name string, err error)
	// Delete deletes one object; its dependents (e.g. a Deployment's pods) are deleted in the background.
	Delete(ctx context.Context, kind Kind, namespace, name string) error
}
