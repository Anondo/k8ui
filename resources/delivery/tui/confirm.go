package tui

import (
	"strings"

	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// confirmWidth is the width of action dialogs, border included.
const confirmWidth = 66

// confirmation describes a change to ask about before making it.
type confirmation struct {
	title     string   // e.g. "Delete pod/web-0"
	namespace string   // "" for cluster-scoped objects
	details   []string // what will happen, pre-formatted lines
	verb      string   // the confirm button, e.g. "Delete"
	typed     string   // when set, the name to type before confirming; the dialog turns red
	run       func()   // makes the change; runs on the UI goroutine after the dialog closes
	onCancel  func()   // runs on Cancel, n or Esc instead of just closing the dialog, if set
	force     *bool    // when set, an unticked Force checkbox below the name field writes here
}

// showConfirm asks before a change. It starts on Cancel. Light changes confirm with y or the button;
// heavy ones (c.typed set) only once the name is typed.
func showConfirm(n *nav.Navigator, d Deps, c confirmation) {

	heavy := c.typed != ""

	lines := dialogLines(d, c.namespace, c.details)
	if heavy {
		lines = append(lines, "", "[red]This can't be undone.[-]")
	} else {
		lines = append(lines, "", "[gray]y confirms · Esc or n cancels[-]")
	}

	confirm := func() {
		n.CloseModal()
		c.run()
	}
	cancel := n.CloseModal
	if c.onCancel != nil {
		cancel = c.onCancel
	}

	form := newDialogForm()

	var input *tview.InputField
	fields := 0
	if heavy {
		input = tview.NewInputField().
			SetLabel("Type " + tview.Escape(c.typed) + " to confirm: ").
			SetFieldWidth(0)
		form.AddFormItem(input)
		fields++
	}
	var force *tview.Checkbox
	if c.force != nil {
		*c.force = false
		force = tview.NewCheckbox().
			SetLabel("Force: ").
			SetUncheckedString(tview.Escape("[ ]")).
			SetCheckedString(tview.Escape("[x]")).
			SetChangedFunc(func(on bool) { *c.force = on })
		form.AddFormItem(force)
		fields++
	}

	form.AddButton("Cancel", cancel)
	form.AddButton(c.verb, func() {
		if !heavy || input.GetText() == c.typed {
			confirm()
		}
	})

	if heavy {
		button := form.GetButton(1)
		button.SetDisabled(true)
		input.SetChangedFunc(func(text string) { button.SetDisabled(text != c.typed) })
		submit := func() bool {
			if input.GetText() != c.typed {
				return false
			}
			confirm()
			return true
		}
		onEnter(input, submit)
		if force != nil {
			// Space ticks Force; Enter confirms, as in the name field, rather than unticking it.
			force.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
				if event.Key() == tcell.KeyEnter {
					submit()
					return nil
				}
				return event
			})
		}
	} else {
		form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
			switch event.Rune() {
			case 'y', 'Y':
				confirm()
				return nil
			case 'n', 'N':
				cancel()
				return nil
			}
			return event
		})
	}

	info := newDialogText(lines)
	form.SetFocus(0) // Cancel, or the name field
	showDialog(n, c.title+"?", info, wrappedHeight(lines, confirmWidth-4), form, fields, heavy)
	if c.onCancel != nil {
		n.OnModalEsc(c.onCancel)
	}
}

// onEnter runs f when Enter is pressed in field; if f returns true, Enter is used up. The form must not see
// an Enter that closed the dialog: it would move focus to a button of the closed dialog, and keys would
// then go nowhere.
func onEnter(field *tview.InputField, f func() bool) {
	field.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEnter && f() {
			return nil
		}
		return event
	})
}

// dialogLines starts an action dialog's text: the context and namespace come first, in bold, so a change
// can't land on the wrong cluster unnoticed, then the details.
func dialogLines(d Deps, namespace string, details []string) []string {

	lines := []string{"Context    [::b]" + tview.Escape(d.Context) + "[::-]"}
	if namespace != "" {
		lines = append(lines, "Namespace  [::b]"+tview.Escape(namespace)+"[::-]")
	}
	if len(details) > 0 {
		lines = append(lines, "")
		lines = append(lines, details...)
	}

	return lines
}

// newDialogText returns the wrapped text part of an action dialog.
func newDialogText(lines []string) *tview.TextView {

	info := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true).
		SetWordWrap(true).
		SetText(joinLines(lines))
	info.SetBorderPadding(0, 0, 1, 1)

	return info
}

// joinLines joins dialog text lines.
func joinLines(lines []string) string {
	return strings.Join(lines, "\n")
}

// newDialogForm returns the field-and-buttons part of an action dialog.
func newDialogForm() *tview.Form {
	form := tview.NewForm().SetButtonsAlign(tview.AlignCenter)
	form.SetBorderPadding(1, 0, 1, 1)
	return form
}

// showDialog frames info (infoHeight rows) above form and its fields, centred and focused; red marks a change that can't be undone.
func showDialog(n *nav.Navigator, title string, info *tview.TextView, infoHeight int, form *tview.Form, fields int, red bool) {

	formHeight := 2 + 2*fields // padding + each field and its gap + buttons
	scroll := newDialogScroll(info, form)
	infoHeight = scroll.fit(n, infoHeight, formHeight)

	box := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(info, infoHeight, 0, false).
		AddItem(form, formHeight, 0, true)
	box.
		SetBorder(true).
		SetTitle(" " + tview.Escape(title) + scroll.hint() + " ")

	if red {
		box.SetBorderColor(tcell.ColorRed).SetTitleColor(tcell.ColorRed)
	}

	n.ShowModal(nav.Centered(box, confirmWidth, infoHeight+formHeight+2), form)
}

// dialogScroll scrolls a dialog's text with ↑/↓ and PgUp/PgDn when the text is cut to fit the screen.
type dialogScroll struct {
	info         *tview.TextView
	shown, total int // rows of text shown and in all
}

// newDialogScroll takes ↑/↓ and PgUp/PgDn on form to scroll info, passing other keys to form's own capture.
func newDialogScroll(info *tview.TextView, form *tview.Form) *dialogScroll {

	s := &dialogScroll{info: info}
	keys := form.GetInputCapture()
	form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {

		step := 0
		switch event.Key() {
		case tcell.KeyUp:
			step = -1
		case tcell.KeyDown:
			step = 1
		case tcell.KeyPgUp:
			step = -(s.shown - 1)
		case tcell.KeyPgDn:
			step = s.shown - 1
		}
		if step == 0 || s.shown >= s.total {
			if keys != nil {
				return keys(event)
			}
			return event
		}

		row, _ := info.GetScrollOffset()
		info.ScrollTo(max(0, min(row+step, s.total-s.shown)), 0)
		return nil
	})

	return s
}

// fit caps total rows of text to what the screen leaves around formHeight rows, and returns the rows to show.
func (s *dialogScroll) fit(n *nav.Navigator, total, formHeight int) int {

	s.total, s.shown = total, total
	if room := n.DialogRoom() - formHeight - 2; room > 0 && total > room { // 2: the border
		s.shown = room
	}
	return s.shown
}

// hint is a title suffix saying the text scrolls, or "" when it all fits.
func (s *dialogScroll) hint() string {
	if s.shown < s.total {
		return " · ↑/↓ PgUp/PgDn to scroll"
	}
	return ""
}

// wrappedHeight counts the rows lines take when word-wrapped at width, as the dialog text wraps them.
func wrappedHeight(lines []string, width int) int {

	rows := 0
	for _, line := range lines {
		rows += max(1, len(tview.WordWrap(line, width)))
	}

	return rows
}
