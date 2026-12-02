package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
)

// nodeActionsHarness opens the overview with actions on, the Nodes panel focused on node-1.
func nodeActionsHarness(t *testing.T, act *fakeActions) (*harness, *fakeResources) {

	t.Helper()

	deps, res, _, _, _ := testDeps()
	deps.Actions, deps.Context = act, "prod-cluster"
	res.set("nodes", nodesTable(), nil)
	res.set("namespaces", namespacesTable(), nil)

	h := newHarness(t, deps)
	h.push(MainScreen)
	h.waitFor("node-1", "y / a     YAML / Actions")

	return h, res
}

// testPlan has every kind of pod a drain meets.
func testPlan() *domain.DrainPlan {
	return &domain.DrainPlan{Pods: []domain.DrainPod{
		{Namespace: "web", Name: "api-0"},
		{Namespace: "web", Name: "cache-0", EmptyDir: true},
		{Namespace: "default", Name: "debug", Unmanaged: true},
		{Namespace: "kube-system", Name: "kube-proxy-x", Skip: "DaemonSet"},
		{Namespace: "kube-system", Name: "etcd-node-1", Skip: "static"},
	}}
}

func TestNodeActionMenu(t *testing.T) {

	h, _ := nodeActionsHarness(t, &fakeActions{})

	h.rune('a')
	s := h.waitFor("Actions: node/node-1", "(C) Cordon / Uncordon…", "(D) Drain…")
	if strings.Contains(s, "Delete") {
		t.Errorf("nodes can't be deleted, but the menu offers it:\n%s", s)
	}
	h.key(tcell.KeyEsc)
	h.waitGone("Actions: node/node-1")

	// Namespaces can only be edited: deleting one is too destructive for a key press.
	h.key(tcell.KeyTab)
	h.rune('a')
	if s := h.waitFor("Actions: namespace/web", "(e) Edit YAML…"); strings.Contains(s, "Delete") {
		t.Errorf("namespaces can't be deleted, but the menu offers it:\n%s", s)
	}
}

func TestCordonAndUncordon(t *testing.T) {

	act := &fakeActions{}
	h, res := nodeActionsHarness(t, act)
	_, lists := res.lastQuery("nodes")

	// A schedulable node is offered Cordon; running pods stay, so y is enough.
	h.rune('C')
	s := h.waitFor("Cordon node/node-1?", "Context    prod-cluster", "running pods stay.", "y confirms")
	if strings.Contains(s, "Namespace  ") { // the dialog's line, not the Namespaces panel
		t.Errorf("a node has no namespace, but the dialog shows one:\n%s", s)
	}
	h.rune('y')
	h.waitFor("✓ cordoned node/node-1")
	if _, n := res.lastQuery("nodes"); n != lists || res.watching("nodes") != 1 {
		t.Errorf("after cordoning: %d lists (want %d), %d watches (want 1)", n, lists, res.watching("nodes"))
	}

	// A cordoned node is offered Uncordon.
	act.mu.Lock()
	act.cordoned = true
	act.mu.Unlock()
	h.rune('C')
	h.waitFor("Uncordon node/node-1?", "New pods can be scheduled on it again.")
	h.rune('y')
	h.waitFor("✓ uncordoned node/node-1")

	if got := act.made(); len(got) != 2 || got[0] != "cordon node-1" || got[1] != "uncordon node-1" {
		t.Errorf("changes = %v, want cordon then uncordon", got)
	}

	// If the state can't be read, nothing is offered.
	act.mu.Lock()
	act.cordonErr = errors.New("connection refused")
	act.mu.Unlock()
	h.rune('C')
	h.waitFor("✗ connection refused")
}

func TestDrain(t *testing.T) {

	act := &fakeActions{plan: testPlan()}
	h, _ := nodeActionsHarness(t, act)

	// The dialog shows what goes, what stays and what's lost, and needs the name.
	h.rune('D')
	h.waitFor("Drain node/node-1?",
		"Cordons it, then evicts 3 pods (PDBs are respected):",
		"web/api-0, web/cache-0, default/debug",
		"Stays: 1 DaemonSet pod, 1 static pod.",
		"No controller, so they won't come back: default/debug",
		"Their emptyDir data is lost: web/cache-0",
		"Type node-1 to confirm:")
	if s := h.text(); strings.Contains(s, "only schedulable node") {
		t.Errorf("other nodes can take the pods, but the dialog says otherwise:\n%s", s)
	}

	h.typing("node-1")
	h.key(tcell.KeyEnter)

	// The outcome stays in the dialog, which only claims success once the pods are gone, until it's closed.
	h.waitFor("Draining node/node-1", "✓ Drained node-1: its pods are gone.", "Evicted: web/api-0, web/cache-0", "Close", "✓ drained node-1")
	if got := act.made(); len(got) != 1 || got[0] != "drain node-1 (5 pods)" {
		t.Errorf("changes = %v, want the drain with the planned pods", got)
	}
	h.key(tcell.KeyEsc)
	h.waitGone("Draining node/node-1")
}

func TestDrainStop(t *testing.T) {

	act := &fakeActions{plan: testPlan(), drainHangs: true}
	h, _ := nodeActionsHarness(t, act)

	h.rune('D')
	h.waitFor("Type node-1 to confirm:")
	h.typing("node-1")
	h.key(tcell.KeyEnter)
	h.waitFor("Draining node/node-1", "evicted 2/2; waiting for 2 pods to terminate…", "Stop")

	// Esc asks first; n and Esc both go back to the progress, still draining.
	h.key(tcell.KeyEsc)
	h.waitFor("Stop draining node/node-1?", "node-1 stays cordoned.")
	h.rune('n')
	h.waitFor("Draining node/node-1", "waiting for 2 pods to terminate…")
	h.key(tcell.KeyEsc)
	h.waitFor("Stop draining node/node-1?")
	h.key(tcell.KeyEsc)
	h.waitFor("Draining node/node-1", "waiting for 2 pods to terminate…")

	// y stops it, and the dialog says what was left.
	h.key(tcell.KeyEsc)
	h.waitFor("Stop draining node/node-1?")
	h.rune('y')
	h.waitFor("Draining node/node-1", "⚠ Stopped. node-1 stays cordoned.", "Still terminating: web/cache-0", "Close")
	h.key(tcell.KeyEsc)
	h.waitGone("Draining node/node-1")
}

func TestDrainOutcome(t *testing.T) {

	res := domain.DrainResult{Evicted: []string{"web/a"}, Blocked: []string{"web/b"}, Terminating: []string{"web/c"}}
	for _, tc := range []struct {
		err          error
		head, notice string
	}{
		{nil, "⚠ node-1 is cordoned, but 1 pod couldn't be evicted.", "PodDisruptionBudget kept 1 pod from being evicted: web/b"},
		{fmt.Errorf("x: %w", context.Canceled), "⚠ Stopped. node-1 stays cordoned.", "⚠ drain of node-1 stopped; it stays cordoned"},
		{fmt.Errorf("x: %w", context.DeadlineExceeded), "✗ Timed out after 5m0s. node-1 stays cordoned;", "✗ drain of node-1 timed out"},
		{errors.New("not allowed"), "✗ Drain stopped: not allowed", "✗ drain of node-1 stopped: not allowed"},
	} {
		lines, notice := drainOutcome("node-1", res, tc.err)
		got := colourTag.ReplaceAllString(strings.Join(lines, "\n"), "")
		if !strings.HasPrefix(got, tc.head) || !strings.Contains(got, "Evicted: web/a") ||
			!strings.Contains(got, "kept these from being evicted: web/b") || !strings.Contains(got, "Still terminating: web/c") {
			t.Errorf("%v: lines = %q", tc.err, got)
		}
		if !strings.Contains(notice, tc.notice) {
			t.Errorf("%v: notice = %q, want %q", tc.err, notice, tc.notice)
		}
	}
}

func TestDrainBlockedByABudget(t *testing.T) {

	act := &fakeActions{plan: testPlan(), blocked: []string{"web/api-0"}}
	h, _ := nodeActionsHarness(t, act)

	h.rune('D')
	h.waitFor("Type node-1 to confirm:")
	h.typing("node-1")
	h.key(tcell.KeyEnter)
	h.waitFor("node-1 is cordoned, but a PodDisruptionBudget kept 1 pod from being evicted: web/api-0")
}

func TestDrainFailures(t *testing.T) {

	// The plan can't be made: nothing is asked.
	act := &fakeActions{planErr: errors.New("not allowed: you can't list pods in this cluster")}
	h, _ := nodeActionsHarness(t, act)
	h.rune('D')
	h.waitFor("✗ not allowed: you can't list pods in this cluster")

	// The drain itself fails.
	act.mu.Lock()
	act.plan, act.planErr, act.changeErr = testPlan(), nil, errors.New("not allowed: you can't cordon nodes in this cluster")
	act.mu.Unlock()
	h.rune('D')
	h.waitFor("Type node-1 to confirm:")
	h.typing("node-1")
	h.key(tcell.KeyEnter)
	h.waitFor("✗ drain of node-1 stopped: not allowed: you can't cordon nodes in this cluster")
}

func TestDrainDetails(t *testing.T) {

	text := func(plan *domain.DrainPlan) string {
		return colourTag.ReplaceAllString(strings.Join(drainDetails(plan), "\n"), "")
	}

	// The only schedulable node: evicted pods have nowhere to go.
	plan := &domain.DrainPlan{Pods: []domain.DrainPod{{Namespace: "web", Name: "api-0"}}, OnlyNode: true}
	if got := text(plan); !strings.Contains(got, "This is the only schedulable node: evicted pods will have nowhere to go.") {
		t.Errorf("single node: %q", got)
	}

	// Nothing to evict: it's only cordoned, and there's no reason to warn.
	plan = &domain.DrainPlan{Pods: []domain.DrainPod{{Namespace: "kube-system", Name: "proxy", Skip: "DaemonSet"}}, OnlyNode: true}
	if got, want := text(plan), "No pods to evict: it's only cordoned.\nStays: 1 DaemonSet pod."; got != want {
		t.Errorf("nothing to evict:\n got %q\nwant %q", got, want)
	}

	// Long lists are cut short.
	plan = &domain.DrainPlan{}
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		plan.Pods = append(plan.Pods, domain.DrainPod{Namespace: "web", Name: n})
	}
	if got := text(plan); !strings.Contains(got, "evicts 6 pods") || !strings.Contains(got, "web/a, web/b, web/c, web/d, and 2 more") {
		t.Errorf("long list: %q", got)
	}
}

func TestReadOnlyHasNoNodeActions(t *testing.T) {

	deps, res, _, _, _ := testDeps() // no Actions: --read-only
	res.set("nodes", nodesTable(), nil)

	h := newHarness(t, deps)
	h.push(MainScreen)
	if s := h.waitFor("node-1", "y         YAML"); strings.Contains(s, "Actions") {
		t.Errorf("read-only Keys box mentions actions:\n%s", s)
	}

	for _, r := range "aCD" {
		h.rune(r)
	}
	h.settle()
	if s := h.text(); strings.Contains(s, "Actions:") || strings.Contains(s, "node/node-1?") {
		t.Errorf("a node action ran in read-only mode:\n%s", s)
	}
}

func TestWrappedHeightWrapsWords(t *testing.T) {

	// Word wrapping needs more rows than the character count suggests: the dialog must not clip the last line.
	line := "Evicted: qa-drain/movable-6f775f7c7d-ktqvh, qa-drain/scratch-58988b7bdd-8wrhd, qa-shop/db-0"
	if got, chars := wrappedHeight([]string{line}, 30), (len(line)+29)/30; got <= chars {
		t.Errorf("wrappedHeight = %d, want more than the %d rows of a character wrap", got, chars)
	}
	if got := wrappedHeight([]string{"", "[red]short[-]"}, 30); got != 2 {
		t.Errorf("empty and tagged lines: %d rows, want 2", got)
	}
}
