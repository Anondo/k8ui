package tui

import (
	"strings"

	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/Anondo/k8ui/internal/ui/theme"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// confirmWidth is the width of action dialogs, border included.
const confirmWidth = 66

// numberFieldWidth fits a long mistyped number whole in the scale and port fields, so its reason matches what's shown.
const numberFieldWidth = 16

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
	width := confirmWidth
	var prompt func(int) []string
	wrong := false // a wrong name was confirmed: the prompt says why until the name changes
	if heavy {
		lines = append(lines, "", "[bad]This can't be undone.[-]")
		asked := typedPrompt(c.typed)
		width, prompt = typedWidth(c.title, c.typed), func(w int) []string {
			if wrong {
				return append(asked(w), wrongName(c.typed))
			}
			return asked(w)
		}
	} else {
		lines = append(lines, "", "[muted]y confirms · Esc or n cancels[-]")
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
			SetLabel("Name: ").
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

	// submit confirms once the name is typed; a wrong one says why and puts focus back in the name field.
	submit := func() {
		if !heavy || input.GetText() == c.typed {
			confirm()
			return
		}
		wrong = true
		focusField(n, form, 0)
	}
	addButton(form, "Cancel", cancel)
	addButton(form, c.verb, submit)

	if heavy {
		input.SetChangedFunc(func(string) { wrong = false })
		onEnter(input, func() bool { submit(); return true }) // a wrong name keeps focus in the field, as in the scale and port fields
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
	showDialog(n, c.title+"?", info, prompt, width, form, fields, heavy)
	if c.onCancel != nil {
		n.OnModalEsc(c.onCancel)
	}
}

// showLoading shows title with a loading line while a dialog's details load, so keys pressed meanwhile reach neither the screen below nor the dialog; Esc cancels. open reports whether it's still showing, i.e. not cancelled.
func showLoading(n *nav.Navigator, title string) (open func() bool) {

	text := tview.NewTextView().SetDynamicColors(true).SetText("[warn]⟳ loading…[-]  [muted]Esc cancels[-]")
	text.SetBorder(true).SetTitle(" "+tview.Escape(title)+" ").SetBorderPadding(0, 0, 1, 1)
	modal := nav.Centered(text, confirmWidth, 3)
	n.ShowModal(modal, text)

	return func() bool { return n.Modal() == modal }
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

// addButton adds a button to form that shows its focus as a bold "▸ label ◂", not by colour alone, at the same width either way.
func addButton(form *tview.Form, label string, selected func()) {
	plain, focused := "  "+label+"  ", "[::b]▸ "+tview.Escape(label)+" ◂[::-]"
	form.AddButton(plain, selected)
	b := form.GetButton(form.GetButtonCount() - 1)
	b.SetFocusFunc(func() { b.SetLabel(focused) })
	b.SetBlurFunc(func() { b.SetLabel(plain) })
}

// focusField puts focus in form's field i, e.g. after a button refused what was typed there, so typing again fixes it.
func focusField(n *nav.Navigator, form *tview.Form, i int) {
	form.SetFocus(i)
	n.SetFocus(form)
}

// wrongName is the red reason a typed-name dialog shows when the name confirmed isn't name.
func wrongName(name string) string {
	return "[bad]⚠ type " + tview.Escape(name) + " exactly[-]"
}

// typedWidth is the width a typed-name dialog would like: "Type <name> to confirm:" and the title on one line each.
func typedWidth(title, name string) int {
	return max(confirmWidth, max(len([]rune("Type "+name+" to confirm:")), len([]rune(title))+1)+4) // +1: the "?"; 4: border and padding
}

// typedPrompt returns the always-shown lines asking for name at a dialog width: "Type <name> to confirm:" if that fits on one line, else the name alone below, so it's never cut.
func typedPrompt(name string) func(width int) []string {
	bold := "[::b]" + tview.Escape(name) + "[::-]"
	return func(width int) []string {
		if len([]rune("Type "+name+" to confirm:")) <= width-4 {
			return []string{"Type " + bold + " to confirm:"}
		}
		return []string{"Type this name to confirm:", bold}
	}
}

// fitWidth caps a dialog that would like want columns to a screen area screen columns wide; it's never narrower than confirmWidth.
func fitWidth(screen, want int) int {
	width := max(confirmWidth, want)
	if room := screen - 2; room > confirmWidth && width > room {
		width = room
	}
	return width
}

// showDialog frames info (scrolling if short) above prompt (always shown; nil for none) and form, centred, focused and as wide as want allows; red marks a change that can't be undone.
func showDialog(n *nav.Navigator, title string, info *tview.TextView, prompt func(width int) []string, want int, form *tview.Form, fields int, red bool) {

	f := &dialogFrame{
		Flex:   tview.NewFlex(),
		col:    tview.NewFlex().SetDirection(tview.FlexRow),
		box:    tview.NewFlex().SetDirection(tview.FlexRow),
		info:   info,
		prompt: prompt,
		form:   form,
		fields: fields,
		want:   want,
		title:  title,
		scroll: newDialogScroll(info, form),
	}

	f.box.AddItem(info, 0, 0, false)
	if prompt != nil {
		f.promptView = newDialogText(nil).SetWordWrap(false) // a long name wraps anywhere, taking fewer rows than at its dashes
		f.box.AddItem(f.promptView, 0, 0, false)
	}
	f.box.AddItem(form, 0, 0, true)
	f.box.SetBorder(true)
	if red {
		f.box.SetBorderColor(theme.Current().Bad).SetTitleColor(theme.Current().Bad)
	}

	f.col.AddItem(nil, 0, 1, false).AddItem(f.box, 0, 0, true).AddItem(nil, 0, 1, false)
	f.AddItem(nil, 0, 1, false).AddItem(f.col, 0, 0, true).AddItem(nil, 0, 1, false)

	f.layout(n.DialogWidth(), n.DialogRoom(), n.DialogWidth() > 0) // sizes before the first draw, as the screen was last drawn
	n.ShowModal(f, form)
}

// dialogFrame centres a dialog and lays it out again at each draw for the room it gets, so its prompt, fields and buttons stay on screen.
type dialogFrame struct {
	*tview.Flex                          // centres col
	col, box    *tview.Flex              // col centres box, the bordered dialog
	info        *tview.TextView          // scrolls when short of room
	prompt      func(width int) []string // nil for none
	promptView  *tview.TextView
	form        *tview.Form
	fields      int
	want        int // the width it would like, border included
	title       string
	scroll      *dialogScroll
}

// Draw lays the dialog out for the current area, then draws it.
func (f *dialogFrame) Draw(screen tcell.Screen) {
	_, _, w, h := f.GetRect()
	f.layout(w, h, true)
	f.Flex.Draw(screen)
}

// layout sizes the dialog for an area w by h: the prompt and form always get their rows (compacted when short), the text gets what's left, at least one row.
func (f *dialogFrame) layout(w, h int, known bool) {

	width := f.want
	if known {
		width = fitWidth(w, f.want)
	}
	text := width - 4 // border and padding

	var prompt []string
	if f.prompt != nil {
		prompt = f.prompt(text + 4)
	}

	total := wrappedHeight(strings.Split(f.info.GetText(false), "\n"), text)
	formHeight, gap := 2+2*f.fields, 1 // padding, each field and its gap, buttons; a blank row above the prompt
	room := func() int { return h - 2 - formHeight - promptRows(prompt, text, gap) }
	if known && total > room() && f.fields > 0 {
		formHeight, gap = f.fields+2, 0 // compact: tview keeps a blank row above the buttons
		f.form.SetItemPadding(0)
		f.form.SetBorderPadding(0, 0, 1, 1)
	} else {
		f.form.SetItemPadding(1)
		f.form.SetBorderPadding(1, 0, 1, 1)
	}

	shown := total
	if known {
		shown = max(1, min(total, room()))
	}
	f.scroll.total, f.scroll.shown = total, shown
	if row, _ := f.info.GetScrollOffset(); row > total-shown {
		f.info.ScrollTo(max(0, total-shown), 0)
	}

	promptHeight := 0
	if f.promptView != nil {
		lines := prompt
		if gap > 0 {
			lines = append([]string{""}, prompt...)
		}
		f.promptView.SetText(joinLines(lines))
		promptHeight = promptRows(prompt, text, gap)
		f.box.ResizeItem(f.promptView, promptHeight, 0)
	}
	f.box.ResizeItem(f.info, shown, 0)
	f.box.ResizeItem(f.form, formHeight, 0)
	title, hint := " "+tview.Escape(f.title), f.scroll.hint()+" "
	f.box.SetTitle(cutTagged(title, width-2-tview.TaggedStringWidth(hint)) + hint) // a long title gives way to the scroll hint

	f.col.ResizeItem(f.box, shown+promptHeight+formHeight+2, 0)
	f.ResizeItem(f.col, width, 0)
}

// promptRows counts the rows prompt takes at width with gap blank rows above it; lines wrap anywhere, as the prompt view wraps them.
func promptRows(prompt []string, width, gap int) int {
	if prompt == nil {
		return 0
	}
	rows := gap
	for _, line := range prompt {
		rows += max(1, (tview.TaggedStringWidth(line)+width-1)/width)
	}
	return rows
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
			step = -max(1, s.shown-1)
		case tcell.KeyPgDn:
			step = max(1, s.shown-1)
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

// fit caps total rows of text to what the screen leaves around formHeight rows, and returns the rows to show (the drain progress dialog).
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
