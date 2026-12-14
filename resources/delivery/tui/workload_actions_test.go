package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
)

// Rows of the Resources list (see domain.NamespacedKinds).
const (
	deploymentsRow = 1
	daemonSetsRow  = 3
)

func TestActionMenuFitsTheKind(t *testing.T) {

	h, _ := actionsHarness(t, &fakeActions{replicas: 2})

	// Pods can only be deleted.
	h.rune('a')
	s := h.waitFor("Actions: pod/web-0", "(d) Delete…")
	if strings.Contains(s, "Rollout restart") || strings.Contains(s, "Scale…") {
		t.Errorf("a pod's menu offers workload actions:\n%s", s)
	}
	h.key(tcell.KeyEsc)

	// A Deployment can be restarted, scaled and deleted, in that order.
	h.showKind(deploymentsRow, "api")
	h.rune('a')
	s = h.waitFor("Actions: deployment/api", "(R) Rollout restart", "(S) Scale…", "(d) Delete…")
	if r, sc, d := strings.Index(s, "(R)"), strings.Index(s, "(S)"), strings.Index(s, "(d)"); r >= sc || sc >= d {
		t.Errorf("menu order is wrong:\n%s", s)
	}
	h.key(tcell.KeyEsc)

	// A DaemonSet runs one pod per node: no scaling.
	h.showKind(daemonSetsRow, "agent")
	h.rune('a')
	s = h.waitFor("Actions: daemonset/agent", "(R) Rollout restart", "(d) Delete…")
	if strings.Contains(s, "Scale…") {
		t.Errorf("a DaemonSet's menu offers scaling:\n%s", s)
	}
}

func TestRolloutRestart(t *testing.T) {

	act := &fakeActions{}
	h, res := actionsHarness(t, act)
	h.showKind(deploymentsRow, "api")
	_, lists := res.lastQuery("deployments")

	// R asks first; pods are replaced gradually, so a y is enough, and Cancel is the default.
	h.rune('R')
	s := h.waitFor("Restart deployment/api?", "Context    prod-cluster", "Namespace  web",
		"replaced a few at a time", "y confirms")
	if strings.Contains(s, "Type api") {
		t.Errorf("a restart shouldn't need the name typed:\n%s", s)
	}
	h.key(tcell.KeyEnter)
	h.waitGone("Restart deployment/api?")
	h.settle()
	if got := act.made(); len(got) != 0 {
		t.Fatalf("Enter on the default button restarted: %v", got)
	}

	h.rune('R')
	h.waitFor("Restart deployment/api?")
	h.rune('y')
	h.waitFor("✓ restarting deployment/api")
	if got := act.made(); len(got) != 1 || got[0] != "restart Deployment web/api" {
		t.Errorf("changes = %v, want the restart", got)
	}
	if _, n := res.lastQuery("deployments"); n != lists || res.watching("deployments") != 1 {
		t.Errorf("after the restart: %d lists (want %d), %d watches (want 1)", n, lists, res.watching("deployments"))
	}

	// A failure (e.g. a paused Deployment) is reported.
	act.mu.Lock()
	act.changeErr = errors.New("deployment/api is paused: resume its rollout first")
	act.mu.Unlock()
	h.rune('R')
	h.waitFor("Restart deployment/api?")
	h.rune('y')
	h.waitFor("✗ deployment/api is paused: resume its rollout first")
}

func TestScale(t *testing.T) {

	act := &fakeActions{replicas: 2}
	h, _ := actionsHarness(t, act)
	h.showKind(deploymentsRow, "api")

	// S opens the count, filled in with the current one; the change shows as you type.
	h.rune('S')
	s := h.waitFor("Scale deployment/api", "Context    prod-cluster", "Replicas   2", "New count:  2")
	if strings.Contains(s, "HorizontalPodAutoscaler") {
		t.Errorf("no HPA, but the dialog warns about one:\n%s", s)
	}
	h.key(tcell.KeyBackspace2)
	h.typing("5")
	h.waitFor("Replicas   2 → 5", "New count:  5")

	// Enter scales: typing the count was the confirmation.
	h.key(tcell.KeyEnter)
	h.waitFor("✓ scaling deployment/api to 5")
	if got := act.made(); len(got) != 1 || got[0] != "scale Deployment web/api to 5" {
		t.Errorf("changes = %v, want the scale to 5", got)
	}

	// The same count changes nothing.
	h.rune('S')
	h.waitFor("New count:  2")
	h.key(tcell.KeyEnter)
	h.waitFor("deployment/api already has 2 replicas")

	// Esc backs out.
	h.rune('S')
	h.waitFor("New count:  2")
	h.key(tcell.KeyEsc)
	h.waitGone("New count:  2")
	h.settle()
	if got := act.made(); len(got) != 1 {
		t.Errorf("changes = %v, want only the first scale", got)
	}
}

func TestScaleRejectsInvalidCounts(t *testing.T) {

	cases := map[string]string{
		"-1":             "can't be negative",
		"1.5":            "not a whole number",
		"0x10":           "not a whole number",
		"80 80":          "not a whole number",
		"abc":            "not a whole number",
		"2147483648":     "at most 2147483647",
		"99999999999999": "at most 2147483647",
		"-99999999999":   "can't be negative",
	}

	for typed, why := range cases {
		t.Run(typed, func(t *testing.T) {

			act := &fakeActions{replicas: 3}
			h, _ := actionsHarness(t, act)
			h.showKind(deploymentsRow, "api")

			// The typed text is kept as is and the count line says what's wrong with it.
			h.rune('S')
			h.waitFor("New count:  3")
			h.key(tcell.KeyBackspace2)
			h.typing(typed)
			h.waitFor("Replicas   3 → ⚠ " + why)
			if len(typed) <= 15 {
				h.waitFor("New count:  " + typed) // kept as typed, not filtered
			}

			// Enter sends nothing and the dialog stays open.
			h.key(tcell.KeyEnter)
			h.settle()
			if got := act.made(); len(got) != 0 {
				t.Fatalf("changes = %v, want none for %q", got, typed)
			}
			h.waitFor("Scale deployment/api", "⚠ "+why)
		})
	}
}

func TestScaleEmptyCountSaysWhyAndKeepsTyping(t *testing.T) {

	act := &fakeActions{replicas: 3}
	h, _ := actionsHarness(t, act)
	h.showKind(deploymentsRow, "api")

	// Empty + Enter: the reason shows and nothing is sent.
	h.rune('S')
	h.waitFor("New count:  3")
	h.key(tcell.KeyBackspace2)
	h.waitFor("Replicas   3 ")
	h.key(tcell.KeyEnter)
	h.waitFor("Replicas   3 → ⚠ type a count", "Scale deployment/api")
	h.settle()
	if got := act.made(); len(got) != 0 {
		t.Fatalf("changes = %v, want none for an empty count", got)
	}

	// Focus stays on the field, so typing goes on and Enter scales.
	h.typing("5")
	h.waitFor("Replicas   3 → 5", "New count:  5")
	h.key(tcell.KeyEnter)
	h.waitFor("✓ scaling deployment/api to 5")
	if got := act.made(); len(got) != 1 || got[0] != "scale Deployment web/api to 5" {
		t.Errorf("changes = %v, want the scale to 5", got)
	}
}

func TestScaleRejectedEnterKeepsFocus(t *testing.T) {

	act := &fakeActions{replicas: 3}
	h, _ := actionsHarness(t, act)
	h.showKind(deploymentsRow, "api")

	h.rune('S')
	h.waitFor("New count:  3")
	h.key(tcell.KeyBackspace2)
	h.typing("abc")
	h.key(tcell.KeyEnter)
	h.waitFor("⚠ not a whole number")

	// Still typing in the field: fix it in place and scale.
	for range 3 {
		h.key(tcell.KeyBackspace2)
	}
	h.typing("4")
	h.waitFor("Replicas   3 → 4")
	h.key(tcell.KeyEnter)
	h.waitFor("✓ scaling deployment/api to 4")
}

func TestScaleTrimsSpacesAndPlus(t *testing.T) {

	for _, typed := range []string{" 4", "4 ", "+4"} {
		act := &fakeActions{replicas: 3}
		h, _ := actionsHarness(t, act)
		h.showKind(deploymentsRow, "api")

		h.rune('S')
		h.waitFor("New count:  3")
		h.key(tcell.KeyBackspace2)
		h.typing(typed)
		h.waitFor("Replicas   3 → 4")
		h.key(tcell.KeyEnter)
		h.waitFor("✓ scaling deployment/api to 4")
		if got := act.made(); len(got) != 1 || got[0] != "scale Deployment web/api to 4" {
			t.Errorf("%q: changes = %v, want the scale to 4", typed, got)
		}
	}
}

func TestScaleBigJumpAsksFirst(t *testing.T) {

	act := &fakeActions{replicas: 3}
	h, _ := actionsHarness(t, act)
	h.showKind(deploymentsRow, "api")

	h.rune('S')
	h.waitFor("New count:  3")
	h.key(tcell.KeyBackspace2)
	h.typing("500")
	h.key(tcell.KeyEnter)

	// 3 → 500 asks first; n backs out without scaling.
	h.waitFor("Scale deployment/api to 500?", "That's a big jump: 3 → 500 replicas.")
	h.settle()
	if got := act.made(); len(got) != 0 {
		t.Fatalf("scaled before confirming: %v", got)
	}
	h.rune('n')
	h.waitGone("big jump")
	h.settle()
	if got := act.made(); len(got) != 0 {
		t.Fatalf("scaled after n: %v", got)
	}

	// y goes ahead.
	h.rune('S')
	h.waitFor("New count:  3")
	h.key(tcell.KeyBackspace2)
	h.typing("500")
	h.key(tcell.KeyEnter)
	h.waitFor("That's a big jump")
	h.rune('y')
	h.waitFor("✓ scaling deployment/api to 500")
	if got := act.made(); len(got) != 1 || got[0] != "scale Deployment web/api to 500" {
		t.Errorf("changes = %v, want the scale to 500", got)
	}
}

func TestBigJump(t *testing.T) {

	cases := []struct {
		current int32
		want    int
		big     bool
	}{
		{3, 30, false}, // 10× but under 50
		{3, 49, false},
		{3, 50, true},
		{5, 50, false}, // exactly 10×
		{5, 51, true},
		{0, 50, true},
		{0, 10, false},
		{100, 200, false},
	}
	for _, c := range cases {
		if got := bigJump(c.current, c.want); got != c.big {
			t.Errorf("bigJump(%d, %d) = %v, want %v", c.current, c.want, got, c.big)
		}
	}
}

func TestParseReplicas(t *testing.T) {

	if _, err := parseReplicas("  "); err == nil {
		t.Error("empty text parsed as a count")
	}
	if v, err := parseReplicas("2147483647"); err != nil || v != 2147483647 {
		t.Errorf("max int32 = %d, %v; want it accepted", v, err)
	}
	if v, err := parseReplicas("0"); err != nil || v != 0 {
		t.Errorf("0 = %d, %v; want it accepted", v, err)
	}
}

func TestScaleToZeroNeedsTheName(t *testing.T) {

	act := &fakeActions{replicas: 3}
	h, _ := actionsHarness(t, act)
	h.showKind(deploymentsRow, "api")

	h.rune('S')
	h.waitFor("New count:  3")
	h.key(tcell.KeyBackspace2)
	h.typing("0")
	h.key(tcell.KeyEnter)

	// Every pod would stop: that's a heavy change.
	h.waitFor("Scale deployment/api to 0?", "All of its pods stop: 3 → 0.", "Type api to confirm:")
	h.settle()
	if got := act.made(); len(got) != 0 {
		t.Fatalf("scaled to 0 before the name was typed: %v", got)
	}

	h.typing("api")
	h.key(tcell.KeyEnter)
	h.waitFor("✓ scaling deployment/api to 0")
	if got := act.made(); len(got) != 1 || got[0] != "scale Deployment web/api to 0" {
		t.Errorf("changes = %v, want the scale to 0", got)
	}
}

func TestScaleWarnsAboutAnHPA(t *testing.T) {

	h, _ := actionsHarness(t, &fakeActions{replicas: 2, hpa: "api-hpa"})
	h.showKind(deploymentsRow, "api")

	h.rune('S')
	h.waitFor("HorizontalPodAutoscaler api-hpa manages this workload", "change the count back")
}

func TestScaleCantReadTheCount(t *testing.T) {

	h, _ := actionsHarness(t, &fakeActions{replicasErr: errors.New("connection refused")})
	h.showKind(deploymentsRow, "api")

	h.rune('S')
	h.waitFor("✗ connection refused")
	if s := h.text(); strings.Contains(s, "New count:") {
		t.Errorf("the scale dialog opened without a count:\n%s", s)
	}
}

func TestWorkloadActionKinds(t *testing.T) {

	want := map[string][2]bool{ // restart, scale
		"Deployments": {true, true}, "StatefulSets": {true, true}, "DaemonSets": {true, false},
	}
	for _, k := range domain.NamespacedKinds {
		w := want[k.Title]
		if restartable(k) != w[0] || scalable(k) != w[1] {
			t.Errorf("%s: restartable %v, scalable %v; want %v, %v", k.Title, restartable(k), scalable(k), w[0], w[1])
		}
	}

	for kind, want := range map[string]string{
		"Deployment":  "a few at a time",
		"StatefulSet": "one at a time, highest ordinal first",
		"DaemonSet":   "every node",
	} {
		if got := strings.Join(restartDetails(domain.Kind{Kind: kind}), " "); !strings.Contains(got, want) {
			t.Errorf("restartDetails(%s) = %q, want it to mention %q", kind, got, want)
		}
	}
}

func TestScaleButtonRefusalPutsFocusBackInTheCount(t *testing.T) {

	act := &fakeActions{replicas: 3}
	h, _ := actionsHarness(t, act)
	h.showKind(deploymentsRow, "api")

	// Empty count, Tab Tab to Scale, Enter: the reason shows, nothing is sent, and focus is back in the count.
	h.rune('S')
	h.waitFor("New count:  3")
	h.key(tcell.KeyBackspace2)
	h.waitFor("Replicas   3 ")
	h.key(tcell.KeyTab)
	h.key(tcell.KeyTab)
	h.waitFor("▸ Scale ◂")
	h.key(tcell.KeyEnter)
	h.waitFor("Replicas   3 → ⚠ type a count")
	h.waitGone("▸ Scale ◂")
	if got := act.made(); len(got) != 0 {
		t.Fatalf("changes = %v, want none for an empty count", got)
	}

	// Typing goes into the count, and Enter scales.
	h.typing("4")
	h.waitFor("Replicas   3 → 4", "New count:  4")
	h.key(tcell.KeyEnter)
	h.waitFor("✓ scaling deployment/api to 4")
}
