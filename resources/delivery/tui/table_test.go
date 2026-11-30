package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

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
	if got := tbl.View().GetCell(1, 1).Text; got != "[green]Running[-]" {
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
	tbl.SetError("[red]boom[-]")
	if got := tbl.View().GetCell(0, 0).Text; got != "[red]boom[-]" {
		t.Errorf("with no data the error replaces the table, got %q", got)
	}

	tbl.SetData(podTable("a", "b"))
	tbl.SetError("[red]boom[-]")

	if !strings.Contains(tbl.View().GetTitle(), "refresh failed") {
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
	if want := "[red]failed to list pods: forbidden: [user[][-]"; got != want {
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

	_, _, selected, _ := screen.GetContent(0, 0)
	fg, bg, _ := selected.Decompose()
	if bg != tview.Styles.PrimaryTextColor || fg != tview.Styles.PrimitiveBackgroundColor {
		t.Fatalf("selected row fg/bg = %v/%v, want %v/%v", fg, bg, tview.Styles.PrimitiveBackgroundColor, tview.Styles.PrimaryTextColor)
	}

	_, _, other, _ := screen.GetContent(0, 1)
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
	tbl.SetError("[red]boom[-]")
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
