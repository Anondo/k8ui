package domain

import "context"

// ActionsUsecase changes cluster state. The screens get none (nil) when k8ui runs with --read-only.
type ActionsUsecase interface {
	// PodController returns the kind and name of the controller that owns a pod, e.g. ("ReplicaSet",
	// "web-7d4f"), or empty strings when nothing does.
	PodController(ctx context.Context, namespace, pod string) (kind, name string, err error)
	// Delete deletes one object; its dependents (e.g. a Deployment's pods) are deleted in the background.
	Delete(ctx context.Context, kind Kind, namespace, name string) error
	// RolloutRestart replaces a workload's pods like kubectl rollout restart (Deployment, StatefulSet, DaemonSet).
	RolloutRestart(ctx context.Context, kind Kind, namespace, name string) error
	// Replicas returns a workload's desired replica count, and the name of the HorizontalPodAutoscaler
	// that manages it ("" if none, or if that couldn't be checked).
	Replicas(ctx context.Context, kind Kind, namespace, name string) (replicas int32, hpa string, err error)
	// Scale sets a workload's desired replica count (Deployment, StatefulSet).
	Scale(ctx context.Context, kind Kind, namespace, name string, replicas int32) error
}
