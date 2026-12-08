package usecase

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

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
	{"metadata":{"namespace":"web","name":"api-0","uid":"u-api","ownerReferences":[{"kind":"ReplicaSet","name":"api-5c9","controller":true}]}},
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
		{Namespace: "web", Name: "api-0", UID: "u-api"},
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

	// Other nodes that are cordoned, not ready or tainted against ordinary pods (a control plane) can't take the pods.
	tainted := func(effect string) string {
		return `{"items":[{"metadata":{"name":"node-1"},"status":{"conditions":[{"type":"Ready","status":"True"}]}},
			{"metadata":{"name":"cp"},"spec":{"taints":[{"key":"node-role.kubernetes.io/control-plane","effect":"` + effect + `"}]},
			 "status":{"conditions":[{"type":"Ready","status":"True"}]}}]}`
	}
	for name, tc := range map[string]struct {
		nodes string
		only  bool
	}{
		"single node":              {nodesWith(), true},
		"other cordoned":           {nodesWith([3]string{"node-2", "true", "True"}), true},
		"other not ready":          {nodesWith([3]string{"node-2", "false", "False"}), true},
		"other NoSchedule":         {tainted("NoSchedule"), true},
		"other NoExecute":          {tainted("NoExecute"), true},
		"other PreferNoSchedule":   {tainted("PreferNoSchedule"), false},
		"other schedulable worker": {nodesWith([3]string{"node-2", "false", "True"}), false},
	} {
		plan, err := NewActions(nodeLists(t, `{"items":[]}`, tc.nodes, nil, nil)).PlanDrain(context.Background(), "node-1")
		if err != nil || plan.OnlyNode != tc.only {
			t.Errorf("%s: OnlyNode = %v, err %v; want %v", name, plan != nil && plan.OnlyNode, err, tc.only)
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

// drainK8s fakes a drain's API calls: cordoning, evicting (evictErr per pod) and reading pods (getPod).
type drainK8s struct {
	mu        sync.Mutex
	calls     []string
	cordonErr error
	evictErr  map[string]error
	getPod    func(ref string) ([]byte, error)
	listed    string // the pods on the node when checked again after the drain; none if empty
	listErr   error
}

func (d *drainK8s) fake() *fakeK8s {
	return &fakeK8s{
		patch: func(_ context.Context, _, _, _, _, name, _ string, _ []byte) error {
			d.record("cordon " + name)
			return d.cordonErr
		},
		evict: func(ctx context.Context, namespace, pod string) error {
			d.record("evict " + namespace + "/" + pod)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return d.evictErr[namespace+"/"+pod]
		},
		list: func(context.Context, string, string, string, string, string) ([]byte, error) {
			if d.listed == "" {
				return []byte(`{"items":[]}`), d.listErr
			}
			return []byte(d.listed), d.listErr
		},
		get: func(ctx context.Context, _, _, resource, namespace, name string) ([]byte, error) {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return d.getPod(namespace + "/" + name)
		},
	}
}

func (d *drainK8s) record(c string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, c)
}

// fastDrainPoll makes drains check for gone pods every millisecond for the test.
func fastDrainPoll(t *testing.T) {
	old := drainPoll
	drainPoll = time.Millisecond
	t.Cleanup(func() { drainPoll = old })
}

var podsGR = schema.GroupResource{Resource: "pods"}

func TestDrain(t *testing.T) {

	fastDrainPoll(t)
	d := &drainK8s{evictErr: map[string]error{
		"web/gone":    apierrors.NewNotFound(podsGR, "gone"),
		"web/guarded": apierrors.NewTooManyRequests("Cannot evict pod as it would violate the pod's disruption budget.", 0),
	}}

	// api-0 takes two checks to go; cache-0 is replaced at once by a new pod of the same name (a StatefulSet's).
	checks := map[string]int{}
	d.getPod = func(ref string) ([]byte, error) {
		checks[ref]++
		switch {
		case ref == "web/api-0" && checks[ref] <= 2:
			return []byte(`{"metadata":{"uid":"u-api"}}`), nil
		case ref == "web/cache-0":
			return []byte(`{"metadata":{"uid":"u-cache-new"}}`), nil
		}
		return nil, apierrors.NewNotFound(podsGR, ref)
	}

	pods := []domain.DrainPod{
		{Namespace: "web", Name: "api-0", UID: "u-api"},
		{Namespace: "kube-system", Name: "proxy-x", Skip: "DaemonSet"},
		{Namespace: "web", Name: "cache-0", UID: "u-cache"},
		{Namespace: "web", Name: "gone"},
		{Namespace: "web", Name: "guarded"},
	}

	var progress []domain.DrainProgress
	res, err := NewActions(d.fake()).Drain(context.Background(), "node-1", pods, func(p domain.DrainProgress) { progress = append(progress, p) })
	if err != nil {
		t.Fatalf("Drain() error = %v", err)
	}

	// Cordon first, then evict all but the skipped pods; a gone pod counts as evicted, a guarded one is reported.
	if want := []string{"cordon node-1", "evict web/api-0", "evict web/cache-0", "evict web/gone", "evict web/guarded"}; !reflect.DeepEqual(d.calls, want) {
		t.Errorf("calls = %q\nwant %q", d.calls, want)
	}
	want := domain.DrainResult{Evicted: []string{"web/api-0", "web/cache-0", "web/gone"}, Blocked: []string{"web/guarded"}}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("result = %+v\nwant %+v", res, want)
	}

	// It only returns once api-0 is gone, reporting the wait.
	if checks["web/api-0"] != 3 {
		t.Errorf("api-0 checked %d times, want 3 (until it was gone)", checks["web/api-0"])
	}
	wantProgress := []domain.DrainProgress{
		{Evicted: 1, Total: 4}, {Evicted: 2, Total: 4}, {Evicted: 3, Total: 4}, {Evicted: 3, Total: 4},
		{Evicted: 3, Total: 4, Waiting: true, Terminating: 1}, {Evicted: 3, Total: 4, Waiting: true, Terminating: 1},
	}
	if !reflect.DeepEqual(progress, wantProgress) {
		t.Errorf("progress = %+v\nwant %+v", progress, wantProgress)
	}
}

func TestDrainEndsEarly(t *testing.T) {

	fastDrainPoll(t)
	pods := []domain.DrainPod{{Namespace: "web", Name: "api-0", UID: "u-api"}, {Namespace: "web", Name: "db-0", UID: "u-db"}}
	stuck := func(string) ([]byte, error) { return []byte(`{"metadata":{"uid":"u-api"}}`), nil }

	// A pod that never goes: the timeout ends the wait, and the result names it.
	d := &drainK8s{getPod: func(ref string) ([]byte, error) {
		if ref == "web/db-0" {
			return nil, apierrors.NewNotFound(podsGR, ref)
		}
		return stuck(ref)
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	res, err := NewActions(d.fake()).Drain(ctx, "node-1", pods, nil)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "drain of node-1 ended with 1 pod still terminating") {
		t.Errorf("timeout: error = %v", err)
	}
	if !reflect.DeepEqual(res.Terminating, []string{"web/api-0"}) || len(res.Evicted) != 2 {
		t.Errorf("timeout: result = %+v, want both evicted and api-0 terminating", res)
	}

	// Stopped while evicting: what's evicted so far is still terminating, the rest isn't touched.
	ctx, cancel = context.WithCancel(context.Background())
	d = &drainK8s{getPod: stuck}
	f := d.fake()
	evict := f.evict
	f.evict = func(c context.Context, namespace, pod string) error {
		err := evict(c, namespace, pod)
		cancel()
		return err
	}
	res, err = NewActions(f).Drain(ctx, "node-1", pods, nil)
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "ended while evicting") {
		t.Errorf("stopped: error = %v", err)
	}
	if !reflect.DeepEqual(res.Terminating, []string{"web/api-0"}) {
		t.Errorf("stopped: result = %+v, want api-0 terminating", res)
	}

	// The pods can't be checked: the drain stops and says why.
	d = &drainK8s{getPod: func(ref string) ([]byte, error) {
		return nil, apierrors.NewForbidden(podsGR, ref, errors.New("rbac"))
	}}
	res, err = NewActions(d.fake()).Drain(context.Background(), "node-1", pods, nil)
	if err == nil || err.Error() != "couldn't check whether web/api-0 is gone: not allowed: you can't get pods in web" {
		t.Errorf("forbidden get: error = %v", err)
	}
	if len(res.Terminating) != 2 {
		t.Errorf("forbidden get: result = %+v, want both pods unaccounted for", res)
	}

	// A pod that can't be decoded.
	d = &drainK8s{getPod: func(string) ([]byte, error) { return []byte("nope"), nil }}
	if _, err := NewActions(d.fake()).Drain(context.Background(), "node-1", pods, nil); err == nil || !strings.Contains(err.Error(), "failed to decode pod web/api-0") {
		t.Errorf("bad pod: error = %v", err)
	}

	// Any other eviction failure stops the drain (the node stays cordoned).
	d = &drainK8s{getPod: stuck, evictErr: map[string]error{"web/db-0": apierrors.NewForbidden(podsGR, "db-0", errors.New("rbac"))}}
	res, err = NewActions(d.fake()).Drain(context.Background(), "node-1", pods, nil)
	if err == nil || err.Error() != "couldn't evict web/db-0: not allowed: you can't evict pods in web" {
		t.Errorf("forbidden eviction: error = %v", err)
	}
	if len(d.calls) != 3 || !reflect.DeepEqual(res.Terminating, []string{"web/api-0"}) {
		t.Errorf("forbidden eviction: calls = %q, result %+v", d.calls, res)
	}

	// If the node can't be cordoned, nothing is evicted.
	d = &drainK8s{cordonErr: errors.New("connection refused")}
	if _, err := NewActions(d.fake()).Drain(context.Background(), "node-1", pods, nil); err == nil {
		t.Error("cordon failing: want an error")
	}
	if len(d.calls) != 1 {
		t.Errorf("calls = %q, want only the cordon", d.calls)
	}
}

func TestDrainReportsPodsThatArrivedAfterThePlan(t *testing.T) {

	fastDrainPoll(t)
	gone := func(ref string) ([]byte, error) { return nil, apierrors.NewNotFound(podsGR, ref) }
	planned := []domain.DrainPod{
		{Namespace: "web", Name: "api-0", UID: "u-api"},
		{Namespace: "web", Name: "orphan", UID: "u-orphan", Unmanaged: true, Skip: "unmanaged"},
	}

	// Checked again: the orphan left for want of Force, a DaemonSet pod, and a bare pod that came after the plan.
	d := &drainK8s{getPod: gone, listed: `{"items":[
		{"metadata":{"namespace":"web","name":"orphan","uid":"u-orphan"}},
		{"metadata":{"namespace":"kube-system","name":"proxy-y","uid":"u-ds","ownerReferences":[{"kind":"DaemonSet","name":"proxy","controller":true}]}},
		{"metadata":{"namespace":"web","name":"late","uid":"u-late"}}]}`}

	res, err := NewActions(d.fake()).Drain(context.Background(), "node-1", planned, nil)
	if err != nil {
		t.Fatalf("Drain() error = %v", err)
	}
	if !reflect.DeepEqual(res.Late, []string{"web/late"}) {
		t.Errorf("Late = %v, want [web/late]: not planned, so not evicted, and not a DaemonSet pod", res.Late)
	}

	// If the node can't be checked again, the drain says so rather than claiming it's empty.
	d = &drainK8s{getPod: gone, listErr: errors.New("connection refused")}
	if _, err := NewActions(d.fake()).Drain(context.Background(), "node-1", planned, nil); err == nil || !strings.Contains(err.Error(), "couldn't check node-1 again") {
		t.Errorf("Drain() error = %v, want it to say the node couldn't be checked again", err)
	}
}

func TestPlanDrainSaysWhetherTheNodeIsAlreadyCordoned(t *testing.T) {

	cordoned := `{"items":[{"metadata":{"name":"node-1"},"spec":{"unschedulable":true},"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}`
	for name, tc := range map[string]struct {
		nodes string
		want  bool
	}{
		"cordoned":     {cordoned, true},
		"not cordoned": {nodesWith([3]string{"node-2", "true", "True"}), false}, // another node's cordon isn't this one's
		"single node":  {nodesWith(), false},
	} {
		plan, err := NewActions(nodeLists(t, `{"items":[]}`, tc.nodes, nil, nil)).PlanDrain(context.Background(), "node-1")
		if err != nil || plan.Cordoned != tc.want {
			t.Errorf("%s: Cordoned = %v, err %v; want %v", name, plan != nil && plan.Cordoned, err, tc.want)
		}
	}
}
