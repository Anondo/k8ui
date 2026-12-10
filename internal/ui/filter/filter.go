// Package filter is the / filter box every k8ui list shares: type to narrow, Enter keeps, Esc clears.
package filter

import (
	"fmt"
	"strings"

	"github.com/Anondo/k8ui/internal/ui/theme"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// NewInput returns the filter box every list uses; onChange gets the text as it's typed.
func NewInput(onChange func(string)) *tview.InputField {
	return tview.NewInputField().
		SetLabel("Filter: ").
		SetLabelColor(theme.Current().Accent).
		SetFieldBackgroundColor(tview.Styles.PrimitiveBackgroundColor).
		SetPlaceholder("type to narrow the list · Enter keep · Esc clear").
		SetPlaceholderTextColor(theme.Current().Muted).
		SetChangedFunc(onChange)
}

// List gives a plain list the / filter: a box under it narrows it as you type; Enter or Tab keeps the filter, Esc clears it.
type List struct {
	text  string
	input *tview.InputField
	host  *tview.Flex           // holds the list; the box goes under it while editing
	list  tview.Primitive       // gets focus back when the box closes
	focus func(tview.Primitive) // moves focus between list and box
}

// NewList adds the box to host (a row Flex holding list) while editing; changed re-renders the list after the text changes.
func NewList(host *tview.Flex, list tview.Primitive, focus func(tview.Primitive), changed func()) *List {

	f := &List{host: host, list: list, focus: focus}
	f.input = NewInput(func(text string) {
		if text != f.text {
			f.text = text
			changed()
		}
	})
	f.input.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEscape {
			f.input.SetText("")
		}
		f.focus(f.list)
	})
	f.input.SetBlurFunc(func() { f.host.RemoveItem(f.input) }) // the filter stays, shown in the title

	return f
}

// Open shows the box under the list and focuses it.
func (f *List) Open() {
	if f.host.GetItemCount() == 1 {
		f.host.AddItem(f.input, 1, 0, false)
	}
	f.focus(f.input)
}

// Clear removes an active filter, reporting whether there was one.
func (f *List) Clear() bool {
	if f.text == "" {
		return false
	}
	f.input.SetText("") // calls changed
	return true
}

// Text returns the filter as typed.
func (f *List) Text() string {
	return f.text
}

// Input returns the filter box, e.g. to give it extra keys.
func (f *List) Input() *tview.InputField {
	return f.input
}

// Editing reports whether the box has focus.
func (f *List) Editing() bool {
	return f.input.HasFocus()
}

// Matches reports whether any of cells contains the filter, ignoring case.
func (f *List) Matches(cells ...string) bool {
	want := strings.ToLower(f.text)
	for _, c := range cells {
		if strings.Contains(strings.ToLower(c), want) {
			return true
		}
	}
	return want == ""
}

// Title is title plus, while filtering, the match count and the filter, as on the other lists.
func (f *List) Title(title string, shown, total int) string {
	if f.text == "" {
		return title
	}
	return fmt.Sprintf("%s (%d of %d) [accent]/%s[-] ", strings.TrimRight(title, " "), shown, total, tview.Escape(f.text))
}

// Keys returns an input capture that opens the box on / and hands other keys to next (nil for none).
func (f *List) Keys(next func(*tcell.EventKey) *tcell.EventKey) func(*tcell.EventKey) *tcell.EventKey {
	return func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyRune && event.Rune() == '/' {
			f.Open()
			return nil
		}
		if next != nil {
			return next(event)
		}
		return event
	}
}
