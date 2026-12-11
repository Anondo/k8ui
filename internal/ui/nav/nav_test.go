package nav

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/internal/ui/theme"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// newTestNav returns a navigator on an app that is never run (no terminal needed).
func newTestNav(t *testing.T) (*Navigator, *tview.Application) {
	t.Helper()
	app := tview.NewApplication()
	n := New(app, tview.NewBox(), 0)
	t.Cleanup(n.Close)
	return n, app
}

func key(k tcell.Key) *tcell.EventKey { return tcell.NewEventKey(k, 0, tcell.ModNone) }
func runeKey(r rune) *tcell.EventKey  { return tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone) }

func title(n *Navigator) string { return n.frame.GetTitle() }

func TestPushPopBreadcrumbAndKeys(t *testing.T) {

	n, _ := newTestNav(t)

	n.Push(&Screen{Name: "", Keys: "main keys", View: tview.NewBox()})
	if got := title(n); got != " K8UI " {
		t.Errorf("title = %q, want %q (unnamed screens add no crumb)", got, " K8UI ")
	}

	n.Push(&Screen{Name: "ns/web", Keys: "ns keys", View: tview.NewBox()})
	n.Push(&Screen{Name: "[red]pod", Keys: "pod keys", View: tview.NewBox()})

	if got, want := title(n), " K8UI › ns/web › [red[]pod "; got != want {
		t.Errorf("title = %q, want %q (names escaped)", got, want)
	}
	if got := n.keys.GetText(false); got != "pod keys" {
		t.Errorf("Keys box = %q, want the top screen's keys", got)
	}
	if got := n.TopName(); got != "[red]pod" {
		t.Errorf("TopName() = %q", got)
	}

	n.Pop()
	if got := n.keys.GetText(false); got != "ns keys" {
		t.Errorf("Keys box after Pop = %q, want ns keys", got)
	}
	if got := title(n); got != " K8UI › ns/web " {
		t.Errorf("title after Pop = %q", got)
	}
}

func TestPopKeepsRootAndCleansUp(t *testing.T) {

	n, _ := newTestNav(t)

	rootRefreshes := 0
	n.Push(&Screen{Name: "root", View: tview.NewBox(), Refresh: func(manual bool) {
		if manual {
			t.Error("revealing a screen should refresh it automatically, not manually")
		}
		rootRefreshes++
	}})

	closed := 0
	n.Push(&Screen{Name: "child", View: tview.NewBox(), OnClose: func() { closed++ }})

	n.Pop()
	if closed != 1 {
		t.Errorf("OnClose called %d times, want 1", closed)
	}
	if rootRefreshes != 1 {
		t.Errorf("revealed screen refreshed %d times, want 1 (it missed refreshes while hidden)", rootRefreshes)
	}

	n.Pop() // the first screen is never popped
	n.Pop()
	if got := n.TopName(); got != "root" {
		t.Errorf("TopName() = %q after popping the root, want root", got)
	}
	if len(n.stack) != 1 {
		t.Errorf("stack has %d screens, want 1", len(n.stack))
	}
}

func TestPopRestoresFocus(t *testing.T) {

	n, app := newTestNav(t)

	a, b := tview.NewBox(), tview.NewBox()
	n.Push(&Screen{Name: "root", View: tview.NewBox(), Focus: []tview.Primitive{a, b}})
	app.SetFocus(b)

	other := tview.NewBox()
	n.Push(&Screen{Name: "child", View: tview.NewBox(), Focus: []tview.Primitive{other}})
	if app.GetFocus() != other {
		t.Error("Push should focus the new screen's first panel")
	}

	n.Pop()
	if app.GetFocus() != b {
		t.Error("Pop should restore the panel that was focused before")
	}
}

func TestNamespaceChange(t *testing.T) {

	n, _ := newTestNav(t)

	var got []string
	n.OnNamespaceChange(func(ns string) { got = append(got, ns) })

	n.Push(&Screen{Name: "main", View: tview.NewBox()})
	n.Push(&Screen{Name: "ns", Namespace: "web", View: tview.NewBox()})
	n.Push(&Screen{Name: "logs", View: tview.NewBox()}) // no namespace of its own: keeps the outer one
	n.Push(&Screen{Name: "ns2", Namespace: "api", View: tview.NewBox()})
	n.Pop()
	n.Pop()
	n.Pop()

	want := []string{"", "web", "web", "api", "web", "web", ""}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("namespaces = %q, want %q", got, want)
	}
}

func TestHandleKeyTabCyclesFocus(t *testing.T) {

	n, app := newTestNav(t)

	a, b, c := tview.NewBox(), tview.NewBox(), tview.NewBox()
	n.Push(&Screen{View: tview.NewBox(), Focus: []tview.Primitive{a, b, c}})

	steps := []struct {
		key  tcell.Key
		want tview.Primitive
	}{
		{tcell.KeyTab, b},
		{tcell.KeyTab, c},
		{tcell.KeyTab, a}, // wraps
		{tcell.KeyBacktab, c},
		{tcell.KeyBacktab, b},
	}

	for i, s := range steps {
		if ev := n.handleKey(key(s.key)); ev != nil {
			t.Errorf("step %d: Tab was not consumed", i)
		}
		if app.GetFocus() != s.want {
			t.Errorf("step %d: focus moved to the wrong panel", i)
		}
	}
}

func TestHandleKeyGlobalKeys(t *testing.T) {

	n, _ := newTestNav(t)

	manual := []bool{}
	n.Push(&Screen{Name: "root", View: tview.NewBox()})
	n.Push(&Screen{Name: "child", View: tview.NewBox(), Refresh: func(m bool) { manual = append(manual, m) }})

	if ev := n.handleKey(runeKey('r')); ev != nil {
		t.Error("r was not consumed")
	}
	if len(manual) != 1 || !manual[0] {
		t.Errorf("r refreshed with %v, want one manual refresh", manual)
	}

	pressed := 0
	n.BindKey('F', func() { pressed++ })
	if ev := n.handleKey(runeKey('F')); ev != nil || pressed != 1 {
		t.Errorf("bound key: consumed=%v, calls=%d; want consumed, 1 call", ev == nil, pressed)
	}

	// Unbound keys pass through to the focused panel.
	if ev := n.handleKey(runeKey('j')); ev == nil {
		t.Error("unbound key j was swallowed")
	}

	if ev := n.handleKey(key(tcell.KeyEsc)); ev != nil {
		t.Error("Esc was not consumed")
	}
	if got := n.TopName(); got != "root" {
		t.Errorf("Esc should pop: top is %q", got)
	}

	if ev := n.handleKey(runeKey('q')); ev != nil {
		t.Error("q was not consumed")
	}
}

func TestOnEscHandlesEscBeforePop(t *testing.T) {

	n, _ := newTestNav(t)

	filtered := true
	n.Push(&Screen{Name: "root", View: tview.NewBox()})
	n.Push(&Screen{Name: "child", View: tview.NewBox(), OnEsc: func() bool {
		was := filtered
		filtered = false
		return was
	}})

	// The first Esc is handled by the screen (e.g. clearing a filter), so it stays.
	if ev := n.handleKey(key(tcell.KeyEsc)); ev != nil {
		t.Error("Esc was not consumed")
	}
	if got := n.TopName(); got != "child" {
		t.Fatalf("Esc handled by OnEsc should not pop: top is %q", got)
	}

	// Nothing left to handle: Esc goes back.
	n.handleKey(key(tcell.KeyEsc))
	if got := n.TopName(); got != "root" {
		t.Errorf("second Esc should pop: top is %q", got)
	}
}

func TestFocusedTextFieldGetsEveryKey(t *testing.T) {

	n, app := newTestNav(t)

	input := tview.NewInputField()
	n.Push(&Screen{Name: "root", View: tview.NewBox()})
	n.Push(&Screen{Name: "child", View: input, Refresh: func(bool) { t.Error("r refreshed while typing") }})
	n.BindKey('c', func() { t.Error("bound key c ran while typing") })
	app.SetFocus(input)

	for _, ev := range []*tcell.EventKey{runeKey('q'), runeKey('r'), runeKey('c'), runeKey('?'), key(tcell.KeyEsc), key(tcell.KeyTab)} {
		if got := n.handleKey(ev); got != ev {
			t.Errorf("key %v was taken from the text field", ev.Name())
		}
	}
	if got := n.TopName(); got != "child" {
		t.Errorf("Esc in a text field popped the screen: top is %q", got)
	}
}

func TestOnRefreshRunsOnEveryRefresh(t *testing.T) {

	n, _ := newTestNav(t)

	var got []bool
	n.OnRefresh(func(manual bool) { got = append(got, manual) })

	n.Push(&Screen{Name: "root", View: tview.NewBox()}) // no Refresh of its own: the hook still runs
	n.Push(&Screen{Name: "child", View: tview.NewBox()})

	n.handleKey(runeKey('r')) // manual
	n.refreshTop(false)       // the auto-refresh timer
	n.Pop()                   // revealing a screen refreshes it

	if want := []bool{true, false, false}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("OnRefresh calls = %v, want %v", got, want)
	}
}

func TestHandleKeyWithoutScreens(t *testing.T) {
	n, _ := newTestNav(t)
	if ev := n.handleKey(runeKey('q')); ev == nil {
		t.Error("keys should pass through before any screen is pushed")
	}
}

func TestModalGetsKeys(t *testing.T) {

	n, app := newTestNav(t)

	panel := tview.NewBox()
	refreshed := 0
	n.Push(&Screen{View: tview.NewBox(), Focus: []tview.Primitive{panel}, Refresh: func(bool) { refreshed++ }})

	pressed := 0
	n.BindKey('c', func() { pressed++ })

	input := tview.NewInputField()
	n.ShowModal(Centered(input, 20, 3), input)
	if app.GetFocus() != input {
		t.Fatal("ShowModal should focus the dialog")
	}

	// While a dialog is open, typing goes to it: r, q, c and Tab are not global keys.
	for _, ev := range []*tcell.EventKey{runeKey('r'), runeKey('q'), runeKey('c'), key(tcell.KeyTab)} {
		if got := n.handleKey(ev); got != ev {
			t.Errorf("key %v was intercepted while a dialog is open", ev.Name())
		}
	}
	if refreshed != 0 || pressed != 0 {
		t.Errorf("global keys ran while a dialog was open: refresh=%d bound=%d", refreshed, pressed)
	}

	// Esc closes the dialog (not the screen) and restores focus.
	if ev := n.handleKey(key(tcell.KeyEsc)); ev != nil {
		t.Error("Esc was not consumed")
	}
	if n.modal != nil {
		t.Error("Esc should close the dialog")
	}
	if app.GetFocus() != panel {
		t.Error("closing the dialog should restore focus")
	}

	n.CloseModal() // no dialog: no-op
}

func TestOnModalEsc(t *testing.T) {

	n, _ := newTestNav(t)
	n.Push(&Screen{View: tview.NewBox()})

	// The dialog handles Esc itself and stays open.
	escs := 0
	n.ShowModal(tview.NewBox(), tview.NewBox())
	n.OnModalEsc(func() { escs++ })
	if ev := n.handleKey(key(tcell.KeyEsc)); ev != nil || escs != 1 || n.modal == nil {
		t.Errorf("Esc: consumed=%v handled=%d open=%v, want the hook to run and the dialog to stay", ev == nil, escs, n.modal != nil)
	}

	// The next dialog starts without the hook.
	n.ShowModal(tview.NewBox(), tview.NewBox())
	n.handleKey(key(tcell.KeyEsc))
	if escs != 1 || n.modal != nil {
		t.Errorf("a new dialog kept the old Esc hook: handled=%d open=%v", escs, n.modal != nil)
	}
}

func TestHelpPopup(t *testing.T) {

	n, app := newTestNav(t)
	n.SetGlobalHelp("[accent]Global[-]\n  q  Quit\n")
	n.Push(&Screen{Name: "Logs", View: tview.NewBox(), Help: "  f  Follow\n"})

	n.handleKey(runeKey('?'))

	view, ok := app.GetFocus().(*tview.TextView)
	if !ok || n.modal == nil {
		t.Fatal("? should open a focused help popup")
	}

	text := view.GetText(true)
	if !strings.Contains(text, "f  Follow") || !strings.Contains(text, "q  Quit") {
		t.Errorf("help = %q, want the screen's keys followed by the global keys", text)
	}
	if !strings.Contains(view.GetTitle(), "Keys: Logs") {
		t.Errorf("help title = %q, want the screen name", view.GetTitle())
	}

	// ? inside the popup closes it.
	view.InputHandler()(runeKey('?'), func(tview.Primitive) {})
	if n.modal != nil {
		t.Error("? in the popup should close it")
	}
}

func TestHelpPopupEmpty(t *testing.T) {
	n, _ := newTestNav(t)
	n.Push(&Screen{View: tview.NewBox()})
	n.handleKey(runeKey('?'))
	if n.modal != nil {
		t.Error("? with no help text should not open an empty popup")
	}
}

func TestTrackRefreshStatus(t *testing.T) {

	n, _ := newTestNav(t)
	n.Push(&Screen{Name: "main", View: tview.NewBox()})

	done1 := n.Track()
	done2 := n.Track()
	if !strings.Contains(title(n), "refreshing") {
		t.Errorf("title = %q while loading, want refreshing", title(n))
	}

	done1(nil)
	if !strings.Contains(title(n), "refreshing") {
		t.Errorf("title = %q with one load left, want still refreshing", title(n))
	}

	done2(errors.New("timeout"))
	if !strings.Contains(title(n), "refresh failed") {
		t.Errorf("title = %q, want refresh failed when any load failed", title(n))
	}

	// Calling a tracker twice must not unbalance the count.
	done2(nil)
	if n.inflight != 0 {
		t.Errorf("inflight = %d, want 0", n.inflight)
	}

	// A new round starts clean.
	done3 := n.Track()
	done3(nil)
	if got := title(n); !strings.Contains(got, "✓ refreshed") || strings.Contains(got, "failed") {
		t.Errorf("title = %q, want a clean refreshed status", got)
	}
}

func TestNotifyAndBadge(t *testing.T) {

	n, _ := newTestNav(t)
	n.Push(&Screen{Name: "main", View: tview.NewBox()})

	n.SetBadge("[good]⇄ 1 forward[-]")
	n.Notify("[good]✓ switched[-]")

	got := title(n)
	if !strings.Contains(got, "⇄ 1 forward") || !strings.Contains(got, "✓ switched") {
		t.Errorf("title = %q, want both badge and notice", got)
	}
	if strings.Index(got, "forward") > strings.Index(got, "switched") {
		t.Errorf("title = %q, want the badge before the notice", got)
	}

	// A running refresh takes priority over the notice.
	n.Track()
	if got := title(n); strings.Contains(got, "switched") || !strings.Contains(got, "refreshing") {
		t.Errorf("title = %q, want refreshing instead of the notice", got)
	}

	n.SetBadge("")
	if strings.Contains(title(n), "forward") {
		t.Errorf("title = %q after clearing the badge", title(n))
	}
}

func TestQueueAfterClose(t *testing.T) {

	n, _ := newTestNav(t)
	n.Close()
	n.Close() // idempotent

	done := make(chan struct{})
	go func() {
		n.Queue(func() { t.Error("queued func ran after Close") })
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Queue blocked after Close")
	}
}

func TestNextFocus(t *testing.T) {

	a, b, c := tview.NewBox(), tview.NewBox(), tview.NewBox()
	order := []tview.Primitive{a, b, c}

	if nextFocus(order, b, 1) != c || nextFocus(order, c, 1) != a || nextFocus(order, a, -1) != c {
		t.Error("nextFocus should step and wrap in both directions")
	}

	// Focus outside the list (e.g. a dialog just closed) starts from the first panel.
	if nextFocus(order, tview.NewBox(), 1) != b {
		t.Error("nextFocus from an unknown primitive should step from the first")
	}
}

func TestDialogRoom(t *testing.T) {

	n, _ := newTestNav(t)
	n.pages.SetRect(0, 0, 120, 37)
	if got := n.DialogRoom(); got != 37 {
		t.Errorf("DialogRoom = %d, want the screen area's 37 rows", got)
	}
}

func TestModeFollowsTheBreadcrumb(t *testing.T) {

	n, _ := newTestNav(t)
	n.Push(&Screen{Name: "web", View: tview.NewBox()})
	n.SetBadge("[good]⇄ 1 forward[-]")

	// Right after the breadcrumb, before the badge, so a narrow title can't cut it off.
	n.SetMode("[warn]read-only[-]")
	if got := title(n); !strings.HasPrefix(got, " K8UI › web · [warn]read-only[-] · ") || strings.Index(got, "read-only") > strings.Index(got, "forward") {
		t.Errorf("title = %q, want read-only right after the breadcrumb", got)
	}

	n.SetMode("")
	if strings.Contains(title(n), "read-only") {
		t.Errorf("title = %q after clearing the mode", title(n))
	}
}

func TestCenteredShrinksToFit(t *testing.T) {

	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	screen.SetSize(80, 24)

	cases := []struct{ w, h, x, y, width, height int }{
		{20, 6, 30, 9, 20, 6},   // fits: centred at its own size
		{120, 40, 0, 0, 80, 24}, // too big: as big as the area
		{120, 6, 0, 9, 80, 6},   // only too wide
	}
	for _, c := range cases {
		box := tview.NewBox()
		p := Centered(box, c.w, c.h)
		p.SetRect(0, 0, 80, 24)
		p.Draw(screen)
		if x, y, w, h := box.GetRect(); x != c.x || y != c.y || w != c.width || h != c.height {
			t.Errorf("Centered %dx%d in 80x24: box at %d,%d size %dx%d; want %d,%d size %dx%d", c.w, c.h, x, y, w, h, c.x, c.y, c.width, c.height)
		}
	}
}

func TestDock(t *testing.T) {

	n, _ := newTestNav(t)

	// Without a dock, showing it does nothing.
	n.ShowDock(true)
	if n.DockShown() || n.frame.GetItemCount() != 2 {
		t.Fatal("ShowDock without a dock should do nothing")
	}

	dock := tview.NewBox()
	n.SetDock(dock, 8)
	if n.DockShown() {
		t.Fatal("a new dock should start hidden")
	}

	n.ShowDock(true)
	n.ShowDock(true) // already shown: not added twice
	if !n.DockShown() || n.frame.GetItemCount() != 3 || n.frame.GetItem(2) != dock {
		t.Fatalf("the dock should be the frame's last row, once; got %d rows", n.frame.GetItemCount())
	}

	n.ShowDock(false)
	if n.DockShown() || n.frame.GetItemCount() != 2 {
		t.Fatal("hiding should remove the dock")
	}

	// Replacing a shown dock hides the old one first.
	n.ShowDock(true)
	other := tview.NewBox()
	n.SetDock(other, 4)
	n.ShowDock(true)
	if n.frame.GetItemCount() != 3 || n.frame.GetItem(2) != other {
		t.Fatal("SetDock should replace the dock")
	}
}

func TestDockLeavesTheScreensRoom(t *testing.T) {

	n, _ := newTestNav(t)
	dock := tview.NewBox()
	n.SetDock(dock, 8)
	n.ShowDock(true)

	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(screen.Fini)

	// Short terminals shrink the dock, to one line at 80x24, so the screens keep their rows; tall ones give it all it asked for.
	for _, tc := range []struct{ rows, dock, pages int }{{24, 3, 8}, {20, 3, 4}, {30, 8, 9}, {50, 8, 29}} {
		screen.SetSize(80, tc.rows)
		n.Root().SetRect(0, 0, 80, tc.rows)
		n.Root().Draw(screen)
		_, _, _, dh := dock.GetRect()
		_, _, _, ph := n.pages.GetRect()
		if dh != tc.dock || ph != tc.pages {
			t.Errorf("at 80x%d: dock %d rows, screens %d; want %d and %d", tc.rows, dh, ph, tc.dock, tc.pages)
		}
	}
}

func TestFocusedPanelGetsTheFocusBorder(t *testing.T) {

	t.Cleanup(func() { theme.Apply(theme.Default) })
	batman, _ := theme.Get("batman")
	theme.Apply(batman)

	n, app := newTestNav(t)
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(screen.Fini)
	screen.SetSize(80, 30)
	draw := func() { n.Root().SetRect(0, 0, 80, 30); n.Root().Draw(screen) }

	left, right := tview.NewBox().SetBorder(true), tview.NewBox().SetBorder(true)
	danger := tview.NewBox().SetBorder(true).SetBorderColor(batman.Bad)
	n.Push(&Screen{Name: "main", View: tview.NewFlex().AddItem(left, 0, 1, true).AddItem(right, 0, 1, false).AddItem(danger, 0, 1, false), Focus: []tview.Primitive{left, right, danger}})

	draw()
	if left.GetBorderColor() != batman.FocusBorder || right.GetBorderColor() != batman.Border {
		t.Fatalf("focused %v, other %v; want the focus colour only on the focused panel", left.GetBorderColor(), right.GetBorderColor())
	}

	// Moving focus moves the colour.
	app.SetFocus(right)
	draw()
	if left.GetBorderColor() != batman.Border || right.GetBorderColor() != batman.FocusBorder {
		t.Fatalf("after Tab: left %v, right %v", left.GetBorderColor(), right.GetBorderColor())
	}

	// A panel with its own border colour keeps it, focused or not.
	app.SetFocus(danger)
	draw()
	app.SetFocus(left)
	draw()
	if danger.GetBorderColor() != batman.Bad {
		t.Errorf("the danger panel's red border became %v", danger.GetBorderColor())
	}

	// A dialog's panel is coloured while it's open.
	dialog := tview.NewBox().SetBorder(true)
	n.ShowModal(dialog, dialog)
	draw()
	if dialog.GetBorderColor() != batman.FocusBorder || left.GetBorderColor() != batman.Border {
		t.Errorf("dialog %v, left %v; want the dialog to have the focus colour", dialog.GetBorderColor(), left.GetBorderColor())
	}
	n.CloseModal()
	draw()
	if left.GetBorderColor() != batman.FocusBorder {
		t.Errorf("focus didn't come back to the panel's border after the dialog closed")
	}
}

func TestNamespaceAndTopTag(t *testing.T) {

	n, _ := newTestNav(t)
	if n.Namespace() != "" || n.TopTag() != "" {
		t.Errorf("empty stack: Namespace() = %q, TopTag() = %q", n.Namespace(), n.TopTag())
	}

	n.Push(&Screen{Name: "ns", Namespace: "web", View: tview.NewBox()})
	n.Push(&Screen{Name: "Widgets", Tag: "kind", View: tview.NewBox()})
	if got := n.Namespace(); got != "web" {
		t.Errorf("Namespace() = %q, want the innermost one, web", got)
	}
	if got := n.TopTag(); got != "kind" {
		t.Errorf("TopTag() = %q, want kind", got)
	}
}
