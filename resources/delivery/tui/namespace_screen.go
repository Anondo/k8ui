package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// namespaceKeys is the Keys box text for the namespace screen.
const namespaceKeys = "" +
	"[yellow]Global[-]\n" +
	"  Tab/⇧Tab  Switch panel\n" +
	"  Esc / q   Back / Quit\n" +
	"[yellow]Lists[-]\n" +
	"  ↑/↓       Select & describe\n" +
	"  Enter     Open resource list\n" +
	"[yellow]Description[-]\n" +
	"  ↑/↓ PgUp/PgDn Scroll\n"

// kindResult is the loaded listing (or error) for one kind.
type kindResult struct {
	data *domain.Table
	err  error
}

// NamespaceScreen lists the namespace's resources by kind, with a description pane.
func NamespaceScreen(n *nav.Navigator, uc domain.ResourceUsecase, namespace string) *nav.Screen {

	ctx, cancel := context.WithCancel(context.Background())

	desc := NewDescribePane(uc, n.Queue)
	items := NewResourceTable("")

	kinds := tview.NewTable().
		SetBorders(false).
		SetSelectable(true, false)
	kinds.
		SetBorder(true).
		SetTitle(" Resources ")

	// results and current are only touched on the UI goroutine.
	results := make([]*kindResult, len(domain.NamespacedKinds))
	current := 0

	// showKind fills the items table from the cached result for kind i.
	showKind := func(i int) {

		current = i
		k := domain.NamespacedKinds[i]
		items.SetTitle(" " + k.Title + " ")

		switch r := results[i]; {
		case r == nil:
			items.SetMessage("[yellow]loading...[-]")
		case r.err != nil:
			items.SetMessage(errorText("failed to load "+strings.ToLower(k.Title), r.err))
		default:
			items.SetData(r.data)
		}
	}

	for i, k := range domain.NamespacedKinds {
		kinds.SetCell(i, 0, newCell(k.Title, tcell.StyleDefault))
		kinds.SetCell(i, 1, newCell("[yellow]…[-]", tcell.StyleDefault).SetAlign(tview.AlignRight))
	}

	kinds.SetSelectionChangedFunc(func(row, column int) {
		if row >= 0 && row < len(domain.NamespacedKinds) {
			showKind(row)
			desc.SetMessage("No Resource Selected")
		}
	})

	kinds.SetSelectedFunc(func(row, column int) { n.SetFocus(items.View()) })

	items.OnChange(func(r domain.Row) { desc.Show(domain.NamespacedKinds[current], namespace, r.Name) })

	kinds.Select(0, 0)

	// Fetch every kind in parallel so the counts fill in and switching kinds is instant.
	for i, k := range domain.NamespacedKinds {
		go func(i int, k domain.Kind) {

			reqCtx, reqCancel := context.WithTimeout(ctx, requestTimeout)
			data, err := uc.List(reqCtx, k, domain.Query{Namespace: namespace})
			reqCancel()

			n.Queue(func() {
				results[i] = &kindResult{data: data, err: err}
				kinds.GetCell(i, 1).SetText(countText(results[i]))
				if current == i {
					showKind(i)
				}
			})
		}(i, k)
	}

	content := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(kinds, 22, 0, true).
		AddItem(items.View(), 0, 1, false)

	view := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(content, 0, 3, true).
		AddItem(desc.View(), 0, 2, false)

	return &nav.Screen{
		Name:      namespace,
		Namespace: namespace,
		View:      view,
		Focus:     []tview.Primitive{kinds, items.View(), desc.View()},
		Keys:      namespaceKeys,
		OnClose: func() {
			cancel()
			desc.Stop()
		},
	}
}

// countText renders a kind's item count for the Resources list.
func countText(r *kindResult) string {

	switch {
	case r.err != nil:
		return "[red]![-]"
	case len(r.data.Rows) == 0:
		return "[gray]0[-]"
	default:
		return fmt.Sprintf("%d", len(r.data.Rows))
	}
}
