package tui

import (
	"errors"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/Anondo/k8ui/domain"
)

func TestFailedDescriptionIsRetriedOnPolls(t *testing.T) {

	cases := map[string]struct {
		open      func(n *navT, d Deps) *screenT
		enter     bool // Enter focuses the items first
		described string
	}{
		"main":      {open: MainScreen, described: "Described Node /node-1"},
		"namespace": {open: func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") }, enter: true, described: "Described Pod web/web-0"},
		"node":      {open: func(n *navT, d Deps) *screenT { return NodeScreen(n, d, "node-1") }, described: "Described Pod web/web-0"},
		"workload": {open: func(n *navT, d Deps) *screenT {
			return WorkloadPodsScreen(n, d, domain.NamespacedKinds[1], "web", "api")
		}, described: "Described Pod web/web-0"},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {

			deps, res, logs, _, _ := testDeps()
			deps.Nodes = &fakeNodes{usage: testUsage()}
			logs.selector = "app=api"
			res.set("nodes", nodesTable(), nil)
			res.set("namespaces", namespacesTable(), nil)
			res.set("pods", podTable("web-0", "web-1"), nil)
			res.setDescribeErr(errors.New("connection refused"))

			h := newHarness(t, deps)
			s := h.push(c.open)
			if c.enter {
				h.waitFor("web-0")
				h.key(tcell.KeyEnter)
			}
			h.waitFor("failed to describe", "connection refused")

			// Still down: a poll retries, and the error stays.
			calls := res.describeCalls()
			h.ui(func() { s.Refresh(false) })
			h.waitUntil("a retry", func(string) bool { return res.describeCalls() > calls })
			h.waitFor("failed to describe")

			// The API is back: the next poll shows the description without a key or a new selection.
			res.setDescribeErr(nil)
			h.ui(func() { s.Refresh(false) })
			h.waitFor(c.described)
			h.waitGone("failed to describe")

			// A good description isn't refetched by polls, so it doesn't move while being read.
			calls = res.describeCalls()
			h.ui(func() { s.Refresh(false) })
			time.Sleep(100 * time.Millisecond)
			if got := res.describeCalls(); got != calls {
				t.Errorf("a poll refetched a good description: %d calls, want %d", got, calls)
			}
		})
	}
}

func TestDescriptionRetriesDoNotPileUp(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.setDescribeErr(errors.New("connection refused"))
	h := newHarness(t, deps)

	var d *DescribePane
	h.ui(func() {
		d = NewDescribePane(deps.Resources, h.nav)
		h.nav.Push(&screenT{Name: "desc", View: d.View()})
		d.Show(domain.KindPod, "web", "web-0")
	})
	h.waitFor("failed to describe")

	// A slow retry is still in flight: further polls don't start (or cancel it for) another.
	block := make(chan struct{})
	res.mu.Lock()
	res.descBlock = block
	res.mu.Unlock()
	calls := res.describeCalls()
	h.ui(d.RetryFailed)
	h.waitUntil("the retry", func(string) bool { return res.describeCalls() == calls+1 })
	h.ui(d.RetryFailed)
	h.ui(d.RetryFailed)
	time.Sleep(50 * time.Millisecond)
	if got := res.describeCalls(); got != calls+1 {
		t.Errorf("describe calls = %d, want %d while one retry is in flight", got, calls+1)
	}

	res.setDescribeErr(nil)
	close(block)
	h.waitFor("Described Pod web/web-0")
}
