package nav

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Screen is one page in the navigation stack.
type Screen struct {
	Name      string            // breadcrumb label
	Namespace string            // namespace being viewed, "" if none
	View      tview.Primitive   // screen content
	Focus     []tview.Primitive // Tab order; the first gets focus when pushed
	Keys      string            // help text for the Keys box
	OnClose   func()            // optional cleanup when popped

	lastFocus tview.Primitive // restored when returning to this screen
	page      string
}

// Navigator owns the app frame: header row, screen stack, breadcrumb and global keys.
type Navigator struct {
	app   *tview.Application
	frame *tview.Flex
	pages *tview.Pages
	keys  *tview.TextView
	stack []*Screen

	onNamespace func(string) // called with the viewed namespace when screens change
}

// New builds the frame with header (e.g. cluster info) above the screen stack.
func New(app *tview.Application, header tview.Primitive) *Navigator {

	n := &Navigator{
		app:   app,
		pages: tview.NewPages(),
		keys:  tview.NewTextView().SetDynamicColors(true),
	}

	n.keys.
		SetBorder(true).
		SetTitle(" Keys ")

	top := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(header, 0, 3, false). // 3/4 width
		AddItem(n.keys, 0, 1, false)  // 1/4 width

	n.frame = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(top, 10, 1, false). // ~fixed height row for top
		AddItem(n.pages, 0, 1, true)

	n.frame.SetBorder(true)

	app.SetInputCapture(n.handleKey)

	return n
}

// Root returns the primitive to pass to app.SetRoot.
func (n *Navigator) Root() tview.Primitive {
	return n.frame
}

// Queue runs f on the UI goroutine and redraws; safe from any goroutine.
func (n *Navigator) Queue(f func()) {
	n.app.QueueUpdateDraw(f)
}

// OnNamespaceChange sets f to receive the innermost viewed namespace ("" if none) on every screen change.
func (n *Navigator) OnNamespaceChange(f func(string)) {
	n.onNamespace = f
}

// SetFocus moves keyboard focus to p (UI goroutine only).
func (n *Navigator) SetFocus(p tview.Primitive) {
	n.app.SetFocus(p)
}

// Push shows s on top of the stack and focuses its first panel (UI goroutine only).
func (n *Navigator) Push(s *Screen) {

	if top := n.top(); top != nil {
		top.lastFocus = n.app.GetFocus()
	}

	s.page = fmt.Sprintf("screen-%d", len(n.stack))
	n.stack = append(n.stack, s)
	n.pages.AddAndSwitchToPage(s.page, s.View, true)

	if len(s.Focus) > 0 {
		n.app.SetFocus(s.Focus[0])
	}

	n.refreshChrome()
}

// Pop closes the top screen and restores the previous one; the first screen is never popped.
func (n *Navigator) Pop() {

	if len(n.stack) < 2 {
		return
	}

	closing := n.top()
	n.stack = n.stack[:len(n.stack)-1]
	n.pages.RemovePage(closing.page)

	if closing.OnClose != nil {
		closing.OnClose()
	}

	prev := n.top()
	n.pages.SwitchToPage(prev.page)
	if prev.lastFocus != nil {
		n.app.SetFocus(prev.lastFocus)
	}

	n.refreshChrome()
}

// top returns the current screen, or nil if the stack is empty.
func (n *Navigator) top() *Screen {
	if len(n.stack) == 0 {
		return nil
	}
	return n.stack[len(n.stack)-1]
}

// refreshChrome updates the breadcrumb title and Keys box for the current screen.
func (n *Navigator) refreshChrome() {

	crumbs := []string{"K8UI"}
	namespace := ""
	for _, s := range n.stack {
		if s.Name != "" {
			crumbs = append(crumbs, s.Name)
		}
		if s.Namespace != "" {
			namespace = s.Namespace
		}
	}
	n.frame.SetTitle(" " + tview.Escape(strings.Join(crumbs, " › ")) + " ")

	if n.onNamespace != nil {
		n.onNamespace(namespace)
	}

	if top := n.top(); top != nil {
		n.keys.SetText(top.Keys)
	}
}

// handleKey implements the global keys: Tab/Shift+Tab, Esc and q.
func (n *Navigator) handleKey(event *tcell.EventKey) *tcell.EventKey {

	top := n.top()
	if top == nil {
		return event
	}

	switch event.Key() {
	case tcell.KeyTab, tcell.KeyBacktab:
		if len(top.Focus) == 0 {
			return nil
		}
		step := 1
		if event.Key() == tcell.KeyBacktab {
			step = -1
		}
		n.app.SetFocus(nextFocus(top.Focus, n.app.GetFocus(), step))
		return nil
	case tcell.KeyEsc:
		n.Pop()
		return nil
	}

	switch event.Rune() {
	case 'q', 'Q':
		n.app.Stop()
		return nil
	}

	return event
}

// nextFocus returns the primitive step positions from current in order, wrapping around.
func nextFocus(order []tview.Primitive, current tview.Primitive, step int) tview.Primitive {
	idx := 0
	for i, p := range order {
		if p == current {
			idx = i
			break
		}
	}
	return order[(idx+step+len(order))%len(order)]
}
