package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func podTable(names ...string) *domain.Table {
	tbl := &domain.Table{Headers: []string{"NAME", "STATUS"}}
	for _, n := range names {
		tbl.Rows = append(tbl.Rows, domain.Row{Namespace: "web", Name: n, Cells: []string{n, "Running"}})
	}
	return tbl
}

// focusedTable returns a table focused in an app that is never run, recording onChange calls.
func focusedTable(t *testing.T) (*ResourceTable, *[]string) {
	t.Helper()

	tbl := NewResourceTable(" Pods ", nil)
	changes := &[]string{}
	tbl.OnChange(func(r domain.Row) { *changes = append(*changes, r.Name) })

	tview.NewApplication().SetFocus(tbl.View())
	return tbl, changes
}

func selectedName(t *testing.T, tbl *ResourceTable) string {
	t.Helper()
	r, ok := tbl.Selected()
	if !ok {
		return ""
	}
	return r.Name
}

func TestResourceTableLoading(t *testing.T) {

	tbl := NewResourceTable(" Pods ", nil)

	if _, ok := tbl.Selected(); ok {
		t.Error("nothing should be selected while loading")
	}
	if got := tbl.View().GetCell(0, 0).Text; !strings.Contains(got, "loading") {
		t.Errorf("first cell = %q, want a loading message", got)
	}
}

func TestResourceTableFirstLoadSelectsFirstRow(t *testing.T) {

	tbl := NewResourceTable(" Pods ", nil)
	tbl.SetData(podTable("a", "b", "c"))

	if got := selectedName(t, tbl); got != "a" {
		t.Errorf("selected %q, want the first row", got)
	}
	if got := tbl.View().GetCell(0, 0).Text; got != "NAME" {
		t.Errorf("header cell = %q, want NAME", got)
	}
	if got := tbl.View().GetCell(1, 1).Text; got != "[good]Running[-]" {
		t.Errorf("status cell = %q, want it coloured", got)
	}
}

func TestResourceTableKeepsSelectionOnRefresh(t *testing.T) {

	tbl, changes := focusedTable(t)
	tbl.SetData(podTable("a", "b", "c"))

	tbl.View().Select(2, 0) // the user moves to b
	*changes = nil

	// A refresh reorders the rows: b is still selected and the description isn't refetched.
	tbl.SetData(podTable("new", "a", "b", "c"))

	if got := selectedName(t, tbl); got != "b" {
		t.Errorf("selected %q after refresh, want b", got)
	}
	if len(*changes) != 0 {
		t.Errorf("onChange called with %q; re-selecting the same object must be silent", *changes)
	}
}

func TestResourceTableSelectionGone(t *testing.T) {

	tbl, changes := focusedTable(t)
	tbl.SetData(podTable("a", "b", "c"))
	tbl.View().Select(3, 0) // c
	*changes = nil

	// c is gone and the list is shorter: select what's now in its place (clamped) and report it.
	tbl.SetData(podTable("a", "b"))

	if got := selectedName(t, tbl); got != "b" {
		t.Errorf("selected %q, want b (the last row)", got)
	}
	if strings.Join(*changes, ",") != "b" {
		t.Errorf("onChange calls = %q, want [b]", *changes)
	}
}

func TestResourceTableSameNameOtherNamespace(t *testing.T) {

	tbl := NewResourceTable(" Pods ", nil)
	tbl.SetData(&domain.Table{Headers: []string{"NAME"}, Rows: []domain.Row{
		{Namespace: "a", Name: "web", Cells: []string{"web"}},
		{Namespace: "b", Name: "web", Cells: []string{"web"}},
	}})
	tbl.View().Select(2, 0)

	tbl.SetData(&domain.Table{Headers: []string{"NAME"}, Rows: []domain.Row{
		{Namespace: "b", Name: "web", Cells: []string{"web"}},
		{Namespace: "a", Name: "web", Cells: []string{"web"}},
	}})

	if r, _ := tbl.Selected(); r.Namespace != "b" {
		t.Errorf("selected %s/%s, want b/web (match by namespace and name)", r.Namespace, r.Name)
	}
}

func TestResourceTableEmpty(t *testing.T) {

	tbl := NewResourceTable(" Pods ", nil)
	tbl.SetData(podTable("a"))
	tbl.SetData(podTable())

	if _, ok := tbl.Selected(); ok {
		t.Error("nothing should be selected in an empty table")
	}
	if got := tbl.View().GetCell(1, 0).Text; !strings.Contains(got, "no resources found") {
		t.Errorf("cell = %q, want no resources found", got)
	}
}

func TestResourceTableError(t *testing.T) {

	tbl := NewResourceTable(" Pods ", nil)
	tbl.SetError("failed to load pods", errors.New("boom"))
	if got := tbl.View().GetCell(0, 0).Text; got != "[bad]failed to load pods: boom[-]" {
		t.Errorf("with no data the error replaces the table, got %q", got)
	}

	tbl.SetData(podTable("a", "b"))
	tbl.SetError("failed to load pods", errors.New("Unauthorized"))

	if !strings.Contains(tbl.View().GetTitle(), "(refresh failed: Unauthorized)") {
		t.Errorf("title = %q, want a stale marker", tbl.View().GetTitle())
	}
	if got := selectedName(t, tbl); got != "a" {
		t.Errorf("existing data should stay visible and selected, got %q", got)
	}

	tbl.SetData(podTable("a", "b"))
	if got := tbl.View().GetTitle(); got != " Pods " {
		t.Errorf("title = %q after a good refresh, want the marker cleared", got)
	}
}

func TestResourceTableKeysAndEnter(t *testing.T) {

	tbl := NewResourceTable(" Pods ", nil)

	var logs, entered []string
	tbl.OnKey('l', func(r domain.Row) { logs = append(logs, r.Name) })
	tbl.OnEnter(func(r domain.Row) { entered = append(entered, r.Name) })

	capture := tbl.View().GetInputCapture()
	l := tcell.NewEventKey(tcell.KeyRune, 'l', tcell.ModNone)

	// No row yet: the key is consumed but does nothing.
	if ev := capture(l); ev != nil {
		t.Error("bound key should be consumed")
	}
	if len(logs) != 0 {
		t.Errorf("key ran without a selected row: %q", logs)
	}

	tbl.SetData(podTable("a", "b"))
	tbl.View().Select(2, 0)

	capture(l)
	if strings.Join(logs, ",") != "b" {
		t.Errorf("l acted on %q, want [b]", logs)
	}

	x := tcell.NewEventKey(tcell.KeyRune, 'x', tcell.ModNone)
	if ev := capture(x); ev != x {
		t.Error("unbound keys should pass through")
	}
	down := tcell.NewEventKey(tcell.KeyDown, 0, tcell.ModNone)
	if ev := capture(down); ev != down {
		t.Error("non-rune keys should pass through")
	}

	tbl.View().InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(tview.Primitive) {})
	if strings.Join(entered, ",") != "b" {
		t.Errorf("Enter acted on %q, want [b]", entered)
	}
}

func TestGuard(t *testing.T) {

	var g guard

	if !g.start(nil) {
		t.Fatal("first start should begin a load")
	}

	var got []error
	if g.start(func(err error) { got = append(got, err) }) {
		t.Error("start while busy should not begin another load")
	}

	boom := errors.New("boom")
	g.finish(boom)
	if len(got) != 1 || !errors.Is(got[0], boom) {
		t.Errorf("waiter got %v, want [boom]", got)
	}

	// The next load starts fresh and earlier waiters aren't told again.
	if !g.start(nil) {
		t.Error("start after finish should begin a load")
	}
	g.finish(nil)
	if len(got) != 1 {
		t.Errorf("waiter called %d times, want once", len(got))
	}
}

func TestLoadErr(t *testing.T) {

	boom := errors.New("boom")

	if err := loadErr(context.Background(), boom); !errors.Is(err, boom) {
		t.Errorf("loadErr(live ctx) = %v, want %v", err, boom)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := loadErr(ctx, context.Canceled); err != nil {
		t.Errorf("loadErr(closed screen) = %v, want nil", err)
	}
}

func TestErrorText(t *testing.T) {
	got := errorText("failed to list pods", errors.New("forbidden: [user]"))
	if want := "[bad]failed to list pods: forbidden: [user[][-]"; got != want {
		t.Errorf("errorText() = %q, want %q", got, want)
	}
}

// The selected row must use explicit colours: tview's default inverts cells, and inverting the terminal's
// default colour yields its default background, which shows iTerm background images through the highlight.
func TestSelectableTableHighlightsWithExplicitColours(t *testing.T) {

	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	screen.SetSize(20, 3)

	table := newSelectableTable()
	table.SetCell(0, 0, newCell("api", tcell.StyleDefault))
	table.SetCell(1, 0, newCell("web", tcell.StyleDefault))
	table.Select(0, 0)
	table.SetRect(0, 0, 20, 3)
	table.Draw(screen)

	_, selected, _ := screen.Get(0, 0)
	fg, bg, _ := selected.Decompose()
	if bg != tview.Styles.PrimaryTextColor || fg != tview.Styles.PrimitiveBackgroundColor {
		t.Fatalf("selected row fg/bg = %v/%v, want %v/%v", fg, bg, tview.Styles.PrimitiveBackgroundColor, tview.Styles.PrimaryTextColor)
	}

	_, other, _ := screen.Get(0, 1)
	if _, bg, _ := other.Decompose(); bg == tview.Styles.PrimaryTextColor {
		t.Fatalf("unselected row is highlighted too (bg %v)", bg)
	}
}

// filterTable returns a filterable table, focused in an app that is never run.
func filterTable(t *testing.T) (*ResourceTable, *tview.Application) {
	t.Helper()
	app := tview.NewApplication()
	tbl := NewResourceTable(" Pods ", func(p tview.Primitive) { app.SetFocus(p) })
	app.SetFocus(tbl.View())
	return tbl, app
}

func shownNames(tbl *ResourceTable) string {
	var names []string
	for _, r := range tbl.rows {
		names = append(names, r.Name)
	}
	return strings.Join(names, ",")
}

func TestResourceTableFilter(t *testing.T) {

	tbl, app := filterTable(t)
	data := podTable("api-1", "api-2", "web-1")
	data.Rows[2].Cells[1] = "CrashLoopBackOff"
	tbl.SetData(data)
	tbl.View().Select(2, 0) // api-2

	// / opens the box under the table and focuses it.
	tbl.View().GetInputCapture()(tcell.NewEventKey(tcell.KeyRune, '/', tcell.ModNone))
	if app.GetFocus() != tbl.input {
		t.Fatal("/ should focus the filter box")
	}
	if n := tbl.layout.GetItemCount(); n != 2 {
		t.Fatalf("layout has %d items while editing, want the table and the box", n)
	}

	// Typing narrows the rows (any case); the selected object stays selected while it matches.
	tbl.input.SetText("API")
	if got := shownNames(tbl); got != "api-1,api-2" {
		t.Errorf("shown = %q, want the api pods", got)
	}
	if got := selectedName(t, tbl); got != "api-2" {
		t.Errorf("selected = %q, want api-2 kept", got)
	}
	if got := tbl.View().GetTitle(); !strings.Contains(got, "(2 of 3)") || !strings.Contains(got, "/API") {
		t.Errorf("title = %q, want the match count and the filter", got)
	}

	// Any column matches; a hidden selection moves to the first match.
	tbl.input.SetText("crash")
	if got := shownNames(tbl); got != "web-1" {
		t.Errorf("shown = %q, want the crash-looping pod (matched on STATUS)", got)
	}
	if got := selectedName(t, tbl); got != "web-1" {
		t.Errorf("selected = %q, want web-1", got)
	}

	// No match: a hint instead of an empty table.
	tbl.input.SetText("nope")
	if got := tbl.View().GetCell(1, 0).Text; !strings.Contains(got, "nothing matches /nope") {
		t.Errorf("no-match row = %q", got)
	}
	if _, ok := tbl.Selected(); ok {
		t.Error("nothing should be selected when nothing matches")
	}

	// A refresh keeps the filter; a failed one keeps the data even though nothing is shown.
	tbl.input.SetText("web")
	tbl.SetData(podTable("api-1", "web-1", "web-2"))
	if got := shownNames(tbl); got != "web-1,web-2" {
		t.Errorf("after refresh shown = %q, want the filter applied to new data", got)
	}
	tbl.input.SetText("nope")
	tbl.SetError("failed to load pods", errors.New("boom"))
	if len(tbl.all) != 3 || !strings.Contains(tbl.View().GetTitle(), "refresh failed") {
		t.Errorf("failed refresh while filtered: %d rows kept, title %q", len(tbl.all), tbl.View().GetTitle())
	}

	// Enter keeps the filter and returns to the table, hiding the box.
	tbl.input.SetText("web-2")
	tbl.input.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), func(tview.Primitive) {})
	if app.GetFocus() != tbl.View() || tbl.layout.GetItemCount() != 1 {
		t.Error("Enter should hide the box and focus the table")
	}
	if tbl.filter != "web-2" {
		t.Errorf("filter = %q after Enter, want it kept", tbl.filter)
	}

	// Esc in the box clears the filter.
	tbl.openFilter()
	tbl.input.InputHandler()(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone), func(tview.Primitive) {})
	if tbl.filter != "" || shownNames(tbl) != "api-1,web-1,web-2" {
		t.Errorf("Esc left filter %q showing %q", tbl.filter, shownNames(tbl))
	}
	if got := tbl.View().GetTitle(); got != " Pods " {
		t.Errorf("title = %q after clearing, want the plain title", got)
	}
}

func TestResourceTableClearFilter(t *testing.T) {

	tbl, app := filterTable(t)
	tbl.SetData(podTable("a", "b"))

	if tbl.ClearFilter() {
		t.Error("ClearFilter reported a filter that wasn't there")
	}
	if clearFocusedFilter(tbl) {
		t.Error("clearFocusedFilter reported a filter that wasn't there")
	}

	tbl.input.SetText("b")
	app.SetFocus(tview.NewBox())
	if clearFocusedFilter(tbl) {
		t.Error("clearFocusedFilter cleared an unfocused table")
	}

	app.SetFocus(tbl.View())
	if !clearFocusedFilter(tbl) || tbl.filter != "" {
		t.Error("clearFocusedFilter should clear the focused table's filter")
	}
}

func TestResourceTableFilterBeforeLoad(t *testing.T) {

	tbl, _ := filterTable(t)
	tbl.input.SetText("api")

	if got := tbl.View().GetTitle(); !strings.Contains(got, "/api") {
		t.Errorf("title = %q, want the filter shown while loading", got)
	}
	if got := tbl.View().GetCell(0, 0).Text; !strings.Contains(got, "loading") {
		t.Errorf("first cell = %q, want the loading message kept", got)
	}

	tbl.SetData(podTable("api-1", "web-1"))
	if got := shownNames(tbl); got != "api-1" {
		t.Errorf("shown = %q, want the filter applied on first load", got)
	}
}

func TestResourceTableWithoutFocusIgnoresSlash(t *testing.T) {

	tbl := NewResourceTable(" Pods ", nil)
	slash := tcell.NewEventKey(tcell.KeyRune, '/', tcell.ModNone)
	if ev := tbl.View().GetInputCapture()(slash); ev != slash {
		t.Error("/ should pass through when the table can't move focus")
	}
}

func sortTable() *domain.Table {
	return &domain.Table{Headers: []string{"NAME", "RESTARTS"}, Rows: rowsOf(
		[]string{"pod-b", "0"},
		[]string{"pod-a", "7 (1m ago)"},
		[]string{"pod-c", "2"},
	)}
}

func press(tbl *ResourceTable, r rune) {
	tbl.View().GetInputCapture()(tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
}

func TestResourceTableSortKeys(t *testing.T) {

	tbl, _ := filterTable(t)
	tbl.SetData(sortTable())
	tbl.View().Select(3, 0) // pod-c

	// O does nothing in server order.
	press(tbl, 'O')
	if got := shownNames(tbl); got != "pod-b,pod-a,pod-c" {
		t.Fatalf("O in server order changed it: %s", got)
	}

	// o: by NAME, ascending, with an arrow; the selection goes to the top.
	press(tbl, 'o')
	if got := shownNames(tbl); got != "pod-a,pod-b,pod-c" {
		t.Errorf("by name: %s", got)
	}
	if got := tbl.View().GetCell(0, 0).Text; got != "NAME [accent]▲[-]" {
		t.Errorf("sorted header = %q", got)
	}
	if got := selectedName(t, tbl); got != "pod-a" {
		t.Errorf("selected = %q after sorting, want the first row (pod-a)", got)
	}

	// O reverses.
	press(tbl, 'O')
	if got := shownNames(tbl); got != "pod-c,pod-b,pod-a" {
		t.Errorf("by name reversed: %s", got)
	}
	if got := tbl.View().GetCell(0, 0).Text; got != "NAME [accent]▼[-]" {
		t.Errorf("reversed header = %q", got)
	}

	// o: RESTARTS starts with the most; the NAME arrow goes.
	press(tbl, 'o')
	if got := shownNames(tbl); got != "pod-a,pod-c,pod-b" {
		t.Errorf("by restarts: %s", got)
	}
	if got := tbl.View().GetCell(0, 0).Text; got != "NAME" {
		t.Errorf("NAME header = %q, want no arrow", got)
	}
	if got := tbl.View().GetCell(0, 1).Text; got != "RESTARTS [accent]▼[-]" {
		t.Errorf("RESTARTS header = %q", got)
	}

	// A refresh keeps the sort, and new rows land in order.
	data := sortTable()
	data.Rows = append(data.Rows, rowsOf([]string{"pod-d", "4"})...)
	tbl.SetData(data)
	if got := shownNames(tbl); got != "pod-a,pod-d,pod-c,pod-b" {
		t.Errorf("after refresh: %s", got)
	}

	// Filter and sort together: the matches stay in sort order.
	tbl.input.SetText("pod-")
	if got := shownNames(tbl); got != "pod-a,pod-d,pod-c,pod-b" {
		t.Errorf("filtered and sorted: %s", got)
	}
	tbl.input.SetText("pod-[ad]") // a literal substring, not a pattern
	if got := shownNames(tbl); got != "" {
		t.Errorf("pattern-like filter matched %s", got)
	}
	tbl.input.SetText("")

	// o after the last column: back to the server's order.
	press(tbl, 'o')
	if got := shownNames(tbl); got != "pod-b,pod-a,pod-c,pod-d" {
		t.Errorf("server order again: %s", got)
	}
	if got := tbl.Sort(); got != serverOrder {
		t.Errorf("Sort() = %+v, want server order", got)
	}
}

func TestResourceTableSetSortBeforeLoad(t *testing.T) {

	tbl := NewResourceTable(" Pods ", nil)
	tbl.SetSort(tableSort{col: 1, desc: true})
	if got := tbl.View().GetCell(0, 0).Text; !strings.Contains(got, "loading") {
		t.Errorf("SetSort before load replaced the loading message: %q", got)
	}

	tbl.SetData(sortTable())
	if got := shownNames(tbl); got != "pod-a,pod-c,pod-b" {
		t.Errorf("restored sort not applied on load: %s", got)
	}
}

func TestResourceTableHeaderClickSorts(t *testing.T) {

	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	screen.SetSize(40, 8)

	tbl := NewResourceTable(" Pods ", nil)
	tbl.SetData(sortTable())
	tbl.View().SetRect(0, 0, 40, 8)
	tbl.View().Draw(screen)

	mouse := tbl.View().MouseHandler()
	click := func(action tview.MouseAction, x, y int) {
		mouse(action, tcell.NewEventMouse(x, y, tcell.ButtonPrimary, tcell.ModNone), func(tview.Primitive) {})
		tbl.View().Draw(screen)
	}

	// Inside the border, screen line 1 is the header row; find where the RESTARTS column starts.
	restartsX := -1
	for x := 1; x < 39 && restartsX < 0; x++ {
		if row, col := tbl.View().CellAt(x, 1); row == 0 && col == 1 {
			restartsX = x
		}
	}
	if restartsX < 0 {
		t.Fatal("RESTARTS header not found on screen")
	}

	click(tview.MouseLeftClick, restartsX, 1)
	if got := shownNames(tbl); got != "pod-a,pod-c,pod-b" {
		t.Errorf("header click: %s, want most restarts first", got)
	}

	// Clicking it again (even quickly, as a double-click) reverses.
	click(tview.MouseLeftDoubleClick, restartsX, 1)
	if got := shownNames(tbl); got != "pod-b,pod-c,pod-a" {
		t.Errorf("second header click: %s, want reversed", got)
	}

	// Row clicks still work as before: a double-click on a row opens it.
	opened := ""
	tbl.OnEnter(func(r domain.Row) { opened = r.Name })
	click(tview.MouseLeftDoubleClick, 1, 3) // second row: pod-c
	if opened != "pod-c" {
		t.Errorf("double-click on a row opened %q, want pod-c", opened)
	}
}

// A long list in a short window, as with many namespaces: the header must stay on screen while scrolled,
// still sort when clicked, and sorting must go to the top rather than follow the selection down.
func TestResourceTableSortOnLongList(t *testing.T) {

	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	screen.SetSize(40, 8) // border + header + 5 rows

	// ns-00 is the oldest (server order is by name, as for namespaces).
	data := &domain.Table{Headers: []string{"NAME", "AGE"}}
	for i := 0; i < 30; i++ {
		name := fmt.Sprintf("ns-%02d", i)
		data.Rows = append(data.Rows, domain.Row{Name: name, Cells: []string{name, fmt.Sprintf("%dd", 300-i)}})
	}

	tbl := NewResourceTable(" Namespaces ", nil)
	tbl.SetData(data)
	tbl.View().SetRect(0, 0, 40, 8)

	line := func(y int) string {
		tbl.View().Draw(screen)
		screen.Show()
		cells, w, _ := screen.GetContents()
		var b strings.Builder
		for _, c := range cells[y*w : (y+1)*w] {
			b.WriteString(string(c.Runes))
		}
		return b.String()
	}

	// Scrolled to the end, the header is still the first line.
	tbl.View().Select(30, 0)
	if got := line(1); !strings.Contains(got, "NAME") {
		t.Fatalf("header scrolled away: first line is %q", got)
	}

	// Clicking it while scrolled sorts by that column.
	tbl.View().MouseHandler()(tview.MouseLeftClick, tcell.NewEventMouse(2, 1, tcell.ButtonPrimary, tcell.ModNone), func(tview.Primitive) {})
	if got := tbl.View().GetCell(0, 0).Text; got != "NAME [accent]▲[-]" {
		t.Errorf("header click while scrolled: NAME header = %q", got)
	}

	// The oldest (ns-00) is selected; sorting AGE newest-first goes to the top instead of following it down.
	tbl.View().Select(1, 0)
	if got := selectedName(t, tbl); got != "ns-00" {
		t.Fatalf("selected %q, want ns-00", got)
	}
	press(tbl, 'o') // AGE
	if got := selectedName(t, tbl); got != "ns-29" {
		t.Errorf("after sorting by AGE selected %q, want the newest at the top (ns-29)", got)
	}
	if got := line(2); !strings.Contains(got, "ns-29") {
		t.Errorf("first row on screen = %q, want the top of the list", got)
	}
	if got := line(1); !strings.Contains(got, "AGE ▲") {
		t.Errorf("header = %q, want AGE ▲", got)
	}
}

// pressWithin sends keys to view's own key handler, failing rather than hanging if tview loops on one.
func pressWithin(t *testing.T, view *tview.Table, keys ...tcell.Key) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, k := range keys {
			view.InputHandler()(tcell.NewEventKey(k, 0, tcell.ModNone), func(tview.Primitive) {})
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("keys %v never returned: the table loops when nothing can be selected", keys)
	}
}

func TestMessageOnlyTableTakesKeys(t *testing.T) {

	moves := []tcell.Key{tcell.KeyDown, tcell.KeyUp, tcell.KeyEnd, tcell.KeyHome, tcell.KeyPgDn, tcell.KeyPgUp}

	// A row below the first was selected, then only a message is left: tview used to spin forever on ↓.
	for name, empty := range map[string]func(*ResourceTable){
		"filter matches nothing": func(tbl *ResourceTable) { tbl.setFilter("zzz") },
		"list became empty":      func(tbl *ResourceTable) { tbl.SetData(podTable()) },
		"message replaces list":  func(tbl *ResourceTable) { tbl.SetMessage("[bad]failed to load pods[-]") },
	} {
		t.Run(name, func(t *testing.T) {
			tbl, _ := filterTable(t)
			tbl.SetData(podTable("a-0", "a-1", "a-2", "a-3"))
			tbl.View().Select(4, 0)

			empty(tbl)
			pressWithin(t, tbl.View(), moves...)
			if _, ok := tbl.Selected(); ok {
				t.Error("a message-only table has a selection")
			}
		})
	}

	// When rows come back, they're selectable again and the keys move the selection.
	tbl, _ := filterTable(t)
	tbl.SetData(podTable("a-0", "a-1", "a-2", "a-3"))
	tbl.View().Select(4, 0)
	tbl.setFilter("zzz")
	tbl.setFilter("")
	pressWithin(t, tbl.View(), tcell.KeyHome, tcell.KeyDown)
	if got := selectedName(t, tbl); got != "a-1" {
		t.Errorf("after the filter is cleared, Home then ↓ selects %q, want a-1", got)
	}
}

func TestAgeText(t *testing.T) {

	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		ago  time.Duration
		want string
	}{
		{0, "0s"},
		{90 * time.Second, "90s"},
		{3*time.Minute + 10*time.Second, "3m10s"},
		{5*time.Hour + 3*time.Minute, "5h3m"},
		{-30 * time.Second, "0s"}, // our clock is behind the server's
	} {
		if got := ageText(now.Add(-tt.ago), now); got != tt.want {
			t.Errorf("ageText(%v ago) = %q, want %q", tt.ago, got, tt.want)
		}
	}
}

// agedTable lists pods with an AGE column whose cells say "0s", as a watch sends them, created ago each.
func agedTable(ago map[string]time.Duration, names ...string) *domain.Table {
	tbl := &domain.Table{Headers: []string{"NAME", "STATUS", "AGE"}}
	for _, n := range names {
		row := domain.Row{Namespace: "web", Name: n, Cells: []string{n, "Running", "0s"}}
		if d, ok := ago[n]; ok {
			row.Created = time.Now().Add(-d)
		}
		tbl.Rows = append(tbl.Rows, row)
	}
	return tbl
}

func TestResourceTableAgeFromCreationTime(t *testing.T) {

	tbl, _ := focusedTable(t)
	tbl.SetData(agedTable(map[string]time.Duration{"old": 3 * time.Hour}, "old", "unknown"))

	// AGE comes from the creation time, not the text the server sent; a row without one keeps its text.
	if got := tbl.View().GetCell(1, 2).Text; got != "3h" {
		t.Errorf("AGE of a pod created 3h ago = %q, want 3h", got)
	}
	if got := tbl.View().GetCell(2, 2).Text; got != "0s" {
		t.Errorf("AGE without a creation time = %q, want the server's 0s", got)
	}

	// Ticking rewrites the AGE cells only: the selection stays.
	tbl.View().Select(2, 0)
	tbl.refreshAges(time.Now().Add(2 * time.Hour))
	if got := tbl.View().GetCell(1, 2).Text; got != "5h" {
		t.Errorf("AGE two hours on = %q, want 5h", got)
	}
	if got := selectedName(t, tbl); got != "unknown" {
		t.Errorf("refreshing ages selected %q, want unknown kept", got)
	}

	// A table without AGE is left alone.
	plain, _ := focusedTable(t)
	plain.SetData(podTable("a"))
	plain.refreshAges(time.Now())
	if got := plain.View().GetCell(1, 1).Text; !strings.Contains(got, "Running") {
		t.Errorf("STATUS = %q after refreshing ages, want it untouched", got)
	}
}

func TestResourceTableSortsAgeByCreationTime(t *testing.T) {

	// All three say "0s" (stale watch text), but were created at different times.
	ago := map[string]time.Duration{"day": 24 * time.Hour, "new": 10 * time.Second, "hour": time.Hour}
	tbl, _ := focusedTable(t)
	tbl.SetData(agedTable(ago, "day", "hour", "new"))

	tbl.SetSort(tableSort{col: 2})
	if got := shownNames(tbl); got != "new,hour,day" {
		t.Errorf("AGE ascending = %q, want the newest first", got)
	}
	tbl.SetSort(tableSort{col: 2, desc: true})
	if got := shownNames(tbl); got != "day,hour,new" {
		t.Errorf("AGE descending = %q, want the oldest first", got)
	}
}

func TestStaleReasonIsShortenedAndEscaped(t *testing.T) {

	tbl := NewResourceTable(" YAML ", nil)
	tbl.SetData(podTable("a"))
	reason := `[red]failed to get configmaps app-config: Get "https://127.0.0.1:63876/api/v1/namespaces/qa-shop/configmaps/app-config": dial tcp 127.0.0.1:63876: connect: connection refused`
	tbl.SetError("failed to load configmaps", errors.New(reason))

	// Escaped, and cut in the middle so the cause at the end stays readable.
	title := tbl.View().GetTitle()
	if !strings.Contains(title, "(refresh failed: [red[]failed to get confi") || !strings.Contains(title, "…") || !strings.HasSuffix(strings.TrimSpace(title), "connect: connection refused)[-]") {
		t.Errorf("title = %q, want the escaped start, an … and the cause at the end", title)
	}
}

func TestShortenMiddle(t *testing.T) {
	if got := shortenMiddle("short", 10); got != "short" {
		t.Errorf("shortenMiddle(short) = %q, want it unchanged", got)
	}
	got := shortenMiddle("abcdefghijklmnopqrstuvwxyz", 10)
	if got != "abc…uvwxyz" || len([]rune(got)) != 10 {
		t.Errorf("shortenMiddle(alphabet, 10) = %q, want abc…uvwxyz", got)
	}
}

func TestOnNoneOnlyWhileFocused(t *testing.T) {

	tbl := NewResourceTable(" Pods ", func(tview.Primitive) {})
	nones, changes := 0, 0
	tbl.OnNone(func() { nones++ })
	tbl.OnChange(func(domain.Row) { changes++ })

	// Unfocused: emptying the table says nothing, as selection changes don't.
	tbl.SetData(podTable("web-0"))
	tbl.SetData(podTable())
	if nones != 0 {
		t.Fatalf("OnNone called %d times while unfocused", nones)
	}

	// Gaining focus with no rows reports none; with a row, the row.
	tbl.View().Focus(func(tview.Primitive) {})
	if nones != 1 || changes != 0 {
		t.Fatalf("focus on an empty table: %d nones, %d changes; want 1, 0", nones, changes)
	}
	tbl.SetData(podTable("web-0"))
	tbl.SetData(podTable())
	if nones != 2 || changes != 1 {
		t.Errorf("focused, a row came and went: %d nones, %d changes; want 2, 1", nones, changes)
	}
}

func TestCyclingBackToServerOrderSaysSo(t *testing.T) {

	tbl := NewResourceTable(" Pods ", nil)
	var notices []string
	tbl.OnNotice(func(s string) { notices = append(notices, s) })
	tbl.SetData(podTable("web-1", "api-0"))

	// Each column first, silently; past the last one, back to server order with a notice.
	tbl.cycleSort()
	tbl.cycleSort()
	if len(notices) != 0 {
		t.Fatalf("sorting by a column gave notices %q", notices)
	}
	tbl.cycleSort()
	if len(notices) != 1 || !strings.Contains(notices[0], "sorted: server order") || tbl.Sort() != serverOrder {
		t.Errorf("after the last column: notices %q, sort %+v; want one server-order notice", notices, tbl.Sort())
	}

	// Without a notice callback it still cycles.
	tbl.OnNotice(nil)
	tbl.cycleSort()
	tbl.cycleSort()
	tbl.cycleSort()
	if tbl.Sort() != serverOrder {
		t.Errorf("sort %+v, want server order", tbl.Sort())
	}
}

// wideTable is a pod list too wide for 40 columns: a long name and six more columns.
func wideTable() *domain.Table {
	return &domain.Table{
		Headers: []string{"NAME", "READY", "STATUS", "CPU", "MEM", "RESTARTS", "AGE"},
		Rows: []domain.Row{{Name: "a-very-long-pod-name-that-hits-the-limit", Cells: []string{
			"a-very-long-pod-name-that-hits-the-limit", "1/1", "Running", "0m", "3Mi", "0", "10h"}}},
	}
}

func TestCutColumnsAreMarkedAndScrollStays(t *testing.T) {

	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	screen.SetSize(40, 6)

	tbl := NewResourceTable(" Pods ", nil)
	tbl.SetData(wideTable())
	tbl.View().Focus(func(tview.Primitive) {})
	rows := func() (header, bottom string) {
		tbl.Layout().SetRect(0, 0, 40, 6)
		tbl.Layout().Draw(screen)
		line := func(y int) string {
			var b strings.Builder
			for x := range 40 {
				r, _, _ := screen.Get(x, y)
				b.WriteString(r)
			}
			return b.String()
		}
		return line(1), line(5)
	}
	key := func(k tcell.Key) {
		if capture := tbl.View().GetInputCapture(); capture != nil && capture(tcell.NewEventKey(k, 0, tcell.ModNone)) == nil {
			return
		}
		tbl.View().InputHandler()(tcell.NewEventKey(k, 0, tcell.ModNone), func(tview.Primitive) {})
	}

	// The name fills the width: the bottom border says six columns are off to the right.
	if header, bottom := rows(); strings.Contains(header, "READY") || !strings.Contains(bottom, "6 more columns →") {
		t.Fatalf("narrow list: header %q, bottom %q; want the cut marked", header, bottom)
	}

	// → shows them all (the name gives way), and stays so across draws and a refresh; more → change nothing.
	key(tcell.KeyRight)
	for i, step := range []func(){func() {}, func() {}, func() { tbl.SetData(wideTable()) }, func() { key(tcell.KeyRight) }} {
		step()
		if header, bottom := rows(); !strings.Contains(header, "AGE") || strings.Contains(bottom, "more") {
			t.Fatalf("after → (step %d): header %q, bottom %q; want every column and no marker", i, header, bottom)
		}
	}

	// ← goes back to the start, marked again.
	key(tcell.KeyLeft)
	if header, bottom := rows(); strings.Contains(header, "READY") || !strings.Contains(bottom, "6 more columns →") {
		t.Errorf("after ←: header %q, bottom %q; want the start, marked", header, bottom)
	}
}

func TestColumnsHint(t *testing.T) {
	tbl := NewResourceTable(" Pods ", nil)
	if got := tbl.columnsHint(func() {}); got != "" {
		t.Errorf("an empty table's hint = %q, want none", got)
	}
	for _, tc := range []struct {
		left, right int
		want        string
	}{{0, 1, "1 more column →"}, {2, 0, "← 2 more columns"}, {1, 3, "← 1 · 3 more →"}} {
		if got := hintText(tc.left, tc.right); got != tc.want {
			t.Errorf("hintText(%d, %d) = %q, want %q", tc.left, tc.right, got, tc.want)
		}
	}
}
