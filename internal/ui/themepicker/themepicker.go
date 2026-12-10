// Package themepicker is the T dialog: a list of themes beside a preview drawn in the highlighted theme's own colours.
package themepicker

import (
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/Anondo/k8ui/internal/ui/theme"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Dialog size: the preview's width, and the rows besides one per theme; the list is as wide as its longest line.
const (
	previewWidth = 46
	extraRows    = 3
)

// currentMark follows the current theme's name in the list.
const currentMark = " (current)"

// Show opens the theme picker with the current theme highlighted; Enter on another theme calls pick with it, which must close or replace the UI.
func Show(n *nav.Navigator, pick func(theme.Theme)) {

	themes := theme.All()
	current := theme.Current().Name

	preview := &preview{Box: tview.NewBox(), theme: theme.Current()}

	list := tview.NewTable().SetSelectable(true, false)
	list.SetSelectedStyle(theme.Current().Selection())
	selected, listWidth := 0, 0
	for _, t := range themes {
		listWidth = max(listWidth, len(t.Name)+len(currentMark)+2)
	}
	for i, t := range themes {
		name := " " + t.Name
		if t.Name == current {
			name += "[muted]" + currentMark + "[-]"
			selected = i
		}
		list.SetCell(i, 0, tview.NewTableCell(name).SetExpansion(1))
	}

	list.SetSelectionChangedFunc(func(row, _ int) {
		if row >= 0 && row < len(themes) {
			preview.theme = themes[row]
		}
	})
	// A new theme rebuilds the UI, so the picker stays up until then: closing it would refocus, and reload, the panel below.
	list.SetSelectedFunc(func(row, _ int) {
		if row >= 0 && row < len(themes) && themes[row].Name != current {
			pick(themes[row])
			return
		}
		n.CloseModal()
	})
	list.Select(selected, 0)

	body := tview.NewFlex().
		AddItem(list, listWidth, 0, true).
		AddItem(preview, 0, 1, false)

	box := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(body, 0, 1, true).
		AddItem(tview.NewTextView().SetDynamicColors(true).SetTextAlign(tview.AlignRight).
			SetText("[muted]↑/↓ preview · Enter apply · Esc cancel[-]"), 1, 0, false)
	box.SetBorder(true).SetTitle(" Theme ")

	n.ShowModal(nav.Centered(box, listWidth+previewWidth+2, max(len(themes), previewRows)+extraRows), list)
}

// previewRows is how tall the preview's sample is, borders included.
const previewRows = 11

// sample is the preview's pod list: name, ready, status, restarts, and the role colouring ready and status.
var sample = []struct {
	name, ready, status, restarts string
	role                          func(theme.Theme) tcell.Color
}{
	{"api-7c9f8d", "1/1", "Running", "0", func(t theme.Theme) tcell.Color { return t.Good }},
	{"worker-5d8b", "0/1", "Pending", "0", func(t theme.Theme) tcell.Color { return t.Warn }},
	{"redis-0", "0/1", "CrashLoop", "7", func(t theme.Theme) tcell.Color { return t.Bad }},
	{"migrate-28", "0/1", "Completed", "0", func(t theme.Theme) tcell.Color { return t.Muted }},
}

// preview draws a sample panel in its theme's colours, whatever theme is applied.
type preview struct {
	*tview.Box
	theme theme.Theme
}

// Draw paints the sample: a focused panel with a header, a selected row, statuses, a hint, a key and the help accent.
func (p *preview) Draw(screen tcell.Screen) {

	x, y, w, h := p.GetInnerRect()
	t := p.theme
	base := tcell.StyleDefault.Foreground(t.Text).Background(t.Background)

	// The panel's background, then its focused border and title.
	for row := y; row < y+h; row++ {
		for col := x; col < x+w; col++ {
			screen.SetContent(col, row, ' ', nil, base)
		}
	}

	h = min(h, previewRows)
	if w < 10 || h < 4 {
		return
	}

	f := t.Frame(true)
	border := base.Foreground(t.FocusBorder)
	for col := x + 1; col < x+w-1; col++ {
		screen.SetContent(col, y, f.H, nil, border)
		screen.SetContent(col, y+h-1, f.H, nil, border)
	}
	for row := y + 1; row < y+h-1; row++ {
		screen.SetContent(x, row, f.V, nil, border)
		screen.SetContent(x+w-1, row, f.V, nil, border)
	}
	screen.SetContent(x, y, f.TL, nil, border)
	screen.SetContent(x+w-1, y, f.TR, nil, border)
	screen.SetContent(x, y+h-1, f.BL, nil, border)
	screen.SetContent(x+w-1, y+h-1, f.BR, nil, border)
	text(screen, x+2, y, w-4, " Pods (shop) ", base.Foreground(t.Title))

	// Columns: name, ready, status, restarts.
	// Rows inside the frame only: a short dialog drops the sample's last lines rather than draw over its border.
	inner := w - 2
	put := func(row, col int, s string, style tcell.Style) {
		if row < h-1 && col < inner {
			text(screen, x+1+col, y+row, inner-col, s, style)
		}
	}
	cols := []int{0, 13, 20, 31}
	cell := func(row int, col int, s string, style tcell.Style) { put(row, cols[col], s, style) }

	for i, head := range []string{"NAME", "READY", "STATUS", "RESTARTS"} {
		cell(1, i, head, base.Bold(true))
	}

	for i, s := range sample {
		row := 2 + i
		style, status := base, base.Foreground(s.role(t))
		if i == 0 && row < h-1 {
			style = t.Selection()
			status = style
			for col := x + 1; col < x+w-1; col++ {
				screen.SetContent(col, y+row, ' ', nil, style)
			}
		}
		cell(row, 0, s.name, style)
		cell(row, 1, s.ready, status)
		cell(row, 2, s.status, status)
		cell(row, 3, s.restarts, style)
	}

	put(7, 0, "host:", base.Foreground(t.Info))
	put(7, 6, "10.0.0.4", base)
	put(8, 0, "? all keys", base.Foreground(t.Accent))
	put(8, 11, "/filter ▲", base.Foreground(t.Accent))
	put(9, 0, "hint: Esc to go back", base.Foreground(t.Muted))
}

// text prints s at x, y in style, cut to width cells.
func text(screen tcell.Screen, x, y, width int, s string, style tcell.Style) {
	for i, r := range []rune(s) {
		if i >= width {
			return
		}
		screen.SetContent(x+i, y, r, nil, style)
	}
}
