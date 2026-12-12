package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// drainTimeout bounds a whole drain, waiting for the evicted pods included.
const drainTimeout = 5 * time.Minute

// confirmCordon looks up whether the node is cordoned, then offers the opposite. Either way running pods
// stay, so a y is enough.
func confirmCordon(n *nav.Navigator, d Deps, r domain.Row, done func()) {

	target := objectRef(domain.KindNode, r.Name)
	open := showLoading(n, "Cordon / Uncordon "+target)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()

		cordoned, err := d.Actions.NodeCordoned(ctx, r.Name)

		n.Queue(func() {
			if !open() {
				return // cancelled while loading
			}
			if err != nil {
				n.CloseModal()
				n.Notify("[bad]✗ " + tview.Escape(err.Error()) + "[-]")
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
	open := showLoading(n, "Drain "+objectRef(domain.KindNode, node))

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()

		plan, err := d.Actions.PlanDrain(ctx, node)

		n.Queue(func() {
			if !open() {
				return // cancelled while loading
			}
			if err != nil {
				n.CloseModal()
				n.Notify("[bad]✗ " + tview.Escape(err.Error()) + "[-]")
				return
			}

			c := confirmation{
				title:   "Drain " + objectRef(domain.KindNode, node),
				details: drainDetails(plan),
				verb:    "Drain",
				typed:   node,
			}
			force := false
			if len(unmanagedPods(plan)) > 0 {
				c.force = &force
			}
			c.run = func() { runDrain(n, d, node, plan, force, done) }
			showConfirm(n, d, c)
		})
	}()
}

// drainDetails describes a drain plan: what's evicted, what stays, and what could go wrong.
func drainDetails(plan *domain.DrainPlan) []string {

	var evict, emptyDir []domain.DrainPod
	unmanaged := unmanagedPods(plan)
	skipped := map[string]int{}
	for _, p := range plan.Pods {
		switch {
		case p.Skip != "":
			skipped[p.Skip]++
		case !p.Unmanaged:
			evict = append(evict, p)
			if p.EmptyDir {
				emptyDir = append(emptyDir, p)
			}
		}
	}

	var lines []string
	if plan.OnlyNode && len(evict)+len(unmanaged) > 0 {
		lines = append(lines, "[bad]This is the only schedulable node: evicted pods will have nowhere to go.[-]")
	}
	cordons := "Cordons it"
	if plan.Cordoned {
		cordons = "It's already cordoned"
	}
	switch {
	case len(evict) == 0 && len(unmanaged) == 0 && plan.Cordoned:
		lines = append(lines, "No pods to evict, and it's already cordoned.")
	case len(evict) == 0 && len(unmanaged) == 0:
		lines = append(lines, "No pods to evict: it's only cordoned.")
	case len(evict) == 0:
		lines = append(lines, cordons+"; no pod with a controller to evict.")
	case plan.Cordoned:
		lines = append(lines, fmt.Sprintf("It's already cordoned; evicts %s (PDBs are respected):", pods(len(evict))))
	default:
		lines = append(lines, fmt.Sprintf("Cordons it, then evicts %s (PDBs are respected):", pods(len(evict))))
		lines = append(lines, podLines(evict, "")...)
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
		lines = append(lines, fmt.Sprintf("[warn]No controller, so %s won't come back if evicted; they stay on the node unless you tick Force (Tab, then Space):[-]",
			pods(len(unmanaged))))
		lines = append(lines, podLines(unmanaged, "warn")...)
	}
	if len(emptyDir) > 0 {
		lines = append(lines, "[warn]Their emptyDir data is lost:[-]")
		lines = append(lines, podLines(emptyDir, "warn")...)
	}

	return lines
}

// unmanagedPods returns the pods a drain evicts only when forced: no controller would bring them back.
func unmanagedPods(plan *domain.DrainPlan) []domain.DrainPod {
	var list []domain.DrainPod
	for _, p := range plan.Pods {
		if p.Skip == "" && p.Unmanaged {
			list = append(list, p)
		}
	}
	return list
}

// pods counts pods, e.g. "1 pod", "3 DaemonSet pods".
func pods(count int, kind ...string) string {
	noun := strings.Join(append(kind, "pod"), " ")
	if count != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", count, noun)
}

// podLines lists pods one per line as namespace/name, indented and in colour ("" for none).
func podLines(list []domain.DrainPod, colour string) []string {

	var lines []string
	for _, p := range list {
		line := "  " + tview.Escape(p.Namespace+"/"+p.Name)
		if colour != "" {
			line = "[" + colour + "]" + line + "[-]"
		}
		lines = append(lines, line)
	}

	return lines
}

// runDrain drains the node in a progress dialog that Esc can stop, then shows the outcome there until closed.
func runDrain(n *nav.Navigator, d Deps, node string, plan *domain.DrainPlan, force bool, done func()) {

	// Without Force, pods with no controller stay, like kubectl drain without --force.
	var left []string
	todo := append([]domain.DrainPod(nil), plan.Pods...)
	for i, p := range todo {
		if p.Skip == "" && p.Unmanaged && !force {
			todo[i].Skip = "unmanaged"
			left = append(left, p.Namespace+"/"+p.Name)
		}
	}

	name := tview.Escape(node)
	ctx, cancel := context.WithTimeout(context.Background(), drainTimeout)

	status := newDialogText(nil)
	form := newDialogForm()
	box := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(status, 0, 1, false).
		AddItem(form, 2, 0, true)
	title := " Draining " + tview.Escape(objectRef(domain.KindNode, node))
	box.SetBorder(true)
	scroll := newDialogScroll(status, form)

	finished, stopping := false, false
	var shown []string
	setStatus := func(lines ...string) {
		shown = dialogLines(d, "", lines)
		status.SetText(joinLines(shown))
	}

	var showProgress func()
	askStop := func() {
		if finished || stopping {
			return
		}
		showConfirm(n, d, confirmation{
			title:    "Stop draining " + objectRef(domain.KindNode, node),
			details:  []string{"Pods already evicted stay evicted; " + name + " stays cordoned."},
			verb:     "Stop",
			onCancel: showProgress,
			run: func() {
				stopping = true
				cancel()
				setStatus("[warn]⟳ stopping…[-]")
				showProgress()
			},
		})
	}
	showProgress = func() {
		rows := scroll.fit(n, max(wrappedHeight(shown, confirmWidth-4), 4), 2)
		box.SetTitle(title + scroll.hint() + " ")
		n.ShowModal(nav.Centered(box, confirmWidth, rows+4), form) // + form and border
		if !finished {
			n.OnModalEsc(askStop)
		}
	}

	addButton(form, "Stop", askStop)
	setStatus("[warn]⟳ cordoning…[-]")
	showProgress()

	go func() {
		defer cancel()

		res, err := d.Actions.Drain(ctx, node, todo, func(p domain.DrainProgress) {
			n.Queue(func() {
				if !stopping {
					setStatus(drainProgressLine(p))
				}
			})
		})

		n.Queue(func() {
			finished = true
			lines, notice := drainOutcome(name, res, left, err)
			setStatus(lines...)
			form.ClearButtons()
			addButton(form, "Close", n.CloseModal)
			showProgress()
			n.Notify(notice)
			if done != nil {
				done()
			}
		})
	}()
}

// drainProgressLine says how far a drain has got.
func drainProgressLine(p domain.DrainProgress) string {
	if p.Waiting {
		return fmt.Sprintf("[warn]⟳ evicted %d/%d; waiting for %s to terminate…[-]", p.Evicted, p.Total, pods(p.Terminating))
	}
	return fmt.Sprintf("[warn]⟳ evicting: %d/%d…[-]", p.Evicted, p.Total)
}

// drainOutcome returns the dialog lines and the title notice for a finished drain; left are pods kept for want of Force.
func drainOutcome(name string, res domain.DrainResult, left []string, err error) ([]string, string) {

	var lines []string
	if len(res.Evicted) > 0 {
		lines = append(lines, "Evicted: "+refList(res.Evicted))
	}
	if len(res.Blocked) > 0 {
		lines = append(lines, "[warn]A PodDisruptionBudget kept these from being evicted: "+refList(res.Blocked)+"[-]")
	}
	if len(res.Terminating) > 0 {
		lines = append(lines, "[warn]Still terminating: "+refList(res.Terminating)+"[-]")
	}
	if len(left) > 0 {
		lines = append(lines, "[warn]Left on the node, no controller (drain with Force to evict them): "+refList(left)+"[-]")
	}
	if len(res.Late) > 0 {
		lines = append(lines, "[warn]Arrived after the plan, so not evicted: "+refList(res.Late)+"[-]")
	}
	stayed := append(append(append([]string(nil), res.Blocked...), left...), res.Late...)

	var head, notice string
	switch {
	case errors.Is(err, context.Canceled):
		head = "[warn]⚠ Stopped. " + name + " stays cordoned.[-]"
		notice = "[warn]⚠ drain of " + name + " stopped; it stays cordoned[-]"
	case errors.Is(err, context.DeadlineExceeded):
		head = fmt.Sprintf("[bad]✗ Timed out after %s. %s stays cordoned; pods with a long grace period may still be shutting down.[-]", drainTimeout, name)
		notice = "[bad]✗ drain of " + name + " timed out[-]"
	case err != nil:
		head = "[bad]✗ Drain stopped: " + tview.Escape(err.Error()) + "[-]"
		notice = "[bad]✗ drain of " + name + " stopped: " + tview.Escape(err.Error()) + "[-]"
	case len(stayed) > 0:
		head = fmt.Sprintf("[warn]⚠ %s is cordoned, but %s stayed on it.[-]", name, pods(len(stayed)))
		notice = fmt.Sprintf("[warn]⚠ %s is cordoned, but %s stayed on it: %s[-]", name, pods(len(stayed)), refList(stayed))
	default:
		head = "[good]✓ Drained " + name + ": its pods are gone.[-]"
		notice = "[good]✓ drained " + name + "[-]"
	}

	return append([]string{head}, lines...), notice
}

// refList joins namespace/name refs for display.
func refList(refs []string) string {
	return tview.Escape(strings.Join(refs, ", "))
}
