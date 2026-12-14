package tui

import (
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// showDetails shows or hides the description panels, as the I key does.
func (h *harness) showDetails(show bool) {
	h.ui(func() { h.nav.ShowDetails(show) })
}

// restDescribes waits out the describe debounce, so a request that would be sent has been.
func (h *harness) restDescribes() {
	time.Sleep(describeDebounce + 150*time.Millisecond)
	h.settle()
}

func TestHiddenDescriptionsFetchNothingAndCatchUp(t *testing.T) {

	h, res := kindHarness(t, nil)
	res.set("pods", podTable("web-0", "web-1", "web-2"), nil)
	h.showDetails(false)
	s := h.push(func(n *navT, d Deps) *screenT { return KindScreen(n, d, podsRes, "web") })
	h.waitFor("web-0")
	h.restDescribes()
	h.waitGone("Description")
	before := res.describeCalls()

	// Moving through the list and reloading send no describe request while the panel is hidden; Tab stays in the list.
	h.key(tcell.KeyDown)
	h.key(tcell.KeyDown)
	h.rune('r')
	h.key(tcell.KeyTab)
	h.restDescribes()
	if got := res.describeCalls(); got != before {
		t.Errorf("%d describe requests while hidden, want none", got-before)
	}
	if h.focus() != s.Focus[0] {
		t.Error("Tab moved focus to the hidden description panel")
	}

	// Shown again: it describes the selected pod, once.
	h.showDetails(true)
	h.waitFor("Description: web-2", "Described Pod web/web-2")
	h.restDescribes()
	if got := res.describeCalls(); got != before+1 {
		t.Errorf("%d describe requests on showing the panel, want 1", got-before)
	}
	h.key(tcell.KeyTab)
	h.eventually("Tab to reach the description panel once it shows", func() bool { return h.focus() == s.Details })
}

func TestHidingTheFocusedDescriptionMovesFocusToTheList(t *testing.T) {

	h, res := kindHarness(t, nil)
	res.set("pods", podTable("web-0"), nil)
	s := h.push(func(n *navT, d Deps) *screenT { return KindScreen(n, d, podsRes, "web") })
	h.waitFor("Described Pod web/web-0")

	h.key(tcell.KeyTab)
	h.eventually("focus in the description", func() bool { return h.focus() == s.Details })
	h.showDetails(false)
	if h.focus() != s.Focus[0] {
		t.Error("focus stayed in the hidden description panel")
	}
	h.waitGone("Description")
}

func TestBackToAScreenWhoseFocusedDescriptionWasHiddenMeanwhile(t *testing.T) {

	h, res := kindHarness(t, nil)
	res.set("pods", podTable("web-0"), nil)
	s := h.push(func(n *navT, d Deps) *screenT { return KindScreen(n, d, podsRes, "web") })
	h.waitFor("Described Pod web/web-0")
	h.key(tcell.KeyTab)
	h.eventually("focus in the description", func() bool { return h.focus() == s.Details })

	// Open another screen, hide the panels there, and come back: focus is in the list, not the hidden panel.
	h.push(func(n *navT, d Deps) *screenT { return KindScreen(n, d, widgets, "") })
	h.waitFor("w1")
	h.showDetails(false)
	h.key(tcell.KeyEscape)
	h.waitFor("web-0")
	if h.focus() != s.Focus[0] {
		t.Error("back on the pods, focus is in their hidden description panel")
	}
}

func TestNodeScreenWithoutTheDescriptionGivesThePodsTheRows(t *testing.T) {

	h, res := kindHarness(t, nil)
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()

	usage, pods := tview.NewBox(), tview.NewBox()
	pane := NewDescribePane(res, h.nav)
	l := &nodeLayout{Flex: tview.NewFlex().SetDirection(tview.FlexRow), usage: usage, pods: pods, desc: pane.View(), pane: pane}
	l.AddItem(usage, usageRows, 0, false).AddItem(pods, 0, 3, true).AddItem(pane.View(), 0, 2, false)

	// Hidden: no description rows, the usage keeps its box where it fits, and the pods get the rest; shown again, it's back.
	for _, tc := range []struct {
		show                bool
		h, usage, pods, des int
	}{{false, 30, 7, 23, 0}, {false, 8, 4, 4, 0}, {true, 30, 7, 13, 10}} {
		h.showDetails(tc.show)
		var uh, ph, dh int
		h.ui(func() {
			screen.SetSize(80, tc.h)
			l.SetRect(0, 0, 80, tc.h)
			l.Draw(screen)
			_, _, _, uh = usage.GetRect()
			_, _, _, ph = pods.GetRect()
			_, _, _, dh = pane.View().GetRect()
		})
		if uh != tc.usage || ph != tc.pods || dh != tc.des {
			t.Errorf("shown %v, %d rows: usage %d, pods %d, description %d; want %d, %d, %d", tc.show, tc.h, uh, ph, dh, tc.usage, tc.pods, tc.des)
		}
	}
}
