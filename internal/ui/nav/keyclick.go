package nav

import (
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Clicking a key, or its name, in the Keys box runs it as if typed. Keys box lines are laid out as
// "  " + a 10-column key column + names, e.g. "  l / s     Logs / Shell". Keys and names pair up in
// order (l = Logs, s = Shell); a single key with several names stands for all of them
// ("d   Stop / remove"). Keys that aren't one character or a named key (like "↑/↓") aren't clickable.

const (
	keyColumn  = 2  // where the key column starts
	nameColumn = 12 // where the names start
)

// span is a clickable stretch of a Keys box line: columns [from, to) standing for key.
type span struct {
	from, to int
	key      string
}

// keySpans splits one Keys box line (without colour tags) into its clickable stretches.
func keySpans(line string) []span {

	// Only key lines: indented by exactly two spaces, with something after the key column (notes aren't).
	runes := []rune(line)
	if len(runes) <= nameColumn || runes[0] != ' ' || runes[1] != ' ' || runes[keyColumn] == ' ' {
		return nil
	}

	// Keys: the key column's words, without the "/" separators ("l / s"). A lone "/" is the key itself.
	var keys []span
	column := words(runes[:nameColumn], keyColumn, " ")
	for _, w := range column {
		if w.key != "/" || len(column) == 1 {
			keys = append(keys, w)
		}
	}

	// Names: separated by " / ".
	names := words(runes, nameColumn, " / ")

	var out []span
	for i, k := range keys {
		out = append(out, k)
		switch {
		case len(keys) == len(names):
			out = append(out, span{names[i].from, names[i].to, k.key})
		case len(keys) == 1:
			for _, nm := range names {
				out = append(out, span{nm.from, nm.to, k.key})
			}
		}
	}

	return out
}

// words splits runes[from:] on sep, returning each non-blank piece (trimmed) with its columns.
func words(runes []rune, from int, sep string) []span {

	var out []span
	text := string(runes[from:])
	col := from

	for _, piece := range strings.Split(text, sep) {
		n := len([]rune(piece))
		trimmed := strings.TrimSpace(piece)
		if trimmed != "" {
			lead := len([]rune(piece)) - len([]rune(strings.TrimLeft(piece, " ")))
			start := col + lead
			out = append(out, span{start, start + len([]rune(trimmed)), trimmed})
		}
		col += n + len([]rune(sep))
	}

	return out
}

// keyEvent returns the key press a Keys box key stands for, or nil if it can't be clicked.
// q is left out: quitting (and stopping port-forwards) stays a deliberate key press.
func keyEvent(key string) *tcell.EventKey {

	named := map[string]tcell.Key{
		"Enter": tcell.KeyEnter, "Esc": tcell.KeyEsc, "Tab": tcell.KeyTab,
		"End": tcell.KeyEnd, "PgUp": tcell.KeyPgUp, "PgDn": tcell.KeyPgDn, "↑": tcell.KeyUp, "↓": tcell.KeyDown,
	}
	if k, ok := named[key]; ok {
		return tcell.NewEventKey(k, 0, tcell.ModNone)
	}

	if r := []rune(key); len(r) == 1 && r[0] != 'q' {
		return tcell.NewEventKey(tcell.KeyRune, r[0], tcell.ModNone)
	}

	return nil
}

// keyAt returns the key press for a click at screen position (x, y) in the Keys box, or nil.
func (n *Navigator) keyAt(x, y int) *tcell.EventKey {

	rx, ry, _, _ := n.keys.GetInnerRect()
	row, _ := n.keys.GetScrollOffset()

	lines := strings.Split(n.keys.GetText(true), "\n")
	if i := y - ry + row; i >= 0 && i < len(lines) {
		for _, s := range keySpans(lines[i]) {
			if x-rx >= s.from && x-rx < s.to {
				return keyEvent(s.key)
			}
		}
	}

	return nil
}

// keysMouse handles mouse events on the Keys box: a click on a key or its name runs it; the box never
// takes focus, so the key acts on the panel you were using.
func (n *Navigator) keysMouse(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {

	if !n.keys.InRect(event.Position()) {
		return action, event
	}

	switch action {
	case tview.MouseLeftClick:
		// Not while a dialog is open or you're typing: the key would land there instead.
		_, typing := n.app.GetFocus().(*tview.InputField)
		if n.modal == nil && !typing {
			if ev := n.keyAt(event.Position()); ev != nil {
				n.app.QueueEvent(ev)
			}
		}
		return tview.MouseConsumed, nil
	case tview.MouseLeftDown, tview.MouseLeftUp, tview.MouseLeftDoubleClick:
		return tview.MouseConsumed, nil
	}

	return action, event
}
