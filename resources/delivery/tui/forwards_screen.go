package tui

import (
	"fmt"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/filter"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// ForwardsScreenName is the breadcrumb label of the Port-forwards screen.
const ForwardsScreenName = "port-forwards"

// ForwardsScreen lists all port-forwards with their state; d stops the selected one and / filters them.
func ForwardsScreen(n *nav.Navigator, d Deps) *nav.Screen {

	table := newSelectableTable()
	table.SetBorder(true)
	host := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(table, 0, 1, true)

	detail := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true)
	detail.
		SetBorder(true).
		SetTitle(" Details ")

	var shown []domain.Forward // the forwards listed: all, or those the filter matches (UI goroutine only)
	var f *filter.List         // / narrows the forwards; set below

	// showDetail writes the selected forward's full state, including untruncated errors.
	showDetail := func() {
		row, _ := table.GetSelection()
		if row < 1 || row > len(shown) {
			detail.SetText("")
			return
		}
		fw := shown[row-1]
		text := fmt.Sprintf("Local:    localhost:%d\nTarget:   %s\nPod:      %s:%d\nStatus:   %s\nStarted:  %s (%s ago)\n",
			fw.LocalPort, tview.Escape(fw.Namespace+"/"+fw.Target()), tview.Escape(fw.Pod), fw.PodPort,
			forwardStatusText(domain.Forward{Status: fw.Status}), fw.Started.Format("15:04:05"), sinceText(fw.Started))
		if fw.Err != "" {
			text += "Error:    [bad]" + tview.Escape(fw.Err) + "[-]\n"
		}
		detail.SetText(text)
	}

	table.SetSelectionChangedFunc(func(row, column int) { showDetail() })

	render := func() {

		prevID := 0
		if row, _ := table.GetSelection(); row >= 1 && row <= len(shown) {
			prevID = shown[row-1].ID
		}

		all := d.Forwards.List()
		shown = nil
		for _, fw := range all {
			if f.Matches(fmt.Sprintf("localhost:%d", fw.LocalPort), fw.Namespace+"/"+fw.Target(), fmt.Sprintf("%s:%d", fw.Pod, fw.PodPort), string(fw.Status), fw.Err) {
				shown = append(shown, fw)
			}
		}

		table.Clear()
		table.SetTitle(f.Title(" Port-forwards ", len(shown), len(all)))
		bold := tcell.StyleDefault.Bold(true)
		for col, h := range []string{"LOCAL", "TARGET", "POD", "STATUS", "SINCE"} {
			table.SetCell(0, col, newCell(h, bold).SetSelectable(false))
		}

		if len(shown) == 0 {
			msg := "[muted]no port-forwards: press f on a pod or service[-]"
			if len(all) > 0 {
				msg = "[muted]nothing matches · Esc clears the filter[-]"
			}
			table.SetCell(1, 0, newCell(msg, tcell.StyleDefault).SetSelectable(false))
			setRowsSelectable(table, false)
			showDetail()
			return
		}

		selectRow := 1
		for i, fw := range shown {

			row := i + 1
			if fw.ID == prevID {
				selectRow = row
			}

			pod := "[muted]resolving...[-]"
			if fw.Pod != "" {
				pod = tview.Escape(fmt.Sprintf("%s:%d", fw.Pod, fw.PodPort))
			}

			table.SetCell(row, 0, newCell(fmt.Sprintf("localhost:%d", fw.LocalPort), tcell.StyleDefault))
			table.SetCell(row, 1, newCell(tview.Escape(fw.Namespace+"/"+fw.Target()), tcell.StyleDefault))
			table.SetCell(row, 2, newCell(pod, tcell.StyleDefault))
			table.SetCell(row, 3, newCell(forwardStatusText(fw), tcell.StyleDefault).SetExpansion(3))
			table.SetCell(row, 4, newCell(sinceText(fw.Started), tcell.StyleDefault))
		}

		setRowsSelectable(table, true)
		table.Select(selectRow, 0)
		showDetail()
	}

	f = filter.NewList(host, table, n.SetFocus, render)
	table.SetInputCapture(f.Keys(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyRune && event.Rune() == 'd' {
			if row, _ := table.GetSelection(); row >= 1 && row <= len(shown) {
				d.Forwards.Stop(shown[row-1].ID)
			}
			return nil
		}
		return event
	}))

	unsubscribe := d.Forwards.Subscribe(func(domain.Forward) { n.Queue(render) })

	render()

	view := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(host, 0, 3, true).
		AddItem(detail, 9, 0, false)

	return &nav.Screen{
		Name:    ForwardsScreenName,
		View:    view,
		Focus:   []tview.Primitive{table},
		Keys:    forwardsKeys,
		Help:    forwardsHelp,
		Refresh: func(bool) { render() }, // keeps SINCE current
		OnEsc:   func() bool { return table.HasFocus() && f.Clear() },
		OnClose: unsubscribe,
	}
}

// forwardStatusText colours a forward's state and appends its error, if any.
func forwardStatusText(f domain.Forward) string {

	var text string
	switch f.Status {
	case domain.ForwardActive:
		text = "[good]active[-]"
	case domain.ForwardStarting:
		text = "[warn]starting[-]"
	default:
		text = "[bad]" + string(f.Status) + "[-]"
	}

	if f.Err != "" {
		text += " [muted]" + tview.Escape(f.Err) + "[-]"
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

	ShowForwardsBadge(n, d)

	target := tview.Escape(f.Target())

	switch {
	case f.Removed:
		n.Notify(fmt.Sprintf("[muted]⇄ stopped localhost:%d → %s[-]", f.LocalPort, target))
	case f.Status == domain.ForwardActive && f.Err == "":
		n.Notify(fmt.Sprintf("[good]✓ forwarding localhost:%d → %s[-]", f.LocalPort, target))
	case f.Status == domain.ForwardFailed, f.Status == domain.ForwardClosed:
		n.Notify(fmt.Sprintf("[bad]⚠ port-forward localhost:%d %s: %s[-]", f.LocalPort, f.Status, tview.Escape(f.Err)))
	}
}

// ShowForwardsBadge puts the count of running port-forwards in the title, or clears it (UI goroutine only).
func ShowForwardsBadge(n *nav.Navigator, d Deps) {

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
		n.SetBadge("[good]⇄ 1 forward[-]")
	default:
		n.SetBadge(fmt.Sprintf("[good]⇄ %d forwards[-]", running))
	}
}
