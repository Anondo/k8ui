// Package theme holds k8ui's named colour themes and applies one to tview, tcell's colour names and the border lines.
package theme

import (
	"sort"
	"strings"
	"sync"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Lines is a border style; focus shows in the border colour, and in the plain and heavy styles in the lines too.
type Lines int

// Border styles: plain lines (focused panels double), rounded corners, or plain lines with heavy focused panels.
const (
	Plain Lines = iota
	Rounded
	Heavy
)

// Theme is a named palette by role, so the code says what a colour means (warn) rather than what it is (yellow).
type Theme struct {
	Name        string
	Background  tcell.Color
	Text        tcell.Color
	Muted       tcell.Color // hints, timestamps, finished things
	Border      tcell.Color
	Field       tcell.Color // input fields, checkboxes and buttons: text must read on it
	FocusBorder tcell.Color // the panel with the keyboard
	Title       tcell.Color
	SelectionBg tcell.Color
	SelectionFg tcell.Color
	Good        tcell.Color // running, ready, done
	Warn        tcell.Color // pending, in progress, needs a look
	Bad         tcell.Color // failed, crashing, dangerous
	Info        tcell.Color // e.g. YAML keys
	Accent      tcell.Color // help headings, the filter, the sort arrow
	Lines       Lines

	TerminalCells bool // table cells keep the terminal's own colours, as k8ui always did (so background images show through)
}

// Roles are the tag names text uses for the theme's colours, e.g. "[warn]pending[-]".
var Roles = []string{"good", "warn", "bad", "muted", "info", "accent"}

// tviewDefaults and bordersDefault are tview's own styles, the base of the default theme and of the plain lines.
var (
	tviewDefaults  = tview.Styles
	bordersDefault = tview.Borders
)

var (
	mu      sync.RWMutex
	current = Default
)

// The default theme's role names resolve from the start, before any theme is chosen.
func init() {
	Apply(Default)
}

// Current returns the theme in use.
func Current() Theme {
	mu.RLock()
	defer mu.RUnlock()
	return current
}

// Apply makes t the theme for everything built after it: tview's styles, the role colour names and the border lines.
func Apply(t Theme) {

	mu.Lock()
	defer mu.Unlock()
	current = t

	tview.Styles = t.styles()

	b := bordersDefault
	f := t.Frame(false)
	b.Horizontal, b.Vertical, b.TopLeft, b.TopRight, b.BottomLeft, b.BottomRight = f.H, f.V, f.TL, f.TR, f.BL, f.BR
	f = t.Frame(true)
	b.HorizontalFocus, b.VerticalFocus = f.H, f.V
	b.TopLeftFocus, b.TopRightFocus, b.BottomLeftFocus, b.BottomRightFocus = f.TL, f.TR, f.BL, f.BR
	tview.Borders = b

	for role, c := range map[string]tcell.Color{
		"good": t.Good, "warn": t.Warn, "bad": t.Bad, "muted": t.Muted, "info": t.Info, "accent": t.Accent,
	} {
		tcell.ColorNames[role] = c
	}
}

// Frame is the line characters of a panel border.
type Frame struct {
	H, V, TL, TR, BL, BR rune
}

// Frame returns the theme's border lines for a panel without or with focus.
func (t Theme) Frame(focused bool) Frame {

	plain := Frame{'─', '│', '┌', '┐', '└', '┘'}

	switch {
	case t.Lines == Rounded:
		return Frame{'─', '│', '╭', '╮', '╰', '╯'}
	case !focused:
		return plain
	case t.Lines == Heavy:
		return Frame{'━', '┃', '┏', '┓', '┗', '┛'}
	default:
		return Frame{'═', '║', '╔', '╗', '╚', '╝'}
	}
}

// Selection is the style of a selected row: explicit colours, since reverse video would let a terminal's background image through.
func (t Theme) Selection() tcell.Style {
	return tcell.StyleDefault.Background(t.SelectionBg).Foreground(t.SelectionFg)
}

// Fill gives a cell style the theme's text and background wherever it leaves them default, unless the theme keeps the terminal's.
func (t Theme) Fill(style tcell.Style) tcell.Style {
	if t.TerminalCells {
		return style
	}
	fg, bg, _ := style.Decompose()
	if fg == tcell.ColorDefault {
		style = style.Foreground(t.Text)
	}
	if bg == tcell.ColorDefault {
		style = style.Background(t.Background)
	}
	return style
}

// styles maps the theme onto tview's styles; the default theme keeps tview's own.
func (t Theme) styles() tview.Theme {

	if t.Name == Default.Name {
		return tviewDefaults
	}

	s := tviewDefaults
	s.PrimitiveBackgroundColor = t.Background
	s.PrimaryTextColor = t.Text
	s.BorderColor = t.Border
	s.TitleColor = t.Title
	s.GraphicsColor = t.Border
	s.ContrastBackgroundColor = t.Field
	s.MoreContrastBackgroundColor = t.SelectionBg
	s.SecondaryTextColor = t.Accent
	s.TertiaryTextColor = t.Muted
	s.InverseTextColor = t.SelectionFg
	s.ContrastSecondaryTextColor = t.Muted // disabled buttons and placeholders

	return s
}

// Get returns the theme named name, ignoring case.
func Get(name string) (Theme, bool) {
	for _, t := range All() {
		if strings.EqualFold(t.Name, name) {
			return t, true
		}
	}
	return Theme{}, false
}

// Names lists the theme names, default first, then alphabetically.
func Names() []string {
	var out []string
	for _, t := range All() {
		out = append(out, t.Name)
	}
	return out
}

// All returns every theme, default first, then alphabetically.
func All() []Theme {
	out := append([]Theme{}, others...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return append([]Theme{Default}, out...)
}
