package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func testUsage() *domain.NodeUsage {
	return &domain.NodeUsage{
		Ready: true, Schedulable: true, KubeletVersion: "v1.31.2",
		CPU:    domain.ResourceUsage{Total: 4000, Requests: 1000, Limits: 2000, Used: -1},
		Memory: domain.ResourceUsage{Total: 8 << 30, Requests: 1 << 30, Limits: 2 << 30, Used: -1},
		Pods:   domain.ResourceUsage{Total: 110, Used: 2},
		Disk:   domain.ResourceUsage{Total: 1024, Used: 512},
	}
}

func nodesTable() *domain.Table {
	return &domain.Table{Headers: []string{"NAME", "STATUS"}, Rows: []domain.Row{
		{Name: "node-1", Cells: []string{"node-1", "Ready"}},
	}}
}

func namespacesTable() *domain.Table {
	return &domain.Table{Headers: []string{"NAME", "STATUS"}, Rows: []domain.Row{
		{Name: "web", Cells: []string{"web", "Active"}},
		{Name: "kube-system", Cells: []string{"kube-system", "Active"}},
	}}
}

// lineWith returns the first drawn line containing s that isn't a border (title) line, or "".
func lineWith(screen, s string) string {
	for _, l := range strings.Split(screen, "\n") {
		if strings.Contains(l, s) && !strings.ContainsAny(l, "─═") {
			return l
		}
	}
	return ""
}

func TestMainScreen(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	deps.Nodes = &fakeNodes{usage: testUsage()}
	res.set("nodes", nodesTable(), nil)
	res.set("namespaces", namespacesTable(), nil)
	res.yaml = "kind: Node\n"

	h := newHarness(t, deps)
	h.push(MainScreen)

	// The focused Nodes table selects its first row, and the description follows it.
	h.waitFor("Nodes (Enter to open)", "node-1", "kube-system", "Described Node /node-1")

	// Enter opens the node; Esc comes back.
	h.key(tcell.KeyEnter)
	h.waitTop("node-1")
	h.waitFor("K8UI › node-1", "Pods on node-1")
	h.key(tcell.KeyEsc)
	h.waitTop("")

	// y shows the YAML of the selected node.
	h.rune('y')
	h.waitTop("yaml node-1")
	h.waitFor("YAML: node/node-1", "kind: Node")
	h.key(tcell.KeyEsc)
	h.waitTop("")

	// Tab moves to Namespaces; the description follows the focused table.
	h.key(tcell.KeyTab)
	h.waitFor("Described Namespace /web")
	h.key(tcell.KeyEnter)
	h.waitTop("web")
	h.waitFor("K8UI › web", " Resources ")
}

func TestSortKeysOnMainAndNodeScreens(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	deps.Nodes = &fakeNodes{usage: testUsage()}
	res.set("nodes", nodesTable(), nil)
	res.set("namespaces", namespacesTable(), nil) // web, kube-system
	res.set("pods", podTable("web-1", "api-0"), nil)

	before := func(s, a, b string) bool { return strings.Index(s, a) < strings.Index(s, b) }

	h := newHarness(t, deps)
	h.push(MainScreen)
	s := h.waitFor("node-1", "kube-system")
	if !before(s, "web", "kube-system") {
		t.Fatal("namespaces should start in server order")
	}

	// Nodes panel (focused first).
	h.rune('o')
	h.waitFor("NAME ▲")

	// Namespaces panel: o sorts it, O reverses.
	h.key(tcell.KeyTab)
	h.rune('o')
	h.waitUntil("namespaces sorted", func(s string) bool { return before(s, "kube-system", "web") })
	h.rune('O')
	s = h.waitFor("NAME ▼")
	if !before(s, "web", "kube-system") {
		t.Errorf("O should reverse the namespaces:\n%s", s)
	}

	// A node's pod list.
	h.key(tcell.KeyBacktab)
	h.key(tcell.KeyEnter)
	h.waitTop("node-1")
	s = h.waitFor("Pods on node-1", "web-1", "api-0")
	if !before(s, "web-1", "api-0") {
		t.Fatal("pods should start in server order")
	}
	h.rune('o')
	h.waitUntil("pods sorted", func(s string) bool { return before(s, "api-0", "web-1") })
}

func TestClickingKeysBoxActsOnSelectedRow(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("pods", podTable("web-0", "web-1"), nil)
	res.yaml = "kind: Pod\n"

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor(" Pods ", "web-1", "Logs / Shell")

	// Select web-1 in the items, then click "YAML" in the Keys box: it acts on web-1.
	h.key(tcell.KeyEnter)
	h.key(tcell.KeyDown)
	h.waitFor("Described Pod web/web-1")
	h.clickOnce(h.locate("YAML"))
	h.waitTop("yaml web-1")

	// Clicking "Back" goes back, to the same panel and row (the click didn't move focus).
	h.clickOnce(h.locate("Back"))
	h.waitTop("web")

	// Clicking "Filter" opens the / filter on the items.
	h.clickOnce(h.locate("Filter"))
	h.waitFor("type to narrow the list")
	h.rune('1')
	h.waitFor("(1 of 2)")
	h.key(tcell.KeyEnter)

	// Clicking "Logs" opens the selected pod's logs.
	h.clickOnce(h.locate("Logs"))
	h.waitTop("logs web-1")
}

func TestMainScreenManualRefresh(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("nodes", nodesTable(), nil)
	res.set("namespaces", namespacesTable(), nil)

	h := newHarness(t, deps)
	h.push(MainScreen)
	h.waitFor("node-1")

	h.rune('r')
	h.waitFor("✓ refreshed")

	if _, n := res.lastQuery("nodes"); n != 2 {
		t.Errorf("nodes listed %d times, want 2 (initial + r)", n)
	}
}

func TestDoubleClickActsLikeEnter(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("pods", podTable("web-0"), nil)
	res.set("deployments", &domain.Table{Headers: []string{"NAME", "READY"}, Rows: []domain.Row{
		{Namespace: "web", Name: "api", Cells: []string{"api", "2/2"}},
	}}, nil)

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor(" Pods ", "web-0")

	// A single click on a kind selects it and shows its items.
	h.clickOnce(h.locate("Deployments"))
	h.waitFor(" Deployments ", "2/2")

	// A single click on a row only selects (and describes) it.
	x, y := h.locate("2/2")
	h.clickOnce(x, y)
	h.waitFor("Described Deployment web/api")
	h.settle()
	if top := h.topName(); top != "web" {
		t.Fatalf("single click opened %q", top)
	}

	// Double-clicking the header row opens nothing.
	h.doubleClick(h.locate("READY"))
	h.settle()
	if top := h.topName(); top != "web" {
		t.Fatalf("double-click on the header opened %q", top)
	}

	// Double-clicking a row does what Enter does: open the workload's pods.
	h.doubleClick(x, y)
	h.waitTop("deployment/api")
	h.waitFor("Pods of deployment/api")
}

func TestNamespaceScreenFilter(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("pods", podTable("web-0", "web-1", "api-0"), nil)
	res.set("deployments", &domain.Table{Headers: []string{"NAME", "READY"}, Rows: []domain.Row{
		{Namespace: "web", Name: "api", Cells: []string{"api", "2/2"}},
	}}, nil)

	h := newHarness(t, deps)
	h.push(func(*navT, Deps) *screenT { return &screenT{Name: "root", View: tview.NewBox()} })
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor(" Pods ", "web-0", "web-1", "api-0")

	// Enter focuses the items; / opens the filter box under them.
	h.key(tcell.KeyEnter)
	h.waitFor("Described Pod web/web-0")
	h.rune('/')
	h.waitFor("Filter:")

	// Typed keys go to the filter: q doesn't quit.
	h.typing("q")
	h.waitFor("(0 of 3) /q", "nothing matches /q")
	h.key(tcell.KeyBackspace2)
	h.typing("api")
	h.waitFor("(1 of 3) /api", "api-0")
	h.waitGone("web-1")

	// Enter keeps the filter and returns to the (narrowed) table, which describes its selection.
	h.key(tcell.KeyEnter)
	h.waitGone("Filter:")
	h.waitFor("(1 of 3) /api", "Described Pod web/api-0")

	// Esc clears the filter first and stays on the screen.
	h.key(tcell.KeyEsc)
	h.waitFor("web-1")
	h.waitGone("of 3)")
	if top := h.topName(); top != "web" {
		t.Fatalf("Esc on a filtered table went back to %q", top)
	}

	// Switching resource type clears the filter.
	h.rune('/')
	h.typing("api")
	h.key(tcell.KeyEnter)
	h.waitFor("(1 of 3) /api")
	h.key(tcell.KeyBacktab) // to the Resources list
	h.key(tcell.KeyDown)
	h.waitFor(" Deployments ", "2/2")
	h.key(tcell.KeyUp)
	h.waitFor(" Pods ", "web-1")
	h.waitGone("of 3)")

	// With no filter, Esc goes back.
	h.key(tcell.KeyEsc)
	h.waitTop("root")
}

func TestNamespaceScreenSortPerKind(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("pods", podTable("web-0", "web-1", "api-0"), nil)
	res.set("deployments", &domain.Table{Headers: []string{"NAME", "READY"}, Rows: []domain.Row{
		{Namespace: "web", Name: "zeta", Cells: []string{"zeta", "1/1"}},
		{Namespace: "web", Name: "alpha", Cells: []string{"alpha", "0/1"}},
	}}, nil)

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	s := h.waitFor(" Pods ", "web-0", "api-0", "All keys") // the Keys box still fits everything

	before := func(s, a, b string) bool { return strings.Index(s, a) < strings.Index(s, b) }
	if !before(s, "web-0", "api-0") {
		t.Fatal("pods should start in server order")
	}

	// o on the items sorts Pods by NAME.
	h.key(tcell.KeyEnter)
	h.rune('o')
	s = h.waitFor("NAME ▲")
	if !before(s, "api-0", "web-0") {
		t.Errorf("o should sort pods by name:\n%s", s)
	}

	// Deployments have their own (server) order.
	h.key(tcell.KeyBacktab)
	h.key(tcell.KeyDown)
	s = h.waitFor(" Deployments ", "zeta", "alpha")
	if strings.Contains(s, "NAME ▲") || !before(s, "zeta", "alpha") {
		t.Errorf("deployments should keep server order:\n%s", s)
	}

	// Back on Pods, their sort is restored.
	h.key(tcell.KeyUp)
	s = h.waitFor(" Pods ", "NAME ▲", "api-0")
	if !before(s, "api-0", "web-0") {
		t.Errorf("pods sort not restored:\n%s", s)
	}
}

func TestMainScreenListError(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("nodes", nil, errors.New("nodes is forbidden"))
	res.set("namespaces", namespacesTable(), nil)

	h := newHarness(t, deps)
	h.push(MainScreen)

	h.waitFor("failed to load nodes: nodes is forbidden", "kube-system")
}

func TestNamespaceScreen(t *testing.T) {

	deps, res, logs, data, _ := testDeps()
	res.set("pods", podTable("web-0", "web-1"), nil)
	res.set("deployments", &domain.Table{Headers: []string{"NAME", "READY"}, Rows: []domain.Row{
		{Namespace: "web", Name: "api", Cells: []string{"api", "2/2"}},
	}}, nil)
	res.set("secrets", &domain.Table{Headers: []string{"NAME"}, Rows: []domain.Row{{Namespace: "web", Name: "db", Cells: []string{"db"}}}}, nil)
	res.set("ingresses", nil, errors.New("ingresses is forbidden"))
	logs.selector = "app=api"
	data.secret = &domain.KeyData{Type: "Opaque", Entries: []domain.DataEntry{{Key: "password", Value: []byte("hunter2")}}}

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })

	h.waitFor(" Pods ", "web-0", "web-1")

	// Counts per kind: items, an error marker, or zero.
	s := h.waitUntil("counts", func(s string) bool {
		return strings.Contains(lineWith(s, "Ingresses"), "!") && strings.Contains(lineWith(s, "Secrets"), "1")
	})
	if l := lineWith(s, "Pods"); !strings.Contains(l, "2") {
		t.Errorf("Pods count line = %q, want 2", l)
	}
	if l := lineWith(s, "ConfigMaps"); !strings.Contains(l, "0") {
		t.Errorf("ConfigMaps count line = %q, want 0", l)
	}
	for _, q := range res.queries["pods"] {
		if q.Namespace != "web" {
			t.Errorf("pods listed in namespace %q, want web", q.Namespace)
		}
	}

	// Moving down the Resources list shows that kind's items.
	h.key(tcell.KeyDown)
	h.waitFor(" Deployments ", "api", "2/2")

	// Enter focuses the items; Enter on a workload opens its pods.
	h.key(tcell.KeyEnter)
	h.waitFor("Described Deployment web/api")
	h.key(tcell.KeyEnter)
	h.waitTop("deployment/api")
	h.waitFor("Pods of deployment/api (2)", "web-0")

	q, _ := res.lastQuery("pods")
	if q.LabelSelector != "app=api" || q.Namespace != "web" {
		t.Errorf("workload pods listed with %+v, want namespace web and selector app=api", q)
	}

	h.key(tcell.KeyEsc)
	h.waitTop("web")

	// Back on the Resources list: go to Secrets and open its values with x.
	h.key(tcell.KeyBacktab)
	for i := 0; i < 8; i++ { // Deployments -> Secrets
		h.key(tcell.KeyDown)
	}
	h.waitFor(" Secrets ", "db")
	h.key(tcell.KeyEnter)
	h.rune('x')
	h.waitTop("secret db")
	h.waitFor("Secret: db (Opaque)", "password")
}

func TestNamespaceScreenKindError(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("pods", nil, errors.New("pods is forbidden"))

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })

	h.waitFor("failed to load pods: pods is forbidden")
}

func TestNamespaceScreenKeysByKind(t *testing.T) {

	deps, res, logs, _, fwd := testDeps()
	res.set("pods", podTable("web-0"), nil)
	logs.containers = []domain.Container{{Name: "app", State: "Running", Default: true}}
	logs.stream = func(domain.LogOptions) (ioReadCloser, error) { return readCloser("started\n"), nil }
	fwd.ports = []domain.Port{{Name: "http", Port: 8080, Container: "app"}}

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor("web-0")

	h.key(tcell.KeyEnter) // focus the items

	// f on a pod opens the port-forward dialog.
	h.waitFor("Described Pod web/web-0")
	h.rune('f')
	h.waitFor("Port-forward pod/web-0", "8080 · http (app)")
	h.key(tcell.KeyEsc)
	h.waitGone("Port-forward pod/web-0")

	// l on a pod opens its logs.
	h.rune('l')
	h.waitTop("logs web-0")
	h.waitFor("started")
}

func TestWorkloadPodsScreenErrors(t *testing.T) {

	deployment := domain.NamespacedKinds[1]

	tests := []struct {
		name     string
		selector string
		err      error
		want     string
	}{
		{"selector lookup fails", "", errors.New("deployments.apps \"api\" not found"), `failed to find pods: deployments.apps "api" not found`},
		{"empty selector", "", nil, "failed to find pods: deployment/api has an empty selector"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			deps, _, logs, _, _ := testDeps()
			logs.selector, logs.selErr = tt.selector, tt.err

			h := newHarness(t, deps)
			h.push(func(n *navT, d Deps) *screenT { return WorkloadPodsScreen(n, d, deployment, "web", "api") })

			h.waitFor(tt.want)
		})
	}
}

func TestNodeScreen(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	deps.Nodes = &fakeNodes{usage: testUsage()}
	res.set("pods", podTable("web-0", "web-1"), nil)

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NodeScreen(n, d, "node-1") })

	h.waitFor(
		"Pods on node-1 (2)",
		"web-0",
		"requests 1 (25%)",
		"used 512B of 1.0Ki (50%)",
		"2 of 110",
		"Ready · Schedulable · kubelet v1.31.2",
		"Described Pod web/web-0",
	)

	if q, _ := res.lastQuery("pods"); q.FieldSelector != "spec.nodeName=node-1" || q.Namespace != "" {
		t.Errorf("pods listed with %+v, want all namespaces on node-1", q)
	}
}

func TestNodeScreenUsageError(t *testing.T) {

	deps, _, _, _, _ := testDeps()
	deps.Nodes = &fakeNodes{err: errors.New("nodes \"node-1\" not found")}

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NodeScreen(n, d, "node-1") })

	h.waitFor(`failed to load node usage: nodes "node-1" not found`)
}

func TestWorkloadEnterListsPodsAndLFollowsTheirLogs(t *testing.T) {

	// The help says what l does on a workload: the logs of all its pods together.
	if help := namespaceHelp(true); !strings.Contains(help, "l              Logs of a pod, or of all a workload's pods together") {
		t.Errorf("namespace help doesn't say l on a workload follows its pods' logs:\n%s", help)
	}

	deps, res, logs, _, _ := testDeps()
	res.set("pods", podTable("web-0", "web-1"), nil)
	res.set("deployments", &domain.Table{Headers: []string{"NAME", "READY"}, Rows: []domain.Row{
		{Namespace: "web", Name: "api", Cells: []string{"api", "2/2"}},
	}}, nil)
	logs.selector = "app=api"

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor(" Pods ", "web-0")
	h.key(tcell.KeyDown)
	h.waitFor(" Deployments ", "api")
	h.key(tcell.KeyEnter)
	h.waitFor("Described Deployment web/api")

	h.key(tcell.KeyEnter)
	h.waitTop("deployment/api")
	h.waitFor("Pods of deployment/api (2)", "web-0")

	h.key(tcell.KeyEscape)
	h.waitFor("Described Deployment web/api")
	h.rune('l')
	h.waitTop("logs deployment/api")
	h.waitFor("Logs: deployment/api · 2 pods")
}

func TestNamespaceScreenFiltersResourceTypes(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("pods", podTable("web-0"), nil)
	res.set("deployments", &domain.Table{Headers: []string{"NAME", "READY"}, Rows: []domain.Row{
		{Namespace: "web", Name: "api", Cells: []string{"api", "2/2"}},
	}}, nil)

	h := newHarness(t, deps)
	h.push(func(*navT, Deps) *screenT { return &screenT{Name: "root", View: tview.NewBox()} })
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor(" Pods ", "web-0", "ConfigMaps")

	// / on the Resources list narrows the kinds and shows the first match; q is typed, not quit.
	h.rune('/')
	h.waitFor("Filter:")
	h.typing("q")
	h.waitFor("(0 of")
	h.key(tcell.KeyBackspace2)
	h.typing("deploy")
	h.waitFor(" Deployments ", "2/2", "(1 of")
	h.waitGone("ConfigMaps", "web-0")

	// Enter keeps it and returns to the list; Esc clears it and stays, the shown kind still selected.
	h.key(tcell.KeyEnter)
	h.waitGone("Filter:")
	h.key(tcell.KeyEsc)
	h.waitFor("ConfigMaps", " Deployments ", "2/2")
	h.waitGone("(1 of")
	if top := h.topName(); top != "web" {
		t.Fatalf("Esc on a filtered list went back to %q", top)
	}
	h.key(tcell.KeyEsc)
	h.waitTop("root")
}

func TestDescriptionClearsWhenTheListEmpties(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("pods", podTable("web-0", "api-0"), nil)

	h := newHarness(t, deps)
	h.push(func(*navT, Deps) *screenT { return &screenT{Name: "root", View: tview.NewBox()} })
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor("web-0", "api-0")
	h.key(tcell.KeyEnter)

	// Filtered to api-0, which is then deleted: the pane stops describing it.
	h.rune('/')
	h.typing("api")
	h.key(tcell.KeyEnter)
	h.waitFor("(1 of 2) /api", "Described Pod web/api-0")
	res.set("pods", podTable("web-0"), nil)
	h.rune('r')
	h.waitFor("nothing matches /api", "No Resource Selected")
	h.waitGone("Described Pod web/api-0", "Description: api-0")

	// Unfiltered, the last pod going does the same.
	h.key(tcell.KeyEsc)
	h.waitFor("Described Pod web/web-0")
	res.set("pods", podTable(), nil)
	h.rune('r')
	h.waitFor("No Resource Selected")
	h.waitGone("Described Pod web/web-0")
}

func TestNamespaceScreenSaysWhenItsNamespaceIsDeleted(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("namespaces", namespacesTable(), nil)
	res.set("pods", podTable("web-0"), nil)

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor("web-0", "●")
	h.eventually("the namespace watched", func() bool { return res.watching("namespaces") == 1 })
	if s := h.text(); strings.Contains(s, "Terminating") || strings.Contains(s, "deleted") {
		t.Fatalf("an active namespace is marked:\n%s", s)
	}

	// Being deleted: the items title says so, whatever kind is shown.
	res.push("namespaces", domain.ListUpdate{State: domain.WatchLive, Table: &domain.Table{Headers: []string{"NAME", "STATUS"},
		Rows: []domain.Row{{Name: "web", Cells: []string{"web", "Terminating"}}}}})
	h.waitFor(" Pods Terminating ")

	// Gone: a notice, and the title keeps saying it while you stay.
	res.push("pods", domain.ListUpdate{State: domain.WatchLive, Table: podTable()})
	res.push("namespaces", domain.ListUpdate{State: domain.WatchLive, Table: &domain.Table{Headers: []string{"NAME", "STATUS"}}})
	h.waitFor("namespace web was deleted", " Pods (namespace deleted) ", "no resources found")
	h.waitGone("Terminating")
	h.key(tcell.KeyDown) // the next kind keeps the marker
	h.waitFor("(namespace deleted) ")
	if top := h.topName(); top != "web" {
		t.Errorf("the screen closed on its own (top %q); it should stay until Esc", top)
	}
}

func TestNamespaceState(t *testing.T) {

	tbl := namespacesTable()
	if st, ok := namespaceState(tbl, "web"); !ok || st != "Active" {
		t.Errorf("web: %q, %v; want Active, listed", st, ok)
	}
	if _, ok := namespaceState(tbl, "gone"); ok {
		t.Error("an unlisted namespace was found")
	}
	if st, ok := namespaceState(&domain.Table{Headers: []string{"NAME"}, Rows: []domain.Row{{Name: "web", Cells: []string{"web"}}}}, "web"); !ok || st != "" {
		t.Errorf("no STATUS column: %q, %v; want empty, listed", st, ok)
	}
}

func TestServerOrderNoticeOnScreens(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	deps.Nodes = &fakeNodes{usage: testUsage()}
	res.set("nodes", nodesTable(), nil)
	res.set("namespaces", namespacesTable(), nil)
	res.set("pods", podTable("web-1", "api-0"), nil)

	// The overview's Nodes table: o past its last column says it's back in server order.
	h := newHarness(t, deps)
	h.push(MainScreen)
	h.waitFor("node-1")
	cols := len(nodesTable().Headers)
	for i := 0; i < cols; i++ {
		h.rune('o')
	}
	h.waitGone("sorted: server order")
	h.rune('o')
	h.waitFor("sorted: server order")

	// A namespace's items do the same.
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor("web-1")
	h.key(tcell.KeyEnter)
	h.waitGone("sorted: server order")
	h.rune('o')
	h.rune('o')
	h.waitFor("STATUS ▲")
	h.rune('o')
	h.waitFor("CPU ▼") // pod use sorts highest first
	h.rune('o')
	h.waitFor("MEM ▼")
	h.rune('o')
	h.waitFor("sorted: server order")
}
