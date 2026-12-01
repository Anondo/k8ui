package usecase

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Anondo/k8ui/domain"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestNodeCordoned(t *testing.T) {

	node := `{"spec":{"unschedulable":true}}`
	a := NewActions(&fakeK8s{get: func(_ context.Context, group, version, resource, namespace, name string) ([]byte, error) {
		if resource != "nodes" || namespace != "" || name != "node-1" {
			t.Errorf("Get(%s %q %s), want node node-1", resource, namespace, name)
		}
		if node == "" {
			return nil, errors.New("connection refused")
		}
		return []byte(node), nil
	}})

	if on, err := a.NodeCordoned(context.Background(), "node-1"); !on || err != nil {
		t.Errorf("NodeCordoned() = %v, %v; want true", on, err)
	}
	node = `{"spec":{}}`
	if on, err := a.NodeCordoned(context.Background(), "node-1"); on || err != nil {
		t.Errorf("NodeCordoned() = %v, %v; want false", on, err)
	}
	for _, broken := range []string{"nope", ""} {
		node = broken
		if _, err := a.NodeCordoned(context.Background(), "node-1"); err == nil {
			t.Errorf("node %q: want an error", broken)
		}
	}
}

func TestCordon(t *testing.T) {

	var patches []string
	patchErr := error(nil)
	a := NewActions(&fakeK8s{patch: func(_ context.Context, group, version, resource, namespace, name, sub string, p []byte) error {
		patches = append(patches, resource+" "+namespace+"/"+name+" "+string(p))
		return patchErr
	}})

	_ = a.Cordon(context.Background(), "node-1", true)
	_ = a.Cordon(context.Background(), "node-1", false)
	want := []string{
		`nodes /node-1 {"spec":{"unschedulable":true}}`,
		`nodes /node-1 {"spec":{"unschedulable":null}}`, // uncordon removes the field, like kubectl
	}
	if !reflect.DeepEqual(patches, want) {
		t.Errorf("patches = %q\nwant %q", patches, want)
	}

	patchErr = apierrors.NewForbidden(schema.GroupResource{Resource: "nodes"}, "node-1", errors.New("rbac"))
	if err := a.Cordon(context.Background(), "node-1", false); err == nil || err.Error() != "not allowed: you can't uncordon nodes in this cluster" {
		t.Errorf("forbidden: error = %v", err)
	}
}

// nodeLists answers the pod and node lists a drain plan needs.
func nodeLists(t *testing.T, pods, nodes string, podsErr, nodesErr error) *fakeK8s {
	return &fakeK8s{list: func(_ context.Context, group, version, resource, namespace, selector string) ([]byte, error) {
		switch resource {
		case "pods":
			if namespace != "" || selector != "spec.nodeName=node-1" {
				t.Errorf("pods listed in %q with %q, want every namespace on node-1", namespace, selector)
			}
			return []byte(pods), podsErr
		case "nodes":
			return []byte(nodes), nodesErr
		}
		t.Errorf("unexpected list of %s", resource)
		return nil, nil
	}}
}

const drainPods = `{"items":[
	{"metadata":{"namespace":"web","name":"api-0","ownerReferences":[{"kind":"ReplicaSet","name":"api-5c9","controller":true}]}},
	{"metadata":{"namespace":"web","name":"cache-0","ownerReferences":[{"kind":"StatefulSet","name":"cache","controller":true}]},
	 "spec":{"volumes":[{"name":"cfg","configMap":{}},{"name":"tmp","emptyDir":{}}]}},
	{"metadata":{"namespace":"default","name":"debug"}},
	{"metadata":{"namespace":"default","name":"done"},"status":{"phase":"Succeeded"}},
	{"metadata":{"namespace":"kube-system","name":"proxy-x","ownerReferences":[{"kind":"DaemonSet","name":"proxy","controller":true}]}},
	{"metadata":{"namespace":"kube-system","name":"etcd-node-1","annotations":{"kubernetes.io/config.mirror":"abc"},
	 "ownerReferences":[{"kind":"Node","name":"node-1","controller":true}]}}]}`

// nodesWith lists node-1 plus the given others as {name, unschedulable, ready}.
func nodesWith(others ...[3]string) string {
	s := `{"items":[{"metadata":{"name":"node-1"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}`
	for _, o := range others {
		s += `,{"metadata":{"name":"` + o[0] + `"},"spec":{"unschedulable":` + o[1] + `},"status":{"conditions":[{"type":"Ready","status":"` + o[2] + `"}]}}`
	}
	return s + `]}`
}

func TestPlanDrain(t *testing.T) {

	a := NewActions(nodeLists(t, drainPods, nodesWith([3]string{"node-2", "false", "True"}), nil, nil))

	plan, err := a.PlanDrain(context.Background(), "node-1")
	if err != nil {
		t.Fatalf("PlanDrain() error = %v", err)
	}

	want := []domain.DrainPod{
		{Namespace: "web", Name: "api-0"},
		{Namespace: "web", Name: "cache-0", EmptyDir: true},
		{Namespace: "default", Name: "debug", Unmanaged: true},
		{Namespace: "default", Name: "done"}, // finished: nothing to lose
		{Namespace: "kube-system", Name: "proxy-x", Skip: "DaemonSet"},
		{Namespace: "kube-system", Name: "etcd-node-1", Skip: "static"},
	}
	if !reflect.DeepEqual(plan.Pods, want) {
		t.Errorf("pods = %+v\nwant %+v", plan.Pods, want)
	}
	if plan.OnlyNode {
		t.Error("node-2 can take the pods, but the plan says node-1 is the only node")
	}
}

func TestPlanDrainOnlyNode(t *testing.T) {

	// Other nodes that are cordoned or not ready can't take the pods.
	for name, nodes := range map[string]string{
		"single node":     nodesWith(),
		"other cordoned":  nodesWith([3]string{"node-2", "true", "True"}),
		"other not ready": nodesWith([3]string{"node-2", "false", "False"}),
	} {
		plan, err := NewActions(nodeLists(t, `{"items":[]}`, nodes, nil, nil)).PlanDrain(context.Background(), "node-1")
		if err != nil || !plan.OnlyNode {
			t.Errorf("%s: OnlyNode = %v, err %v; want true", name, plan != nil && plan.OnlyNode, err)
		}
	}
}

func TestPlanDrainErrors(t *testing.T) {

	forbidden := apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "", errors.New("rbac"))

	for name, tc := range map[string]struct {
		pods, nodes       string
		podsErr, nodesErr error
		want              string
	}{
		"pods forbidden":  {"", "", forbidden, nil, "not allowed: you can't list pods in this cluster"},
		"bad pods":        {"nope", "", nil, nil, "failed to decode the pods on node-1"},
		"nodes forbidden": {`{"items":[]}`, "", nil, forbidden, "not allowed: you can't list nodes in this cluster"},
		"bad nodes":       {`{"items":[]}`, "nope", nil, nil, "failed to decode nodes"},
	} {
		_, err := NewActions(nodeLists(t, tc.pods, tc.nodes, tc.podsErr, tc.nodesErr)).PlanDrain(context.Background(), "node-1")
		if err == nil || len(err.Error()) < len(tc.want) || err.Error()[:len(tc.want)] != tc.want {
			t.Errorf("%s: error = %v, want %q", name, err, tc.want)
		}
	}
}

func TestDrain(t *testing.T) {

	gr := schema.GroupResource{Resource: "pods"}
	evictErr := map[string]error{
		"web/gone":    apierrors.NewNotFound(gr, "gone"),
		"web/guarded": apierrors.NewTooManyRequests("Cannot evict pod as it would violate the pod's disruption budget.", 0),
	}

	var calls []string
	cordonErr := error(nil)
	a := NewActions(&fakeK8s{
		patch: func(_ context.Context, _, _, resource, _, name, _ string, p []byte) error {
			calls = append(calls, "cordon "+name)
			return cordonErr
		},
		evict: func(_ context.Context, namespace, pod string) error {
			calls = append(calls, "evict "+namespace+"/"+pod)
			return evictErr[namespace+"/"+pod]
		},
	})

	pods := []domain.DrainPod{
		{Namespace: "web", Name: "api-0"},
		{Namespace: "kube-system", Name: "proxy-x", Skip: "DaemonSet"},
		{Namespace: "web", Name: "gone"},
		{Namespace: "web", Name: "guarded"},
	}

	var progress [][2]int
	blocked, err := a.Drain(context.Background(), "node-1", pods, func(e, total int) { progress = append(progress, [2]int{e, total}) })
	if err != nil {
		t.Fatalf("Drain() error = %v", err)
	}

	// Cordon first, then evict all but the skipped pods; a gone pod counts as evicted, a guarded one is reported.
	if want := []string{"cordon node-1", "evict web/api-0", "evict web/gone", "evict web/guarded"}; !reflect.DeepEqual(calls, want) {
		t.Errorf("calls = %q\nwant %q", calls, want)
	}
	if !reflect.DeepEqual(blocked, []string{"web/guarded"}) {
		t.Errorf("blocked = %q, want [web/guarded]", blocked)
	}
	if want := [][2]int{{1, 3}, {2, 3}, {2, 3}}; !reflect.DeepEqual(progress, want) {
		t.Errorf("progress = %v, want %v", progress, want)
	}

	// Any other eviction failure stops the drain (the node stays cordoned).
	calls = nil
	evictErr["web/api-0"] = apierrors.NewForbidden(gr, "api-0", errors.New("rbac"))
	_, err = a.Drain(context.Background(), "node-1", pods, nil)
	if err == nil || err.Error() != "couldn't evict web/api-0: not allowed: you can't evict pods in web" {
		t.Errorf("forbidden eviction: error = %v", err)
	}
	if len(calls) != 2 {
		t.Errorf("calls = %q, want the drain to stop at the failed eviction", calls)
	}

	// If the node can't be cordoned, nothing is evicted.
	calls, cordonErr = nil, errors.New("connection refused")
	if _, err := a.Drain(context.Background(), "node-1", pods, nil); err == nil {
		t.Error("cordon failing: want an error")
	}
	if len(calls) != 1 {
		t.Errorf("calls = %q, want only the cordon", calls)
	}
}
