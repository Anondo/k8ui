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
	h.typing("x5") // letters aren't accepted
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
