package tui

import (
	"fmt"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// ForwardsScreenName is the breadcrumb label of the Port-forwards screen.
const ForwardsScreenName = "port-forwards"

// forwardsKeys is the Keys box text for the Port-forwards screen.
const forwardsKeys = "" +
	"[yellow]Global[-]\n" +
	"  Esc / q   Back / Quit\n" +
	"[yellow]Port-forwards[-]\n" +
	"  ↑/↓       Select (details below)\n" +
	"  d         Stop / remove\n" +
	"\n" +
	"[gray]Forwards keep running in the[-]\n" +
	"[gray]background; quitting stops them.[-]\n"

// ForwardsScreen lists all port-forwards with their state; d stops the selected one.
func ForwardsScreen(n *nav.Navigator, d Deps) *nav.Screen {

	table := tview.NewTable().
		SetBorders(false).
		SetSelectable(true, false)
	table.
		SetBorder(true).
		SetTitle(" Port-forwards ")

	detail := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true)
	detail.
		SetBorder(true).
		SetTitle(" Details ")

	var shown []domain.Forward // UI goroutine only

	// showDetail writes the selected forward's full state, including untruncated errors.
	showDetail := func() {
		row, _ := table.GetSelection()
		if row < 1 || row > len(shown) {
			detail.SetText("")
			return
		}
		f := shown[row-1]
		text := fmt.Sprintf("Local:    localhost:%d\nTarget:   %s\nPod:      %s:%d\nStatus:   %s\nStarted:  %s (%s ago)\n",
			f.LocalPort, tview.Escape(f.Namespace+"/"+f.Target()), tview.Escape(f.Pod), f.PodPort,
			forwardStatusText(domain.Forward{Status: f.Status}), f.Started.Format("15:04:05"), sinceText(f.Started))
		if f.Err != "" {
			text += "Error:    [red]" + tview.Escape(f.Err) + "[-]\n"
		}
		detail.SetText(text)
	}

	table.SetSelectionChangedFunc(func(row, column int) { showDetail() })

	render := func() {

		prevID := 0
		if row, _ := table.GetSelection(); row >= 1 && row <= len(shown) {
			prevID = shown[row-1].ID
		}

		shown = d.Forwards.List()

		table.Clear()
		bold := tcell.StyleDefault.Bold(true)
		for col, h := range []string{"LOCAL", "TARGET", "POD", "STATUS", "SINCE"} {
			table.SetCell(0, col, newCell(h, bold).SetSelectable(false))
		}

		if len(shown) == 0 {
			table.SetCell(1, 0, newCell("[gray]no port-forwards: press f on a pod or service[-]", tcell.StyleDefault).SetSelectable(false))
			showDetail()
			return
		}

		selectRow := 1
		for i, f := range shown {

			row := i + 1
			if f.ID == prevID {
				selectRow = row
			}

			pod := "[gray]resolving...[-]"
			if f.Pod != "" {
				pod = tview.Escape(fmt.Sprintf("%s:%d", f.Pod, f.PodPort))
			}

			table.SetCell(row, 0, newCell(fmt.Sprintf("localhost:%d", f.LocalPort), tcell.StyleDefault))
			table.SetCell(row, 1, newCell(tview.Escape(f.Namespace+"/"+f.Target()), tcell.StyleDefault))
			table.SetCell(row, 2, newCell(pod, tcell.StyleDefault))
			table.SetCell(row, 3, newCell(forwardStatusText(f), tcell.StyleDefault).SetExpansion(3))
			table.SetCell(row, 4, newCell(sinceText(f.Started), tcell.StyleDefault))
		}

		table.Select(selectRow, 0)
		showDetail()
	}

	table.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyRune && event.Rune() == 'd' {
			if row, _ := table.GetSelection(); row >= 1 && row <= len(shown) {
				d.Forwards.Stop(shown[row-1].ID)
			}
			return nil
		}
		return event
	})

	unsubscribe := d.Forwards.Subscribe(func(domain.Forward) { n.Queue(render) })

	render()

	view := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(table, 0, 3, true).
		AddItem(detail, 9, 0, false)

	return &nav.Screen{
		Name:    ForwardsScreenName,
		View:    view,
		Focus:   []tview.Primitive{table},
		Keys:    forwardsKeys,
		Refresh: func(bool) { render() }, // keeps SINCE current
		OnClose: unsubscribe,
	}
}

// forwardStatusText colours a forward's state and appends its error, if any.
func forwardStatusText(f domain.Forward) string {

	var text string
	switch f.Status {
	case domain.ForwardActive:
		text = "[green]active[-]"
	case domain.ForwardStarting:
		text = "[yellow]starting[-]"
	default:
		text = "[red]" + string(f.Status) + "[-]"
	}

	if f.Err != "" {
		text += " [gray]" + tview.Escape(f.Err) + "[-]"
	}

	return text
}

// sinceText renders how long ago t was, kubectl-age style.
func sinceText(t time.Time) string {

	d := time.Since(t).Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	default:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	}
}

// OnForwardEvent updates the title badge and notices for a forward change (UI goroutine only).
func OnForwardEvent(n *nav.Navigator, d Deps, f domain.Forward) {

	running := 0
	for _, x := range d.Forwards.List() {
		if x.Status == domain.ForwardActive || x.Status == domain.ForwardStarting {
			running++
		}
	}

	switch running {
	case 0:
		n.SetBadge("")
	case 1:
		n.SetBadge("[green]⇄ 1 forward[-]")
	default:
		n.SetBadge(fmt.Sprintf("[green]⇄ %d forwards[-]", running))
	}

	target := tview.Escape(f.Target())

	switch {
	case f.Removed:
		n.Notify(fmt.Sprintf("[gray]⇄ stopped localhost:%d → %s[-]", f.LocalPort, target))
	case f.Status == domain.ForwardActive && f.Err == "":
		n.Notify(fmt.Sprintf("[green]✓ forwarding localhost:%d → %s[-]", f.LocalPort, target))
	case f.Status == domain.ForwardFailed, f.Status == domain.ForwardClosed:
		n.Notify(fmt.Sprintf("[red]⚠ port-forward localhost:%d %s: %s[-]", f.LocalPort, f.Status, tview.Escape(f.Err)))
	}
}
