package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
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
	h.waitFor("node-1", "y / a / E YAML / Actions / Events")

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

	// The dialog shows what goes, what stays and what's lost, and needs the name; Force starts unticked.
	h.rune('D')
	h.waitFor("Drain node/node-1?",
		"Cordons it, then evicts 2 pods (PDBs are respected):",
		"  web/api-0 ",
		"  web/cache-0 ",
		"Stays: 1 DaemonSet pod, 1 static pod.",
		"No controller, so 1 pod won't come back if evicted; they stay",
		"  default/debug ",
		"Their emptyDir data is lost:",
		"Type node-1 to confirm:",
		"Force: ")
	if s := h.text(); strings.Contains(s, "only schedulable node") || strings.Contains(s, "to scroll") {
		t.Errorf("a short plan needs no warning or scrolling:\n%s", s)
	}

	h.typing("node-1")
	h.key(tcell.KeyEnter)

	// Without Force the pod with no controller stays, and the outcome says so instead of claiming success.
	h.waitFor("Draining node/node-1", "⚠ node-1 is cordoned, but 1 pod stayed on it.", "Left on the node, no controller", "default/debug", "Close")
	if got := act.made(); len(got) != 1 || got[0] != "drain node-1: web/api-0, web/cache-0" {
		t.Errorf("changes = %v, want only the pods with a controller evicted", got)
	}
	h.key(tcell.KeyEsc)
	h.waitGone("Draining node/node-1")
}

func TestDrainForce(t *testing.T) {

	act := &fakeActions{plan: testPlan()}
	h, _ := nodeActionsHarness(t, act)

	// Tab to Force, Space ticks it, Enter confirms (it doesn't untick it).
	h.rune('D')
	h.waitFor("Type node-1 to confirm:", "Force: ", "[ ]")
	h.typing("node-1")
	h.key(tcell.KeyTab)
	h.rune(' ')
	h.waitFor("[x]")
	h.key(tcell.KeyEnter)

	h.waitFor("✓ Drained node-1: its pods are gone.", "✓ drained node-1")
	if got := act.made(); len(got) != 1 || got[0] != "drain node-1: web/api-0, web/cache-0, default/debug" {
		t.Errorf("changes = %v, want the pod with no controller evicted too", got)
	}
}

func TestDrainForceNeedsTheName(t *testing.T) {

	act := &fakeActions{plan: testPlan()}
	h, _ := nodeActionsHarness(t, act)

	// Enter on Force does nothing until the name is typed.
	h.rune('D')
	h.waitFor("Type node-1 to confirm:")
	h.key(tcell.KeyTab)
	h.rune(' ')
	h.key(tcell.KeyEnter)
	h.settle()
	if s := h.waitFor("Drain node/node-1?", "[x]"); strings.Contains(s, "Draining") || len(act.made()) != 0 {
		t.Errorf("drained without the name typed: %v\n%s", act.made(), s)
	}
}

func TestDrainWithoutUnmanagedPodsHasNoForce(t *testing.T) {

	act := &fakeActions{plan: &domain.DrainPlan{Pods: []domain.DrainPod{{Namespace: "web", Name: "api-0"}}}}
	h, _ := nodeActionsHarness(t, act)

	h.rune('D')
	if s := h.waitFor("Type node-1 to confirm:"); strings.Contains(s, "Force:") {
		t.Errorf("Force offered with no pod that needs it:\n%s", s)
	}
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
		{nil, "⚠ node-1 is cordoned, but 2 pods stayed on it.", "⚠ node-1 is cordoned, but 2 pods stayed on it: web/b, web/d"},
		{fmt.Errorf("x: %w", context.Canceled), "⚠ Stopped. node-1 stays cordoned.", "⚠ drain of node-1 stopped; it stays cordoned"},
		{fmt.Errorf("x: %w", context.DeadlineExceeded), "✗ Timed out after 5m0s. node-1 stays cordoned;", "✗ drain of node-1 timed out"},
		{errors.New("not allowed"), "✗ Drain stopped: not allowed", "✗ drain of node-1 stopped: not allowed"},
	} {
		lines, notice := drainOutcome("node-1", res, []string{"web/d"}, tc.err)
		got := colourTag.ReplaceAllString(strings.Join(lines, "\n"), "")
		if !strings.HasPrefix(got, tc.head) || !strings.Contains(got, "Evicted: web/a") ||
			!strings.Contains(got, "kept these from being evicted: web/b") || !strings.Contains(got, "Still terminating: web/c") ||
			!strings.Contains(got, "drain with Force to evict them): web/d") {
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
	h.waitFor("node-1 is cordoned, but 2 pods stayed on it.", "A PodDisruptionBudget kept these from being evicted: web/api-0")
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

	// Only pods with no controller: it's cordoned, and they go only with Force. The warning comes first, so scrolling can't hide it.
	plan = &domain.DrainPlan{Pods: []domain.DrainPod{{Namespace: "web", Name: "debug", Unmanaged: true}}, OnlyNode: true}
	want := "This is the only schedulable node: evicted pods will have nowhere to go.\n" +
		"Cordons it; no pod with a controller to evict.\n" +
		"No controller, so 1 pod won't come back if evicted; they stay on the node unless you tick Force (Tab, then Space):\n" +
		"  web/debug"
	if got := text(plan); got != want {
		t.Errorf("only unmanaged pods:\n got %q\nwant %q", got, want)
	}

	// Every pod is listed, one per line, never cut short.
	plan = &domain.DrainPlan{}
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		plan.Pods = append(plan.Pods, domain.DrainPod{Namespace: "web", Name: n})
	}
	if got, want := text(plan), "Cordons it, then evicts 6 pods (PDBs are respected):\n  web/a\n  web/b\n  web/c\n  web/d\n  web/e\n  web/f"; got != want {
		t.Errorf("long list:\n got %q\nwant %q", got, want)
	}
}

func TestDrainDialogScrollsALongList(t *testing.T) {

	plan := &domain.DrainPlan{}
	for i := 1; i <= 60; i++ {
		plan.Pods = append(plan.Pods, domain.DrainPod{Namespace: "web", Name: fmt.Sprintf("pod-%02d", i)})
	}
	act := &fakeActions{plan: plan}
	h, _ := nodeActionsHarness(t, act)

	// The dialog fits the screen and says it scrolls; the name field still has focus.
	h.rune('D')
	s := h.waitFor("Drain node/node-1? · ↑/↓ PgUp/PgDn to scroll", "evicts 60 pods", "web/pod-01", "Type node-1 to confirm:")
	if strings.Contains(s, "web/pod-60") {
		t.Fatalf("60 pods fit a 50-row screen? the list should scroll:\n%s", s)
	}

	// PgDn and ↓ reach the last pod; PgUp goes back to the top.
	for i := 0; i < 5; i++ {
		h.key(tcell.KeyPgDn)
	}
	h.key(tcell.KeyDown)
	h.waitFor("web/pod-60")
	h.waitGone("evicts 60 pods")
	for i := 0; i < 5; i++ {
		h.key(tcell.KeyPgUp)
	}
	h.key(tcell.KeyUp)
	h.waitFor("evicts 60 pods", "web/pod-01")

	// Typing and Enter still confirm.
	h.typing("node-1")
	h.key(tcell.KeyEnter)
	h.waitFor("Draining node/node-1")
	if got := act.made(); len(got) != 1 || !strings.HasSuffix(got[0], "web/pod-60") {
		t.Errorf("changes = %v, want the drain of all 60 pods", got)
	}
}

func TestReadOnlyHasNoNodeActions(t *testing.T) {

	deps, res, _, _, _ := testDeps() // no Actions: --read-only
	res.set("nodes", nodesTable(), nil)

	h := newHarness(t, deps)
	h.push(MainScreen)
	if s := h.waitFor("node-1", "y / E     YAML / Events"); strings.Contains(s, "Actions") {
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
	if got := wrappedHeight([]string{"", "[bad]short[-]"}, 30); got != 2 {
		t.Errorf("empty and tagged lines: %d rows, want 2", got)
	}
}

func TestDrainDialogOnAShortScreen(t *testing.T) {

	plan := &domain.DrainPlan{}
	for i := 1; i <= 12; i++ {
		plan.Pods = append(plan.Pods, domain.DrainPod{Namespace: "web", Name: fmt.Sprintf("pod-%02d", i), Unmanaged: true})
	}
	act := &fakeActions{plan: plan}
	h, _ := nodeActionsHarness(t, act)
	h.screen.SetSize(80, 24)
	h.settle() // laid out at the new size before the dialog measures the screen

	// The prompt and fields lose their blank rows, so four rows of the plan show next to Name, Force and the buttons.
	h.rune('D')
	h.waitFor("PgUp/PgDn to scroll", "Context    prod-cluster", "Cordons it", "No controller, so 12 pods", "Type node-1 to confirm:", "Name:", "Force:", "Cancel", "Drain ")

	// PgDn pages through the plan to its last pod, PgUp back to the top.
	for range 12 {
		h.key(tcell.KeyPgDn)
	}
	h.waitFor("web/pod-12")
	for range 12 {
		h.key(tcell.KeyPgUp)
	}
	h.waitFor("Context")
	h.waitGone("web/pod-12")
}

func TestDialogPagesWhenOneRowShows(t *testing.T) {

	info := tview.NewTextView().SetText("a\nb\nc").ScrollTo(0, 0) // at the top, as once drawn
	form := tview.NewForm()
	s := newDialogScroll(info, form)
	s.total, s.shown = 3, 1

	// With one row shown, PgDn and PgUp still move a row.
	form.GetInputCapture()(tcell.NewEventKey(tcell.KeyPgDn, 0, tcell.ModNone))
	if row, _ := info.GetScrollOffset(); row != 1 {
		t.Errorf("after PgDn row = %d, want 1", row)
	}
	form.GetInputCapture()(tcell.NewEventKey(tcell.KeyPgUp, 0, tcell.ModNone))
	if row, _ := info.GetScrollOffset(); row != 0 {
		t.Errorf("after PgUp row = %d, want 0", row)
	}
}

func TestDrainOutcomeCountsPodsThatArrivedAfterThePlan(t *testing.T) {

	// Force on: everything planned went, but a pod that came later is still there, so it isn't "gone".
	res := domain.DrainResult{Evicted: []string{"web/a"}, Late: []string{"web/late"}}
	lines, notice := drainOutcome("node-1", res, nil, nil)
	got := colourTag.ReplaceAllString(strings.Join(lines, "\n"), "")
	if !strings.HasPrefix(got, "⚠ node-1 is cordoned, but 1 pod stayed on it.") || !strings.Contains(got, "Arrived after the plan, so not evicted: web/late") || strings.Contains(got, "gone") {
		t.Errorf("lines = %q, want the late pod counted and named", got)
	}
	if !strings.Contains(notice, "1 pod stayed on it: web/late") {
		t.Errorf("notice = %q, want the late pod named", notice)
	}

	// Force off: the late pod adds to those left without a controller.
	lines, _ = drainOutcome("node-1", res, []string{"web/o1", "web/o2", "web/o3"}, nil)
	if got := colourTag.ReplaceAllString(lines[0], ""); got != "⚠ node-1 is cordoned, but 4 pods stayed on it." {
		t.Errorf("head = %q, want 4 pods stayed", got)
	}
}

func TestDrainDetailsSayTheNodeIsAlreadyCordoned(t *testing.T) {

	text := func(plan *domain.DrainPlan) string {
		return colourTag.ReplaceAllString(strings.Join(drainDetails(plan), "\n"), "")
	}
	for name, tc := range map[string]struct {
		pods       []domain.DrainPod
		want, gone string
	}{
		"pods to evict":  {[]domain.DrainPod{{Namespace: "web", Name: "api-0"}}, "It's already cordoned; evicts 1 pod (PDBs are respected):", "Cordons it"},
		"only unmanaged": {[]domain.DrainPod{{Namespace: "web", Name: "debug", Unmanaged: true}}, "It's already cordoned; no pod with a controller to evict.", "Cordons it"},
		"nothing":        {[]domain.DrainPod{{Namespace: "kube-system", Name: "proxy", Skip: "DaemonSet"}}, "No pods to evict, and it's already cordoned.", "only cordoned"},
	} {
		got := text(&domain.DrainPlan{Pods: tc.pods, Cordoned: true})
		if !strings.Contains(got, tc.want) || strings.Contains(got, tc.gone) {
			t.Errorf("%s: %q, want %q and no %q", name, got, tc.want, tc.gone)
		}
	}
}

func TestNodeScreenKeepsItsPodListOnShortScreens(t *testing.T) {

	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()

	usage, pods, desc := tview.NewBox(), tview.NewBox(), tview.NewBox()
	l := &nodeLayout{Flex: tview.NewFlex().SetDirection(tview.FlexRow), usage: usage, pods: pods, desc: desc}
	l.AddItem(usage, usageRows, 0, false).AddItem(pods, 0, 3, true).AddItem(desc, 0, 2, false)

	// The screen's rows: tall, at 80x24, and at 80x24 with the kubectl panel open. The pod list always keeps a header and a row.
	for _, tc := range []struct{ h, usage, pods, desc int }{{30, 7, 13, 10}, {11, 4, 4, 3}, {8, 3, 5, 0}} {
		screen.SetSize(80, tc.h)
		l.SetRect(0, 0, 80, tc.h)
		l.Draw(screen)
		_, _, _, uh := usage.GetRect()
		_, _, _, ph := pods.GetRect()
		_, _, _, dh := desc.GetRect()
		if uh != tc.usage || ph != tc.pods || dh != tc.desc {
			t.Errorf("%d rows: usage %d, pods %d, description %d; want %d, %d, %d", tc.h, uh, ph, dh, tc.usage, tc.pods, tc.desc)
		}
	}
}
