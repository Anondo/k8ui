package tui

import (
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// requestTimeout caps each API call made from the TUI.
const requestTimeout = 10 * time.Second

// newTable returns a bordered, row-selectable table showing a loading row.
func newTable(title string, headers []string) *tview.Table {

	t := tview.NewTable().
		SetBorders(false).
		SetSelectable(true, false)

	t.
		SetBorder(true).
		SetTitle(title)

	setMessage(t, headers, "[yellow]loading...[-]")

	return t
}

// setHeader clears the table and writes the bold, non-selectable header row.
func setHeader(t *tview.Table, headers []string) {

	t.Clear()

	for col, h := range headers {
		t.SetCell(0, col, newCell(h, tcell.StyleDefault.Bold(true)).SetSelectable(false))
	}
}

// setRows replaces the table body; each row's first value is kept as the cell reference.
func setRows(t *tview.Table, headers []string, rows [][]string) {

	setHeader(t, headers)

	for i, row := range rows {
		for col, text := range row {
			cell := newCell(tview.Escape(text), tcell.StyleDefault)
			if col == 0 {
				cell.SetReference(text)
			}
			t.SetCell(i+1, col, cell)
		}
	}

	// Select the first data row so Enter works without moving first.
	if len(rows) > 0 {
		t.Select(1, 0)
	}

	t.ScrollToBeginning()
}

// selectedName returns the raw name stored on a row, or "" for header/message rows.
func selectedName(t *tview.Table, row int) string {

	cell := t.GetCell(row, 0)
	if cell == nil {
		return ""
	}

	name, _ := cell.GetReference().(string)
	return name
}

// setMessage replaces the table body with a single non-selectable message row.
func setMessage(t *tview.Table, headers []string, msg string) {

	setHeader(t, headers)
	t.SetCell(1, 0, newCell(msg, tcell.StyleDefault).SetSelectable(false))
}

// errorText formats an error as escaped red text for tview.
func errorText(prefix string, err error) string {
	return "[red]" + tview.Escape(prefix+": "+err.Error()) + "[-]"
}

// newCell returns a left-aligned, expanding table cell.
func newCell(text string, style tcell.Style) *tview.TableCell {
	return tview.NewTableCell(text).
		SetStyle(style).
		SetExpansion(1).
		SetAlign(tview.AlignLeft)
}
