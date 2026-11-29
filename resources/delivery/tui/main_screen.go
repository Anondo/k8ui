package tui

import (
	"context"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// mainKeys is the Keys box text for the main screen.
const mainKeys = "" +
	"[yellow]Global[-]\n" +
	"  Tab/⇧Tab  Switch panel\n" +
	"  q         Quit\n" +
	"[yellow]Tables[-]\n" +
	"  ↑/↓       Select & describe\n" +
	"  Enter     Open namespace\n" +
	"[yellow]Description[-]\n" +
	"  ↑/↓ PgUp/PgDn Scroll\n"

// MainScreen builds the nodes/namespaces overview; Enter on a namespace opens it.
func MainScreen(n *nav.Navigator, uc domain.ResourceUsecase) *nav.Screen {

	desc := NewDescribePane(uc, n.Queue)
	nodes := NewResourceTable(" Nodes ")
	nss := NewResourceTable(" Namespaces (Enter to open) ")

	nodes.OnChange(func(r domain.Row) { desc.Show(domain.KindNode, "", r.Name) })
	nss.OnChange(func(r domain.Row) { desc.Show(domain.KindNamespace, "", r.Name) })
	nss.OnEnter(func(r domain.Row) { n.Push(NamespaceScreen(n, uc, r.Name)) })

	go loadTable(context.Background(), n.Queue, uc, domain.KindNode, "", nodes)
	go loadTable(context.Background(), n.Queue, uc, domain.KindNamespace, "", nss)

	tables := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(nodes.View(), 0, 3, true).
		AddItem(nss.View(), 0, 2, false)

	view := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(tables, 0, 3, true).
		AddItem(desc.View(), 0, 2, false)

	return &nav.Screen{
		View:  view,
		Focus: []tview.Primitive{nodes.View(), nss.View(), desc.View()},
		Keys:  mainKeys,
	}
}

// loadTable fetches kind into t via queue, showing the error in place on failure.
func loadTable(ctx context.Context, queue func(func()), uc domain.ResourceUsecase, kind domain.Kind, namespace string, t *ResourceTable) {

	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	data, err := uc.List(ctx, kind, namespace)

	queue(func() {
		if err != nil {
			t.SetMessage(errorText("failed to load "+strings.ToLower(kind.Title), err))
			return
		}
		t.SetData(data)
	})
}
