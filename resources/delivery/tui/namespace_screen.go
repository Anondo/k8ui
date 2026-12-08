package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/filter"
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

	ctx, cancel := context.WithCancel(n.Context())

	desc := NewDescribePane(uc, n)
	items := NewResourceTable("", n.SetFocus)
	items.OnNotice(n.Notify)

	kinds := newSelectableTable()
	kinds.
		SetBorder(true).
		SetTitle(" Resources ")

	// results, sorts and current are only touched on the UI goroutine.
	results := make([]*kindResult, len(domain.NamespacedKinds))
	sorts := make([]tableSort, len(domain.NamespacedKinds)) // each kind keeps its own sort for the screen's life
	for i := range sorts {
		sorts[i] = serverOrder
	}
	current := 0
	nsMarker := "" // the namespace's own state in the items title: Terminating, or deleted once seen gone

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
		title := " " + k.Title + " "
		if nsMarker != "" {
			title += nsMarker + " "
		}
		items.SetTitle(title)

		switch r := results[i]; {
		case r == nil:
			items.SetMessage("[yellow]loading...[-]")
		case r.err != nil:
			items.SetError("failed to load "+strings.ToLower(k.Title), r.err)
		default:
			items.SetData(r.data)
		}
	}

	// The kinds listed, by index: all, or those the / filter matches; quiet while they're listed again.
	var listed []int
	quiet := false
	kindsBox := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(kinds, 0, 1, true)
	var kindFilter *filter.List

	// countCell returns kind i's count cell, nil if the filter hides it.
	countCell := func(i int) *tview.TableCell {
		for row, k := range listed {
			if k == i {
				return kinds.GetCell(row, 1)
			}
		}
		return nil
	}

	// listKinds lists the kinds the filter matches, keeping the shown kind selected if it's listed, else showing the first.
	listKinds := func() {
		quiet = true
		kinds.Clear()
		listed = listed[:0]
		selected := 0
		for i, k := range domain.NamespacedKinds {
			if !kindFilter.Matches(k.Title) {
				continue
			}
			if i == current {
				selected = len(listed)
			}
			count := "[yellow]…[-]"
			if results[i] != nil {
				count = countText(results[i])
			}
			kinds.SetCell(len(listed), 0, newCell(k.Title, tcell.StyleDefault))
			kinds.SetCell(len(listed), 1, newCell(count, tcell.StyleDefault).SetAlign(tview.AlignRight))
			listed = append(listed, i)
		}
		kinds.SetTitle(kindFilter.Title(" Resources ", len(listed), len(domain.NamespacedKinds)))
		kinds.Select(selected, 0)
		quiet = false
		if len(listed) > 0 && listed[selected] != current {
			showKind(listed[selected])
			desc.SetMessage("No Resource Selected")
		}
	}
	kindFilter = filter.NewList(kindsBox, kinds, n.SetFocus, listKinds)
	kinds.SetInputCapture(kindFilter.Keys(nil))

	kinds.SetSelectionChangedFunc(func(row, column int) {
		if !quiet && row >= 0 && row < len(listed) {
			showKind(listed[row])
			desc.SetMessage("No Resource Selected")
		}
	})

	kinds.SetSelectedFunc(func(row, column int) { n.SetFocus(items.View()) })

	items.OnChange(func(r domain.Row) { desc.Show(domain.NamespacedKinds[current], namespace, r.Name) })
	items.OnNone(func() { desc.SetMessage("No Resource Selected") })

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

	listKinds()
	showKind(current)

	// Every kind is watched while the screen is shown, so the counts stay current and switching kinds is
	// instant.
	live := newLiveScreen(n, ctx, d)
	live.ages(items)
	for i, k := range domain.NamespacedKinds {
		live.watch(uc, k, domain.Query{Namespace: namespace}, func(u domain.ListUpdate) {

			switch {
			case u.Table != nil:
				results[i] = &kindResult{data: u.Table}
			case results[i] == nil || results[i].err != nil:
				results[i] = &kindResult{err: u.Err} // nothing listed yet
			}
			if c := countCell(i); c != nil {
				c.SetText(countText(results[i]))
			}

			if current == i {
				showKind(i)
				// Rows already shown stay, marked stale.
				if u.Err != nil && results[i].err == nil {
					items.SetError("failed to load "+strings.ToLower(k.Title), u.Err)
				}
			}
		})
	}

	// The namespace itself is watched too, so its screen says when it's being deleted and when it's gone.
	seen := false
	live.watch(uc, domain.KindNamespace, domain.Query{FieldSelector: "metadata.name=" + namespace}, func(u domain.ListUpdate) {
		if u.Table == nil {
			return // can't tell (e.g. no access to namespaces): say nothing
		}
		state, found := namespaceState(u.Table, namespace)
		switch {
		case found:
			seen = true
			if state == "Terminating" {
				state = "[yellow]Terminating[-]"
			} else {
				state = ""
			}
		case seen:
			state = "[red](namespace deleted)[-]"
		}
		if state == nsMarker {
			return
		}
		if !found {
			n.Notify("[red]⚠ namespace " + tview.Escape(namespace) + " was deleted[-]")
		}
		nsMarker = state
		showKind(current)
	})

	// a opens the actions menu for the selected item; d deletes it (both ask first). Changes show up
	// through the watches.
	bindActions(n, d, items, func() domain.Kind { return domain.NamespacedKinds[current] }, nil)

	content := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(kindsBox, 22, 0, true).
		AddItem(items.Layout(), 0, 1, false)

	view := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(content, 0, 3, true).
		AddItem(desc.View(), 0, 2, false)

	return live.attach(&nav.Screen{
		Name:      namespace,
		Namespace: namespace,
		View:      view,
		Focus:     []tview.Primitive{kinds, items.View(), desc.View()},
		Keys:      namespaceKeys(d.Actions != nil),
		Help:      namespaceHelp(d.Actions != nil),
		Refresh: func(manual bool) {
			// The lists are live; r lists them again and reloads the description, and each poll retries a failed one.
			if manual {
				live.refresh()
				desc.Refresh()
			} else {
				desc.RetryFailed()
			}
		},
		OnEsc: func() bool { return clearFocusedFilter(items) || kinds.HasFocus() && kindFilter.Clear() },
		OnClose: func() {
			cancel()
			desc.Stop()
		},
	})
}

// namespaceState returns the STATUS of namespace in t, and whether it's listed at all.
func namespaceState(t *domain.Table, namespace string) (string, bool) {
	col := -1
	for i, h := range t.Headers {
		if h == "STATUS" {
			col = i
		}
	}
	for _, r := range t.Rows {
		if r.Name == namespace {
			if col >= 0 && col < len(r.Cells) {
				return r.Cells[col], true
			}
			return "", true
		}
	}
	return "", false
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
