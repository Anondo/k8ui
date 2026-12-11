package tui

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// waitTimeout bounds every wait for the UI to reach a state; generous, as CI's macOS runner under -race can take seconds to catch up.
const waitTimeout = 20 * time.Second

// Short names for screen builders passed to push.
type (
	navT         = nav.Navigator
	screenT      = nav.Screen
	ioReadCloser = io.ReadCloser
)

// readCloser returns a log stream that yields s and then ends.
func readCloser(s string) io.ReadCloser { return io.NopCloser(strings.NewReader(s)) }

// harness runs a real tview event loop on tcell's simulation screen, so screens are driven by injected keys
// (through the navigator's global keys to the focused widget) and checked by what is actually drawn.
type harness struct {
	t      *testing.T
	app    *tview.Application
	screen tcell.SimulationScreen
	nav    *nav.Navigator
	deps   Deps
}

// newHarness starts the app with a navigator (auto-refresh off) and the given use cases.
func newHarness(t *testing.T, deps Deps) *harness {

	t.Helper()

	screen := tcell.NewSimulationScreen("UTF-8")
	app := tview.NewApplication().SetScreen(screen)
	screen.SetSize(160, 50)

	n := nav.New(app, tview.NewTextView().SetText("header"), 0)
	n.SetGlobalHelp("[accent]Global[-]\n  q  Quit\n")
	app.SetRoot(n.Root(), true).EnableMouse(true) // as in internal/cmd

	done := make(chan struct{})
	go func() {
		if err := app.Run(); err != nil {
			t.Errorf("app.Run() error = %v", err)
		}
		close(done)
	}()

	h := &harness{t: t, app: app, screen: screen, nav: n, deps: deps}

	t.Cleanup(func() {
		app.Stop()
		select {
		case <-done:
		case <-time.After(waitTimeout):
			t.Error("app did not stop")
		}
		n.Close()
	})

	// A first update only runs once the event loop is up.
	h.ui(func() {})

	return h
}

// ui runs f on the UI goroutine and waits for it.
func (h *harness) ui(f func()) {
	h.t.Helper()
	done := make(chan struct{})
	h.app.QueueUpdate(func() {
		f()
		close(done)
	})
	select {
	case <-done:
	case <-time.After(waitTimeout):
		h.t.Fatal("UI goroutine did not run the update")
	}
}

// push builds a screen on the UI goroutine (as the app does) and shows it.
func (h *harness) push(build func(n *nav.Navigator, d Deps) *nav.Screen) *nav.Screen {
	h.t.Helper()
	var s *nav.Screen
	h.ui(func() {
		s = build(h.nav, h.deps)
		h.nav.Push(s)
	})
	return s
}

// text draws the app and returns the screen contents, one line per row.
func (h *harness) text() string {

	h.t.Helper()

	// Updates run in order: the first draws, the second reads what was drawn.
	h.app.QueueUpdateDraw(func() {})

	var out string
	h.ui(func() {
		cells, w, _ := h.screen.GetContents()
		var b strings.Builder
		for i, c := range cells {
			if len(c.Runes) > 0 {
				b.WriteString(string(c.Runes))
			} else {
				b.WriteByte(' ')
			}
			if (i+1)%w == 0 {
				b.WriteByte('\n')
			}
		}
		out = b.String()
	})

	return out
}

// waitFor waits until the drawn screen contains every want.
func (h *harness) waitFor(want ...string) string {
	h.t.Helper()
	return h.waitUntil(strings.Join(want, ", "), func(s string) bool {
		for _, w := range want {
			if !strings.Contains(s, w) {
				return false
			}
		}
		return true
	})
}

// waitGone waits until the drawn screen contains none of gone.
func (h *harness) waitGone(gone ...string) string {
	h.t.Helper()
	return h.waitUntil("no "+strings.Join(gone, ", "), func(s string) bool {
		for _, g := range gone {
			if strings.Contains(s, g) {
				return false
			}
		}
		return true
	})
}

// waitUntil polls the drawn screen until cond holds, failing with the last screen after a timeout.
func (h *harness) waitUntil(desc string, cond func(string) bool) string {

	h.t.Helper()

	deadline := time.Now().Add(waitTimeout)
	for {
		s := h.text()
		if cond(s) {
			return s
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s; screen:\n%s", desc, s)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// eventually waits until cond (checked off the UI goroutine) holds.
func (h *harness) eventually(desc string, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for !cond() {
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s; screen:\n%s", desc, h.text())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// key injects a special key; rune injects a character key; typing injects a string.
func (h *harness) key(k tcell.Key) { h.screen.InjectKey(k, 0, tcell.ModNone) }
func (h *harness) rune(r rune)     { h.screen.InjectKey(tcell.KeyRune, r, tcell.ModNone) }
func (h *harness) typing(s string) {
	for _, r := range s {
		h.rune(r)
	}
}

// click presses and releases the left button at (x, y); two quick clicks make a double-click.
func (h *harness) click(x, y int) {
	h.screen.InjectMouse(x, y, tcell.ButtonPrimary, tcell.ModNone)
	h.screen.InjectMouse(x, y, tcell.ButtonNone, tcell.ModNone)
}

func (h *harness) doubleClick(x, y int) {
	h.pastDoubleClick()
	h.click(x, y)
	h.click(x, y)
}

// pastDoubleClick waits long enough that the next click can't pair with an earlier one.
func (h *harness) pastDoubleClick() {
	time.Sleep(tview.DoubleClickInterval + 50*time.Millisecond)
}

// clickOnce is a single click that can't be read as the second half of a double-click.
func (h *harness) clickOnce(x, y int) {
	h.pastDoubleClick()
	h.click(x, y)
}

// locate returns the screen position of the first occurrence of s.
func (h *harness) locate(s string) (x, y int) {
	h.t.Helper()
	for y, line := range strings.Split(h.waitFor(s), "\n") { // waits for it: a slow runner may not have drawn it yet
		if i := strings.Index(line, s); i >= 0 {
			return len([]rune(line[:i])), y
		}
	}
	h.t.Fatalf("%q not on screen", s)
	return 0, 0
}

// settle lets pending events and loads run, for asserting that something did not happen.
func (h *harness) settle() {
	time.Sleep(150 * time.Millisecond)
	h.text()
}

// focus returns the focused primitive.
func (h *harness) focus() tview.Primitive {
	var p tview.Primitive
	h.ui(func() { p = h.app.GetFocus() })
	return p
}

// topName returns the current screen's breadcrumb label.
func (h *harness) topName() string {
	var name string
	h.ui(func() { name = h.nav.TopName() })
	return name
}

// waitTop waits for the screen named name to be on top.
func (h *harness) waitTop(name string) {
	h.t.Helper()
	h.eventually("screen "+name, func() bool { return h.topName() == name })
}
