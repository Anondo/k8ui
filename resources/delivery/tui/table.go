package tui

import (
	"context"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// requestTimeout caps each API call made from the TUI.
const requestTimeout = 10 * time.Second

// ResourceTable is a kubectl-get style table; all methods must run on the UI goroutine.
type ResourceTable struct {
	view     *tview.Table
	title    string
	rows     []domain.Row
	quiet    bool // suppresses onChange while a refresh re-selects the same row
	onChange func(domain.Row)
	onEnter  func(domain.Row)
	keys     map[rune]func(domain.Row)
}

// NewResourceTable returns a bordered, row-selectable table showing a loading row.
func NewResourceTable(title string) *ResourceTable {

	t := &ResourceTable{
		view: newSelectableTable(),
	}

	t.view.SetBorder(true)
	t.SetTitle(title)

	// Report selection changes only while focused, so tables sharing a pane don't race.
	t.view.SetSelectionChangedFunc(func(row, column int) {
		if t.view.HasFocus() && !t.quiet {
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

	// Keys bound with OnKey act on the selected row.
	t.view.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() != tcell.KeyRune {
			return event
		}
		f, ok := t.keys[event.Rune()]
		if !ok {
			return event
		}
		if r, ok := t.Selected(); ok {
			f(r)
		}
		return nil
	})

	t.SetMessage("[yellow]loading...[-]")

	return t
}

// View returns the underlying tview table.
func (t *ResourceTable) View() *tview.Table {
	return t.view
}

// SetTitle changes the table's border title (and clears any stale marker).
func (t *ResourceTable) SetTitle(title string) {
	t.title = title
	t.view.SetTitle(title)
}

// OnChange sets the callback for selection changes while focused (and on focus).
func (t *ResourceTable) OnChange(f func(domain.Row)) {
	t.onChange = f
}

// OnKey binds a rune key to act on the selected row.
func (t *ResourceTable) OnKey(key rune, f func(domain.Row)) {
	if t.keys == nil {
		t.keys = map[rune]func(domain.Row){}
	}
	t.keys[key] = f
}

// OnEnter sets the callback for Enter on a row.
func (t *ResourceTable) OnEnter(f func(domain.Row)) {
	t.onEnter = f
}

// SetData replaces the contents, keeping the selected object and scroll position across refreshes.
func (t *ResourceTable) SetData(data *domain.Table) {

	prev, hadPrev := t.Selected()
	prevRow, _ := t.view.GetSelection()
	offsetRow, _ := t.view.GetOffset()

	t.view.Clear()
	t.view.SetTitle(t.title)
	t.rows = data.Rows

	for col, h := range data.Headers {
		t.view.SetCell(0, col, newCell(tview.Escape(h), tcell.StyleDefault.Bold(true)).SetSelectable(false))
	}

	for i, row := range data.Rows {
		for col, text := range colorRow(data.Headers, row.Cells) {
			t.view.SetCell(i+1, col, newCell(text, tcell.StyleDefault))
		}
	}

	if len(data.Rows) == 0 {
		t.view.SetCell(1, 0, newCell("[gray]no resources found[-]", tcell.StyleDefault).SetSelectable(false))
		t.view.ScrollToBeginning()
		return
	}

	if !hadPrev {
		// First load: select the first row so Enter works without moving first.
		t.view.ScrollToBeginning()
		t.view.Select(1, 0)
		return
	}

	t.view.SetOffset(offsetRow, 0)

	// Same object still listed: re-select it silently so the description isn't refetched.
	for i, row := range data.Rows {
		if row.Namespace == prev.Namespace && row.Name == prev.Name {
			t.quiet = true
			t.view.Select(i+1, 0)
			t.quiet = false
			return
		}
	}

	// It's gone: select the row now at its position, which reports the change.
	t.view.Select(min(prevRow, len(data.Rows)), 0)
}

// SetError shows a load failure; existing data stays visible with a stale marker in the title.
func (t *ResourceTable) SetError(msg string) {

	if len(t.rows) == 0 {
		t.SetMessage(msg)
		return
	}

	t.view.SetTitle(t.title + "[red](refresh failed)[-] ")
}

// SetMessage replaces the table contents with a single message row.
func (t *ResourceTable) SetMessage(msg string) {

	t.view.Clear()
	t.view.SetTitle(t.title)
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

// guard skips starting a load while the previous one is still running (UI goroutine only).
type guard struct {
	busy    bool
	waiters []func(error) // told the result of the running load
}

// start reports whether to begin a load; wait (optional) receives the result of whichever load is running.
func (g *guard) start(wait func(error)) bool {
	if wait != nil {
		g.waiters = append(g.waiters, wait)
	}
	if g.busy {
		return false
	}
	g.busy = true
	return true
}

// finish marks the load finished and passes err to any waiters.
func (g *guard) finish(err error) {
	g.busy = false
	for _, w := range g.waiters {
		w(err)
	}
	g.waiters = nil
}

// trackIf returns a refresh-status tracker for manual refreshes, or nil for automatic ones.
func trackIf(n *nav.Navigator, manual bool) func(error) {
	if !manual {
		return nil
	}
	return n.Track()
}

// loadErr hides errors caused by the screen closing, so they don't count as refresh failures.
func loadErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// errorText formats an error as escaped red text for tview.
func errorText(prefix string, err error) string {
	return "[red]" + tview.Escape(prefix+": "+err.Error()) + "[-]"
}

// selectedRowStyle highlights the selected row with explicit colours, matching tview's lists. tview's default
// inverts each cell, and cells using the terminal's default colour then get the terminal's default background,
// which lets iTerm background images show through the highlighted row.
var selectedRowStyle = tcell.StyleDefault.
	Background(tview.Styles.PrimaryTextColor).
	Foreground(tview.Styles.PrimitiveBackgroundColor)

// newSelectableTable returns a borderless, row-selectable table using selectedRowStyle, where double-clicking
// a row acts like pressing Enter on it.
func newSelectableTable() *tview.Table {

	table := tview.NewTable().
		SetBorders(false).
		SetSelectable(true, false).
		SetSelectedStyle(selectedRowStyle)

	table.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if action != tview.MouseLeftDoubleClick || !table.InRect(event.Position()) {
			return action, event
		}
		row, column := table.CellAt(event.Position())
		if row < 0 || row >= table.GetRowCount() || table.GetCell(row, column).NotSelectable {
			return tview.MouseConsumed, nil // headers, messages and empty space: nothing to open
		}
		// tview reports a double-click for any two quick clicks, so select the row under the pointer first.
		table.Select(row, column)
		table.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(tview.Primitive) {})
		return tview.MouseConsumed, nil
	})

	return table
}

// newCell returns a left-aligned, expanding table cell.
func newCell(text string, style tcell.Style) *tview.TableCell {
	return tview.NewTableCell(text).
		SetStyle(style).
		SetExpansion(1).
		SetAlign(tview.AlignLeft)
}
