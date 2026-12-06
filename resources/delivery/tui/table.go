package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/duration"
)

// requestTimeout caps each API call made from the TUI.
const requestTimeout = 10 * time.Second

// ResourceTable is a kubectl-get style table with a / filter and column sorting; all methods must run on the UI goroutine.
type ResourceTable struct {
	view     *tview.Table
	title    string
	headers  []string
	all      []domain.Row // everything loaded, in server order
	rows     []domain.Row // the rows shown: all, narrowed by the filter and sorted
	sort     tableSort
	quiet    bool // suppresses onChange while a refresh re-selects the same row
	onChange func(domain.Row)
	onEnter  func(domain.Row)
	keys     map[rune]func(domain.Row)

	filter string                // case-insensitive substring a row must contain in one of its cells
	input  *tview.InputField     // filter box under the table, shown while editing
	layout *tview.Flex           // the table, plus the filter box while editing
	focus  func(tview.Primitive) // moves focus between table and filter box; nil disables /
}

// NewResourceTable returns a bordered, row-selectable table showing a loading row. focus (usually
// Navigator.SetFocus) enables the / filter; nil leaves the table unfilterable.
func NewResourceTable(title string, focus func(tview.Primitive)) *ResourceTable {

	t := &ResourceTable{
		view:  newSelectableTable(),
		focus: focus,
		sort:  serverOrder,
	}

	// Clicking a column header sorts by it; clicking it again reverses. Other clicks keep their usual
	// handling (including double-click to open a row).
	rowClicks := t.view.GetMouseCapture()
	t.view.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if (action == tview.MouseLeftClick || action == tview.MouseLeftDoubleClick) && t.view.InRect(event.Position()) {
			if row, col := t.view.CellAt(event.Position()); row == 0 && col >= 0 && col < len(t.headers) {
				t.sortBy(col)
				return tview.MouseConsumed, nil
			}
		}
		return rowClicks(action, event)
	})

	t.layout = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(t.view, 0, 1, true)

	t.input = tview.NewInputField().
		SetLabel("Filter: ").
		SetLabelColor(tcell.ColorYellow).
		SetFieldBackgroundColor(tview.Styles.PrimitiveBackgroundColor).
		SetPlaceholder("type to narrow the list · Enter keep · Esc clear").
		SetPlaceholderTextColor(tcell.ColorGray).
		SetChangedFunc(t.setFilter)

	// Enter (or Tab) keeps the filter and returns to the table; Esc clears it first.
	t.input.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEscape {
			t.input.SetText("")
		}
		t.focus(t.view)
	})

	// Leaving the box by any route (keys or a click elsewhere) hides it; the filter stays, shown in the title.
	t.input.SetBlurFunc(func() { t.layout.RemoveItem(t.input) })

	// Pin the header row so it stays visible (and clickable for sorting) however far the list scrolls.
	t.view.SetFixed(1, 0)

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
		switch event.Rune() {
		case '/':
			if t.focus != nil {
				t.openFilter()
				return nil
			}
		case 'o':
			t.cycleSort()
			return nil
		case 'O':
			t.reverseSort()
			return nil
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

// View returns the underlying tview table: the primitive to focus.
func (t *ResourceTable) View() *tview.Table {
	return t.view
}

// Layout returns what to place on screen: the table, with the filter box under it while editing.
func (t *ResourceTable) Layout() tview.Primitive {
	return t.layout
}

// SetTitle changes the table's border title (and clears any stale marker).
func (t *ResourceTable) SetTitle(title string) {
	t.title = title
	t.view.SetTitle(t.titleText())
}

// titleText is the title plus, while filtering, the match count and the filter.
func (t *ResourceTable) titleText() string {
	if t.filter == "" {
		return t.title
	}
	return fmt.Sprintf("%s (%d of %d) [yellow]/%s[-] ",
		strings.TrimRight(t.title, " "), len(t.rows), len(t.all), tview.Escape(t.filter))
}

// openFilter shows the filter box under the table and focuses it.
func (t *ResourceTable) openFilter() {
	if t.layout.GetItemCount() == 1 {
		t.layout.AddItem(t.input, 1, 0, false)
	}
	t.focus(t.input)
}

// ClearFilter removes an active filter, reporting whether there was one.
func (t *ResourceTable) ClearFilter() bool {
	if t.filter == "" {
		return false
	}
	t.input.SetText("") // calls setFilter("")
	return true
}

// clearFocusedFilter clears the filter of whichever table has focus, for a screen's OnEsc: Esc on a
// filtered table clears the filter first, and only a second Esc goes back.
func clearFocusedFilter(tables ...*ResourceTable) bool {
	for _, t := range tables {
		if t.view.HasFocus() {
			return t.ClearFilter()
		}
	}
	return false
}

// setFilter narrows the rows to those matching text, keeping the selected object if it still matches.
func (t *ResourceTable) setFilter(text string) {
	if text == t.filter {
		return
	}
	t.filter = text
	if t.headers == nil {
		t.view.SetTitle(t.titleText()) // nothing loaded yet: just show the filter
		return
	}
	t.render(1)
}

// matches reports whether any cell contains the filter, ignoring case.
func (t *ResourceTable) matches(r domain.Row) bool {
	if t.filter == "" {
		return true
	}
	want := strings.ToLower(t.filter)
	for _, c := range r.Cells {
		if strings.Contains(strings.ToLower(c), want) {
			return true
		}
	}
	return false
}

// cycleSort sorts by the next column, then back to the server's order after the last one.
func (t *ResourceTable) cycleSort() {
	next := t.sort.col + 1
	if next >= len(t.headers) {
		t.setSort(serverOrder)
		return
	}
	t.setSort(tableSort{col: next, desc: defaultDescending[t.headers[next]]})
}

// reverseSort flips the direction of the current sort (no-op in server order).
func (t *ResourceTable) reverseSort() {
	if t.sort.col < 0 {
		return
	}
	t.setSort(tableSort{col: t.sort.col, desc: !t.sort.desc})
}

// sortBy sorts by col, or reverses if already sorted by it.
func (t *ResourceTable) sortBy(col int) {
	if col == t.sort.col {
		t.reverseSort()
		return
	}
	t.setSort(tableSort{col: col, desc: defaultDescending[t.headers[col]]})
}

// setSort re-sorts the rows and goes to the top: you sort to see what comes first, so following the
// selected object (possibly to the bottom) would hide exactly that. Refreshes keep the selection instead.
func (t *ResourceTable) setSort(s tableSort) {
	t.sort = s
	if t.headers == nil {
		return
	}
	t.render(1)
	if len(t.rows) > 0 {
		t.view.ScrollToBeginning()
		t.view.Select(1, 0)
	}
}

// Sort returns the current sort order, to restore later with SetSort.
func (t *ResourceTable) Sort() tableSort {
	return t.sort
}

// SetSort restores a sort order from Sort (going to the top); it applies from the next SetData if nothing is loaded.
func (t *ResourceTable) SetSort(s tableSort) {
	t.setSort(s)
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

// SetData replaces the contents, keeping the filter, the selected object and the scroll position across refreshes.
func (t *ResourceTable) SetData(data *domain.Table) {

	prevRow, _ := t.view.GetSelection()

	t.headers = data.Headers
	t.all = data.Rows

	t.render(prevRow)
}

// render redraws the rows that match the filter, in sort order. The selected object stays selected if
// still shown; otherwise the row at position fallback is selected (and reported).
func (t *ResourceTable) render(fallback int) {

	prev, hadPrev := t.Selected()
	offsetRow, _ := t.view.GetOffset()

	t.rows = nil
	for _, r := range t.all {
		if t.matches(r) {
			t.rows = append(t.rows, r)
		}
	}
	sortRows(t.rows, t.all, t.sort, t.sort.col >= 0 && t.sort.col == t.ageColumn())

	t.view.Clear()
	t.view.SetTitle(t.titleText())

	for col, h := range t.headers {
		text := tview.Escape(h)
		if col == t.sort.col {
			arrow := "▲"
			if t.sort.desc {
				arrow = "▼"
			}
			text += " [yellow]" + arrow + "[-]"
		}
		t.view.SetCell(0, col, newCell(text, tcell.StyleDefault.Bold(true)).SetSelectable(false))
	}

	now := time.Now()
	for i, row := range t.rows {
		for col, text := range t.cellTexts(row, now) {
			t.view.SetCell(i+1, col, newCell(text, tcell.StyleDefault))
		}
	}

	if len(t.rows) == 0 {
		msg := "[gray]no resources found[-]"
		if len(t.all) > 0 {
			msg = "[gray]nothing matches /" + tview.Escape(t.filter) + " · Esc clears the filter[-]"
		}
		t.view.SetCell(1, 0, newCell(msg, tcell.StyleDefault).SetSelectable(false))
		setRowsSelectable(t.view, false)
		t.view.ScrollToBeginning()
		return
	}
	setRowsSelectable(t.view, true)

	if !hadPrev {
		// First load (or the filter had hidden everything): select the first row so Enter works without moving first.
		t.view.ScrollToBeginning()
		t.view.Select(1, 0)
		return
	}

	t.view.SetOffset(offsetRow, 0)

	// Same object still listed: re-select it silently so the description isn't refetched.
	for i, row := range t.rows {
		if row.Namespace == prev.Namespace && row.Name == prev.Name {
			t.quiet = true
			t.view.Select(i+1, 0)
			t.quiet = false
			return
		}
	}

	// It's gone: select the row now at the fallback position, which reports the change.
	t.view.Select(max(1, min(fallback, len(t.rows))), 0)
}

// SetError shows a load failure as "prefix: err"; existing data stays visible, its title marked stale with the reason.
func (t *ResourceTable) SetError(prefix string, err error) {

	if len(t.all) == 0 {
		t.SetMessage(errorText(prefix, err))
		return
	}

	t.view.SetTitle(t.titleText() + refreshFailed(err) + " ")
}

// refreshFailed is the red title marker for content kept after a failed reload, with the reason shortened in the middle so its cause at the end stays readable.
func refreshFailed(err error) string {
	return "[red]" + tview.Escape("(refresh failed: "+shortenMiddle(err.Error(), staleReasonWidth)+")") + "[-]"
}

// shortenMiddle cuts s to at most max runes by replacing its middle with "…", keeping the start and the longer end.
func shortenMiddle(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	head := max / 3
	return string(r[:head]) + "…" + string(r[len(r)-(max-head-1):])
}

// staleMarker is refreshFailed, except when the object no longer exists: then it says it was deleted.
func staleMarker(err error) string {
	if apierrors.IsNotFound(err) {
		return "[red](deleted: showing the last copy)[-]"
	}
	return refreshFailed(err)
}

// staleReasonWidth caps the reason shown in a stale list's title.
const staleReasonWidth = 72

// ageColumn is the index of the AGE column, or -1 if the table has none.
func (t *ResourceTable) ageColumn() int {
	for i, h := range t.headers {
		if h == "AGE" {
			return i
		}
	}
	return -1
}

// cellTexts returns row's coloured cells, with AGE worked out from its creation time as of now.
func (t *ResourceTable) cellTexts(row domain.Row, now time.Time) []string {

	cells := row.Cells
	if col := t.ageColumn(); col >= 0 && col < len(cells) && !row.Created.IsZero() {
		cells = append([]string(nil), cells...)
		cells[col] = ageText(row.Created, now)
	}

	return colorRow(t.headers, cells)
}

// refreshAges rewrites the shown AGE cells as of now, leaving everything else (selection, order) alone.
func (t *ResourceTable) refreshAges(now time.Time) {

	col := t.ageColumn()
	if col < 0 {
		return
	}

	for i, row := range t.rows {
		if row.Created.IsZero() {
			continue
		}
		if cell := t.view.GetCell(i+1, col); cell != nil {
			if text := t.cellTexts(row, now)[col]; cell.Text != text {
				cell.SetText(text)
			}
		}
	}
}

// ageText is kubectl's AGE for an object created at created; a clock behind the server's shows 0s, not <invalid>.
func ageText(created, now time.Time) string {
	return duration.HumanDuration(max(0, now.Sub(created)))
}

// SetMessage replaces the table contents with a single message row.
func (t *ResourceTable) SetMessage(msg string) {

	t.view.Clear()
	t.headers, t.all, t.rows = nil, nil, nil
	t.view.SetTitle(t.titleText())
	t.view.SetCell(0, 0, newCell(msg, tcell.StyleDefault).SetSelectable(false))
	setRowsSelectable(t.view, false)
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

// setRowsSelectable turns row selection on, or off while a table only shows a message: tview's ↓ loops forever when no cell can be selected.
func setRowsSelectable(view *tview.Table, on bool) {
	view.SetSelectable(on, false)
}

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
