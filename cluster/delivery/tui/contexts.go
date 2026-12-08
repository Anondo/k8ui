package tui

import (
	"fmt"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/filter"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// ContextPicker lists the kubeconfig contexts in a dialog; onPick gets the chosen context unless it's the current one.
// warning (optional, pre-formatted) is shown in the title, e.g. that switching stops port-forwards (UI goroutine only).
func (c *Cluster) ContextPicker(n *nav.Navigator, warning string, onPick func(name string)) {

	contexts := c.clusterUsecase.Contexts()
	if len(contexts) == 0 {
		n.Notify("[red]⚠ no contexts in the kubeconfig[-]")
		return
	}

	list := tview.NewList()
	list.SetSecondaryTextColor(tview.Styles.TertiaryTextColor)
	host := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(list, 0, 1, true)

	width := 44
	for _, ctx := range contexts {
		if w := len(detail(ctx)) + 4; w > width {
			width = w
		}
	}

	title := " Switch context · Enter to switch, Esc to cancel "
	if warning != "" {
		title = " Switch context · " + warning + " "
		if w := tview.TaggedStringWidth(title) + 4; w > width {
			width = w
		}
	}
	list.SetBorder(true)

	// fill lists the contexts the / filter matches, the current one selected if it's listed.
	var f *filter.List
	fill := func() {
		list.Clear()
		shown, current := 0, -1
		for _, ctx := range contexts {

			if !f.Matches(ctx.Name, ctx.Cluster, ctx.User, ctx.Namespace) {
				continue
			}

			name := ctx.Name
			main := "  " + tview.Escape(name)
			if ctx.Current {
				main = "[green]● " + tview.Escape(name) + " (current)[-]"
				current = shown
			}

			isCurrent := ctx.Current
			list.AddItem(main, tview.Escape(detail(ctx)), 0, func() {
				n.CloseModal()
				if !isCurrent {
					onPick(name)
				}
			})
			shown++
		}
		if current >= 0 {
			list.SetCurrentItem(current)
		}
		list.SetTitle(f.Title(title, shown, len(contexts)))
	}
	f = filter.NewList(host, list, n.SetFocus, fill)
	list.SetInputCapture(f.Keys(nil))
	fill()

	n.ShowModal(nav.Centered(host, width, len(contexts)*2+3), list) // +1 row for the filter box

	// Esc leaves the filter box, then clears the filter, then closes the picker.
	n.OnModalEsc(func() {
		switch {
		case f.Editing():
			f.Clear()
			n.SetFocus(list)
		case f.Clear():
		default:
			n.CloseModal()
		}
	})
}

// detail is a context's second line: its cluster, user and namespace.
func detail(ctx domain.ContextInfo) string {
	ns := ctx.Namespace
	if ns == "" {
		ns = "default"
	}
	return fmt.Sprintf("    cluster %s · user %s · namespace %s", ctx.Cluster, ctx.User, ns)
}
