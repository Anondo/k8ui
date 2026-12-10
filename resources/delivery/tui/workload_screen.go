package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// WorkloadPodsScreen lists the pods a workload owns (via its label selector), opened by Enter or l on the workload; l on a pod opens its logs.
func WorkloadPodsScreen(n *nav.Navigator, d Deps, kind domain.Kind, namespace, name string) *nav.Screen {

	ctx, cancel := context.WithCancel(n.Context())

	ref := strings.ToLower(kind.Kind) + "/" + name

	desc := NewDescribePane(d.Resources, n)

	title := " Pods of " + tview.Escape(ref) + " "
	pods := NewResourceTable(title, n.SetFocus)
	pods.OnNotice(n.Notify)
	pods.OnChange(func(r domain.Row) { desc.Show(domain.KindPod, r.Namespace, r.Name) })
	pods.OnNone(func() { desc.SetMessage("No Resource Selected") })
	pods.OnKey('l', func(r domain.Row) { n.Push(LogsScreen(n, d, r.Namespace, r.Name)) })
	pods.OnKey('f', func(r domain.Row) { openForwardDialog(n, d, r.Namespace, r.Name, false) })
	pods.OnKey('y', func(r domain.Row) { n.Push(YAMLScreen(n, d, domain.KindPod, r.Namespace, r.Name)) })
	pods.OnKey('s', func(r domain.Row) { openShell(n, d, r.Namespace, r.Name) })
	pods.OnKey('E', func(r domain.Row) {
		n.Push(EventsScreen(n, d, eventScope{namespace: r.Namespace, kind: domain.KindPod, name: r.Name}))
	})

	live := newLiveScreen(n, ctx, d)
	live.ages(pods)

	// The pods are found by the workload's label selector, then watched. selGuard is UI goroutine only.
	var selGuard guard
	resolved := false
	selector := ""
	metrics := addPodMetrics(n, ctx, d, pods, func() domain.Query { return domain.Query{Namespace: namespace, LabelSelector: selector} }, func() bool { return resolved })

	findPods := func(manual bool) {

		if !selGuard.start(trackIf(n, manual)) {
			return
		}

		go func() {

			reqCtx, reqCancel := context.WithTimeout(ctx, requestTimeout)
			sel, err := d.Logs.PodSelector(reqCtx, kind, namespace, name)
			reqCancel()

			if err == nil && sel == "" {
				err = fmt.Errorf("%s has an empty selector", ref)
			}

			n.Queue(func() {
				selGuard.finish(loadErr(ctx, err))
				if err != nil {
					pods.SetError("failed to find pods", err)
					return
				}
				resolved, selector = true, sel
				metrics.poll()
				live.watch(d.Resources, domain.KindPod, domain.Query{Namespace: namespace, LabelSelector: selector}, showIn(pods, domain.KindPod,
					func(data *domain.Table) {
						pods.SetTitle(fmt.Sprintf("%s(%d) ", title, len(data.Rows)))
					}))
			})
		}()
	}

	findPods(false)

	refresh := func(manual bool) {
		switch {
		case !resolved:
			findPods(manual) // e.g. the workload couldn't be read: try again
		case manual:
			live.refresh()
		}
		metrics.poll()
		if manual {
			desc.Refresh()
		} else {
			desc.RetryFailed()
		}
	}

	bindActions(n, d, pods, func() domain.Kind { return domain.KindPod }, nil)

	view := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(pods.Layout(), 0, 3, true).
		AddItem(desc.View(), 0, 2, false)

	return live.attach(&nav.Screen{
		Name:      ref,
		Namespace: namespace,
		View:      view,
		Focus:     []tview.Primitive{pods.View(), desc.View()},
		Keys:      podListKeys(d.Actions != nil),
		Help:      podListHelp(d.Actions != nil),
		Refresh:   refresh,
		OnEsc:     func() bool { return clearFocusedFilter(pods) },
		OnClose: func() {
			cancel()
			desc.Stop()
		},
	})
}
