package nav

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// clickable describes a line's spans as "key@from-to" for comparison.
func clickable(line string) string {
	var out []string
	for _, s := range keySpans(line) {
		out = append(out, fmt.Sprintf("%s@%d-%d", s.key, s.from, s.to))
	}
	return strings.Join(out, " ")
}

func TestKeySpans(t *testing.T) {

	for _, tc := range []struct {
		line string
		want string
	}{
		// Keys pair with names in order; the key letters are clickable too.
		{"  l / s     Logs / Shell", "l@2-3 l@12-16 s@6-7 s@19-24"},
		// Named keys; a key column that runs into the names.
		{"  ↑/↓ Enter Select / open", "↑/↓@2-5 ↑/↓@12-18 Enter@6-11 Enter@21-25"},
		// One key, several names: all of them.
		{"  d         Stop / remove", "d@2-3 d@12-16 d@19-25"},
		// One name.
		{"  y         YAML", "y@2-3 y@12-16"},
		{"  ?         All keys", "?@2-3 ?@12-20"},
		// "/" alone is the key, not a separator.
		{"  /         Filter", "/@2-3 /@12-18"},
		{"  o / O     Sort / Reverse", "o@2-3 o@12-16 O@6-7 O@19-26"},
		// Three keys filling the key column.
		{"  F / K / H Forwards / Context / Cmds", "F@2-3 F@12-20 K@6-7 K@23-30 H@10-11 H@33-37"},
		{"  Tab / T   Next panel / Theme", "Tab@2-5 Tab@12-22 T@8-9 T@25-30"},
		// More keys than names: only the keys.
		{"  ↑/↓ PgUp  Scroll", "↑/↓@2-5 PgUp@6-10"},
		// Not key lines: notes, blank lines, help text.
		{"Forwards keep running in the", ""},
		{"", ""},
		{"  y", ""},
	} {
		if got := clickable(tc.line); got != tc.want {
			t.Errorf("keySpans(%q)\n got: %s\nwant: %s", tc.line, got, tc.want)
		}
	}
}

func TestKeyEvent(t *testing.T) {

	for key, want := range map[string]string{
		"l": "Rune[l]", "O": "Rune[O]", "/": "Rune[/]", "?": "Rune[?]",
		"Enter": "Enter", "Esc": "Esc", "Tab": "Tab", "End": "End", "PgUp": "PgUp", "↑": "Up",
	} {
		ev := keyEvent(key)
		if ev == nil || ev.Name() != want {
			t.Errorf("keyEvent(%q) = %v, want %s", key, ev, want)
		}
	}

	// Not clickable: arrows standing for movement, unknown words, and quitting.
	for _, key := range []string{"↑/↓", "click", "q", ""} {
		if ev := keyEvent(key); ev != nil {
			t.Errorf("keyEvent(%q) = %v, want nil", key, ev.Name())
		}
	}
}

func TestClickingKeysBoxRunsKeys(t *testing.T) {

	n, app := runningNav(t, 0)

	// A focused panel recording the keys it gets.
	got := make(chan string, 10)
	panel := tview.NewBox()
	panel.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		got <- ev.Name()
		return nil
	})

	var rx, ry int
	n.Queue(func() {
		n.Push(&Screen{
			Name:  "pods",
			View:  panel,
			Focus: []tview.Primitive{panel},
			Keys:  "  l / s     Logs / Shell\n  r / q     Refresh / Quit\n",
		})
	})
	n.Queue(func() { rx, ry, _, _ = n.keys.GetInnerRect() }) // after a draw

	mouse := func(action tview.MouseAction, x, y int) (tview.MouseAction, *tcell.EventMouse) {
		var a tview.MouseAction
		var ev *tcell.EventMouse
		n.Queue(func() { a, ev = n.keysMouse(action, tcell.NewEventMouse(x, y, tcell.ButtonPrimary, tcell.ModNone)) })
		return a, ev
	}
	expect := func(want string) {
		t.Helper()
		select {
		case k := <-got:
			if k != want {
				t.Errorf("panel got %s, want %s", k, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("panel got nothing, want %s", want)
		}
	}
	nothing := func(why string) {
		t.Helper()
		select {
		case k := <-got:
			t.Errorf("panel got %s: %s", k, why)
		case <-time.After(100 * time.Millisecond):
		}
	}

	// Pressing the mouse on the box is swallowed, so it never takes focus from the panel.
	if a, ev := mouse(tview.MouseLeftDown, rx+20, ry); a != tview.MouseConsumed || ev != nil {
		t.Error("mouse down on the Keys box should be consumed")
	}

	// Clicking a name, or the key itself, runs the key on the focused panel.
	mouse(tview.MouseLeftClick, rx+20, ry) // "Shell"
	expect("Rune[s]")
	mouse(tview.MouseLeftClick, rx+2, ry) // "l"
	expect("Rune[l]")

	var focused tview.Primitive
	n.Queue(func() { focused = app.GetFocus() })
	if focused != panel {
		t.Errorf("focus moved to %T, want it kept on the panel", focused)
	}

	// Gaps, "Quit" and blank space do nothing.
	mouse(tview.MouseLeftClick, rx+17, ry)   // between "Logs" and "Shell"
	mouse(tview.MouseLeftClick, rx+19, ry+1) // "Quit"
	mouse(tview.MouseLeftClick, rx+2, ry+5)  // below the keys
	nothing("clicked nothing clickable")

	// Clicks outside the box pass through.
	if a, ev := mouse(tview.MouseLeftClick, 0, 0); a != tview.MouseLeftClick || ev == nil {
		t.Error("a click outside the Keys box should pass through")
	}

	// Not while a dialog is open: the key would land in it.
	n.Queue(func() { n.ShowModal(tview.NewBox(), nil) })
	mouse(tview.MouseLeftClick, rx+20, ry)
	nothing("clicked while a dialog was open")
	n.Queue(n.CloseModal)

	// Not while typing in a text field: the letter would be typed.
	input := tview.NewInputField()
	n.Queue(func() { app.SetFocus(input) })
	mouse(tview.MouseLeftClick, rx+20, ry)
	nothing("clicked while typing")
}
