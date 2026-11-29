package tui

import (
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// requestTimeout caps each API call made from the TUI.
const requestTimeout = 10 * time.Second

// ResourceTable is a kubectl-get style table; all methods must run on the UI goroutine.
type ResourceTable struct {
	view     *tview.Table
	rows     []domain.Row
	onChange func(domain.Row)
	onEnter  func(domain.Row)
}

// NewResourceTable returns a bordered, row-selectable table showing a loading row.
func NewResourceTable(title string) *ResourceTable {

	t := &ResourceTable{
		view: tview.NewTable().
			SetBorders(false).
			SetSelectable(true, false),
	}

	t.view.
		SetBorder(true).
		SetTitle(title)

	// Report selection changes only while focused, so tables sharing a pane don't race.
	t.view.SetSelectionChangedFunc(func(row, column int) {
		if t.view.HasFocus() {
			t.notifyChange()
		}
	})

	// Gaining focus reports the current selection, so the pane follows the focused table.
	t.view.SetFocusFunc(t.notifyChange)

	t.view.SetSelectedFunc(func(row, column int) {
		if r, ok := t.Selected(); ok && t.onEnter != nil {
			t.onEnter(r)
		}
	})

	t.SetMessage("[yellow]loading...[-]")

	return t
}

// View returns the underlying tview table.
func (t *ResourceTable) View() *tview.Table {
	return t.view
}

// SetTitle changes the table's border title.
func (t *ResourceTable) SetTitle(title string) {
	t.view.SetTitle(title)
}

// OnChange sets the callback for selection changes while focused (and on focus).
func (t *ResourceTable) OnChange(f func(domain.Row)) {
	t.onChange = f
}

// OnEnter sets the callback for Enter on a row.
func (t *ResourceTable) OnEnter(f func(domain.Row)) {
	t.onEnter = f
}

// SetData replaces the table contents and selects the first row.
func (t *ResourceTable) SetData(data *domain.Table) {

	t.view.Clear()
	t.rows = data.Rows

	for col, h := range data.Headers {
		t.view.SetCell(0, col, newCell(tview.Escape(h), tcell.StyleDefault.Bold(true)).SetSelectable(false))
	}

	for i, row := range data.Rows {
		for col, text := range row.Cells {
			t.view.SetCell(i+1, col, newCell(tview.Escape(text), tcell.StyleDefault))
		}
	}

	if len(data.Rows) == 0 {
		t.view.SetCell(1, 0, newCell("[gray]no resources found[-]", tcell.StyleDefault).SetSelectable(false))
	}

	t.view.ScrollToBeginning()

	// Select the first data row so Enter works without moving first.
	if len(data.Rows) > 0 {
		t.view.Select(1, 0)
	}
}

// SetMessage replaces the table contents with a single message row.
func (t *ResourceTable) SetMessage(msg string) {

	t.view.Clear()
	t.rows = nil
	t.view.SetCell(0, 0, newCell(msg, tcell.StyleDefault).SetSelectable(false))
}

// Selected returns the currently selected row, if any.
func (t *ResourceTable) Selected() (domain.Row, bool) {

	row, _ := t.view.GetSelection()
	if row < 1 || row > len(t.rows) {
		return domain.Row{}, false
	}

	return t.rows[row-1], true
}

// notifyChange calls onChange with the current selection, if any.
func (t *ResourceTable) notifyChange() {
	if r, ok := t.Selected(); ok && t.onChange != nil {
		t.onChange(r)
	}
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
