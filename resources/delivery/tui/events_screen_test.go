package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// ev is an event row: about kind/obj (apiVersion v1 unless kind has a group in it, e.g. "apps/v1 Deployment"), last seen ago.
func ev(ns, typ, reason, kind, obj, msg string, ago time.Duration, count int32) domain.Row {
	apiVersion := "v1"
	if v, k, ok := strings.Cut(kind, " "); ok {
		apiVersion, kind = v, k
	}
	last := time.Now().Add(-ago)
	return domain.Row{
		Namespace: ns,
		Name:      obj + "." + strings.ToLower(reason),
		Cells:     []string{"x", typ, reason, strings.ToLower(kind) + "/" + obj, msg},
		Event: &domain.Event{
			Type: typ, Reason: reason, Message: msg, Count: count,
			Object: domain.EventObject{Kind: kind, APIVersion: apiVersion, Namespace: ns, Name: obj},
			First:  last.Add(-41 * time.Minute), Last: last, Source: "kubelet on node-1",
		},
	}
}

// eventTable lists rows in the server's columns.
func eventTable(rows ...domain.Row) *domain.Table {
	return &domain.Table{Headers: []string{"LAST SEEN", "TYPE", "REASON", "OBJECT", "MESSAGE"}, Rows: rows}
}

// webEvents are three events in web, listed oldest first.
func webEvents() *domain.Table {
	return eventTable(
		ev("web", "Normal", "Pulled", "Pod", "web-1", "Container image already present", 3*time.Minute, 1),
		ev("web", "Warning", "BackOff", "Pod", "web-0", "Back-off restarting failed container main", 12*time.Second, 37),
		ev("web", "Warning", "FailedScheduling", "Pod", "big-0", "0/3 nodes are available: insufficient memory", 2*time.Minute, 4),
	)
}

func eventsScreen(scope eventScope) func(n *navT, d Deps) *screenT {
	return func(n *navT, d Deps) *screenT { return EventsScreen(n, d, scope) }
}

func TestEventsNewestFirstWithWarnings(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("events", webEvents(), nil)

	h := newHarness(t, deps)
	h.push(eventsScreen(eventScope{namespace: "web"}))

	text := h.waitFor("Events · web · 2 warnings (3)", "LAST SEEN ▲", "12s", "3m",
		"Event: pod/web-0", "BackOff: Back-off restarting failed container main",
		"first seen 41m ago · last 12s ago · 37 times · from kubelet on node-1")

	if a, b, c := strings.Index(text, "BackOff "), strings.Index(text, "FailedScheduling"), strings.Index(text, "Pulled"); a > b || b > c {
		t.Errorf("not newest first:\n%s", text)
	}
	if q, _ := res.lastQuery("events"); q != (domain.Query{Namespace: "web"}) {
		t.Errorf("query = %+v, want web's events", q)
	}

	h.key(tcell.KeyDown)
	h.waitFor("Event: pod/big-0", "0/3 nodes are available: insufficient memory", "4 times")
	h.key(tcell.KeyDown)
	h.waitFor("Event: pod/web-1", "once")

	// W shows warnings only, asking the server for them; W again shows all.
	h.rune('W')
	h.waitFor("Events · web · warnings only")
	h.eventually("a warnings-only query", func() bool {
		q, _ := res.lastQuery("events")
		return q.FieldSelector == "type=Warning"
	})
	h.rune('W')
	h.waitFor("2 warnings (3)")
	h.eventually("an unfiltered query", func() bool {
		q, _ := res.lastQuery("events")
		return q.FieldSelector == ""
	})

	// The list updates live.
	res.push("events", domain.ListUpdate{Table: eventTable(ev("web", "Normal", "Started", "Pod", "web-2", "Started container", time.Second, 1)), State: domain.WatchLive})
	h.waitFor("Events · web · no warnings (1)", "Started container")
}

func TestEventsOfOneObject(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("events", eventTable(webEvents().Rows[1]), nil)

	h := newHarness(t, deps)
	h.push(eventsScreen(eventScope{namespace: "web", kind: domain.KindPod, name: "web-0"}))
	h.waitFor("Events of pod/web-0 · 1 warning (1)")

	if q, _ := res.lastQuery("events"); q != (domain.Query{Namespace: "web", FieldSelector: "involvedObject.kind=Pod,involvedObject.name=web-0"}) {
		t.Errorf("query = %+v, want web-0's events", q)
	}

	h.rune('W')
	h.eventually("warnings of web-0", func() bool {
		q, _ := res.lastQuery("events")
		return q.FieldSelector == "involvedObject.kind=Pod,involvedObject.name=web-0,type=Warning"
	})
}

func TestEventsOfAWorkloadIncludeItsPods(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("events", eventTable(
		ev("web", "Normal", "ScalingReplicaSet", "apps/v1 Deployment", "api", "Scaled up replica set api-7cd7959ccd to 2", time.Minute, 1),
		ev("web", "Normal", "SuccessfulCreate", "apps/v1 ReplicaSet", "api-7cd7959ccd", "Created pod: api-7cd7959ccd-x2b9q", time.Minute, 1),
		ev("web", "Warning", "BackOff", "Pod", "api-7cd7959ccd-x2b9q", "Back-off pulling image", time.Second, 3),
		ev("web", "Warning", "BackOff", "Pod", "api-gateway-7cd79-x2b9q", "another deployment's pod", time.Second, 1),
		ev("web", "Normal", "Pulled", "Pod", "web-0", "someone else", time.Second, 1),
	), nil)

	h := newHarness(t, deps)
	h.push(eventsScreen(eventScope{namespace: "web", kind: deployment, name: "api"}))

	h.waitFor("Events of deployment/api and its pods · 1 warning (3)", "Scaled up replica set", "Created pod", "Back-off pulling image")
	h.waitGone("another deployment's pod", "someone else")

	if q, _ := res.lastQuery("events"); q != (domain.Query{Namespace: "web"}) {
		t.Errorf("query = %+v, want web's events, picked out here", q)
	}
}

func TestWorkloadNames(t *testing.T) {

	sts := domain.Kind{Group: "apps", Kind: "StatefulSet"}
	ds := domain.Kind{Group: "apps", Kind: "DaemonSet"}

	for _, c := range []struct {
		kind domain.Kind
		name string
		yes  []string
		no   []string
	}{
		{deployment, "api", []string{"api-7cd7959ccd", "api-7cd7959ccd-x2b9q", "api-5fcf994f85-fvq6c"}, []string{"api-gateway-7cd79-x2b9q", "api-gateway", "api", "api-7cd7959ccd-x2b9q-extra", "web-7cd7959ccd"}},
		{sts, "db", []string{"db-0", "db-12"}, []string{"db-x", "db-0-1", "dbx-0"}},
		{ds, "agent", []string{"agent-x2b9q"}, []string{"agent-7cd7959ccd-x2b9q", "agent-abcde"}},
	} {
		re := workloadNames(c.kind, c.name)
		for _, s := range c.yes {
			if !re.MatchString(s) {
				t.Errorf("%s %s: %q should match", c.kind.Kind, c.name, s)
			}
		}
		for _, s := range c.no {
			if re.MatchString(s) {
				t.Errorf("%s %s: %q shouldn't match", c.kind.Kind, c.name, s)
			}
		}
	}

	// A ReplicaSet only belongs to a Deployment.
	job := eventScope{kind: domain.Kind{Group: "batch", Kind: "Job"}, name: "once"}
	if job.about(&domain.Event{Object: domain.EventObject{Kind: "ReplicaSet", Name: "once-x2b9q"}}, workloadNames(job.kind, "once")) {
		t.Error("a Job's events include a ReplicaSet")
	}
}

func TestEnterOpensTheEventsObject(t *testing.T) {

	h, res := kindHarness(t, nil)
	h.deps.Nodes = &fakeNodes{usage: testUsage()}
	res.set("pods", podTable("web-0", "web-1", "web-2"), nil)
	res.set("nodes", nodesTable(), nil)
	res.set("namespaces", namespacesTable(), nil)
	res.set("events", eventTable(
		ev("web", "Warning", "BackOff", "Pod", "web-2", "Back-off", 10*time.Second, 1),
		ev("web", "Normal", "Made", "example.com/v1 Widget", "w1", "Made a widget", 20*time.Second, 1),
		ev("", "Warning", "NodeNotReady", "Node", "node-1", "Node is not ready", 30*time.Second, 1),
		ev("", "Normal", "Created", "Namespace", "web", "Namespace made", 40*time.Second, 1),
		ev("web", "Normal", "Odd", "odd.io/v1 Thing", "t1", "Unknown type", 50*time.Second, 1),
		ev("web", "Warning", "Gone", "Pod", "web-9", "Gone pod", 60*time.Second, 1),
	), nil)
	h.push(eventsScreen(eventScope{}))
	h.waitFor("Events · all namespaces", "Back-off")

	// A pod: the pod list, with it selected.
	h.key(tcell.KeyEnter)
	h.waitTop("Pods")
	h.waitFor("Description: web-2")
	h.key(tcell.KeyEscape)
	h.waitTop("events")

	// A custom object: its type from discovery.
	h.key(tcell.KeyDown)
	h.waitFor("Event: widget/w1")
	h.key(tcell.KeyEnter)
	h.waitTop("Widgets")
	h.waitFor("Description: w1")
	h.key(tcell.KeyEscape)

	// A node, then a namespace: their own screens.
	h.waitTop("events")
	h.key(tcell.KeyDown)
	h.waitFor("Event: node/node-1")
	h.key(tcell.KeyEnter)
	h.waitTop("node-1")
	h.key(tcell.KeyEscape)
	h.waitTop("events")
	h.key(tcell.KeyDown)
	h.waitFor("Event: namespace/web")
	h.key(tcell.KeyEnter)
	h.waitTop("web")
	h.key(tcell.KeyEscape)
	h.waitTop("events")

	// A type the server doesn't serve.
	h.key(tcell.KeyDown)
	h.waitFor("Event: thing/t1")
	h.key(tcell.KeyEnter)
	h.waitFor("can't open thing/t1: its type isn't served")

	// An object that's gone: it says so and stays on the events, rather than opening a list with another object selected.
	h.key(tcell.KeyDown)
	h.waitFor("Event: pod/web-9")
	h.key(tcell.KeyEnter)
	h.waitFor("⚠ pod/web-9 no longer exists")
	if top := h.topName(); top != "events" {
		t.Errorf("after Enter on a gone pod's event the screen is %q, want events", top)
	}
	if q, _ := res.lastQuery("pods"); q.FieldSelector != "metadata.name=web-9" || q.Namespace != "web" {
		t.Errorf("checked %+v, want pod web-9 in web looked up by name", q)
	}
}

func TestLeavingEventsBeforeTheCheckOpensNothing(t *testing.T) {

	h, res := kindHarness(t, nil)
	res.set("pods", podTable("web-2"), nil)
	res.set("events", eventTable(ev("web", "Warning", "BackOff", "Pod", "web-2", "Back-off", 10*time.Second, 1)), nil)
	block := make(chan struct{})
	res.mu.Lock()
	res.nameBlock = block
	res.mu.Unlock()
	h.push(eventsScreen(eventScope{}))
	h.waitFor("Back-off")

	// Enter, then Esc while k8ui checks the pod is still there: the pod list doesn't open over the screen you went back to.
	h.key(tcell.KeyEnter)
	h.eventually("the check", func() bool { q, _ := res.lastQuery("pods"); return q.FieldSelector != "" })
	h.key(tcell.KeyEscape)
	h.eventually("back from events", func() bool { return h.topName() != "events" })
	before := h.topName()
	close(block)
	h.settle()
	if top := h.topName(); top != before {
		t.Errorf("the pod list opened after leaving events: top is %q, want %q", top, before)
	}
}

func TestOpenEventObjectWhenDiscoveryFails(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.setTypes(nil, errors.New("the server is unavailable: try later"))
	h := newHarness(t, deps)
	h.ui(func() {
		openEventObject(h.nav, deps, domain.EventObject{Kind: "Thing", APIVersion: "odd.io/v1", Name: "t1"})
	})
	h.waitFor("can't open thing/t1: the server is unavailable")
}

func TestEventsKeysEverywhere(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	deps.Nodes = &fakeNodes{usage: testUsage()}
	res.setTypes(testTypes, nil)
	res.set("nodes", &domain.Table{Headers: []string{"NAME"}, Rows: []domain.Row{{Name: "node-1", Cells: []string{"node-1"}}}}, nil)
	res.set("namespaces", &domain.Table{Headers: []string{"NAME"}, Rows: []domain.Row{{Name: "web", Cells: []string{"web"}}}}, nil)
	res.set("pods", podTable("web-0"), nil)
	h := newHarness(t, deps)
	h.push(MainScreen)

	// Overview: E on a node, then on a namespace.
	h.waitFor("y / E     YAML / Events", "node-1")
	h.rune('E')
	h.waitTop("events node/node-1")
	if q, _ := res.lastQuery("events"); q.Namespace != "" || q.FieldSelector != "involvedObject.kind=Node,involvedObject.name=node-1" {
		t.Errorf("node events query = %+v", q)
	}
	h.key(tcell.KeyEscape)
	h.waitGone("Events of node/node-1")
	h.key(tcell.KeyTab)
	h.rune('E')
	h.waitTop("events")
	h.waitFor("Events · web")
	h.key(tcell.KeyEscape)
	h.waitGone("Events · web")

	// A namespace: its Events row, and E on an item.
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor("web-0", "Events")
	h.key(tcell.KeyEnd)
	h.key(tcell.KeyUp)
	h.key(tcell.KeyEnter)
	h.waitFor("Events · web")
	h.key(tcell.KeyEscape)
	h.waitTop("web")
	h.key(tcell.KeyHome)
	h.key(tcell.KeyEnter)
	h.waitFor("Description: web-0")
	h.rune('E')
	h.waitTop("events pod/web-0")
	h.key(tcell.KeyEscape)
	h.waitTop("web")

	// : → Events opens the events view, not a plain list.
	res.setTypes(append(append([]domain.APIResource(nil), testTypes...), domain.APIResource{Kind: domain.KindEvent, Namespaced: true}), nil)
	h.openPicker()
	h.typing("events")
	h.key(tcell.KeyEnter)
	h.waitTop("events")
	h.waitFor("Events · web", "W         Warnings only on/off")
}

func TestEventsKeysOnPodLists(t *testing.T) {

	deps, res, logs, _, _ := testDeps()
	deps.Nodes = &fakeNodes{usage: testUsage()}
	res.set("pods", podTable("web-0"), nil)
	logs.selector = "app=web"

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return WorkloadPodsScreen(n, d, deployment, "web", "web") })
	h.waitFor("web-0", "f / y / E Forward / YAML / Events")
	h.rune('E')
	h.waitTop("events pod/web-0")
	h.key(tcell.KeyEscape)
	h.waitGone("Events of pod/web-0")

	h.push(func(n *navT, d Deps) *screenT { return NodeScreen(n, d, "node-1") })
	h.waitFor("web-0")
	h.rune('E')
	h.waitTop("events pod/web-0")
}

func TestEventText(t *testing.T) {

	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	e := &domain.Event{
		Type: "Normal", Reason: "Pulled", Message: "  Image [x] pulled\n", Count: 1,
		First: now.Add(-time.Hour), Source: "kubelet",
		Object: domain.EventObject{FieldPath: "spec.containers{main}"},
	}
	want := "[muted]Pulled[-]: Image [x[] pulled\n[muted]first seen 60m ago · last unknown · once · from kubelet · in spec.containers{main}[-]"
	if got := eventText(e, now); got != want {
		t.Errorf("eventText = %q\nwant %q", got, want)
	}
}

func TestEventTypeColours(t *testing.T) {
	got := colorRow([]string{"TYPE", "TYPE", "TYPE"}, []string{"Warning", "Normal", "ClusterIP"})
	if want := []string{"[bad]Warning[-]", "[muted]Normal[-]", "ClusterIP"}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("colours = %q, want %q", got, want)
	}
}

func TestListOverDetailKeepsTheListsRowsOnShortScreens(t *testing.T) {

	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()

	// Events' 5-row detail and port-forwards' 9-row one: tall, at 80x24 with the kubectl panel (8 rows), and shorter; the list always keeps its header and a row.
	for _, tc := range []struct{ rows, h, list, detail int }{
		{5, 30, 25, 5}, {5, 9, 4, 5}, {5, 8, 4, 4}, {5, 7, 4, 3}, {5, 6, 6, 0},
		{9, 30, 21, 9}, {9, 13, 4, 9}, {9, 8, 4, 4},
	} {
		list, detail := tview.NewBox(), tview.NewBox()
		l := listOverDetail(list, detail, tc.rows)
		screen.SetSize(80, tc.h)
		l.SetRect(0, 0, 80, tc.h)
		l.Draw(screen)
		_, _, _, lh := list.GetRect()
		_, _, _, dh := detail.GetRect()
		if lh != tc.list || dh != tc.detail {
			t.Errorf("detail up to %d, %d rows: list %d, detail %d; want %d, %d", tc.rows, tc.h, lh, dh, tc.list, tc.detail)
		}
	}
}
