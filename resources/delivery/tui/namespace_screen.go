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

// kindResult is the loaded listing (or error) for one kind.
type kindResult struct {
	data *domain.Table
	err  error
}

// NamespaceScreen lists the namespace's resources by kind, with a description pane.
func NamespaceScreen(n *nav.Navigator, d Deps, namespace string) *nav.Screen {

	uc := d.Resources

	ctx, cancel := context.WithCancel(context.Background())

	desc := NewDescribePane(uc, n)
	items := NewResourceTable("", n.SetFocus)

	kinds := newSelectableTable()
	kinds.
		SetBorder(true).
		SetTitle(" Resources ")

	// results, guards, sorts and current are only touched on the UI goroutine.
	results := make([]*kindResult, len(domain.NamespacedKinds))
	guards := make([]guard, len(domain.NamespacedKinds))
	sorts := make([]tableSort, len(domain.NamespacedKinds)) // each kind keeps its own sort for the screen's life
	for i := range sorts {
		sorts[i] = serverOrder
	}
	current := 0

	// showKind fills the items table from the cached result for kind i.
	showKind := func(i int) {

		// A different kind starts fresh: no selection carries over by name, and the filter is cleared.
		// Its own sort comes back.
		if i != current {
			sorts[current] = items.Sort()
			items.SetMessage("")
			items.ClearFilter()
			items.SetSort(sorts[i])
		}

		current = i
		k := domain.NamespacedKinds[i]
		items.SetTitle(" " + k.Title + " ")

		switch r := results[i]; {
		case r == nil:
			items.SetMessage("[yellow]loading...[-]")
		case r.err != nil:
			items.SetError(errorText("failed to load "+strings.ToLower(k.Title), r.err))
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

	// Enter on a workload (Deployment, StatefulSet, DaemonSet, ReplicaSet, Job) opens its pods.
	items.OnEnter(func(r domain.Row) {
		if k := domain.NamespacedKinds[current]; k.IsWorkload() {
			n.Push(WorkloadPodsScreen(n, d, k, namespace, r.Name))
		}
	})

	// l opens logs for a pod, or the pod list of a workload.
	items.OnKey('l', func(r domain.Row) {
		k := domain.NamespacedKinds[current]
		switch {
		case k == domain.KindPod:
			n.Push(LogsScreen(n, d, namespace, r.Name))
		case k.IsWorkload():
			n.Push(WorkloadPodsScreen(n, d, k, namespace, r.Name))
		}
	})

	// s opens a shell in a pod.
	items.OnKey('s', func(r domain.Row) {
		if domain.NamespacedKinds[current] == domain.KindPod {
			openShell(n, d, namespace, r.Name)
		}
	})

	// y shows any item's YAML.
	items.OnKey('y', func(r domain.Row) {
		n.Push(YAMLScreen(n, d, domain.NamespacedKinds[current], namespace, r.Name))
	})

	// f port-forwards a pod or service.
	items.OnKey('f', func(r domain.Row) {
		switch domain.NamespacedKinds[current] {
		case domain.KindPod:
			openForwardDialog(n, d, namespace, r.Name, false)
		case domain.KindService:
			openForwardDialog(n, d, namespace, r.Name, true)
		}
	})

	// x opens a secret's values (masked until revealed) or a configmap's values.
	items.OnKey('x', func(r domain.Row) {
		switch domain.NamespacedKinds[current] {
		case domain.KindSecret:
			n.Push(SecretScreen(n, d, namespace, r.Name))
		case domain.KindConfigMap:
			n.Push(ConfigMapScreen(n, d, namespace, r.Name))
		}
	})

	kinds.Select(0, 0)

	// refresh fetches every kind in parallel so counts stay current and switching kinds is instant.
	refresh := func(manual bool) {

		for i, k := range domain.NamespacedKinds {

			if !guards[i].start(trackIf(n, manual)) {
				continue
			}

			go func(i int, k domain.Kind) {

				reqCtx, reqCancel := context.WithTimeout(ctx, requestTimeout)
				data, err := uc.List(reqCtx, k, domain.Query{Namespace: namespace})
				reqCancel()

				n.Queue(func() {
					guards[i].finish(loadErr(ctx, err))

					// On a failed refresh keep the last good data, shown as stale.
					if err != nil && results[i] != nil && results[i].err == nil {
						if current == i {
							items.SetError(errorText("failed to load "+strings.ToLower(k.Title), err))
						}
						return
					}

					results[i] = &kindResult{data: data, err: err}
					kinds.GetCell(i, 1).SetText(countText(results[i]))
					if current == i {
						showKind(i)
					}
				})
			}(i, k)
		}

		if manual {
			desc.Refresh()
		}
	}

	refresh(false)

	// a opens the actions menu for the selected item; d deletes it (both ask first).
	bindActions(n, d, items, func() domain.Kind { return domain.NamespacedKinds[current] }, func() { refresh(false) })

	content := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(kinds, 22, 0, true).
		AddItem(items.Layout(), 0, 1, false)

	view := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(content, 0, 3, true).
		AddItem(desc.View(), 0, 2, false)

	return &nav.Screen{
		Name:      namespace,
		Namespace: namespace,
		View:      view,
		Focus:     []tview.Primitive{kinds, items.View(), desc.View()},
		Keys:      namespaceKeys(d.Actions != nil),
		Help:      namespaceHelp(d.Actions != nil),
		Refresh:   refresh,
		OnEsc:     func() bool { return clearFocusedFilter(items) },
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
