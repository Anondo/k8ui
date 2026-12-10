package tui

import (
	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// MainScreen builds the nodes/namespaces overview; Enter opens the selected node or namespace.
func MainScreen(n *nav.Navigator, d Deps) *nav.Screen {

	uc := d.Resources

	desc := NewDescribePane(uc, n)
	nodes := NewResourceTable(" Nodes (Enter to open) ", n.SetFocus)
	nodes.OnNotice(n.Notify)
	nss := NewResourceTable(" Namespaces (Enter to open) ", n.SetFocus)
	nss.OnNotice(n.Notify)

	nodes.OnChange(func(r domain.Row) { desc.Show(domain.KindNode, "", r.Name) })
	nodes.OnNone(func() { desc.SetMessage("No Resource Selected") })
	nodes.OnEnter(func(r domain.Row) { n.Push(NodeScreen(n, d, r.Name)) })
	nss.OnChange(func(r domain.Row) { desc.Show(domain.KindNamespace, "", r.Name) })
	nss.OnNone(func() { desc.SetMessage("No Resource Selected") })
	nss.OnEnter(func(r domain.Row) { n.Push(NamespaceScreen(n, d, r.Name)) })
	nodes.OnKey('y', func(r domain.Row) { n.Push(YAMLScreen(n, d, domain.KindNode, "", r.Name)) })
	nss.OnKey('y', func(r domain.Row) { n.Push(YAMLScreen(n, d, domain.KindNamespace, "", r.Name)) })
	nodes.OnKey('E', func(r domain.Row) { n.Push(EventsScreen(n, d, eventScope{kind: domain.KindNode, name: r.Name})) })
	nss.OnKey('E', func(r domain.Row) { n.Push(EventsScreen(n, d, eventScope{namespace: r.Name})) })

	// Both lists update live while the overview is shown (it's never closed, so it ends with the app).
	live := newLiveScreen(n, n.Context(), d)
	live.watch(uc, domain.KindNode, domain.Query{}, showIn(nodes, domain.KindNode, nil))
	live.watch(uc, domain.KindNamespace, domain.Query{}, ownNamespaceWhenDenied(nss, d.Namespace, showIn(nss, domain.KindNamespace, nil)))
	live.ages(nodes, nss)

	// a opens the node actions (cordon, drain) and editing; changes show up through the watches.
	bindActions(n, d, nodes, func() domain.Kind { return domain.KindNode }, nil)
	bindActions(n, d, nss, func() domain.Kind { return domain.KindNamespace }, nil)

	tables := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(nodes.Layout(), 0, 3, true).
		AddItem(nss.Layout(), 0, 2, false)

	view := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(tables, 0, 3, true).
		AddItem(desc.View(), 0, 2, false)

	return live.attach(&nav.Screen{
		View:  view,
		Focus: []tview.Primitive{nodes.View(), nss.View(), desc.View()},
		Keys:  mainKeys(d.Actions != nil),
		Help:  mainHelp(d.Actions != nil),
		Refresh: func(manual bool) {
			// The lists are live; r lists them again and reloads the description, and each poll retries a failed one.
			if manual {
				live.refresh()
				desc.Refresh()
			} else {
				desc.RetryFailed()
			}
		},
		OnEsc: func() bool { return clearFocusedFilter(nodes, nss) },
	})
}

// ownNamespaceWhenDenied wraps a Namespaces apply func: when namespaces may not be listed, it lists ns (from -n or the context) so Enter can still open it.
func ownNamespaceWhenDenied(t *ResourceTable, ns string, apply func(domain.ListUpdate)) func(domain.ListUpdate) {
	return func(u domain.ListUpdate) {
		if u.State != domain.WatchNoAccess || ns == "" {
			apply(u)
			return
		}
		t.SetData(&domain.Table{
			Headers: []string{"NAME", "NOTE"},
			Rows:    []domain.Row{{Name: ns, Cells: []string{ns, "you can't list namespaces; this one is from -n or your context"}}},
		})
	}
}
