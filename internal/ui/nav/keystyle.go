package nav

import (
	"regexp"
	"sort"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Clickable keys and their names are underlined, the keys in the accent colour, so they read as links;
// the one under the mouse is shown in reverse, like a pressed button.

var (
	tagPattern  = regexp.MustCompile(`\[[^\[\]]*\]`) // a colour tag (the Keys texts have no escaped brackets)
	leadingRole = regexp.MustCompile(`^ *\[([a-z]+)\]`)
)

// hoverKey is the key under the mouse: its line in the Keys box and the key it stands for.
type hoverKey struct {
	line int
	key  string
}

// styleKeys underlines text's clickable keys and names, reversing those of hover (nil for none).
func styleKeys(text string, hover *hoverKey) string {

	lines := strings.Split(text, "\n")
	for i, line := range lines {
		h := ""
		if hover != nil && hover.line == i {
			h = hover.key
		}
		lines[i] = styleLine(line, h)
	}

	return strings.Join(lines, "\n")
}

// styleLine styles one Keys box line; hover is the key under the mouse on it, "" for none.
func styleLine(line, hover string) string {

	plain := []rune(tagPattern.ReplaceAllString(line, ""))

	var spans []span
	for _, s := range keySpans(string(plain)) {
		if keyEvent(s.key) != nil {
			spans = append(spans, s)
		}
	}
	if len(spans) == 0 {
		return line // nothing to click: as written
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].from < spans[j].from })

	// The line's own colour (e.g. the accent "? All keys" line) stays on everything but the keys.
	base := "-"
	if m := leadingRole.FindStringSubmatch(line); m != nil {
		base = m[1]
	}
	plainText := func(s string) string {
		if base == "-" || strings.TrimSpace(s) == "" {
			return tview.Escape(s)
		}
		return "[" + base + "]" + tview.Escape(s) + "[-]"
	}

	var b strings.Builder
	at := 0
	for _, s := range spans {
		b.WriteString(plainText(string(plain[at:s.from])))
		color, attrs := base, "u"
		if s.from < nameColumn {
			color = "accent"
		}
		if s.key == hover {
			attrs += "r"
		}
		b.WriteString("[" + color + "::" + attrs + "]" + tview.Escape(string(plain[s.from:s.to])) + "[-::UR]")
		at = s.to
	}
	b.WriteString(plainText(string(plain[at:])))

	return b.String()
}

// setKeys shows a screen's Keys text, styled, with nothing hovered.
func (n *Navigator) setKeys(text string) {
	n.keysText, n.hover = text, nil
	n.keys.SetText(styleKeys(text, nil))
}

// hoverAt highlights the clickable key at screen position (x, y), if any, and un-highlights the last one.
func (n *Navigator) hoverAt(x, y int) {

	var h *hoverKey
	if n.modal == nil && n.keys.InRect(x, y) {
		h = n.keyHoverAt(x, y)
	}
	if h == n.hover || h != nil && n.hover != nil && *h == *n.hover {
		return
	}

	n.hover = h
	row, col := n.keys.GetScrollOffset()
	n.keys.SetText(styleKeys(n.keysText, h))
	n.keys.ScrollTo(row, col)
}

// keyHoverAt returns the clickable key at (x, y) in the Keys box, or nil.
func (n *Navigator) keyHoverAt(x, y int) *hoverKey {

	rx, ry, _, _ := n.keys.GetInnerRect()
	row, _ := n.keys.GetScrollOffset()

	lines := strings.Split(n.keys.GetText(true), "\n")
	if i := y - ry + row; i >= 0 && i < len(lines) {
		for _, s := range keySpans(lines[i]) {
			if x-rx >= s.from && x-rx < s.to && keyEvent(s.key) != nil {
				return &hoverKey{line: i, key: s.key}
			}
		}
	}

	return nil
}

// MouseHandler follows the mouse for the Keys box's hover highlight, then handles the event as usual.
func (f *frame) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (bool, tview.Primitive) {

	inner := f.Flex.MouseHandler()

	return func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (bool, tview.Primitive) {
		if action == tview.MouseMove {
			x, y := event.Position()
			before := f.n.hover
			f.n.hoverAt(x, y)
			if f.n.hover != before {
				go f.n.app.QueueUpdateDraw(func() {}) // a move draws nothing by itself
			}
		}
		return inner(action, event, setFocus)
	}
}
