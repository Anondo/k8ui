package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// workloadKeys is the Keys box text for a workload's pod list.
const workloadKeys = "" +
	"[yellow]Global[-]\n" +
	"  Tab/⇧Tab  Switch panel\n" +
	"  r Esc q   Refresh·Back·Quit\n" +
	"[yellow]Pods[-]\n" +
	"  ↑/↓       Select & describe\n" +
	"  l f y s   Logs·Fwd·YAML·Shell\n" +
	"[yellow]Description[-]\n" +
	"  ↑/↓ PgUp/PgDn Scroll\n"

// WorkloadPodsScreen lists the pods a workload owns (via its label selector), opened by Enter or l on the workload; l on a pod opens its logs.
func WorkloadPodsScreen(n *nav.Navigator, d Deps, kind domain.Kind, namespace, name string) *nav.Screen {

	ctx, cancel := context.WithCancel(context.Background())

	ref := strings.ToLower(kind.Kind) + "/" + name

	desc := NewDescribePane(d.Resources, n)

	title := " Pods of " + tview.Escape(ref) + " "
	pods := NewResourceTable(title)
	pods.OnChange(func(r domain.Row) { desc.Show(domain.KindPod, r.Namespace, r.Name) })
	pods.OnKey('l', func(r domain.Row) { n.Push(LogsScreen(n, d, r.Namespace, r.Name)) })
	pods.OnKey('f', func(r domain.Row) { openForwardDialog(n, d, r.Namespace, r.Name, false) })
	pods.OnKey('y', func(r domain.Row) { n.Push(YAMLScreen(n, d, domain.KindPod, r.Namespace, r.Name)) })
	pods.OnKey('s', func(r domain.Row) { openShell(n, d, r.Namespace, r.Name) })

	// selector and the guards are only touched on the UI goroutine.
	selector := ""
	var selGuard, podsGuard guard

	var refresh func(manual bool)
	refresh = func(manual bool) {

		if selector != "" {
			loadTable(ctx, n, d.Resources, domain.KindPod, domain.Query{Namespace: namespace, LabelSelector: selector}, pods, &podsGuard, manual,
				func(data *domain.Table) {
					pods.SetTitle(fmt.Sprintf("%s(%d) ", title, len(data.Rows)))
				})
			if manual {
				desc.Refresh()
			}
			return
		}

		// First resolve the workload's selector, then list its pods.
		if !selGuard.start(trackIf(n, manual)) {
			return
		}

		go func() {

			reqCtx, reqCancel := context.WithTimeout(ctx, requestTimeout)
			s, err := d.Logs.PodSelector(reqCtx, kind, namespace, name)
			reqCancel()

			if err == nil && s == "" {
				err = fmt.Errorf("%s has an empty selector", ref)
			}

			n.Queue(func() {
				selGuard.finish(loadErr(ctx, err))
				if err != nil {
					pods.SetError(errorText("failed to find pods", err))
					return
				}
				selector = s
				refresh(false)
			})
		}()
	}

	refresh(false)

	view := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(pods.View(), 0, 3, true).
		AddItem(desc.View(), 0, 2, false)

	return &nav.Screen{
		Name:      ref,
		Namespace: namespace,
		View:      view,
		Focus:     []tview.Primitive{pods.View(), desc.View()},
		Keys:      workloadKeys,
		Refresh:   refresh,
		OnClose: func() {
			cancel()
			desc.Stop()
		},
	}
}
