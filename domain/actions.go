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

	// NodeCordoned reports whether a node is cordoned (unschedulable).
	NodeCordoned(ctx context.Context, node string) (bool, error)
	// Cordon marks a node unschedulable (on) or schedulable again (off); running pods stay either way.
	Cordon(ctx context.Context, node string, on bool) error
	// PlanDrain lists what draining a node would do, for the confirmation.
	PlanDrain(ctx context.Context, node string) (*DrainPlan, error)
	// Drain cordons the node and evicts plan's pods that aren't skipped, reporting progress after each.
	// Pods a PodDisruptionBudget protects aren't evicted; they're returned as "namespace/name".
	Drain(ctx context.Context, node string, pods []DrainPod, progress func(evicted, total int)) (blocked []string, err error)
}

// DrainPlan is what draining a node would do.
type DrainPlan struct {
	Pods     []DrainPod
	OnlyNode bool // no other ready, schedulable node can take the evicted pods
}

// DrainPod is one pod on a node being drained.
type DrainPod struct {
	Namespace string
	Name      string
	Skip      string // why it isn't evicted, like kubectl drain: "DaemonSet" or "static"; "" if it is
	Unmanaged bool   // no controller owns it, so it won't come back
	EmptyDir  bool   // it has emptyDir volumes, whose data is lost
}
