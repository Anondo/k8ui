package tui

import (
	"fmt"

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

	width := 44
	current := 0
	for i, ctx := range contexts {

		name := ctx.Name
		main := "  " + tview.Escape(name)
		if ctx.Current {
			main = "[green]● " + tview.Escape(name) + " (current)[-]"
			current = i
		}

		ns := ctx.Namespace
		if ns == "" {
			ns = "default"
		}
		detail := fmt.Sprintf("    cluster %s · user %s · namespace %s", ctx.Cluster, ctx.User, ns)
		if w := len(detail) + 4; w > width {
			width = w
		}

		isCurrent := ctx.Current
		list.AddItem(main, tview.Escape(detail), 0, func() {
			n.CloseModal()
			if !isCurrent {
				onPick(name)
			}
		})
	}
	list.SetCurrentItem(current)

	title := " Switch context · Enter to switch, Esc to cancel "
	if warning != "" {
		title = " Switch context · " + warning + " "
		if w := tview.TaggedStringWidth(title) + 4; w > width {
			width = w
		}
	}
	list.
		SetBorder(true).
		SetTitle(title)

	n.ShowModal(nav.Centered(list, width, len(contexts)*2+2), list)
}
