package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// drainTimeout bounds a whole drain: one eviction request per pod.
const drainTimeout = 5 * time.Minute

// drainListed is how many pod names a drain dialog lists before "and N more".
const drainListed = 4

// confirmCordon looks up whether the node is cordoned, then offers the opposite. Either way running pods
// stay, so a y is enough.
func confirmCordon(n *nav.Navigator, d Deps, r domain.Row, done func()) {

	target := objectRef(domain.KindNode, r.Name)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()

		cordoned, err := d.Actions.NodeCordoned(ctx, r.Name)

		n.Queue(func() {
			if err != nil {
				n.Notify("[red]✗ " + tview.Escape(err.Error()) + "[-]")
				return
			}

			verb, did := "Cordon", "cordoned "
			details := []string{"New pods won't be scheduled on it; running pods stay."}
			if cordoned {
				verb, did = "Uncordon", "uncordoned "
				details = []string{"New pods can be scheduled on it again."}
			}

			showConfirm(n, d, confirmation{
				title:   verb + " " + target,
				details: details,
				verb:    verb,
				run: func() {
					runAction(n, did+target, func(ctx context.Context) error {
						return d.Actions.Cordon(ctx, r.Name, !cordoned)
					}, done)
				},
			})
		})
	}()
}

// confirmDrain works out what draining the node would do, then asks for its name before doing it.
func confirmDrain(n *nav.Navigator, d Deps, r domain.Row, done func()) {

	node := r.Name

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()

		plan, err := d.Actions.PlanDrain(ctx, node)

		n.Queue(func() {
			if err != nil {
				n.Notify("[red]✗ " + tview.Escape(err.Error()) + "[-]")
				return
			}

			showConfirm(n, d, confirmation{
				title:   "Drain " + objectRef(domain.KindNode, node),
				details: drainDetails(plan),
				verb:    "Drain",
				typed:   node,
				run:     func() { runDrain(n, d, node, plan, done) },
			})
		})
	}()
}

// drainDetails describes a drain plan: what's evicted, what stays, and what could go wrong.
func drainDetails(plan *domain.DrainPlan) []string {

	var evict, unmanaged, emptyDir []domain.DrainPod
	skipped := map[string]int{}
	for _, p := range plan.Pods {
		switch {
		case p.Skip != "":
			skipped[p.Skip]++
		default:
			evict = append(evict, p)
			if p.Unmanaged {
				unmanaged = append(unmanaged, p)
			}
			if p.EmptyDir {
				emptyDir = append(emptyDir, p)
			}
		}
	}

	var lines []string
	if len(evict) == 0 {
		lines = append(lines, "No pods to evict: it's only cordoned.")
	} else {
		lines = append(lines,
			fmt.Sprintf("Cordons it, then evicts %s (PDBs are respected):", pods(len(evict))),
			"  "+podNames(evict))
	}

	var stays []string
	if c := skipped["DaemonSet"]; c > 0 {
		stays = append(stays, pods(c, "DaemonSet"))
	}
	if c := skipped["static"]; c > 0 {
		stays = append(stays, pods(c, "static"))
	}
	if len(stays) > 0 {
		lines = append(lines, "Stays: "+strings.Join(stays, ", ")+".")
	}

	if len(unmanaged) > 0 {
		lines = append(lines, "[yellow]No controller, so they won't come back: "+podNames(unmanaged)+"[-]")
	}
	if len(emptyDir) > 0 {
		lines = append(lines, "[yellow]Their emptyDir data is lost: "+podNames(emptyDir)+"[-]")
	}
	if plan.OnlyNode && len(evict) > 0 {
		lines = append(lines, "[red]This is the only schedulable node: evicted pods will have nowhere to go.[-]")
	}

	return lines
}

// pods counts pods, e.g. "1 pod", "3 DaemonSet pods".
func pods(count int, kind ...string) string {
	noun := strings.Join(append(kind, "pod"), " ")
	if count != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", count, noun)
}

// podNames lists up to drainListed pods as namespace/name, then how many more.
func podNames(list []domain.DrainPod) string {

	var names []string
	for i, p := range list {
		if i == drainListed {
			names = append(names, fmt.Sprintf("and %d more", len(list)-drainListed))
			break
		}
		names = append(names, tview.Escape(p.Namespace+"/"+p.Name))
	}

	return strings.Join(names, ", ")
}

// runDrain drains the node in the background, showing progress in the title, then reports the outcome.
func runDrain(n *nav.Navigator, d Deps, node string, plan *domain.DrainPlan, done func()) {

	name := tview.Escape(node)
	n.Notify("[yellow]⟳ draining " + name + "…[-]")

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), drainTimeout)
		defer cancel()

		blocked, err := d.Actions.Drain(ctx, node, plan.Pods, func(evicted, total int) {
			n.Queue(func() { n.Notify(fmt.Sprintf("[yellow]⟳ draining %s: %d/%d evicted…[-]", name, evicted, total)) })
		})

		n.Queue(func() {
			switch {
			case err != nil:
				n.Notify("[red]✗ drain of " + name + " stopped: " + tview.Escape(err.Error()) + "[-]")
			case len(blocked) > 0:
				n.Notify(fmt.Sprintf("[yellow]⚠ %s is cordoned, but a PodDisruptionBudget kept %s from being evicted: %s[-]",
					name, pods(len(blocked)), tview.Escape(strings.Join(blocked, ", "))))
			default:
				n.Notify("[green]✓ drained " + name + "[-]")
			}
			if done != nil {
				done()
			}
		})
	}()
}
