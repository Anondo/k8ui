// Package cmdpanel shows the kubectl commands k8ui runs, newest at the bottom, like a SQL client's query log.
package cmdpanel

import (
	"context"
	"fmt"
	"time"

	"github.com/Anondo/k8ui/internal/cmdlog"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Height is the panel's rows, borders included.
const Height = 8

// errWidth caps how much of a failure's message the last column shows.
const errWidth = 40

// Panel lists a recorder's commands; it never takes focus, and the mouse wheel scrolls it.
type Panel struct {
	table *table
	rec   *cmdlog.Recorder
	dirty chan struct{}
}

// table fits the command column to the width it's drawn at, so the outcome column always shows.
type table struct {
	*tview.Table
}

// Draw caps the command column at what's left beside the time, mark and outcome columns, then draws.
func (t *table) Draw(screen tcell.Screen) {

	_, _, width, _ := t.GetInnerRect()

	outcomeW := 0
	for row := 0; row < t.GetRowCount(); row++ {
		if c := t.GetCell(row, 3); c != nil {
			outcomeW = max(outcomeW, tview.TaggedStringWidth(c.Text))
		}
	}

	// Time (8) and mark (1) columns, plus a gap after each column but the last.
	commandW := max(width-8-1-1-1-outcomeW-1, 10)
	for row := 0; row < t.GetRowCount(); row++ {
		if c := t.GetCell(row, 2); c != nil {
			c.SetMaxWidth(commandW)
		}
	}

	t.Table.Draw(screen)
}

// New returns the panel for rec; call Watch to keep it current.
func New(rec *cmdlog.Recorder) *Panel {

	p := &Panel{table: &table{tview.NewTable()}, rec: rec, dirty: make(chan struct{}, 1)}

	p.table.SetSelectable(false, false)
	p.table.SetBorder(true)

	// Clicks would focus the table and take the keys from the screen: only the wheel reaches it.
	p.table.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if action == tview.MouseScrollUp || action == tview.MouseScrollDown {
			return action, event
		}
		return tview.MouseConsumed, nil
	})

	p.Render()
	p.table.ScrollToEnd()

	return p
}

// Primitive is the panel to put on screen.
func (p *Panel) Primitive() tview.Primitive {
	return p.table
}

// Watch re-renders the panel through queue after recorder changes, until ctx ends; run it on its own goroutine.
func (p *Panel) Watch(ctx context.Context, queue func(func())) {

	// Changes can come from the UI goroutine (e.g. a shell starting), so only flag them here.
	unsubscribe := p.rec.Subscribe(func() {
		select {
		case p.dirty <- struct{}{}:
		default:
		}
	})
	defer unsubscribe()

	for {
		select {
		case <-ctx.Done():
			return
		case <-p.dirty:
			queue(p.Render)
		}
	}
}

// Render redraws the rows from the recorder, keeping the scroll position (UI goroutine only).
func (p *Panel) Render() {

	entries := p.rec.Entries()

	p.table.Clear()
	commands := 0
	for row, e := range entries {

		p.table.SetCell(row, 0, cell("[muted]"+e.Start.Format("15:04:05")+"[-]"))

		if e.Status == cmdlog.Note {
			p.table.SetCell(row, 1, cell(""))
			p.table.SetCell(row, 2, cell("[muted]# "+tview.Escape(e.Command)+"[-]").SetExpansion(1))
			p.table.SetCell(row, 3, cell(""))
			continue
		}
		commands++

		command := tview.Escape(e.Command)
		if e.Count > 1 {
			command += fmt.Sprintf(" [muted]×%d[-]", e.Count)
		}

		p.table.SetCell(row, 1, cell(mark(e.Status)))
		p.table.SetCell(row, 2, cell(command).SetExpansion(1))
		p.table.SetCell(row, 3, cell(outcome(e)).SetAlign(tview.AlignRight))
	}

	p.table.SetTitle(fmt.Sprintf(" kubectl · %d commands · H to hide ", commands))
}

// cell is a plain, unselectable table cell.
func cell(text string) *tview.TableCell {
	return tview.NewTableCell(text).SetSelectable(false)
}

// mark is a command's status symbol.
func mark(s cmdlog.Status) string {
	switch s {
	case cmdlog.Running:
		return "[good]●[-]"
	case cmdlog.Done:
		return "[good]✓[-]"
	case cmdlog.Failed:
		return "[bad]✗[-]"
	default:
		return "[muted]■[-]"
	}
}

// outcome is the last column: how long it took, that it's running, or why it failed.
func outcome(e cmdlog.Entry) string {
	switch e.Status {
	case cmdlog.Running:
		if e.Long {
			return "[good]running[-]"
		}
		return "[warn]…[-]"
	case cmdlog.Failed:
		return "[bad]" + tview.Escape(shorten(e.Err, errWidth)) + "[-]"
	case cmdlog.Stopped:
		return "[muted]stopped after " + duration(e.Took) + "[-]"
	default:
		return "[muted]" + duration(e.Took) + "[-]"
	}
}

// shorten cuts s to at most n runes, marking the cut with "…".
func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// duration is short and rounded: 38ms, 1.2s, 1m02s, 2h05m.
func duration(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.1fs", d.Seconds())
	case d < time.Hour:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	default:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
}
