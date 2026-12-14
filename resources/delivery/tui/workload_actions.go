package tui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// confirmRestart asks before a rollout restart. Pods are replaced gradually, so a y is enough.
func confirmRestart(n *nav.Navigator, d Deps, kind domain.Kind, r domain.Row, done func()) {

	target := objectRef(kind, r.Name)

	showConfirm(n, d, confirmation{
		title:     "Restart " + target,
		namespace: r.Namespace,
		details:   restartDetails(kind),
		verb:      "Restart",
		run: func() {
			runAction(n, "restarting "+target, func(ctx context.Context) error {
				return d.Actions.RolloutRestart(ctx, kind, r.Namespace, r.Name)
			}, done)
		},
	})
}

// restartDetails says how a rollout restart replaces the pods of kind.
func restartDetails(kind domain.Kind) []string {

	switch kind.Kind {
	case "StatefulSet":
		return []string{"Its pods are replaced one at a time, highest ordinal first."}
	case "DaemonSet":
		return []string{"Its pod on every node is replaced, following its update strategy."}
	}

	return []string{"Its pods are replaced a few at a time, following its rollout strategy."}
}

// openScale reads the current replica count (and any HPA), then opens the scale dialog.
func openScale(n *nav.Navigator, d Deps, kind domain.Kind, r domain.Row, done func()) {

	open := showLoading(n, "Scale "+objectRef(kind, r.Name))

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()

		replicas, hpa, err := d.Actions.Replicas(ctx, kind, r.Namespace, r.Name)

		n.Queue(func() {
			if !open() {
				return // cancelled while loading
			}
			if err != nil {
				n.CloseModal()
				n.Notify("[bad]✗ " + tview.Escape(err.Error()) + "[-]")
				return
			}
			showScale(n, d, kind, r, replicas, hpa, done)
		})
	}()
}

// showScale asks for the new replica count; typing it is the confirmation, except scaling to 0, which
// stops every pod and so needs the name typed too.
func showScale(n *nav.Navigator, d Deps, kind domain.Kind, r domain.Row, current int32, hpa string, done func()) {

	target := objectRef(kind, r.Name)

	var details []string
	countLine := len(dialogLines(d, r.Namespace, nil)) + 1 // the line updated as you type
	details = append(details, scaleLine(current, strconv.Itoa(int(current))))
	if hpa != "" {
		details = append(details, "", "[warn]HorizontalPodAutoscaler "+tview.Escape(hpa)+" manages this workload and will change the count back.[-]")
	}
	lines := append(dialogLines(d, r.Namespace, details), "", "[muted]Enter scales · Esc cancels[-]")

	info := newDialogText(lines)
	form := newDialogForm()

	input := tview.NewInputField().
		SetLabel("New count: ").
		SetText(strconv.Itoa(int(current))).
		SetFieldWidth(numberFieldWidth)
	form.AddFormItem(input)

	input.SetChangedFunc(func(text string) {
		lines[countLine] = scaleLine(current, text)
		info.SetText(joinLines(lines))
	})

	// submit scales to the typed count; a missing or invalid one shows why and keeps the dialog (and focus) on the field.
	submit := func() bool {

		want, err := parseReplicas(input.GetText())
		if err != nil {
			lines[countLine] = rejectedLine(current, err)
			info.SetText(joinLines(lines))
			focusField(n, form, 0) // also from the Scale button, so typing fixes the count
			return true
		}

		n.CloseModal()

		scale := func() {
			runAction(n, fmt.Sprintf("scaling %s to %d", target, want), func(ctx context.Context) error {
				return d.Actions.Scale(ctx, kind, r.Namespace, r.Name, int32(want))
			}, done)
		}

		switch {
		case want == int(current):
			n.Notify(fmt.Sprintf("[warn]%s already has %d replicas[-]", tview.Escape(target), current))
		case bigJump(current, want):
			showConfirm(n, d, confirmation{
				title:     "Scale " + target + fmt.Sprintf(" to %d", want),
				namespace: r.Namespace,
				details:   []string{fmt.Sprintf("That's a big jump: %d → %d replicas.", current, want)},
				verb:      "Scale",
				run:       scale,
			})
		case want == 0:
			showConfirm(n, d, confirmation{
				title:     "Scale " + target + " to 0",
				namespace: r.Namespace,
				details:   []string{fmt.Sprintf("All of its pods stop: %d → 0.", current)},
				verb:      "Scale",
				typed:     r.Name,
				run:       scale,
			})
		default:
			scale()
		}

		return true
	}

	onEnter(input, submit)
	addButton(form, "Cancel", n.CloseModal)
	addButton(form, "Scale", func() { submit() })

	form.SetFocus(0) // the count
	showDialog(n, "Scale "+target, info, nil, confirmWidth, form, 1, false)
}

// scaleLine shows the change being made, e.g. "Replicas   3 → 5", or why the typed count can't be used.
func scaleLine(current int32, typed string) string {

	if strings.TrimSpace(typed) == "" {
		return fmt.Sprintf("Replicas   %d", current)
	}

	want, err := parseReplicas(typed)
	switch {
	case err != nil:
		return rejectedLine(current, err)
	case want == int(current):
		return fmt.Sprintf("Replicas   %d", current)
	}

	return fmt.Sprintf("Replicas   %d → [::b]%d[::-]", current, want)
}

// rejectedLine shows why a typed count can't be used, e.g. "Replicas   3 → ⚠ not a whole number".
func rejectedLine(current int32, err error) string {
	return fmt.Sprintf("Replicas   %d → [bad]⚠ %s[-]", current, tview.Escape(err.Error()))
}

// parseReplicas reads a typed replica count: a whole number from 0 to the int32 maximum, spaces and a leading + allowed.
func parseReplicas(text string) (int, error) {

	text = strings.TrimSpace(text)
	if text == "" {
		return 0, errors.New("type a count")
	}

	v, err := strconv.ParseInt(text, 10, 32)
	switch {
	case errors.Is(err, strconv.ErrRange) && strings.HasPrefix(text, "-"), err == nil && v < 0:
		return 0, errors.New("can't be negative")
	case errors.Is(err, strconv.ErrRange):
		return 0, fmt.Errorf("at most %d", math.MaxInt32)
	case err != nil:
		return 0, errors.New("not a whole number")
	}

	return int(v), nil
}

// bigJump reports whether scaling from current to want is large enough to ask first: over 10× and at least 50 replicas.
func bigJump(current int32, want int) bool {
	return want >= 50 && want > 10*int(current)
}
