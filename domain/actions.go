package domain

import (
	"context"
	"errors"
)

// ErrConflict means an object changed after it was read, so a change based on the old copy was refused.
var ErrConflict = errors.New("changed since you opened it")

// ErrCantEdit marks an edit refused for a reason changing the YAML can't fix, such as no permission or the object being gone.
var ErrCantEdit = errors.New("can't be edited")

// ActionsUsecase changes cluster state. The screens get none (nil) when k8ui runs with --read-only.
type ActionsUsecase interface {
	// PodController returns a pod's controller kind and name ("" if none) and its phase, e.g. "Succeeded".
	PodController(ctx context.Context, namespace, pod string) (kind, name, phase string, err error)
	// Delete deletes one object (its dependents, e.g. a Deployment's pods, go in the background); gone is false while it's still terminating.
	Delete(ctx context.Context, kind Kind, namespace, name string) (gone bool, err error)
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
	// Drain cordons, evicts the unskipped pods and waits until they're gone; on error the result says what's left.
	Drain(ctx context.Context, node string, pods []DrainPod, progress func(DrainProgress)) (DrainResult, error)

	// EditYAML returns an object's YAML for editing: fresh from the server, without managedFields, and with
	// Secret values as they are (base64), like kubectl edit.
	EditYAML(ctx context.Context, kind Kind, namespace, name string) (string, error)
	// ApplyYAML saves an edited object. It must still be the same object (apiVersion, kind, name and
	// namespace); if it changed on the server since it was read, the error wraps ErrConflict. dryRun only
	// checks the edit on the server.
	ApplyYAML(ctx context.Context, kind Kind, namespace, name, edited string, dryRun bool) error
}

// DrainPlan is what draining a node would do.
type DrainPlan struct {
	Pods     []DrainPod
	OnlyNode bool // no other ready, schedulable node can take the evicted pods
	Cordoned bool // the node is already cordoned, so the drain only evicts
}

// DrainPod is one pod on a node being drained.
type DrainPod struct {
	Namespace string
	Name      string
	UID       string // tells it apart from a replacement with the same name
	Skip      string // why it isn't evicted: "DaemonSet", "static" or "unmanaged" (not forced); "" if it is
	Unmanaged bool   // no controller owns it, so it won't come back
	EmptyDir  bool   // it has emptyDir volumes, whose data is lost
}

// DrainProgress is how far a drain has got: evicting, then waiting for Terminating pods to go.
type DrainProgress struct {
	Evicted, Total int
	Waiting        bool
	Terminating    int
}

// DrainResult is what a drain did, pods as "namespace/name".
type DrainResult struct {
	Evicted     []string
	Blocked     []string // kept by a PodDisruptionBudget
	Terminating []string // evicted but not gone when the drain ended early
	Late        []string // arrived on the node after the plan, so not evicted
}
