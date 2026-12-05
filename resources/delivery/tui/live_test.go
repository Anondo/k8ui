package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
)

func TestOverviewIsLive(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("nodes", nodesTable(), nil)
	res.set("namespaces", namespacesTable(), nil)

	h := newHarness(t, deps)
	h.push(MainScreen)
	h.waitFor("node-1", "●")

	// A change in the cluster shows up without pressing anything.
	res.push("nodes", domain.ListUpdate{State: domain.WatchLive, Table: &domain.Table{Headers: []string{"NAME", "STATUS"}, Rows: []domain.Row{
		{Name: "node-1", Cells: []string{"node-1", "Ready,SchedulingDisabled"}},
		{Name: "node-2", Cells: []string{"node-2", "NotReady"}},
	}}})
	h.waitFor("SchedulingDisabled", "node-2")

	// A dropped connection shows in the title; the rows stay, marked stale.
	res.push("nodes", domain.ListUpdate{State: domain.WatchReconnecting, Err: errors.New("connection refused"),
		Table: &domain.Table{Headers: []string{"NAME", "STATUS"}, Rows: []domain.Row{{Name: "node-2", Cells: []string{"node-2", "NotReady"}}}}})
	s := h.waitFor("⟳ reconnecting…", "(refresh failed: connection refused)")
	if strings.Contains(s, "●") {
		t.Errorf("reconnecting and live at once:\n%s", s)
	}

	// Back: live again.
	res.push("nodes", domain.ListUpdate{State: domain.WatchLive, Table: nodesTable()})
	h.waitFor("●")
	h.waitGone("reconnecting", "(refresh failed")
}

// waitWatching waits until each resource has an open watch, so pushed updates reach it.
func waitWatching(t *testing.T, res *fakeResources, resources ...string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for _, r := range resources {
		for res.watching(r) == 0 {
			if time.Now().After(deadline) {
				t.Fatalf("no watch of %s", r)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func TestOverviewWithoutAccess(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	deps.Namespace = "team-a"
	forbidden := errors.New(`nodes is forbidden: User "dev" cannot list resource "nodes"`)
	res.set("nodes", nil, forbidden)
	res.set("namespaces", nil, errors.New(`namespaces is forbidden: User "dev" cannot list resource "namespaces"`))
	res.set("pods", podTable("web-1"), nil)

	h := newHarness(t, deps)
	h.push(MainScreen)

	// Neither list may be read: the title says so instead of reconnecting forever.
	waitWatching(t, res, "nodes", "namespaces")
	res.push("nodes", domain.ListUpdate{State: domain.WatchNoAccess, Err: forbidden})
	res.push("namespaces", domain.ListUpdate{State: domain.WatchNoAccess, Err: errors.New("namespaces is forbidden")})
	s := h.waitFor("no access", "nodes is forbidden", "team-a", "you can't list namespaces")
	if strings.Contains(s, "reconnecting") {
		t.Errorf("no access shown as reconnecting:\n%s", s)
	}

	// The namespace from -n or the context is listed, so Enter opens it.
	h.key(tcell.KeyTab)
	h.key(tcell.KeyEnter)
	h.waitTop("team-a")
	h.waitFor("K8UI › team-a", "web-1")
}

func TestNoAccessToOneListKeepsTheScreenLive(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("nodes", nil, errors.New("nodes is forbidden"))
	res.set("namespaces", namespacesTable(), nil)

	h := newHarness(t, deps)
	h.push(MainScreen)

	// Nodes can't be read but namespaces are live: live, and the panel says why nodes are missing.
	waitWatching(t, res, "nodes")
	res.push("nodes", domain.ListUpdate{State: domain.WatchNoAccess, Err: errors.New("nodes is forbidden")})
	s := h.waitFor("●", "failed to load nodes: nodes is forbidden", "kube-system")
	if strings.Contains(s, "reconnecting") || strings.Contains(s, "no access") {
		t.Errorf("one list without access should not mark the screen:\n%s", s)
	}
}

func TestNamespacesFallbackNeedsANamespace(t *testing.T) {

	deps, res, _, _, _ := testDeps() // no Namespace
	res.set("nodes", nodesTable(), nil)
	res.set("namespaces", nil, errors.New("namespaces is forbidden"))

	h := newHarness(t, deps)
	h.push(MainScreen)
	waitWatching(t, res, "namespaces")
	res.push("namespaces", domain.ListUpdate{State: domain.WatchNoAccess, Err: errors.New("namespaces is forbidden")})
	h.waitFor("failed to load namespaces: namespaces is forbidden")
}

func TestPollingIsShown(t *testing.T) {

	for name, tc := range map[string]struct {
		poll time.Duration
		want string
	}{
		"every 5s":  {5 * time.Second, "polling every 5s"},
		"only on r": {0, "not live: refresh with r"},
	} {
		t.Run(name, func(t *testing.T) {
			deps, res, _, _, _ := testDeps()
			deps.Poll = tc.poll
			res.set("nodes", nodesTable(), nil)

			h := newHarness(t, deps)
			h.push(MainScreen)
			h.waitFor("node-1", "●")

			// The cluster doesn't allow watching nodes: listed by polling instead.
			res.push("nodes", domain.ListUpdate{State: domain.WatchPolling, Table: nodesTable()})
			h.waitFor(tc.want)
		})
	}
}

func TestFailedPollIsShownAsReconnecting(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	deps.Poll = 5 * time.Second
	res.set("pods", podTable("web-0"), nil)

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor("web-0")
	h.eventually("every kind watched", func() bool { return res.watching("pods") == 1 && res.watching("secrets") == 1 })

	// Every list is polled (watching isn't allowed).
	for _, k := range domain.NamespacedKinds {
		res.push(k.Resource, domain.ListUpdate{State: domain.WatchPolling, Table: podTable("web-0")})
	}
	h.waitFor("polling every 5s")

	// The credentials expire: the title stops claiming to poll and the stale list says why.
	res.push("pods", domain.ListUpdate{State: domain.WatchReconnecting, Err: errors.New("failed to list pods: Unauthorized"), Table: podTable("web-0")})
	s := h.waitFor("⟳ reconnecting…", "(refresh failed: failed to list pods: Unauthorized)", "web-0")
	if strings.Contains(s, "polling every") {
		t.Errorf("still claims to poll after a failed poll:\n%s", s)
	}

	// A poll that works again brings polling back.
	res.push("pods", domain.ListUpdate{State: domain.WatchPolling, Table: podTable("web-0")})
	h.waitFor("polling every 5s")
	h.waitGone("reconnecting", "refresh failed")
}

func TestOnlyTheVisibleScreenWatches(t *testing.T) {

	deps, res, logs, _, _ := testDeps()
	res.set("pods", podTable("web-0"), nil)
	logs.stream = func(domain.LogOptions) (ioReadCloser, error) { return readCloser("hello\n"), nil }
	logs.containers = []domain.Container{{Name: "app", State: "Running", Default: true}}

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor("web-0", "●")
	h.eventually("every kind watched", func() bool {
		return res.watching("pods") == 1 && res.watching("deployments") == 1 && res.watching("secrets") == 1
	})
	_, lists := res.lastQuery("pods")

	// Logs cover the namespace screen: its watches stop, and the logs screen shows no live status.
	h.key(tcell.KeyEnter)
	h.rune('l')
	h.waitTop("logs web-0")
	h.eventually("the namespace watches stopped", func() bool { return res.watching("pods") == 0 && res.watching("secrets") == 0 })
	if s := h.waitFor("hello"); strings.Contains(s, "●") {
		t.Errorf("the covered screen's live status shows on the logs screen:\n%s", s)
	}

	// Back: watching again, from a fresh list.
	h.key(tcell.KeyEsc)
	h.waitTop("web")
	h.eventually("watching again", func() bool { return res.watching("pods") == 1 })
	if _, n := res.lastQuery("pods"); n <= lists {
		t.Errorf("pods listed %d times, want a fresh list on coming back", n)
	}
	h.waitFor("●")
}

func TestClosingAScreenEndsItsWatches(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	deps.Nodes = &fakeNodes{usage: &domain.NodeUsage{}}
	res.set("pods", podTable("web-0"), nil)

	h := newHarness(t, deps)
	h.push(baseScreen)
	h.push(func(n *navT, d Deps) *screenT { return NodeScreen(n, d, "node-1") })
	h.eventually("pods watched", func() bool { return res.watching("pods") == 1 })

	h.key(tcell.KeyEsc)
	h.eventually("the watch ended", func() bool { return res.watching("pods") == 0 })
}

func TestStoppingTheAppEndsTheWatches(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("nodes", nodesTable(), nil)

	h := newHarness(t, deps)
	h.push(MainScreen)
	h.eventually("nodes watched", func() bool { return res.watching("nodes") == 1 })

	// Switching context or quitting closes the navigator: nothing keeps watching the old cluster.
	h.nav.Close()
	h.eventually("the watches ended", func() bool { return res.watching("nodes") == 0 && res.watching("namespaces") == 0 })
}

func TestRefreshListsEverythingAgain(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("pods", podTable("web-0"), nil)

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor("web-0", "●")
	_, pods := res.lastQuery("pods")
	_, secrets := res.lastQuery("secrets")

	// r restarts every watch (a fresh list each), shown in the refresh status.
	h.rune('r')
	h.waitFor("✓ refreshed")
	if _, n := res.lastQuery("pods"); n != pods+1 {
		t.Errorf("pods listed %d times, want %d", n, pods+1)
	}
	if _, n := res.lastQuery("secrets"); n != secrets+1 {
		t.Errorf("secrets listed %d times, want %d", n, secrets+1)
	}
	h.eventually("one watch each", func() bool { return res.watching("pods") == 1 && res.watching("secrets") == 1 })
}

func TestNamespaceCountsAreLive(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("pods", podTable("web-0"), nil)
	res.set("configmaps", nil, errors.New("forbidden")) // fails before ever loading

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor("web-0", "⟳ reconnecting…") // ConfigMaps can't be listed: not everything is live
	h.eventually("secrets watched", func() bool { return res.watching("secrets") == 1 })

	// A kind not on show still updates its count.
	res.push("secrets", domain.ListUpdate{State: domain.WatchLive, Table: &domain.Table{Headers: []string{"NAME"}, Rows: []domain.Row{
		{Namespace: "web", Name: "a", Cells: []string{"a"}}, {Namespace: "web", Name: "b", Cells: []string{"b"}},
	}}})
	h.waitUntil("secrets counted", func(s string) bool { return strings.Contains(lineWith(s, "Secrets"), "2") })

	// The kind on show updates its rows.
	res.push("pods", domain.ListUpdate{State: domain.WatchLive, Table: podTable("web-0", "web-1")})
	h.waitFor("web-1")

	// A kind that fails before ever loading is marked; one that fails later keeps its rows.
	h.waitUntil("configmaps failed", func(s string) bool { return strings.Contains(lineWith(s, "ConfigMaps"), "!") })
	res.push("pods", domain.ListUpdate{State: domain.WatchReconnecting, Err: errors.New("connection refused"), Table: podTable("web-0", "web-1")})
	h.waitFor("web-1", "(refresh failed: connection refused)", "⟳ reconnecting…")
}

func TestWorkloadPodsAreLive(t *testing.T) {

	deps, res, logs, _, _ := testDeps()
	logs.selector = "app=api"
	res.set("pods", podTable("api-0"), nil)

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT {
		return WorkloadPodsScreen(n, d, domain.NamespacedKinds[1], "web", "api")
	})
	h.waitFor("api-0", "●", "(1)")

	res.push("pods", domain.ListUpdate{State: domain.WatchLive, Table: podTable("api-0", "api-1")})
	h.waitFor("api-1", "(2)")
	if q, _ := res.lastQuery("pods"); q.LabelSelector != "app=api" || q.Namespace != "web" {
		t.Errorf("pods listed with %+v, want the workload's selector in its namespace", q)
	}
}

func TestWorkloadSelectorRetried(t *testing.T) {

	deps, res, logs, _, _ := testDeps()
	logs.selErr = errors.New("connection refused")
	res.set("pods", podTable("api-0"), nil)

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT {
		return WorkloadPodsScreen(n, d, domain.NamespacedKinds[1], "web", "api")
	})
	h.waitFor("failed to find pods: connection refused")
	if res.watching("pods") != 0 {
		t.Error("pods watched without a selector")
	}

	// The next refresh tries again; once found, the pods are watched.
	logs.selErr, logs.selector = nil, "app=api"
	h.rune('r')
	h.waitFor("api-0", "●")
}

func TestAgesTickWhileShown(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("pods", agedTable(map[string]time.Duration{"web-0": 50 * time.Second}, "web-0"), nil)

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })

	// The watch sent "0s"; the cell shows the real age and keeps counting with no new event.
	h.waitFor("web-0")
	h.waitGone(" 0s")
	h.waitFor("53s")
}
