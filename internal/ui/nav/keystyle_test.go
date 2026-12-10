package nav

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestStyleLine(t *testing.T) {

	for _, tc := range []struct{ line, hover, want string }{
		// Keys in the accent colour, keys and names underlined.
		{"  l / s     Logs / Shell", "", "  [accent::u]l[-::UR] / [accent::u]s[-::UR]     [-::u]Logs[-::UR] / [-::u]Shell[-::UR]"},
		// The hovered key and its name are reversed too.
		{"  l / s     Logs / Shell", "s", "  [accent::u]l[-::UR] / [accent::ur]s[-::UR]     [-::u]Logs[-::UR] / [-::ur]Shell[-::UR]"},
		// q and ↑/↓ can't be clicked: left plain.
		{"  r / q     Refresh / Quit", "", "  [accent::u]r[-::UR] / q     [-::u]Refresh[-::UR] / Quit"},
		{"  ↑/↓       Select & describe", "", "  ↑/↓       Select & describe"},
		// A coloured line keeps its colour.
		{"  [accent]?         All keys[-]", "", "  [accent::u]?[-::UR]         [accent::u]All keys[-::UR]"},
		// Notes and blank lines stay as written.
		{"[muted]Forwards keep running in the[-]", "", "[muted]Forwards keep running in the[-]"},
		{"", "", ""},
	} {
		if got := styleLine(tc.line, tc.hover); got != tc.want {
			t.Errorf("styleLine(%q, %q) =\n%q\nwant\n%q", tc.line, tc.hover, got, tc.want)
		}
	}

	// The text shown is the same, so clicks still line up.
	text := "  l / s     Logs / Shell\n  [accent]?         All keys[-]\n"
	box := tview.NewTextView().SetDynamicColors(true)
	box.SetText(styleKeys(text, &hoverKey{line: 0, key: "l"}))
	if got, want := box.GetText(true), tview.NewTextView().SetDynamicColors(true).SetText(text).GetText(true); got != want {
		t.Errorf("styled text reads %q, want %q", got, want)
	}
}

func TestHoveringAKeyHighlightsIt(t *testing.T) {

	n, _ := runningNav(t, 0)

	var rx, ry int
	n.Queue(func() {
		n.Push(&Screen{Name: "pods", View: tview.NewBox(), Keys: "  l / s     Logs / Shell\n  r / q     Refresh / Quit\n"})
	})
	n.Queue(func() { rx, ry, _, _ = n.keys.GetInnerRect() }) // after a draw

	move := func(x, y int) string {
		var text string
		n.Queue(func() {
			n.root.MouseHandler()(tview.MouseMove, tcell.NewEventMouse(x, y, tcell.ButtonNone, tcell.ModNone), func(tview.Primitive) {})
			text = n.keys.GetText(false)
		})
		return text
	}
	hovered := func(text string) []string {
		var out []string
		for _, part := range strings.Split(text, "[") {
			if name, ok := strings.CutPrefix(part, "-::ur]"); ok {
				out = append(out, name)
			}
		}
		return out
	}

	if got := hovered(move(rx+20, ry)); strings.Join(got, ",") != "Shell" { // "Shell"
		t.Errorf("hovering Shell highlights %v", got)
	}
	if got := hovered(move(rx+2, ry+1)); strings.Join(got, ",") != "Refresh" { // "r"
		t.Errorf("hovering r highlights %v", got)
	}
	for _, at := range [][2]int{{rx + 19, ry + 1}, {rx + 17, ry}, {0, 0}} { // "Quit", a gap, outside the box
		if got := hovered(move(at[0], at[1])); len(got) != 0 {
			t.Errorf("hovering %v highlights %v", at, got)
		}
	}

	// Not while a dialog is open; a new screen starts with nothing hovered.
	n.Queue(func() { n.ShowModal(tview.NewBox(), nil) })
	if got := hovered(move(rx+20, ry)); len(got) != 0 {
		t.Errorf("hovering under a dialog highlights %v", got)
	}
	n.Queue(n.CloseModal)
	move(rx+20, ry)
	n.Queue(func() { n.Push(&Screen{Name: "next", View: tview.NewBox(), Keys: "  l / s     Logs / Shell\n"}) })
	n.Queue(func() {
		if n.hover != nil || strings.Contains(n.keys.GetText(false), "::ur]") {
			t.Error("a new screen kept the hover")
		}
	})
}

func TestStyledKeysDrawUnderlined(t *testing.T) {

	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	screen.SetSize(40, 3)

	box := tview.NewTextView().SetDynamicColors(true)
	box.SetRect(0, 0, 40, 3)
	box.SetText(styleKeys("  Enter     Open node/namespace\n  l / s     Logs / Shell", &hoverKey{line: 1, key: "s"}))
	box.Draw(screen)
	screen.Show()

	// u: underlined, r: reversed too, .: plain.
	marks := func(y int) string {
		var b strings.Builder
		for x := range 30 {
			_, style, _ := screen.Get(x, y)
			_, _, attrs := style.Decompose()
			switch {
			case attrs&tcell.AttrReverse != 0:
				b.WriteByte('r')
			case style.GetUnderlineStyle() != tcell.UnderlineStyleNone:
				b.WriteByte('u')
			default:
				b.WriteByte('.')
			}
		}
		return b.String()
	}

	for y, want := range []string{
		"..uuuuu.....uuuuuuuuuuuuuuuuuuu", // Enter, Open node/namespace
		"..u...r.....uuuu...rrrrr.......", // l, s (hovered), Logs, Shell (hovered)
	} {
		if got := marks(y); got != want[:30] {
			t.Errorf("line %d: %s, want %s", y, got, want[:30])
		}
	}
}
