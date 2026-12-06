package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/Anondo/k8ui/domain"
)

const dialRefused = `failed to list pods: Get "https://127.0.0.1:26443/api/v1/namespaces/qa-shop/pods": dial tcp 127.0.0.1:26443: connect: connection refused`

// drawTopRow draws p at width w and returns its top (border/title) row.
func drawTopRow(t *testing.T, p tview.Primitive, w int) string {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	defer screen.Fini()
	screen.SetSize(w, 6)
	p.SetRect(0, 0, w, 6)
	p.Draw(screen)
	var b strings.Builder
	for x := range w {
		r, _, _ := screen.Get(x, 0)
		b.WriteString(r)
	}
	return b.String()
}

func TestStaleListTitleKeepsTheCauseWhenNarrow(t *testing.T) {

	tbl := NewResourceTable(" Pods ", nil)
	tbl.SetData(podTable("a"))
	tbl.SetError("failed to list pods", errors.New(dialRefused))

	// The Pods panel's width at 80x24, then wider, then narrow again: refitted at each draw.
	for _, w := range []int{56, 200, 56} {
		row := drawTopRow(t, tbl.Layout(), w)
		if !strings.Contains(row, " Pods (refresh failed: ") || !strings.Contains(row, "connect: connection refused)") {
			t.Errorf("width %d: title row = %q, want Pods, the marker and the whole cause", w, row)
		}
		if w == 200 && !strings.Contains(row, "failed to list pods") {
			t.Errorf("width 200: title row = %q, want the reason's start too", row)
		}
	}
}

func TestStaleYAMLTitleKeepsTheCauseAt80x24(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.yaml = "kind: Secret\n"

	h := newHarness(t, deps)
	h.screen.SetSize(80, 24)
	h.push(func(n *navT, d Deps) *screenT {
		return YAMLScreen(n, d, domain.KindSecret, "qa-shop", "a-secret-with-a-rather-long-name")
	})
	h.waitFor("kind: Secret")

	res.mu.Lock()
	res.yamlErr = errors.New(dialRefused)
	res.mu.Unlock()
	h.rune('r')

	// The long title gives way so the end of the reason stays on screen.
	h.waitFor(" YAML: secret/a-secret-with", "… (refresh failed: …", "connect: connection refused)", "kind: Secret")
}

func TestStaleValuesTitleKeepsTheCauseAt80x24(t *testing.T) {

	deps, _, _, data, _ := testDeps()
	data.secret = testSecret()
	h := newHarness(t, deps)
	h.screen.SetSize(80, 24)
	h.push(secretScreen)
	h.waitFor("password")

	data.setErr(errors.New(dialRefused))
	h.rune('r')

	h.waitFor("Secret: db (Opaque) (refresh failed: …", "connect: connection refused)", "password")
}

func TestFitTitle(t *testing.T) {

	if got := fitTitle(" Pods ", "", 10); got != " Pods " {
		t.Errorf("no reason: %q, want the title unchanged", got)
	}

	// No width known (not drawn yet): only the 72-rune cap.
	got := fitTitle(" Pods ", dialRefused, 0)
	if !strings.HasPrefix(got, " Pods [red](refresh failed: failed to") || !strings.HasSuffix(got, "connection refused)[-] ") {
		t.Errorf("unlimited: %q, want the start and end of the reason", got)
	}

	for _, w := range []int{52, 40, 20} {
		got := fitTitle(" YAML: configmap/app-config · values masked (x to reveal) ", dialRefused, w)
		if tview.TaggedStringWidth(got) > w && w == 52 {
			t.Errorf("width %d: %q is %d wide", w, got, tview.TaggedStringWidth(got))
		}
		if !strings.HasSuffix(got, "connection refused)[-] ") {
			t.Errorf("width %d: %q, want the cause at the end", w, got)
		}
	}
}

func TestShortenStartAndCutTagged(t *testing.T) {
	if got := shortenStart("abcdef", 4); got != "…def" {
		t.Errorf("shortenStart = %q, want …def", got)
	}
	if got := shortenStart("abc", 4); got != "abc" {
		t.Errorf("shortenStart(short) = %q, want it unchanged", got)
	}
	if got := cutTagged(" Pods [yellow]/web[-] ", 7); got != " Pods [yellow][-]…" {
		t.Errorf("cutTagged = %q, want the title cut before the filter", got)
	}
	if got := cutTagged("abc", 0); got != "" {
		t.Errorf("cutTagged(width 0) = %q, want empty", got)
	}
}
