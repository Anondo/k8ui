package filter

import (
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// fixture returns a filter over a list in host, the focus moves it made, and how often it changed.
func fixture() (*List, *tview.Flex, tview.Primitive, *[]tview.Primitive, *int) {
	list := tview.NewBox()
	host := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(list, 0, 1, true)
	var focused []tview.Primitive
	changes := 0
	f := NewList(host, list, func(p tview.Primitive) { focused = append(focused, p) }, func() { changes++ })
	return f, host, list, &focused, &changes
}

func key(k tcell.Key, r rune) *tcell.EventKey { return tcell.NewEventKey(k, r, tcell.ModNone) }

func TestListOpensOnSlashOnly(t *testing.T) {

	f, host, _, focused, _ := fixture()
	passed := 0
	keys := f.Keys(func(e *tcell.EventKey) *tcell.EventKey { passed++; return e })

	// Other keys go on to the list's own handling; / opens the box under the list and focuses it.
	if keys(key(tcell.KeyRune, 'x')) == nil || passed != 1 {
		t.Errorf("x: passed %d times, want it handed on", passed)
	}
	if keys(key(tcell.KeyRune, '/')) != nil || passed != 1 {
		t.Error("/ should be used up, not handed on")
	}
	if host.GetItemCount() != 2 || len(*focused) != 1 || (*focused)[0] != f.input {
		t.Errorf("after /: %d items, focus moves %v; want the box added and focused", host.GetItemCount(), *focused)
	}

	// Opening again doesn't add a second box; with no next, other keys pass through.
	f.Open()
	if host.GetItemCount() != 2 {
		t.Errorf("%d items after a second open, want 2", host.GetItemCount())
	}
	if e := key(tcell.KeyRune, 'q'); f.Keys(nil)(e) != e {
		t.Error("with no next, keys should pass through")
	}
}

func TestListNarrowsKeepsAndClears(t *testing.T) {

	f, host, list, focused, changes := fixture()

	// Nothing typed matches everything; then any cell matches, ignoring case.
	if !f.Matches("anything") || !f.Matches() {
		t.Error("an empty filter should match every row")
	}
	f.Open()
	f.input.SetText("BIN")
	if *changes != 1 || !f.Matches("api-token", "binary-blob") || f.Matches("api-token", "text") {
		t.Errorf("changes %d; Matches wrong for BIN", *changes)
	}
	f.input.SetText("BIN") // unchanged text doesn't re-render
	if *changes != 1 {
		t.Errorf("changes = %d after the same text, want 1", *changes)
	}
	if got, want := f.Title(" Values ", 1, 3), " Values (1 of 3) [accent]/BIN[-] "; got != want {
		t.Errorf("Title = %q, want %q", got, want)
	}

	// Enter keeps the filter and returns to the list; leaving the box hides it.
	f.input.InputHandler()(key(tcell.KeyEnter, 0), func(tview.Primitive) {})
	if last := (*focused)[len(*focused)-1]; last != list || f.text != "BIN" {
		t.Errorf("Enter: focus %v, text %q; want the list and the filter kept", last, f.text)
	}
	f.input.Blur()
	if host.GetItemCount() != 1 {
		t.Errorf("%d items after leaving the box, want the box gone", host.GetItemCount())
	}

	// Clear removes it once; Esc in the box clears it too.
	if !f.Clear() || f.Clear() || *changes != 2 || f.Title(" Values ", 3, 3) != " Values " {
		t.Errorf("Clear: changes %d, title %q", *changes, f.Title(" Values ", 3, 3))
	}
	f.Open()
	f.input.SetText("x")
	f.input.InputHandler()(key(tcell.KeyEscape, 0), func(tview.Primitive) {})
	if f.text != "" || (*focused)[len(*focused)-1] != list {
		t.Errorf("Esc: text %q; want it cleared and focus back on the list", f.text)
	}
}

func TestListEditing(t *testing.T) {

	f, _, _, _, _ := fixture()
	if f.Editing() {
		t.Error("editing before the box was focused")
	}
	f.input.Focus(nil)
	if !f.Editing() {
		t.Error("not editing with the box focused")
	}
}
