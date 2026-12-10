package tui

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/clipboard"
	"github.com/Anondo/k8ui/internal/ui/filter"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

const (
	secretMask       = "••••••••" // fixed width, so the mask doesn't hint at the value's length
	secretPreviewLen = 80         // runes of a revealed value shown in the table
)

// dataSource describes what a data screen shows and how it loads it.
type dataSource struct {
	label     string // "Secret" or "ConfigMap"
	sensitive bool   // masked by default, with a revealed-count warning
	load      func(ctx context.Context, namespace, name string) (*domain.KeyData, error)
}

// dataView holds the data screen state; fields are only touched on the UI goroutine.
type dataView struct {
	n         *nav.Navigator
	src       dataSource
	name      string
	table     *tview.Table
	value     *tview.TextView
	data      *domain.KeyData
	revealed  map[string]bool // explicit per-key choices; missing keys use the source default
	shownKey  string          // key whose value the pane shows, to keep its scroll across re-renders
	errorText string
	stale     string             // deleted marker while the shown values are from an earlier load
	reason    string             // why the last refresh failed, while the shown values are from an earlier load
	frame     *titleFrame        // fits the table title, with any reason, to its width
	filter    *filter.List       // / narrows the keys
	rows      []domain.DataEntry // the entries listed: all, or those the filter matches
}

// SecretScreen shows a secret's decoded values, masked until revealed; nothing is kept after it closes.
func SecretScreen(n *nav.Navigator, d Deps, namespace, name string) *nav.Screen {
	return dataScreen(n, dataSource{label: "Secret", sensitive: true, load: d.Data.Secret}, namespace, name)
}

// ConfigMapScreen shows a configmap's values; they're visible by default but can be hidden like a secret's.
func ConfigMapScreen(n *nav.Navigator, d Deps, namespace, name string) *nav.Screen {
	return dataScreen(n, dataSource{label: "ConfigMap", load: d.Data.ConfigMap}, namespace, name)
}

// dataScreen builds the key/value screen shared by Secrets and ConfigMaps.
func dataScreen(n *nav.Navigator, src dataSource, namespace, name string) *nav.Screen {

	ctx, cancel := context.WithCancel(context.Background())

	s := &dataView{
		n:        n,
		src:      src,
		name:     name,
		revealed: map[string]bool{},
		table:    newSelectableTable(),
		value: tview.NewTextView().
			SetDynamicColors(true).
			SetWrap(true).
			SetScrollable(true),
	}

	s.table.SetBorder(true)
	s.frame = newTitleFrame(s.table.Box)
	s.frame.AddItem(s.table, 0, 1, true)
	s.value.SetBorder(true)

	s.table.SetSelectionChangedFunc(func(row, column int) { s.renderValue() })
	s.table.SetSelectedFunc(func(row, column int) {
		if e, ok := s.selected(); ok {
			s.revealed[e.Key] = !s.isRevealed(e.Key)
			s.render()
		}
	})
	s.filter = filter.NewList(s.frame.Flex, s.table, n.SetFocus, s.render)
	s.table.SetInputCapture(s.filter.Keys(s.handleKey))
	s.value.SetInputCapture(s.handleKey)

	s.render()

	var g guard
	var rc *reconnector // retries a failed refresh; set below

	refresh := func(manual bool) {

		if !g.start(trackIf(n, manual)) {
			return
		}

		go func() {

			reqCtx, reqCancel := context.WithTimeout(ctx, requestTimeout)
			kd, err := src.load(reqCtx, namespace, name)
			reqCancel()

			n.Queue(func() {
				g.finish(loadErr(ctx, err))

				if err != nil {
					if ctx.Err() != nil {
						return
					}
					if apierrors.IsNotFound(err) {
						rc.done()
					} else {
						rc.failed()
					}
					// Keep showing the last good values, marked stale (the title keeps the marker across re-renders).
					if s.data == nil {
						s.errorText = errorText("failed to load "+strings.ToLower(src.label), err)
					} else {
						notifyGone(n, strings.ToLower(src.label)+"/"+name, s.stale, err, manual)
						s.stale, s.reason = staleMarker(err)
					}
					s.render()
					return
				}

				rc.done()
				s.stale, s.reason = "", ""

				// Unchanged data: skip re-rendering so the value pane keeps its scroll position.
				if s.data != nil && sameData(s.data, kd) {
					s.frame.setTitle(s.title(), s.reason)
					return
				}

				s.data = kd
				s.errorText = ""
				s.render()
			})
		}()
	}

	refresh(false)

	view := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(s.frame, 0, 2, true).
		AddItem(s.value, 0, 3, false)

	rc = newReconnector(n, ctx, func() { refresh(false) })
	rc.screen = &nav.Screen{
		Name:      strings.ToLower(src.label) + " " + name,
		Namespace: namespace,
		View:      view,
		Focus:     []tview.Primitive{s.table, s.value},
		Keys:      dataKeys,
		Help:      dataHelp,
		Refresh:   refresh,
		OnEsc:     func() bool { return s.table.HasFocus() && s.filter.Clear() },
		OnClose: func() {
			cancel()
			// Drop decoded values as soon as the screen closes.
			s.data = nil
			s.rows = nil
			s.revealed = nil
		},
	}
	return rc.screen
}

// handleKey implements x (reveal/hide all) and c (copy) on both panels.
func (s *dataView) handleKey(event *tcell.EventKey) *tcell.EventKey {

	if event.Key() != tcell.KeyRune {
		return event
	}

	switch event.Rune() {
	case 'x':
		s.toggleAll()
		return nil
	case 'c':
		s.copySelected()
		return nil
	}

	return event
}

// toggleAll reveals every listed key if any of them is hidden, otherwise hides them all; a filter's hidden keys are left alone.
func (s *dataView) toggleAll() {

	if s.data == nil {
		return
	}

	reveal := false
	for _, e := range s.rows {
		reveal = reveal || !s.isRevealed(e.Key)
	}
	for _, e := range s.rows {
		s.revealed[e.Key] = reveal
	}

	s.render()
}

// copySelected copies the selected value (even while masked) and reports the result in the title.
func (s *dataView) copySelected() {

	e, ok := s.selected()
	if !ok {
		return
	}

	key, value := e.Key, e.Value

	go func() {
		err := clipboard.Copy(value)
		s.n.Queue(func() {
			if err != nil {
				s.n.Notify("[bad]⚠ copy failed: " + tview.Escape(err.Error()) + "[-]")
				return
			}
			s.n.Notify("[good]✓ copied " + tview.Escape(key) + "[-]")
		})
	}()
}

// render redraws the key table (keeping the selected key) and the value pane.
func (s *dataView) render() {

	prev, hadPrev := s.selected()

	s.rows = nil
	if s.data != nil {
		for _, e := range s.data.Entries {
			if s.filter.Matches(e.Key) {
				s.rows = append(s.rows, e)
			}
		}
	}

	s.table.Clear()
	s.frame.setTitle(s.title(), s.reason)

	if s.data == nil {
		msg := s.errorText
		if msg == "" {
			msg = "[warn]loading...[-]"
		}
		s.table.SetCell(0, 0, newCell(msg, tcell.StyleDefault).SetSelectable(false))
		setRowsSelectable(s.table, false)
		s.renderValue()
		return
	}

	bold := tcell.StyleDefault.Bold(true)
	s.table.SetCell(0, 0, newCell("KEY", bold).SetSelectable(false))
	s.table.SetCell(0, 1, newCell("SIZE", bold).SetSelectable(false).SetExpansion(0))
	s.table.SetCell(0, 2, newCell("VALUE", bold).SetSelectable(false).SetExpansion(3))

	if len(s.data.Entries) == 0 {
		s.table.SetCell(1, 0, newCell("[muted]"+strings.ToLower(s.src.label)+" has no data[-]", tcell.StyleDefault).SetSelectable(false))
		setRowsSelectable(s.table, false)
		s.renderValue()
		return
	}

	selectRow := 1
	for i, e := range s.rows {

		row := i + 1
		if hadPrev && e.Key == prev.Key {
			selectRow = row
		}

		val := "[muted]" + secretMask + "[-]"
		if s.isRevealed(e.Key) {
			val = previewValue(e.Value)
		}

		s.table.SetCell(row, 0, newCell(tview.Escape(e.Key), tcell.StyleDefault))
		s.table.SetCell(row, 1, newCell(formatBytes(int64(len(e.Value))), tcell.StyleDefault).SetExpansion(0))
		s.table.SetCell(row, 2, newCell(val, tcell.StyleDefault).SetExpansion(3))
	}

	setRowsSelectable(s.table, true)
	// tview pins a table to its end once its rows fit, which hid the selection when more keys came: keep the offset instead.
	if hadPrev {
		row, _ := s.table.GetOffset()
		s.table.SetOffset(row, 0)
	} else {
		s.table.ScrollToBeginning()
	}
	s.table.Select(selectRow, 0)
	s.renderValue()
}

// renderValue shows the selected key's full value, masked unless revealed.
func (s *dataView) renderValue() {

	e, ok := s.selected()
	if !ok {
		s.shownKey = ""
		s.value.SetTitle(" Value ")
		s.value.SetText("")
		return
	}

	row, col := s.value.GetScrollOffset()

	s.value.SetTitle(" Value: " + tview.Escape(e.Key) + " ")

	switch {
	case !s.isRevealed(e.Key):
		s.value.SetText(fmt.Sprintf("[muted]%s (%d bytes): Enter to reveal, c to copy without revealing[-]", secretMask, len(e.Value)))
	case isBinary(e.Value):
		s.value.SetText(fmt.Sprintf("[muted]binary data (%d bytes): c copies the raw bytes[-]", len(e.Value)))
	default:
		s.value.SetText(tview.Escape(string(e.Value)))
	}

	// Same key re-rendered (e.g. reveal toggled): keep the reading position; new key: start at the top.
	if e.Key == s.shownKey {
		s.value.ScrollTo(row, col)
	} else {
		s.value.ScrollToBeginning()
	}
	s.shownKey = e.Key
}

// selected returns the entry on the selected row, if any.
func (s *dataView) selected() (domain.DataEntry, bool) {

	if s.data == nil {
		return domain.DataEntry{}, false
	}

	row, _ := s.table.GetSelection()
	if row < 1 || row > len(s.rows) {
		return domain.DataEntry{}, false
	}

	return s.rows[row-1], true
}

// revealedCount returns how many keys are currently revealed.
func (s *dataView) revealedCount() int {

	if s.data == nil {
		return 0
	}

	count := 0
	for _, e := range s.data.Entries {
		if s.isRevealed(e.Key) {
			count++
		}
	}
	return count
}

// isRevealed reports whether key's value is shown: an explicit choice, else the source default.
func (s *dataView) isRevealed(key string) bool {
	if v, ok := s.revealed[key]; ok {
		return v
	}
	return !s.src.sensitive
}

// title shows the name, secret type and, for sensitive data, a warning when values are revealed.
func (s *dataView) title() string {

	title := " " + s.src.label + ": " + tview.Escape(s.name)
	if s.data != nil && s.data.Type != "" {
		title += " (" + tview.Escape(s.data.Type) + ")"
	}
	if c := s.revealedCount(); c > 0 && s.src.sensitive {
		title += fmt.Sprintf(" · [warn]%d revealed[-]", c)
	}
	if s.stale != "" {
		title += " " + s.stale
	}
	title += " "

	if s.data == nil {
		return title
	}
	return s.filter.Title(title, len(s.rows), len(s.data.Entries))
}

// previewValue renders a revealed value on one table line: first line, truncated.
func previewValue(v []byte) string {

	if isBinary(v) {
		return "[muted]binary data[-]"
	}

	text := string(v)
	more := false

	if i := strings.IndexAny(text, "\r\n"); i >= 0 {
		text, more = text[:i], true
	}
	if r := []rune(text); len(r) > secretPreviewLen {
		text, more = string(r[:secretPreviewLen]), true
	}

	out := tview.Escape(text)
	if more {
		out += "[muted]…[-]"
	}

	return out
}

// isBinary reports whether v isn't printable text (invalid UTF-8 or NUL bytes).
func isBinary(v []byte) bool {
	return !utf8.Valid(v) || bytes.IndexByte(v, 0) >= 0
}

// sameData reports whether two loads hold identical data.
func sameData(a, b *domain.KeyData) bool {

	if a.Type != b.Type || len(a.Entries) != len(b.Entries) {
		return false
	}

	for i := range a.Entries {
		if a.Entries[i].Key != b.Entries[i].Key || !bytes.Equal(a.Entries[i].Value, b.Entries[i].Value) {
			return false
		}
	}

	return true
}
