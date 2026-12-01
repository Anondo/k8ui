package tui

import (
	"context"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// MainScreen builds the nodes/namespaces overview; Enter opens the selected node or namespace.
func MainScreen(n *nav.Navigator, d Deps) *nav.Screen {

	uc := d.Resources

	ctx := context.Background()

	desc := NewDescribePane(uc, n)
	nodes := NewResourceTable(" Nodes (Enter to open) ", n.SetFocus)
	nss := NewResourceTable(" Namespaces (Enter to open) ", n.SetFocus)

	nodes.OnChange(func(r domain.Row) { desc.Show(domain.KindNode, "", r.Name) })
	nodes.OnEnter(func(r domain.Row) { n.Push(NodeScreen(n, d, r.Name)) })
	nss.OnChange(func(r domain.Row) { desc.Show(domain.KindNamespace, "", r.Name) })
	nss.OnEnter(func(r domain.Row) { n.Push(NamespaceScreen(n, d, r.Name)) })
	nodes.OnKey('y', func(r domain.Row) { n.Push(YAMLScreen(n, d, domain.KindNode, "", r.Name)) })
	nss.OnKey('y', func(r domain.Row) { n.Push(YAMLScreen(n, d, domain.KindNamespace, "", r.Name)) })

	var nodesGuard, nssGuard guard

	refresh := func(manual bool) {
		loadTable(ctx, n, uc, domain.KindNode, domain.Query{}, nodes, &nodesGuard, manual, nil)
		loadTable(ctx, n, uc, domain.KindNamespace, domain.Query{}, nss, &nssGuard, manual, nil)
		if manual {
			desc.Refresh()
		}
	}

	refresh(false)

	// a opens the node actions (cordon, drain); namespaces have none.
	bindActions(n, d, nodes, func() domain.Kind { return domain.KindNode }, func() { refresh(false) })
	bindActions(n, d, nss, func() domain.Kind { return domain.KindNamespace }, func() { refresh(false) })

	tables := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(nodes.Layout(), 0, 3, true).
		AddItem(nss.Layout(), 0, 2, false)

	view := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(tables, 0, 3, true).
		AddItem(desc.View(), 0, 2, false)

	return &nav.Screen{
		View:    view,
		Focus:   []tview.Primitive{nodes.View(), nss.View(), desc.View()},
		Keys:    mainKeys(d.Actions != nil),
		Help:    mainHelp(d.Actions != nil),
		Refresh: refresh,
		OnEsc:   func() bool { return clearFocusedFilter(nodes, nss) },
	}
}

// loadTable starts fetching kind into t unless g says a load is running; manual loads show in the refresh status (UI goroutine only).
func loadTable(ctx context.Context, n *nav.Navigator, uc domain.ResourceUsecase, kind domain.Kind, query domain.Query, t *ResourceTable, g *guard, manual bool, onLoaded func(*domain.Table)) {

	if !g.start(trackIf(n, manual)) {
		return
	}

	go func() {

		reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
		defer cancel()

		data, err := uc.List(reqCtx, kind, query)

		n.Queue(func() {
			g.finish(loadErr(ctx, err))
			if err != nil {
				t.SetError(errorText("failed to load "+strings.ToLower(kind.Title), err))
				return
			}
			t.SetData(data)
			if onLoaded != nil {
				onLoaded(data)
			}
		})
	}()
}
