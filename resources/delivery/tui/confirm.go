package tui

import (
	"strings"

	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// confirmWidth is the confirmation dialog's width, border included.
const confirmWidth = 66

// confirmation describes a change to ask about before making it.
type confirmation struct {
	title     string   // e.g. "Delete pod/web-0"
	namespace string   // "" for cluster-scoped objects
	details   []string // what will happen, pre-formatted lines
	verb      string   // the confirm button, e.g. "Delete"
	typed     string   // when set, the name to type before confirming; the dialog turns red
	run       func()   // makes the change; runs on the UI goroutine after the dialog closes
}

// showConfirm asks before a change. It always shows the context and namespace, so a change can't land on
// the wrong cluster unnoticed, and starts on Cancel. Light changes confirm with y or the button; heavy ones
// (c.typed set) only once the name is typed.
func showConfirm(n *nav.Navigator, d Deps, c confirmation) {

	heavy := c.typed != ""

	lines := []string{
		"Context    [::b]" + tview.Escape(d.Context) + "[::-]",
	}
	if c.namespace != "" {
		lines = append(lines, "Namespace  [::b]"+tview.Escape(c.namespace)+"[::-]")
	}
	if len(c.details) > 0 {
		lines = append(lines, "")
		lines = append(lines, c.details...)
	}
	if heavy {
		lines = append(lines, "", "[red]This can't be undone.[-]")
	} else {
		lines = append(lines, "", "[gray]y confirms · Esc or n cancels[-]")
	}

	info := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true).
		SetWordWrap(true).
		SetText(strings.Join(lines, "\n"))
	info.SetBorderPadding(0, 0, 1, 1)

	confirm := func() {
		n.CloseModal()
		c.run()
	}

	form := tview.NewForm().SetButtonsAlign(tview.AlignCenter)
	form.SetBorderPadding(1, 0, 1, 1)

	var input *tview.InputField
	if heavy {
		input = tview.NewInputField().
			SetLabel("Type " + tview.Escape(c.typed) + " to confirm: ").
			SetFieldWidth(0)
		form.AddFormItem(input)
	}

	form.AddButton("Cancel", n.CloseModal)
	form.AddButton(c.verb, func() {
		if !heavy || input.GetText() == c.typed {
			confirm()
		}
	})

	if heavy {
		button := form.GetButton(1)
		button.SetDisabled(true)
		input.SetChangedFunc(func(text string) { button.SetDisabled(text != c.typed) })
		input.SetDoneFunc(func(key tcell.Key) {
			if key == tcell.KeyEnter && input.GetText() == c.typed {
				confirm()
			}
		})
	} else {
		form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
			switch event.Rune() {
			case 'y', 'Y':
				confirm()
				return nil
			case 'n', 'N':
				n.CloseModal()
				return nil
			}
			return event
		})
	}

	formHeight := 2 // padding + buttons
	if heavy {
		formHeight = 4 // padding + field + gap + buttons
	}

	box := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(info, wrappedHeight(lines, confirmWidth-4), 0, false).
		AddItem(form, formHeight, 0, true)
	box.
		SetBorder(true).
		SetTitle(" " + tview.Escape(c.title) + "? ")

	if heavy {
		box.SetBorderColor(tcell.ColorRed).SetTitleColor(tcell.ColorRed)
	}

	form.SetFocus(0) // Cancel, or the name field
	n.ShowModal(nav.Centered(box, confirmWidth, wrappedHeight(lines, confirmWidth-4)+formHeight+2), form)
}

// wrappedHeight estimates how many rows lines take when wrapped at width (colour tags don't count).
func wrappedHeight(lines []string, width int) int {

	rows := 0
	for _, line := range lines {
		n := tview.TaggedStringWidth(line)
		rows += max(1, (n+width-1)/width)
	}

	return rows
}
