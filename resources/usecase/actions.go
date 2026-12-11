package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/cmdlog"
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

// PodController returns the controller owning the pod, from its ownerReferences, and the pod's phase.
func (a *Actions) PodController(ctx context.Context, namespace, pod string) (string, string, string, error) {

	k := domain.KindPod
	raw, err := a.k8sSvc.Get(ctx, k.Group, k.Version, k.Resource, namespace, pod)
	if err != nil {
		return "", "", "", err
	}

	var obj struct {
		metav1.ObjectMeta `json:"metadata"`
		Status            struct {
			Phase string `json:"phase"`
		} `json:"status"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return "", "", "", fmt.Errorf("failed to decode pod %s: %v", pod, err)
	}

	if ref := metav1.GetControllerOfNoCopy(&obj.ObjectMeta); ref != nil {
		return ref.Kind, ref.Name, obj.Status.Phase, nil
	}

	return "", "", obj.Status.Phase, nil
}

// Delete deletes one object, explaining the common failures in plain words, then checks whether it's gone or still terminating.
func (a *Actions) Delete(ctx context.Context, kind domain.Kind, namespace, name string) (gone bool, err error) {

	ctx, end := cmdlog.Group(ctx, a.k8sSvc, cmdlog.Kubectl("delete", cmdlog.Resource(kind.Group, kind.Resource), name, cmdlog.Namespace(namespace)), false)
	defer func() { end(err) }()

	if err := a.k8sSvc.Delete(ctx, kind.Group, kind.Version, kind.Resource, namespace, name); err != nil {
		return false, actionError("delete", kind, namespace, name, err)
	}

	raw, err := a.k8sSvc.Get(ctx, kind.Group, kind.Version, kind.Resource, namespace, name)
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, nil // deleted, but whether it's gone yet is unknown
	}

	// A replacement of the same name (a StatefulSet's pod) isn't being deleted: the deleted one is gone.
	var obj struct {
		Metadata metav1.ObjectMeta `json:"metadata"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return false, nil
	}
	return obj.Metadata.DeletionTimestamp == nil, nil
}

// restartedAtAnnotation is the pod template annotation kubectl rollout restart sets; changing it rolls the pods.
const restartedAtAnnotation = "kubectl.kubernetes.io/restartedAt"

// now is the clock for restart timestamps (a var so tests can fix it).
var now = time.Now

// RolloutRestart stamps the pod template like kubectl rollout restart, so the controller replaces the pods
// following its update strategy. A paused Deployment wouldn't roll, so that's an error, as in kubectl.
func (a *Actions) RolloutRestart(ctx context.Context, kind domain.Kind, namespace, name string) (err error) {

	ctx, end := cmdlog.Group(ctx, a.k8sSvc, cmdlog.Kubectl("rollout", "restart", cmdlog.Resource(kind.Group, kind.Resource), name, cmdlog.Namespace(namespace)), false)
	defer func() { end(err) }()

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
func (a *Actions) Scale(ctx context.Context, kind domain.Kind, namespace, name string, replicas int32) (err error) {

	if replicas < 0 {
		return fmt.Errorf("replicas can't be negative")
	}

	ctx, end := cmdlog.Group(ctx, a.k8sSvc, cmdlog.Kubectl("scale", cmdlog.Resource(kind.Group, kind.Resource), name, cmdlog.Namespace(namespace), fmt.Sprintf("--replicas=%d", replicas)), false)
	defer func() { end(err) }()

	patch := []byte(fmt.Sprintf(`{"spec":{"replicas":%d}}`, replicas))
	err = a.k8sSvc.Patch(ctx, kind.Group, kind.Version, kind.Resource, namespace, name, "scale", patch)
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
func (a *Actions) Cordon(ctx context.Context, node string, on bool) (err error) {

	patch := `{"spec":{"unschedulable":null}}`
	verb := "uncordon"
	if on {
		patch, verb = `{"spec":{"unschedulable":true}}`, "cordon"
	}

	ctx, end := cmdlog.Group(ctx, a.k8sSvc, cmdlog.Kubectl(verb, node), false)
	defer func() { end(err) }()

	k := domain.KindNode
	err = a.k8sSvc.Patch(ctx, k.Group, k.Version, k.Resource, "", node, "", []byte(patch))
	return actionError(verb, k, "", node, err)
}

// PlanDrain lists the node's pods the way kubectl drain sorts them: DaemonSet pods and static pods stay
// (their controllers would put them straight back), everything else is evicted. It also checks whether any
// other node could take the pods.
func (a *Actions) PlanDrain(ctx context.Context, node string) (*domain.DrainPlan, error) {

	pods, err := a.nodePods(ctx, node)
	if err != nil {
		return nil, err
	}
	plan := &domain.DrainPlan{Pods: pods}

	others, cordoned, err := a.schedulableNodes(ctx, node)
	if err != nil {
		return nil, err
	}
	plan.OnlyNode, plan.Cordoned = others == 0, cordoned

	return plan, nil
}

// nodePods lists the pods on node as a drain sees them: what to skip, what won't come back, what loses data.
func (a *Actions) nodePods(ctx context.Context, node string) ([]domain.DrainPod, error) {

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

	var out []domain.DrainPod
	for _, p := range pods.Items {

		dp := domain.DrainPod{Namespace: p.Metadata.Namespace, Name: p.Metadata.Name, UID: string(p.Metadata.UID)}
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

		out = append(out, dp)
	}

	return out, nil
}

// schedulableNodes counts the other nodes that are Ready, not cordoned and untainted (tolerations aside), so could take the pods.
func (a *Actions) schedulableNodes(ctx context.Context, node string) (int, bool, error) {

	raw, err := a.k8sSvc.List(ctx, "", "v1", "nodes", "", "")
	if err != nil {
		return 0, false, actionError("list", domain.KindNode, "", "", err)
	}

	var nodes struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				Unschedulable bool `json:"unschedulable"`
				Taints        []struct {
					Effect string `json:"effect"`
				} `json:"taints"`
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
		return 0, false, fmt.Errorf("failed to decode nodes: %v", err)
	}

	count, cordoned := 0, false
nodes:
	for _, n := range nodes.Items {
		if n.Metadata.Name == node {
			cordoned = n.Spec.Unschedulable
			continue
		}
		if n.Spec.Unschedulable {
			continue
		}
		for _, t := range n.Spec.Taints {
			if t.Effect == "NoSchedule" || t.Effect == "NoExecute" {
				continue nodes
			}
		}
		for _, c := range n.Status.Conditions {
			if c.Type == "Ready" && c.Status == "True" {
				count++
			}
		}
	}

	return count, cordoned, nil
}

// drainPoll is how often a drain checks whether evicted pods are gone (a var so tests can shorten it).
var drainPoll = time.Second

// Drain cordons the node, evicts its unskipped pods (PDB-blocked ones are reported) and waits until they're gone.
func (a *Actions) Drain(ctx context.Context, node string, pods []domain.DrainPod, progress func(domain.DrainProgress)) (res domain.DrainResult, err error) {

	ctx, end := cmdlog.Group(ctx, a.k8sSvc, drainCommand(node, pods), false)
	defer func() { end(err) }()

	report := func(p domain.DrainProgress) {
		if progress != nil {
			progress(p)
		}
	}

	if err = a.Cordon(ctx, node, true); err != nil {
		return res, err
	}

	var evict, evicted []domain.DrainPod
	for _, p := range pods {
		if p.Skip == "" {
			evict = append(evict, p)
		}
	}

	for _, p := range evict {

		err := a.k8sSvc.Evict(ctx, p.Namespace, p.Name)
		switch {
		case err == nil || apierrors.IsNotFound(err):
			evicted = append(evicted, p)
			res.Evicted = append(res.Evicted, podRef(p))
		case ctx.Err() != nil:
			res.Terminating = podRefs(evicted)
			return res, fmt.Errorf("drain of %s ended while evicting: %w", node, ctx.Err())
		case apierrors.IsTooManyRequests(err):
			res.Blocked = append(res.Blocked, podRef(p))
		default:
			res.Terminating = podRefs(evicted)
			return res, fmt.Errorf("couldn't evict %s: %v", podRef(p),
				actionError("evict", domain.KindPod, p.Namespace, p.Name, err))
		}

		report(domain.DrainProgress{Evicted: len(evicted), Total: len(evict)})
	}

	// Like kubectl drain, only call it drained once the evicted pods are really gone.
	left := evicted
	for {
		var err error
		left, err = a.stillThere(ctx, left)
		if err == nil && len(left) == 0 {
			res.Late, err = a.latePods(ctx, node, pods)
			return res, err
		}
		if err == nil {
			report(domain.DrainProgress{Evicted: len(evicted), Total: len(evict), Waiting: true, Terminating: len(left)})
			select {
			case <-ctx.Done():
			case <-time.After(drainPoll):
				continue
			}
		}

		res.Terminating = podRefs(left)
		if ctx.Err() != nil {
			return res, fmt.Errorf("drain of %s ended with %s still terminating: %w", node, countPods(len(left)), ctx.Err())
		}
		return res, err
	}
}

// drainCommand is the kubectl drain these pods amount to: flags only for the kinds of pods the node has.
func drainCommand(node string, pods []domain.DrainPod) string {

	var daemonSets, emptyDir, unmanaged bool
	for _, p := range pods {
		daemonSets = daemonSets || p.Skip == "DaemonSet"
		emptyDir = emptyDir || (p.Skip == "" && p.EmptyDir)
		unmanaged = unmanaged || (p.Skip == "" && p.Unmanaged)
	}

	flags := []string{}
	if daemonSets {
		flags = append(flags, "--ignore-daemonsets")
	}
	if emptyDir {
		flags = append(flags, "--delete-emptydir-data")
	}
	if unmanaged {
		flags = append(flags, "--force")
	}

	return cmdlog.Kubectl("drain", node, flags)
}

// latePods returns the pods on node that weren't in the drain's plan, DaemonSet and static pods aside: they arrived after it, so weren't evicted.
func (a *Actions) latePods(ctx context.Context, node string, planned []domain.DrainPod) ([]string, error) {

	now, err := a.nodePods(ctx, node)
	if err != nil {
		return nil, fmt.Errorf("couldn't check %s again after the drain: %w", node, err)
	}

	known := map[string]bool{}
	for _, p := range planned {
		known[p.UID] = true
	}

	var late []string
	for _, p := range now {
		if p.Skip == "" && !known[p.UID] {
			late = append(late, podRef(p))
		}
	}
	return late, nil
}

// stillThere returns the pods that still exist; a pod with the same name but another UID is a replacement.
func (a *Actions) stillThere(ctx context.Context, pods []domain.DrainPod) ([]domain.DrainPod, error) {

	var left []domain.DrainPod
	k := domain.KindPod
	for _, p := range pods {

		raw, err := a.k8sSvc.Get(ctx, k.Group, k.Version, k.Resource, p.Namespace, p.Name)
		switch {
		case apierrors.IsNotFound(err):
			continue
		case ctx.Err() != nil:
			return pods, ctx.Err()
		case err != nil:
			return pods, fmt.Errorf("couldn't check whether %s is gone: %v", podRef(p),
				actionError("get", k, p.Namespace, p.Name, err))
		}

		var meta metav1.PartialObjectMetadata
		if err := json.Unmarshal(raw, &meta); err != nil {
			return pods, fmt.Errorf("failed to decode pod %s: %v", podRef(p), err)
		}
		if p.UID == "" || string(meta.UID) == p.UID {
			left = append(left, p)
		}
	}

	return left, nil
}

// countPods counts pods, e.g. "1 pod", "3 pods".
func countPods(n int) string {
	if n == 1 {
		return "1 pod"
	}
	return fmt.Sprintf("%d pods", n)
}

// podRef names a pod as namespace/name.
func podRef(p domain.DrainPod) string { return p.Namespace + "/" + p.Name }

// podRefs names pods as namespace/name.
func podRefs(pods []domain.DrainPod) []string {
	var refs []string
	for _, p := range pods {
		refs = append(refs, podRef(p))
	}
	return refs
}

// EditYAML fetches the object and renders it as on the YAML screen, but with Secret values unmasked.
func (a *Actions) EditYAML(ctx context.Context, kind domain.Kind, namespace, name string) (string, error) {

	ctx, end := cmdlog.Group(ctx, a.k8sSvc, getYAML(kind, namespace, name), false)
	raw, err := a.k8sSvc.Get(ctx, kind.Group, kind.Version, kind.Resource, namespace, name)
	end(err)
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

	if apierrors.IsForbidden(err) || apierrors.IsNotFound(err) {
		return cantEdit{actionError("edit", kind, namespace, name, err)}
	}
	return apiMessage(actionError("edit", kind, namespace, name, err))
}

// cantEdit is an edit refusal that another try at the YAML can't fix; it matches domain.ErrCantEdit.
type cantEdit struct{ error }

// Is reports whether target is domain.ErrCantEdit.
func (e cantEdit) Is(target error) bool { return target == domain.ErrCantEdit }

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
