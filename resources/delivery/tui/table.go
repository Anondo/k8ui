package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/filter"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/Anondo/k8ui/internal/ui/theme"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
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
	onNone   func() // the focused table has no row to select
	onEnter  func(domain.Row)
	notice   func(string) // shows a passing notice, e.g. that o went back to server order
	keys     map[rune]func(domain.Row)
	raw      *domain.Table                     // the last data given, before decorate
	prefer   *domain.Row                       // the object to select when the first rows come, set by Prefer
	decorate func(*domain.Table) *domain.Table // adds columns, e.g. pod CPU and MEM; nil for none

	filter string                // case-insensitive substring a row must contain in one of its cells
	input  *tview.InputField     // filter box under the table, shown while editing
	layout *titleFrame           // the table, plus the filter box while editing; fits the title to its width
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

	t.layout = newTitleFrame(t.view.Box)
	t.layout.AddItem(t.view, 0, 1, true)
	t.layout.footer = t.columnsHint

	t.input = filter.NewInput(t.setFilter)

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
		if event.Key() == tcell.KeyRight {
			if _, right, _ := t.hiddenColumns(); right == 0 {
				return nil // nothing more to the right: scrolling on would only hide columns
			}
		}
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

	t.SetMessage("[warn]loading...[-]")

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
	t.layout.setTitle(t.titleText(), "")
}

// titleText is the title plus, while filtering, the match count and the filter.
func (t *ResourceTable) titleText() string {
	if t.filter == "" {
		return t.title
	}
	return fmt.Sprintf("%s (%d of %d) [accent]/%s[-] ",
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
		t.layout.setTitle(t.titleText(), "") // nothing loaded yet: just show the filter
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
		// Server order looks like the unsorted start, so say that o got there.
		if t.notice != nil {
			t.notice("[muted]sorted: server order[-]")
		}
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

// OnNotice sets where the table shows a passing notice (usually Navigator.Notify).
func (t *ResourceTable) OnNotice(f func(string)) {
	t.notice = f
}

// OnNone sets the callback for the focused table losing its last row, or gaining focus with none.
func (t *ResourceTable) OnNone(f func()) {
	t.onNone = f
}

// Prefer selects the object namespace/name when the first rows come, saying if it isn't among them.
func (t *ResourceTable) Prefer(namespace, name string) {
	t.prefer = &domain.Row{Namespace: namespace, Name: name}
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

	t.raw = data
	if t.decorate != nil {
		data = t.decorate(data)
	}

	t.headers = data.Headers
	t.all = data.Rows

	t.render(prevRow)
}

// SetDecorator adds columns to every listing shown, from f; Redecorate applies it again to the last one.
func (t *ResourceTable) SetDecorator(f func(*domain.Table) *domain.Table) {
	t.decorate = f
}

// Redecorate shows the last listing again with fresh added columns, e.g. new pod metrics.
func (t *ResourceTable) Redecorate() {
	if t.raw != nil && len(t.all) > 0 {
		t.SetData(t.raw)
	}
}

// render redraws the rows that match the filter, in sort order. The selected object stays selected if
// still shown; otherwise the row at position fallback is selected (and reported).
func (t *ResourceTable) render(fallback int) {

	prev, hadPrev := t.Selected()
	offsetRow, offsetColumn := t.view.GetOffset() // kept across refreshes: a list scrolled sideways (→) stays scrolled

	t.rows = nil
	for _, r := range t.all {
		if t.matches(r) {
			t.rows = append(t.rows, r)
		}
	}
	var at func(domain.Row) time.Time
	if col, rowTime := t.timeColumn(); t.sort.col >= 0 && t.sort.col == col {
		at = rowTime
	}
	sortRows(t.rows, t.all, t.sort, at)

	t.view.Clear()
	t.layout.setTitle(t.titleText(), "")

	for col, h := range t.headers {
		text := tview.Escape(h)
		if col == t.sort.col {
			arrow := "▲"
			if t.sort.desc {
				arrow = "▼"
			}
			text += " [accent]" + arrow + "[-]"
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
		msg := "[muted]no resources found[-]"
		if len(t.all) > 0 {
			msg = "[muted]nothing matches /" + tview.Escape(t.filter) + " · Esc clears the filter[-]"
		}
		t.view.SetCell(1, 0, newCell(msg, tcell.StyleDefault).SetSelectable(false))
		setRowsSelectable(t.view, false)
		t.view.ScrollToBeginning()
		if t.view.HasFocus() {
			t.notifyChange()
		}
		return
	}
	setRowsSelectable(t.view, true)

	if want := t.prefer; want != nil {
		t.prefer = nil
		for i, row := range t.rows {
			if row.Namespace == want.Namespace && row.Name == want.Name {
				t.view.Select(i+1, 0)
				return
			}
		}
		if t.notice != nil {
			t.notice("[warn]⚠ " + tview.Escape(want.Name) + " isn't there any more[-]")
		}
	}

	if !hadPrev {
		// First load (or the filter had hidden everything): select the first row so Enter works without moving first.
		t.view.ScrollToBeginning()
		t.view.Select(1, 0)
		return
	}

	t.view.SetOffset(offsetRow, offsetColumn)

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

	t.layout.setTitle(t.titleText(), err.Error())
}

// timeColumn is the index of the column shown as time since something, AGE (creation) or an event's
// LAST SEEN, and the time a row's cell counts from (zero if unknown); -1 if the table has none.
func (t *ResourceTable) timeColumn() (int, func(domain.Row) time.Time) {
	for i, h := range t.headers {
		switch h {
		case "AGE":
			return i, func(r domain.Row) time.Time { return r.Created }
		case "LAST SEEN":
			return i, func(r domain.Row) time.Time {
				if r.Event == nil {
					return time.Time{}
				}
				return r.Event.Last
			}
		}
	}
	return -1, nil
}

// cellTexts returns row's coloured cells, with AGE or LAST SEEN worked out as of now.
func (t *ResourceTable) cellTexts(row domain.Row, now time.Time) []string {

	cells := row.Cells
	if col, at := t.timeColumn(); col >= 0 && col < len(cells) && !at(row).IsZero() {
		cells = append([]string(nil), cells...)
		cells[col] = ageText(at(row), now)
	}

	return colorRow(t.headers, cells)
}

// refreshAges rewrites the shown AGE or LAST SEEN cells as of now, leaving everything else (selection, order) alone.
func (t *ResourceTable) refreshAges(now time.Time) {

	col, at := t.timeColumn()
	if col < 0 {
		return
	}

	for i, row := range t.rows {
		if at(row).IsZero() {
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
	t.headers, t.all, t.rows, t.raw = nil, nil, nil, nil
	t.layout.setTitle(t.titleText(), "")
	t.view.SetCell(0, 0, newCell(msg, tcell.StyleDefault).SetSelectable(false))
	setRowsSelectable(t.view, false)
	if t.view.HasFocus() {
		t.notifyChange() // no row now: a description of the last one would be stale
	}
}

// Selected returns the currently selected row, if any.
func (t *ResourceTable) Selected() (domain.Row, bool) {

	row, _ := t.view.GetSelection()
	if row < 1 || row > len(t.rows) {
		return domain.Row{}, false
	}

	return t.rows[row-1], true
}

// notifyChange calls onChange with the current selection, or onNone when there is none.
func (t *ResourceTable) notifyChange() {
	r, ok := t.Selected()
	switch {
	case ok && t.onChange != nil:
		t.onChange(r)
	case !ok && t.onNone != nil:
		t.onNone()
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
	return "[bad]" + tview.Escape(prefix+": "+err.Error()) + "[-]"
}

// selectedRowStyle highlights the selected row with the theme's explicit colours. tview's default inverts each cell,
// and cells using the terminal's default colour then get its default background, letting iTerm background images through.
func selectedRowStyle() tcell.Style {
	return theme.Current().Selection()
}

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
		SetSelectedStyle(selectedRowStyle())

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

// columnsHint draws the table with draw and says which columns are off screen and that ←/→ scroll to them, e.g. "3 more columns →"; "" when all show.
func (t *ResourceTable) columnsHint(draw func()) string {

	_, offset := t.view.GetOffset()
	left, right, packed := t.hiddenColumns()
	draw()
	if packed {
		row, _ := t.view.GetOffset()
		t.view.SetOffset(row, offset) // tview resets it after packing columns from the right; kept, so the next draw doesn't unpack them
	}

	return hintText(left, right)
}

// hintText says how many columns are off screen on each side, e.g. "← 1 · 3 more →"; "" for none.
func hintText(left, right int) string {
	switch {
	case left > 0 && right > 0:
		return fmt.Sprintf("← %d · %d more →", left, right)
	case left > 0:
		return fmt.Sprintf("← %d more %s", left, columnsWord(left))
	case right > 0:
		return fmt.Sprintf("%d more %s →", right, columnsWord(right))
	}
	return ""
}

// columnsWord is "column" or "columns" for n.
func columnsWord(n int) string {
	if n == 1 {
		return "column"
	}
	return "columns"
}

// hiddenColumns counts the columns the next draw leaves out, left and right of those shown, working them out as tview's Table.Draw does:
// from the column offset, each column as wide as its widest visible cell plus a separator, until the width is used up (a cut one still
// shows); scrolled past the last column, it fills from the right instead.
func (t *ResourceTable) hiddenColumns() (left, right int, packed bool) {

	columns := t.view.GetColumnCount()
	_, _, width, height := t.view.GetInnerRect()
	rowOffset, offset := t.view.GetOffset()
	if columns == 0 || width <= 0 || height <= 0 || len(t.rows) == 0 {
		return 0, 0, false
	}
	offset = max(0, min(offset, columns-1))

	rows := []int{0} // the fixed header row, then those scrolled into view
	for row := 1 + rowOffset; row < t.view.GetRowCount() && len(rows) < height; row++ {
		rows = append(rows, row)
	}
	widest := func(column int) int {
		w := 0
		for _, row := range rows {
			if cell := t.view.GetCell(row, column); cell != nil {
				w = max(w, tview.TaggedStringWidth(cell.Text))
			}
		}
		return w
	}

	// fill adds columns from first by step until the width is used up, returning the first left out (-1 for none) and the width used.
	fill := func(first, step int) (out, used int) {
		for column := first; column >= 0 && column < columns; column += step {
			if used >= width {
				return column, used
			}
			used += min(widest(column), width-used) + 1
		}
		return -1, used
	}

	out, used := fill(offset, 1)
	if out < 0 && offset > 0 && used < width {
		out, _ = fill(columns-1, -1)
		return out + 1, 0, true // -1 (all fit) gives 0
	}
	if out < 0 {
		return offset, 0, false
	}
	return offset, columns - out, false
}

// newCell returns a left-aligned, expanding table cell in the theme's colours where style leaves them default.
func newCell(text string, style tcell.Style) *tview.TableCell {
	return tview.NewTableCell(text).
		SetStyle(theme.Current().Fill(style)).
		SetExpansion(1).
		SetAlign(tview.AlignLeft)
}
