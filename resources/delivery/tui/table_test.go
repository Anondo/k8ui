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

	tbl := NewResourceTable(" Pods ")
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

	tbl := NewResourceTable(" Pods ")

	if _, ok := tbl.Selected(); ok {
		t.Error("nothing should be selected while loading")
	}
	if got := tbl.View().GetCell(0, 0).Text; !strings.Contains(got, "loading") {
		t.Errorf("first cell = %q, want a loading message", got)
	}
}

func TestResourceTableFirstLoadSelectsFirstRow(t *testing.T) {

	tbl := NewResourceTable(" Pods ")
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

	tbl := NewResourceTable(" Pods ")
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

	tbl := NewResourceTable(" Pods ")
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

	tbl := NewResourceTable(" Pods ")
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

	tbl := NewResourceTable(" Pods ")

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
