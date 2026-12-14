package nav

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Anondo/k8ui/internal/ui/theme"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Screen is one page in the navigation stack.
type Screen struct {
	Name      string            // breadcrumb label
	Namespace string            // namespace being viewed, "" if none
	View      tview.Primitive   // screen content
	Focus     []tview.Primitive // Tab order; the first gets focus when pushed
	Keys      string            // essentials for the Keys box
	Help      string            // full key reference for the ? popup (global keys are appended)
	OnClose   func()            // optional cleanup when popped
	Refresh   func(manual bool) // optional reload; manual is true for the r key
	OnEsc     func() bool       // optional; returns true when it handled Esc (e.g. cleared a filter), so the screen stays
	OnHide    func()            // optional; another screen now covers this one (e.g. stop watching)
	OnShow    func()            // optional; this screen is visible again after being covered
	Tag       string            // optional; tells screens of one sort apart, e.g. resource type lists
	Details   tview.Primitive   // optional; the description panel, which ShowDetails hides on every screen (the screen's layout sizes it)

	lastFocus tview.Primitive // restored when returning to this screen
	page      string
	live      string // pre-formatted live status for the title, set with SetLive
}

// Navigator owns the app frame: header row, screen stack, breadcrumb and global keys.
type Navigator struct {
	app   *tview.Application
	frame *tview.Flex
	root  *frame // frame, colouring the focused panel's border as it draws

	keysText string    // the Keys box text, before styling
	hover    *hoverKey // the Keys box key under the mouse, nil for none

	pages *tview.Pages
	keys  *tview.TextView
	stack []*Screen

	onNamespace func(string)      // called with the viewed namespace when screens change
	onRefresh   func(manual bool) // called on every refresh, before the top screen's

	closed    chan struct{} // closed by Close; stops the refresh timer and unblocks Queue
	closeOnce sync.Once
	ctx       context.Context // cancelled by Close
	cancel    context.CancelFunc

	// Manual refresh status shown in the title (UI goroutine only).
	inflight int       // tracked loads still running
	failed   bool      // a load in the current round failed
	updated  time.Time // when the last round finished; zero hides the status
	round    int       // bumped per round, so an old round's clear timer is ignored

	notice    string // short message shown in the title (UI goroutine only)
	noticeSeq int    // bumped per notice, so an old notice's clear timer is ignored

	badge      string          // persistent title suffix, e.g. active port-forwards (UI goroutine only)
	mode       string          // persistent marker right after the breadcrumb, e.g. read-only (UI goroutine only)
	globalKeys map[rune]func() // extra global keys

	globalHelp string // global keys appended to every screen's help

	modal      tview.Primitive // open dialog, if any; it gets all keys except Esc
	modalFocus tview.Primitive // focus to restore when the dialog closes
	modalEsc   func()          // runs on Esc instead of closing the dialog, if set
	modalPanel tview.Primitive // the dialog's focused part, for the focus border

	focused tview.Primitive // the panel last drawn with the focus border colour

	dock       tview.Primitive // optional panel under the screens, e.g. the kubectl commands (see SetDock)
	dockHeight int
	dockShown  bool
	noDetails  bool // the screens' description panels are hidden (ShowDetails)
}

// HelpWidth is how many columns of help text fit in the ? popup without wrapping.
const HelpWidth = 70

// statusLinger is how long the finished-refresh status and notices stay in the title (a var so tests can shorten it).
var statusLinger = 3 * time.Second

// New builds the frame with header (e.g. cluster info) above the screen stack; interval > 0 auto-refreshes the top screen.
func New(app *tview.Application, header tview.Primitive, interval time.Duration) *Navigator {

	ctx, cancel := context.WithCancel(context.Background())

	n := &Navigator{
		ctx:    ctx,
		cancel: cancel,
		closed: make(chan struct{}),
		app:    app,
		pages:  tview.NewPages(),
		keys:   tview.NewTextView().SetDynamicColors(true),
	}

	n.keys.
		SetBorder(true).
		SetTitle(" Keys ")

	// Keys and their names can be clicked (see keyclick.go).
	n.keys.SetMouseCapture(n.keysMouse)

	top := &headerRow{Flex: tview.NewFlex().SetDirection(tview.FlexColumn), keys: n.keys}
	top.
		AddItem(header, 0, 1, false).
		AddItem(n.keys, 0, 0, false) // sized by headerRow.Draw

	n.frame = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(top, headerRows, 1, false). // ~fixed height row for top
		AddItem(n.pages, 0, 1, true)
	n.root = &frame{Flex: n.frame, n: n}

	n.frame.SetBorder(true)

	app.SetInputCapture(n.handleKey)

	if interval > 0 {
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-n.closed:
					return
				case <-ticker.C:
					n.Queue(func() { n.refreshTop(false) })
				}
			}
		}()
	}

	return n
}

// OnRefresh sets f to run on every refresh, automatic or manual, whatever screen is shown (e.g. to reload
// the header); it runs on the UI goroutine.
func (n *Navigator) OnRefresh(f func(manual bool)) {
	n.onRefresh = f
}

// refreshTop runs the OnRefresh hook and reloads the visible screen, if it supports refreshing (UI goroutine only).
func (n *Navigator) refreshTop(manual bool) {
	if n.onRefresh != nil {
		n.onRefresh(manual)
	}
	if top := n.top(); top != nil && top.Refresh != nil {
		top.Refresh(manual)
	}
}

// Root returns the primitive to pass to app.SetRoot.
func (n *Navigator) Root() tview.Primitive {
	return n.root
}

// frame draws the navigator, first giving the focused panel the theme's focus border.
type frame struct {
	*tview.Flex
	n *Navigator
}

// Draw colours the focused panel's border, fits the dock to the height, then draws the frame.
func (f *frame) Draw(screen tcell.Screen) {
	f.n.colorFocus(f.n.focusedPanel())
	if f.n.dockShown {
		_, _, _, h := f.GetInnerRect()
		f.ResizeItem(f.n.dock, dockRows(h, f.n.dockHeight), 0)
	}
	f.Flex.Draw(screen)
}

// headerRows is the height of the Cluster Info and Keys row.
const headerRows = 11

// minScreenRows is what the screens keep when the dock is open, so their lists still show rows.
const minScreenRows = 8

// dockRows is the dock's height inside a frame h rows tall: as asked, less what the screens need, but never under one line and its borders.
func dockRows(h, want int) int {
	return max(3, min(want, h-headerRows-minScreenRows))
}

// focusedPanel returns the dialog's or the top screen's panel that has focus, or nil; it asks the panels, since the app is locked while drawing.
func (n *Navigator) focusedPanel() tview.Primitive {

	candidates := []tview.Primitive{n.modalPanel}
	if top := n.top(); top != nil {
		candidates = append(candidates, top.Focus...)
	}

	for _, p := range candidates {
		if p != nil && p.HasFocus() {
			return p
		}
	}
	return nil
}

// Queue runs f on the UI goroutine and redraws, waiting until it has run; call it only from
// background goroutines, never from the UI goroutine itself (that would deadlock).
func (n *Navigator) Queue(f func()) {

	select {
	case <-n.closed:
		return // the app has stopped; nothing would run f
	default:
	}

	// Wait for f to run, or for Close (after which the app won't run it), so no caller hangs forever.
	done := make(chan struct{})
	go func() {
		n.app.QueueUpdateDraw(f)
		close(done)
	}()

	select {
	case <-done:
	case <-n.closed:
	}
}

// Close stops the refresh timer, cancels Context and releases goroutines waiting in Queue; call it once
// the app has stopped.
func (n *Navigator) Close() {
	n.closeOnce.Do(func() {
		n.cancel()
		close(n.closed)
	})
}

// Context is cancelled when the app stops (Close), e.g. on quitting or switching context. Long-running
// work, like watches, should derive from it so nothing keeps talking to the old cluster.
func (n *Navigator) Context() context.Context {
	return n.ctx
}

// SetLive sets screen s's live status, shown in the title while s is on top, e.g. a green "●"; "" hides it
// (UI goroutine only).
func (n *Navigator) SetLive(s *Screen, status string) {
	s.live = status
	n.renderTitle()
}

// Stop ends the app's event loop (Run returns); safe from any goroutine.
func (n *Navigator) Stop() {
	n.app.Stop()
}

// Track records a load started by a manual refresh for the title status; call the returned func once with its result (UI goroutine only).
func (n *Navigator) Track() func(error) {

	// A new round starts when nothing is in flight.
	if n.inflight == 0 {
		n.round++
		n.failed = false
		n.updated = time.Time{}
	}
	n.inflight++
	n.renderTitle()

	finished := false
	return func(err error) {
		if finished {
			return
		}
		finished = true

		n.inflight--
		if err != nil {
			n.failed = true
		}

		if n.inflight == 0 {
			n.updated = time.Now()

			// Clear the status after a while unless a newer round has started.
			round := n.round
			time.AfterFunc(statusLinger, func() {
				n.Queue(func() {
					if n.round == round && n.inflight == 0 {
						n.updated = time.Time{}
						n.renderTitle()
					}
				})
			})
		}

		n.renderTitle()
	}
}

// Notify shows a short, pre-formatted message in the title for a few seconds (UI goroutine only).
func (n *Navigator) Notify(msg string) {

	n.notice = msg
	n.noticeSeq++
	seq := n.noticeSeq
	n.renderTitle()

	time.AfterFunc(statusLinger, func() {
		n.Queue(func() {
			if n.noticeSeq == seq {
				n.notice = ""
				n.renderTitle()
			}
		})
	})
}

// BindKey adds a global key (ignored while a dialog is open); f runs on the UI goroutine.
func (n *Navigator) BindKey(key rune, f func()) {
	if n.globalKeys == nil {
		n.globalKeys = map[rune]func(){}
	}
	n.globalKeys[key] = f
}

// SetGlobalHelp sets the global key reference appended to every screen's ? help.
func (n *Navigator) SetGlobalHelp(help string) {
	n.globalHelp = help
}

// showHelp opens the ? popup for the current screen; Esc or ? closes it (UI goroutine only).
func (n *Navigator) showHelp() {

	top := n.top()
	if top == nil {
		return
	}

	text := top.Help
	if n.globalHelp != "" {
		if text != "" {
			text += "\n"
		}
		text += n.globalHelp
	}
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return
	}

	view := tview.NewTextView().
		SetDynamicColors(true).
		SetScrollable(true).
		SetWrap(true).
		SetText(text)

	title := "Keys"
	if top.Name != "" {
		title += ": " + top.Name
	}
	view.
		SetBorder(true).
		SetTitle(" " + tview.Escape(title) + " · Esc or ? to close ")

	view.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyRune && event.Rune() == '?' {
			n.CloseModal()
			return nil
		}
		return event
	})

	// Fit the text, within the space the screens get (it scrolls if it doesn't fit).
	lines := strings.Count(text, "\n") + 1
	h := lines + 2
	if _, _, _, ph := n.pages.GetRect(); ph > 4 && h > ph-2 {
		h = ph - 2
	}

	n.ShowModal(Centered(view, HelpWidth+2, h), view) // +2 for the border
}

// SetMode sets a persistent, pre-formatted marker right after the breadcrumb, where a narrow title can't cut it off; "" clears it (UI goroutine only).
func (n *Navigator) SetMode(mode string) {
	n.mode = mode
	n.renderTitle()
}

// SetBadge sets a persistent, pre-formatted title suffix; "" clears it (UI goroutine only).
func (n *Navigator) SetBadge(badge string) {
	n.badge = badge
	n.renderTitle()
}

// Top returns the current screen, or nil (UI goroutine only).
func (n *Navigator) Top() *Screen {
	return n.top()
}

// TopName returns the current screen's breadcrumb label.
func (n *Navigator) TopName() string {
	if top := n.top(); top != nil {
		return top.Name
	}
	return ""
}

// TopTag returns the current screen's Tag.
func (n *Navigator) TopTag() string {
	if top := n.top(); top != nil {
		return top.Tag
	}
	return ""
}

// Namespace returns the innermost namespace being viewed, "" if none.
func (n *Navigator) Namespace() string {
	namespace := ""
	for _, s := range n.stack {
		if s.Namespace != "" {
			namespace = s.Namespace
		}
	}
	return namespace
}

// ShowModal overlays p (e.g. a centred form) on the current screen and focuses focus; Esc closes it (UI goroutine only).
func (n *Navigator) ShowModal(p, focus tview.Primitive) {

	n.CloseModal()

	n.modal, n.modalPanel = p, focus
	n.modalFocus = n.app.GetFocus()
	n.modalEsc = nil
	n.pages.AddPage("modal", p, true, true)
	n.app.SetFocus(focus)
}

// Modal returns the open dialog, as given to ShowModal, or nil (UI goroutine only).
func (n *Navigator) Modal() tview.Primitive {
	return n.modal
}

// CloseModal removes the open dialog, if any, and restores focus (UI goroutine only).
func (n *Navigator) CloseModal() {

	if n.modal == nil {
		return
	}

	n.pages.RemovePage("modal")
	n.modal, n.modalPanel = nil, nil
	n.modalEsc = nil
	if n.modalFocus != nil {
		n.app.SetFocus(n.modalFocus)
	}
}

// DialogRoom returns the rows a dialog can use: the screen area's height as last drawn.
func (n *Navigator) DialogRoom() int {
	_, _, _, h := n.pages.GetRect()
	return h
}

// DialogWidth returns the columns a dialog can use: the screen area's width as last drawn (0 before the first draw).
func (n *Navigator) DialogWidth() int {
	_, _, w, _ := n.pages.GetRect()
	return w
}

// OnModalEsc makes Esc run f instead of closing the open dialog, until it closes (UI goroutine only).
func (n *Navigator) OnModalEsc(f func()) {
	n.modalEsc = f
}

// Centered returns p in a w×h box centred over whatever is behind it, shrunk to fit a smaller screen.
func Centered(p tview.Primitive, w, h int) tview.Primitive {
	column := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(p, h, 0, true).
		AddItem(nil, 0, 1, false)
	outer := tview.NewFlex().
		AddItem(nil, 0, 1, false).
		AddItem(column, w, 0, true).
		AddItem(nil, 0, 1, false)
	return &centered{Flex: outer, column: column, p: p, w: w, h: h}
}

// centered is Centered's layout; it sizes the box at draw time, since a box wider than the screen garbles it.
type centered struct {
	*tview.Flex
	column *tview.Flex
	p      tview.Primitive
	w, h   int
}

// Draw fits the box to the area it's given, then draws it.
func (c *centered) Draw(screen tcell.Screen) {
	_, _, width, height := c.GetRect()
	c.ResizeItem(c.column, min(c.w, width), 0)
	c.column.ResizeItem(c.p, min(c.h, height), 0)
	c.Flex.Draw(screen)
}

// SetDock sets an optional panel shown under the screens, height rows tall, hidden until ShowDock (UI goroutine only).
func (n *Navigator) SetDock(p tview.Primitive, height int) {
	n.ShowDock(false)
	n.dock, n.dockHeight = p, height
}

// ShowDock shows or hides the dock panel, if one is set (UI goroutine only).
func (n *Navigator) ShowDock(show bool) {
	if n.dock == nil || show == n.dockShown {
		return
	}
	n.dockShown = show
	if show {
		n.frame.AddItem(n.dock, n.dockHeight, 0, false)
	} else {
		n.frame.RemoveItem(n.dock)
	}
}

// DockShown reports whether the dock panel is showing.
func (n *Navigator) DockShown() bool {
	return n.dockShown
}

// ShowDetails shows or hides every screen's description panel, moving focus off it when it hides (UI goroutine only).
func (n *Navigator) ShowDetails(show bool) {
	n.noDetails = !show
	if top := n.top(); top != nil && !show && top.Details != nil && n.app.GetFocus() == top.Details && len(top.Focus) > 0 {
		n.app.SetFocus(top.Focus[0])
	}
}

// DetailsShown reports whether the screens' description panels show.
func (n *Navigator) DetailsShown() bool {
	return !n.noDetails
}

// focusable is s's Tab order, without its description panel while that's hidden.
func (n *Navigator) focusable(s *Screen) []tview.Primitive {
	if !n.noDetails || s.Details == nil {
		return s.Focus
	}
	var out []tview.Primitive
	for _, p := range s.Focus {
		if p != s.Details {
			out = append(out, p)
		}
	}
	return out
}

// OnNamespaceChange sets f to receive the innermost viewed namespace ("" if none) on every screen change.
func (n *Navigator) OnNamespaceChange(f func(string)) {
	n.onNamespace = f
}

// Suspend hands the terminal to f (e.g. an interactive shell) and restores the UI afterwards; it reports
// false if the terminal couldn't be released (UI goroutine only).
func (n *Navigator) Suspend(f func()) bool {
	return n.app.Suspend(f)
}

// SetFocus moves keyboard focus to p (UI goroutine only).
func (n *Navigator) SetFocus(p tview.Primitive) {
	n.app.SetFocus(p)
}

// Push shows s on top of the stack and focuses its first panel (UI goroutine only).
func (n *Navigator) Push(s *Screen) {

	if top := n.top(); top != nil {
		top.lastFocus = n.app.GetFocus()
		if top.OnHide != nil {
			top.OnHide()
		}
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
	switch {
	case prev.lastFocus != nil && (prev.lastFocus != prev.Details || !n.noDetails):
		n.app.SetFocus(prev.lastFocus)
	case len(prev.Focus) > 0:
		n.app.SetFocus(prev.Focus[0]) // its description panel had focus, and was hidden meanwhile
	}
	if prev.OnShow != nil {
		prev.OnShow()
	}

	n.refreshChrome()

	// Hidden screens don't auto-refresh, so catch up the one being revealed.
	n.refreshTop(false)
}

// top returns the current screen, or nil if the stack is empty.
func (n *Navigator) top() *Screen {
	if len(n.stack) == 0 {
		return nil
	}
	return n.stack[len(n.stack)-1]
}

// refreshChrome updates the title, viewed namespace and Keys box for the current screen.
func (n *Navigator) refreshChrome() {

	n.renderTitle()

	if n.onNamespace != nil {
		n.onNamespace(n.Namespace())
	}

	if top := n.top(); top != nil {
		n.setKeys(top.Keys)
	}
}

// renderTitle writes the breadcrumb plus any manual refresh status into the frame title.
func (n *Navigator) renderTitle() {

	crumbs := []string{"K8UI"}
	for _, s := range n.stack {
		if s.Name != "" {
			crumbs = append(crumbs, s.Name)
		}
	}

	title := " " + tview.Escape(strings.Join(crumbs, " › "))

	if n.mode != "" {
		title += " · " + n.mode
	}

	if top := n.top(); top != nil && top.live != "" {
		title += " · " + top.live
	}

	if n.badge != "" {
		title += " · " + n.badge
	}

	switch {
	case n.inflight > 0:
		title += " · [warn]⟳ refreshing…[-]"
	case n.notice != "":
		title += " · " + n.notice
	case n.updated.IsZero():
	case n.failed:
		title += " · [bad]⚠ refresh failed " + n.updated.Format("15:04:05") + "[-]"
	default:
		title += " · [good]✓ refreshed " + n.updated.Format("15:04:05") + "[-]"
	}

	n.frame.SetTitle(title + " ")
}

// headerRow lays out the header and the Keys box: the box is as wide as its longest line, at least 1/4 and at most 1/2 of the row.
type headerRow struct {
	*tview.Flex
	keys *tview.TextView
}

// Draw sizes the Keys box for its current text, then draws the row.
func (r *headerRow) Draw(screen tcell.Screen) {
	_, _, width, _ := r.GetRect()
	r.ResizeItem(r.keys, keysBoxWidth(r.keys.GetText(false), width), 0)
	r.Flex.Draw(screen)
}

// keysBoxWidth is how wide the Keys box is in a row of width columns for text: its longest line plus borders, between 1/4 and 1/2 of the row.
func keysBoxWidth(text string, width int) int {
	need := 0
	for _, line := range strings.Split(text, "\n") {
		need = max(need, tview.TaggedStringWidth(line))
	}
	return min(max(need+2, width/4), width/2)
}

// bordered is a primitive whose border colour can be read and set (every tview Box).
type bordered interface {
	GetBorderColor() tcell.Color
	SetBorderColor(tcell.Color) *tview.Box
}

// colorFocus gives the newly focused panel the theme's focus border, and the previous one its plain border back; custom borders (e.g. a red danger dialog) are left alone.
func (n *Navigator) colorFocus(focus tview.Primitive) {

	if focus == n.focused {
		return
	}
	t := theme.Current()

	if b, ok := n.focused.(bordered); ok && b.GetBorderColor() == t.FocusBorder {
		b.SetBorderColor(t.Border)
	}
	if b, ok := focus.(bordered); ok && b.GetBorderColor() == t.Border {
		b.SetBorderColor(t.FocusBorder)
	}
	n.focused = focus
}

// handleKey implements the global keys: Tab/Shift+Tab, Esc, r and q, plus keys added with BindKey.
func (n *Navigator) handleKey(event *tcell.EventKey) *tcell.EventKey {

	top := n.top()
	if top == nil {
		return event
	}

	// An open dialog gets every key (so typing works); Esc closes it, unless it handles Esc itself.
	if n.modal != nil {
		if event.Key() == tcell.KeyEsc && n.modalEsc != nil {
			n.modalEsc()
			return nil
		}
		if event.Key() == tcell.KeyEsc {
			n.CloseModal()
			return nil
		}
		return event
	}

	// A focused text field (e.g. a table filter) gets every key, so typing "q" or "K" doesn't quit or switch context.
	if _, typing := n.app.GetFocus().(*tview.InputField); typing {
		return event
	}

	switch event.Key() {
	case tcell.KeyTab, tcell.KeyBacktab:
		order := n.focusable(top)
		if len(order) == 0 {
			return nil
		}
		step := 1
		if event.Key() == tcell.KeyBacktab {
			step = -1
		}
		n.app.SetFocus(nextFocus(order, n.app.GetFocus(), step))
		return nil
	case tcell.KeyEsc:
		if top.OnEsc == nil || !top.OnEsc() {
			n.Pop()
		}
		return nil
	}

	switch event.Rune() {
	case '?':
		n.showHelp()
		return nil
	case 'r':
		n.refreshTop(true)
		return nil
	case 'q', 'Q':
		n.app.Stop()
		return nil
	}

	if f, ok := n.globalKeys[event.Rune()]; ok && event.Key() == tcell.KeyRune {
		f()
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
