package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// fakeActions records the changes made; what it reports (a pod's owner, replicas, an HPA) is set per test.
type fakeActions struct {
	mu          sync.Mutex
	ownerKind   string
	owner       string
	ownerErr    error
	phase       string        // the pod's phase, e.g. "Succeeded"
	ownerGate   chan struct{} // when set, PodController waits for it to close
	deleteErr   error
	terminating bool     // deleted objects are still there, terminating
	deleted     []string // "kind namespace/name"
	replicas    int32
	hpa         string
	replicasErr error
	changeErr   error    // for restarts, scaling, cordoning and draining
	changes     []string // e.g. "restart Deployment web/api", "scale Deployment web/api to 5", "cordon node-1"
	cordoned    bool
	cordonErr   error // reading whether a node is cordoned
	plan        *domain.DrainPlan
	planErr     error
	blocked     []string // pods a PodDisruptionBudget protects during a drain
	drainHangs  bool     // the drain waits on terminating pods until its context ends
	yamls       []string // EditYAML's answers in turn; the last repeats
	yamlErr     error
	applyErrs   []error  // ApplyYAML's answers in turn; nil once used up
	applied     []string // "dry-run: <yaml>" or "save: <yaml>"
}

func (f *fakeActions) EditYAML(context.Context, domain.Kind, string, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.yamlErr != nil {
		return "", f.yamlErr
	}
	y := f.yamls[0]
	if len(f.yamls) > 1 {
		f.yamls = f.yamls[1:]
	}
	return y, nil
}

func (f *fakeActions) ApplyYAML(_ context.Context, _ domain.Kind, _, _, edited string, dryRun bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	how := "save: "
	if dryRun {
		how = "dry-run: "
	}
	f.applied = append(f.applied, how+edited)
	if len(f.applyErrs) == 0 {
		return nil
	}
	err := f.applyErrs[0]
	f.applyErrs = f.applyErrs[1:]
	return err
}

func (f *fakeActions) applies() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.applied...)
}

func (f *fakeActions) NodeCordoned(context.Context, string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cordoned, f.cordonErr
}

func (f *fakeActions) Cordon(_ context.Context, node string, on bool) error {
	verb := "uncordon "
	if on {
		verb = "cordon "
	}
	return f.change(verb + node)
}

func (f *fakeActions) PlanDrain(context.Context, string) (*domain.DrainPlan, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.plan, f.planErr
}

func (f *fakeActions) Drain(ctx context.Context, node string, pods []domain.DrainPod, progress func(domain.DrainProgress)) (domain.DrainResult, error) {
	var evict []string
	for _, p := range pods {
		if p.Skip == "" {
			evict = append(evict, p.Namespace+"/"+p.Name)
		}
	}
	if err := f.change(fmt.Sprintf("drain %s: %s", node, strings.Join(evict, ", "))); err != nil {
		return domain.DrainResult{}, err
	}
	progress(domain.DrainProgress{Evicted: 1, Total: 2})
	progress(domain.DrainProgress{Evicted: 2, Total: 2, Waiting: true, Terminating: 2})
	f.mu.Lock()
	res := domain.DrainResult{Evicted: []string{"web/api-0", "web/cache-0"}, Blocked: f.blocked}
	hangs := f.drainHangs
	f.mu.Unlock()
	if hangs {
		<-ctx.Done()
		res.Terminating = []string{"web/cache-0"}
		return res, fmt.Errorf("drain of %s ended with 1 pod still terminating: %w", node, ctx.Err())
	}
	return res, nil
}

func (f *fakeActions) RolloutRestart(_ context.Context, kind domain.Kind, namespace, name string) error {
	return f.change("restart " + kind.Kind + " " + namespace + "/" + name)
}

func (f *fakeActions) Replicas(context.Context, domain.Kind, string, string) (int32, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.replicas, f.hpa, f.replicasErr
}

func (f *fakeActions) Scale(_ context.Context, kind domain.Kind, namespace, name string, replicas int32) error {
	return f.change(fmt.Sprintf("scale %s %s/%s to %d", kind.Kind, namespace, name, replicas))
}

func (f *fakeActions) change(c string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.changeErr != nil {
		return f.changeErr
	}
	f.changes = append(f.changes, c)
	return nil
}

func (f *fakeActions) made() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.changes...)
}

func (f *fakeActions) PodController(context.Context, string, string) (string, string, string, error) {
	if f.ownerGate != nil {
		<-f.ownerGate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ownerKind, f.owner, f.phase, f.ownerErr
}

func (f *fakeActions) Delete(_ context.Context, kind domain.Kind, namespace, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return false, f.deleteErr
	}
	f.deleted = append(f.deleted, kind.Kind+" "+namespace+"/"+name)
	return !f.terminating, nil
}

func (f *fakeActions) deletes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.deleted...)
}

// actionsHarness opens the namespace screen of "web" with actions enabled, on the Pods items.
func actionsHarness(t *testing.T, act *fakeActions) (*harness, *fakeResources) {

	t.Helper()

	deps, res, _, _, _ := testDeps()
	deps.Actions, deps.Context = act, "prod-cluster"
	res.set("pods", podTable("web-0", "web-1"), nil)
	res.set("deployments", &domain.Table{Headers: []string{"NAME", "READY"}, Rows: []domain.Row{
		{Namespace: "web", Name: "api", Cells: []string{"api", "2/2"}},
	}}, nil)
	res.set("daemonsets", &domain.Table{Headers: []string{"NAME", "READY"}, Rows: []domain.Row{
		{Namespace: "web", Name: "agent", Cells: []string{"agent", "1/1"}},
	}}, nil)

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor("web-1", "y / a / E YAML / Actions / Events")
	h.key(tcell.KeyEnter) // into the items

	return h, res
}

// showKind moves from the items to the resource type at row (Pods is 0) and back into its items.
func (h *harness) showKind(row int, want string) {
	h.t.Helper()
	h.key(tcell.KeyBacktab)
	h.key(tcell.KeyHome)
	for i := 0; i < row; i++ {
		h.key(tcell.KeyDown)
	}
	h.waitFor(want)
	h.key(tcell.KeyTab)
}

func TestActionMenu(t *testing.T) {

	act := &fakeActions{ownerKind: "ReplicaSet", owner: "web-7d4f"}
	h, _ := actionsHarness(t, act)

	// a lists what can be done to the selected pod; Esc closes it without doing anything.
	h.rune('a')
	h.waitFor("Actions: pod/web-0", "(d) Delete…")
	h.key(tcell.KeyEsc)
	h.waitGone("Actions: pod/web-0")
	h.waitTop("web") // Esc closed the menu, not the screen

	// Its key picks an action, which asks first.
	h.rune('a')
	h.waitFor("(d) Delete…")
	h.rune('d')
	h.waitFor("Delete pod/web-0?", "Managed by ReplicaSet web-7d4f")
	h.key(tcell.KeyEsc)
	h.waitGone("Delete pod/web-0?")

	// Clicking a menu entry works too.
	h.rune('a')
	h.clickOnce(h.locate("Delete…"))
	h.waitFor("Delete pod/web-0?")
	h.key(tcell.KeyEsc)

	if got := act.deletes(); len(got) != 0 {
		t.Errorf("nothing was confirmed, but deleted %v", got)
	}
}

func TestDeleteManagedPod(t *testing.T) {

	act := &fakeActions{ownerKind: "ReplicaSet", owner: "web-7d4f"}
	h, res := actionsHarness(t, act)
	_, lists := res.lastQuery("pods")

	// d asks, showing the cluster and namespace and that the pod will be replaced.
	h.key(tcell.KeyDown)
	h.rune('d')
	screen := h.waitFor("Delete pod/web-1?", "Context    prod-cluster", "Namespace  web",
		"Managed by ReplicaSet web-7d4f: a new pod will replace it.", "y confirms")
	if strings.Contains(screen, "Type web-1") {
		t.Errorf("a managed pod shouldn't need its name typed:\n%s", screen)
	}

	// The dialog starts on Cancel: Enter backs out.
	h.key(tcell.KeyEnter)
	h.waitGone("Delete pod/web-1?")
	h.settle()
	if got := act.deletes(); len(got) != 0 {
		t.Fatalf("Enter on the default button deleted %v", got)
	}

	// y confirms: the pod is deleted and reported. The watch shows the change: no need to list again.
	h.rune('d')
	h.waitFor("Delete pod/web-1?")
	h.rune('y')
	h.waitFor("✓ deleted pod/web-1")
	if got := act.deletes(); len(got) != 1 || got[0] != "Pod web/web-1" {
		t.Errorf("deleted %v, want [Pod web/web-1]", got)
	}
	if _, n := res.lastQuery("pods"); n != lists || res.watching("pods") != 1 {
		t.Errorf("after the delete: %d lists (want %d), %d watches (want 1)", n, lists, res.watching("pods"))
	}
}

func TestDeleteNeedsTheNameTyped(t *testing.T) {

	act := &fakeActions{}
	h, _ := actionsHarness(t, act)

	// A Deployment takes its pods with it: the name must be typed.
	h.key(tcell.KeyBacktab)
	h.key(tcell.KeyDown) // Deployments
	h.waitFor("api")
	h.key(tcell.KeyTab)
	h.rune('d')
	h.waitFor("Delete deployment/api?", "Its ReplicaSets and pods are deleted too.", "This can't be undone.", "Type api to confirm:")

	// y is just typing here, and a wrong name doesn't confirm.
	h.typing("y")
	h.key(tcell.KeyEnter)
	h.settle()
	if got := act.deletes(); len(got) != 0 {
		t.Fatalf("deleted %v before the name was typed", got)
	}

	// The right name and Enter deletes it.
	h.key(tcell.KeyEsc)
	h.waitGone("Delete deployment/api?")
	h.rune('d')
	h.waitFor("Type api to confirm:")
	h.typing("api")
	h.key(tcell.KeyEnter)
	h.waitFor("✓ deleted deployment/api")
	if got := act.deletes(); len(got) != 1 || got[0] != "Deployment web/api" {
		t.Errorf("deleted %v, want [Deployment web/api]", got)
	}

	// Keys still work afterwards: the Enter that closed the dialog didn't strand the focus in it.
	h.rune('a')
	h.waitFor("Actions: deployment/api")
}

func TestDeleteStandalonePodNeedsTheName(t *testing.T) {

	act := &fakeActions{} // no controller
	h, _ := actionsHarness(t, act)

	h.rune('d')
	h.waitFor("Delete pod/web-0?", "No controller owns this pod: it won't come back.", "Type web-0 to confirm:")

	h.typing("web-0")
	h.key(tcell.KeyEnter)
	h.waitFor("✓ deleted pod/web-0")
}

func TestDeleteFinishedJobPodNeedsTheName(t *testing.T) {

	act := &fakeActions{ownerKind: "Job", owner: "migrate", phase: "Succeeded"}
	h, _ := actionsHarness(t, act)

	// Its Job won't replace it, so y alone must not delete it and lose its logs.
	h.rune('d')
	h.waitFor("Delete pod/web-0?", "Owned by Job migrate, but it has finished (Succeeded):", "nothing replaces it, and its logs are lost.", "Type web-0 to confirm:")
	h.rune('y')
	h.settle()
	if got := act.deletes(); len(got) != 0 {
		t.Fatalf("y deleted a finished Job's pod: %v", got)
	}

	h.key(tcell.KeyBackspace2)
	h.typing("web-0")
	h.key(tcell.KeyEnter)
	h.waitFor("✓ deleted pod/web-0")
}

func TestDeleteFailureIsReported(t *testing.T) {

	act := &fakeActions{ownerKind: "ReplicaSet", owner: "web-7d4f",
		deleteErr: errors.New("not allowed: you can't delete pods in web")}
	h, _ := actionsHarness(t, act)

	h.rune('d')
	h.waitFor("Delete pod/web-0?")
	h.rune('y')
	h.waitFor("✗ not allowed: you can't delete pods in web")
}

func TestReadOnlyHasNoActions(t *testing.T) {

	deps, res, _, _, _ := testDeps() // no Actions: --read-only
	res.set("pods", podTable("web-0"), nil)

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	screen := h.waitFor("web-0", "y / E     YAML / Events")
	if strings.Contains(screen, "Actions") {
		t.Errorf("read-only Keys box mentions actions:\n%s", screen)
	}

	h.key(tcell.KeyEnter)
	for _, r := range "adRS" {
		h.rune(r)
	}
	h.settle()
	if s := h.text(); strings.Contains(s, "Actions:") || strings.Contains(s, "Delete pod") {
		t.Errorf("a or d did something in read-only mode:\n%s", s)
	}

	h.rune('?')
	if s := h.waitFor("Keys: web"); strings.Contains(s, "Actions menu") {
		t.Errorf("read-only help lists actions:\n%s", s)
	}
}

func TestPodListsHaveActions(t *testing.T) {

	for name, open := range map[string]func(n *navT, d Deps) *screenT{
		"node": func(n *navT, d Deps) *screenT { return NodeScreen(n, d, "node-1") },
		"workload": func(n *navT, d Deps) *screenT {
			return WorkloadPodsScreen(n, d, domain.NamespacedKinds[1], "web", "api")
		},
	} {
		t.Run(name, func(t *testing.T) {

			deps, res, logs, _, _ := testDeps()
			act := &fakeActions{ownerKind: "ReplicaSet", owner: "api-5c9"}
			deps.Actions = act
			deps.Nodes = &fakeNodes{usage: &domain.NodeUsage{}}
			logs.selector = "app=api"
			res.set("pods", podTable("api-0"), nil)

			h := newHarness(t, deps)
			h.push(open)
			h.waitFor("api-0", "a         Actions")

			h.rune('a')
			h.rune('d')
			h.waitFor("Delete pod/api-0?")
			h.rune('y')
			h.waitFor("✓ deleted pod/api-0")
		})
	}
}

func TestPodDeleteDetails(t *testing.T) {

	for _, tc := range []struct {
		kind, name, phase string
		err               error
		want              string
		heavy             bool
	}{
		{"ReplicaSet", "web-7d4f", "Running", nil, "Managed by ReplicaSet web-7d4f: a new pod will replace it.", false},
		{"StatefulSet", "db", "Running", nil, "Managed by StatefulSet db: a new pod will replace it.", false},
		{"DaemonSet", "agent", "Pending", nil, "Managed by DaemonSet agent: a new pod will replace it.", false},
		{"Job", "migrate", "Running", nil, "Owned by Job migrate: it starts a new pod if it hasn't finished.", false},
		{"Node", "node-1", "Running", nil, "A static pod of node node-1: the kubelet recreates it.", false},
		{"Rollout", "web", "Running", nil, "Managed by Rollout web, which should replace it.", false},
		{"", "", "Running", nil, "No controller owns this pod: it won't come back.", true},
		{"", "", "Running", errors.New("forbidden"), "Couldn't check whether a controller will replace this pod.", true},
		// A finished pod is never replaced, whatever owns it, and deleting it loses its logs.
		{"Job", "migrate", "Succeeded", nil, "Owned by Job migrate, but it has finished (Succeeded): nothing replaces it, and its logs are lost.", true},
		{"Job", "failing", "Failed", nil, "Owned by Job failing, but it has finished (Failed): nothing replaces it, and its logs are lost.", true},
		{"ReplicaSet", "web-7d4f", "Failed", nil, "Owned by ReplicaSet web-7d4f, but it has finished (Failed): nothing replaces it, and its logs are lost.", true},
		{"", "", "Succeeded", nil, "No controller owns this pod and it has finished (Succeeded): its logs are lost.", true},
	} {
		lines, heavy := podDeleteDetails(tc.kind, tc.name, tc.phase, tc.err)
		got := colourTag.ReplaceAllString(strings.Join(lines, "\n"), "")
		if got != tc.want || heavy != tc.heavy {
			t.Errorf("podDeleteDetails(%q, %q, %q, %v) = %q, heavy %v; want %q, heavy %v", tc.kind, tc.name, tc.phase, tc.err, got, heavy, tc.want, tc.heavy)
		}
	}
}

func TestEveryNamespacedKindCanBeDeleted(t *testing.T) {

	for _, k := range domain.NamespacedKinds {
		if !deletable(k) {
			t.Errorf("%s can't be deleted", k.Title)
		}
		if k != domain.KindPod && len(deleteDetails(k)) == 0 {
			t.Errorf("deleting %s says nothing about what else goes", k.Title)
		}
	}

	// Not in this version: too destructive for a one-key flow.
	for _, k := range []domain.Kind{domain.KindNamespace, domain.KindNode} {
		if deletable(k) {
			t.Errorf("%s shouldn't be deletable", k.Title)
		}
	}
}

func TestTypedNameDialogShowsALongNameWhole(t *testing.T) {

	long := "a-very-long-pod-name-that-hits-the-sixty-three-character-limitx" // 63 characters
	for _, size := range [][2]int{{160, 50}, {80, 24}} {

		h := newHarness(t, Deps{Context: "kind-k8ui-qa"})
		h.screen.SetSize(size[0], size[1])
		h.push(baseScreen)
		h.waitFor("K8UI › base")
		h.settle() // laid out at the new size before the dialog measures the screen

		ran := false
		h.ui(func() {
			showConfirm(h.nav, h.deps, confirmation{title: "Delete pod/" + long, namespace: "qa-edge", verb: "Delete", typed: long, run: func() { ran = true }})
		})

		// Wide enough: one line. At 80x24 the name gets a line of its own. Never cut or split.
		want := []string{"Type " + long + " to confirm:", "Name:"}
		if size[0] < 160 {
			want = []string{"Type this name to confirm:", long, "Name:"}
		}
		h.waitFor(want...)

		// Typing it confirms.
		h.typing(long)
		h.key(tcell.KeyEnter)
		h.eventually("the delete to run", func() bool {
			var done bool
			h.ui(func() { done = ran })
			return done
		})
	}
}

func TestFitWidth(t *testing.T) {

	cases := []struct{ want, got int }{{14, confirmWidth}, {67, 67}, {304, 156}} // 158-column dialog area, less a margin
	for _, c := range cases {
		if w := fitWidth(158, c.want); w != c.got {
			t.Errorf("fitWidth(%d) = %d, want %d", c.want, w, c.got)
		}
	}
}

func TestKeysWhileADialogLoadsGoNowhere(t *testing.T) {

	gate := make(chan struct{})
	act := &fakeActions{ownerGate: gate} // no controller: the name must be typed
	h, _ := actionsHarness(t, act)

	// While the pod's owner loads, a loading dialog takes the keys: none reach the list below (d, y, j) or the dialog to come.
	h.rune('d')
	h.waitFor("Delete pod/web-0", "⟳ loading…")

	// Count the keys the loading dialog gets, so the load ends only once all have arrived (a slow runner may lag).
	var got atomic.Int32
	h.ui(func() {
		h.app.GetFocus().(*tview.TextView).SetInputCapture(func(e *tcell.EventKey) *tcell.EventKey { got.Add(1); return e })
	})
	typed := "dyjweb-0"
	h.typing(typed)
	h.eventually("the typed keys reach the loading dialog", func() bool { return got.Load() == int32(len(typed)) })
	close(gate)
	h.waitFor("Type web-0 to confirm:")
	field, ok := h.focus().(*tview.InputField)
	if !ok || field.GetText() != "" {
		t.Fatalf("after loading: focus %T with %q, want the empty name field", h.focus(), h.text())
	}
	if got := act.deletes(); len(got) != 0 {
		t.Fatalf("deleted %v while loading", got)
	}
}

func TestEscWhileADialogLoadsCancelsIt(t *testing.T) {

	gate := make(chan struct{})
	act := &fakeActions{ownerGate: gate}
	h, _ := actionsHarness(t, act)

	h.rune('d')
	h.waitFor("⟳ loading…")
	h.key(tcell.KeyEsc)
	h.waitGone("⟳ loading…")
	close(gate)
	h.settle()
	if s := h.text(); strings.Contains(s, "Type web-0 to confirm:") {
		t.Fatalf("the dialog opened after Esc:\n%s", s)
	}
	if _, ok := h.focus().(*tview.Table); !ok {
		t.Errorf("focus after Esc = %T, want the list", h.focus())
	}
}

func TestWrongTypedNameKeepsFocusInTheField(t *testing.T) {

	act := &fakeActions{} // no controller: the name must be typed
	h, _ := actionsHarness(t, act)

	h.rune('d')
	h.waitFor("Type web-0 to confirm:")

	// A wrong name and Enter: nothing is deleted, and the field keeps focus, so Ctrl+U and typing still go there.
	h.typing("web-")
	h.key(tcell.KeyEnter)
	h.waitFor("⚠ type web-0 exactly")
	if _, ok := h.focus().(*tview.InputField); !ok {
		t.Fatalf("focus after a wrong name = %T, want the name field", h.focus())
	}

	// The Delete button with a wrong name says why too, and focus goes back to the field.
	h.typing("x")
	h.waitGone("⚠ type web-0 exactly")
	h.key(tcell.KeyTab)
	h.key(tcell.KeyTab)
	h.key(tcell.KeyEnter)
	h.waitFor("⚠ type web-0 exactly")
	if _, ok := h.focus().(*tview.InputField); !ok {
		t.Fatalf("focus after Delete with a wrong name = %T, want the name field", h.focus())
	}
	if got := act.deletes(); len(got) != 0 {
		t.Fatalf("deleted %v with a wrong name", got)
	}
	h.key(tcell.KeyCtrlU)
	h.typing("web-0")
	h.key(tcell.KeyEnter)
	h.waitFor("✓ deleted pod/web-0")
	if got := act.deletes(); len(got) != 1 {
		t.Errorf("deleted %v, want one delete", got)
	}
}

// nameRows splits name into the rows a dialog of text width w shows it on.
func nameRows(name string, w int) []string {
	var rows []string
	for r := []rune(name); len(r) > 0; r = r[min(w, len(r)):] {
		rows = append(rows, string(r[:min(w, len(r))]))
	}
	return rows
}

func TestTypedNameDialogKeepsFieldAndButtonsOnScreen(t *testing.T) {

	for _, n := range []int{102, 253} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {

			name := "qa-longname-" + strings.Repeat("x", n-12)
			deps, res, _, _, _ := testDeps()
			deps.Context, deps.Actions, deps.Nodes = "kind-k8ui-qa", &fakeActions{}, &fakeNodes{usage: testUsage()}
			res.set("nodes", nodesTable(), nil)
			res.set("namespaces", namespacesTable(), nil)
			h := newHarness(t, deps)
			h.push(MainScreen) // the real header, so the dialog gets the rows it gets in the app
			h.screen.SetSize(80, 24)
			h.settle()

			ran := false
			h.ui(func() {
				showConfirm(h.nav, h.deps, confirmation{title: "Delete configmap/" + name, namespace: "qa-edge", verb: "Delete",
					details: []string{"Pods that use it may fail to start or restart."}, typed: name, run: func() { ran = true }})
			})

			// The instruction, the whole name, the field and both buttons at once; the text scrolls instead.
			want := append([]string{"Type this name to confirm:", "Name:", "Cancel", "Delete ", "PgUp/PgDn to scroll"}, nameRows(name, 72)...)
			h.waitFor(want...)

			// Opened wide, then made small: laid out again, all of it still on screen; and back.
			h.screen.SetSize(160, 50)
			h.waitFor("qa-longname-xxxx", "Name:", "Cancel", "Context    kind-k8ui-qa", "This can't be undone.")
			h.screen.SetSize(80, 24)
			h.waitFor(want...)

			// Typed in chunks that each wait for the field, so a dialog that closes early says when and where focus went.
			for typed := 0; typed < len(name); {
				chunk := name[typed:min(typed+20, len(name))]
				h.typing(chunk)
				typed += len(chunk)
				h.eventually(fmt.Sprintf("%d characters in the Name field", typed), func() bool {
					var got int
					var where string
					h.ui(func() {
						in, ok := h.app.GetFocus().(*tview.InputField)
						if ok {
							got = len(in.GetText())
						}
						where = fmt.Sprintf("%T", h.app.GetFocus())
					})
					if where != "*tview.InputField" {
						h.t.Fatalf("after %d characters focus is on %s, not the Name field; screen:\n%s", typed, where, h.text())
					}
					return got == typed
				})
			}
			h.key(tcell.KeyEnter)
			h.eventually("the delete to run", func() bool {
				var done bool
				h.ui(func() { done = ran })
				return done
			})
		})
	}
}

func TestDeleteSaysWhenItsStillTerminating(t *testing.T) {

	act := &fakeActions{terminating: true} // e.g. held by a finalizer
	h, _ := actionsHarness(t, act)

	h.key(tcell.KeyBacktab)
	h.key(tcell.KeyDown) // Deployments
	h.waitFor("api")
	h.key(tcell.KeyTab)
	h.rune('d')
	h.waitFor("Type api to confirm:")
	h.typing("api")
	h.key(tcell.KeyEnter)

	// The delete was accepted, but the object is still there: never "deleted".
	h.waitFor("✓ delete requested: deployment/api is still terminating")
	h.waitGone("✓ deleted")
	if got := act.deletes(); len(got) != 1 {
		t.Errorf("deleted %v, want one delete", got)
	}
}

func TestActionMenuFitsAnEightyColumnScreen(t *testing.T) {

	name := "qa-longname-" + strings.Repeat("x", 90)
	deps, res, _, _, _ := testDeps()
	deps.Actions = &fakeActions{}
	res.set("pods", podTable(name), nil)
	h := newHarness(t, deps)
	h.screen.SetSize(80, 24)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor("qa-longname-xxx")
	h.key(tcell.KeyEnter)

	// A name wider than the screen: the menu shrinks to the screen, so its entries still show.
	h.rune('a')
	h.waitFor("Actions: pod/qa-longname-xxx", "x…", "(d) Delete…")
	var x, w int
	h.ui(func() { x, _, w, _ = h.app.GetFocus().GetRect() })
	if x < 0 || x+w > 80 {
		t.Fatalf("the menu spans columns %d to %d of an 80-column screen:\n%s", x, x+w, h.text())
	}
}

func TestDialogButtonsShowWhichHasFocus(t *testing.T) {

	h := newHarness(t, Deps{Context: "kind-k8ui-qa"})
	h.push(baseScreen)
	h.waitFor("K8UI › base")
	h.ui(func() {
		showConfirm(h.nav, h.deps, confirmation{title: "Delete deployment/paused", namespace: "qa-shop", verb: "Delete", typed: "paused", run: func() {}})
	})
	h.waitFor("Name:", "Cancel", "Delete")
	if strings.Contains(h.text(), "▸") {
		t.Fatal("a button is marked while the name field has focus")
	}

	// Tab goes to Cancel, then Delete: the arrows say which, not the colours alone.
	h.key(tcell.KeyTab)
	h.waitFor("▸ Cancel ◂")
	h.waitGone("▸ Delete ◂")
	h.key(tcell.KeyTab)
	h.waitFor("▸ Delete ◂")
	h.waitGone("▸ Cancel ◂")
}
