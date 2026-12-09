package cmdpanel

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/internal/cmdlog"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// draw renders the panel on a w×h simulated screen and returns its rows.
func draw(t *testing.T, p *Panel, w, h int) []string {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(screen.Fini)
	screen.SetSize(w, h)

	p.Primitive().SetRect(0, 0, w, h)
	p.Primitive().Draw(screen)
	screen.Show()

	cells, cw, _ := screen.GetContents()
	var rows []string
	var b strings.Builder
	for i, c := range cells {
		if len(c.Runes) > 0 {
			b.WriteString(string(c.Runes))
		} else {
			b.WriteByte(' ')
		}
		if (i+1)%cw == 0 {
			rows = append(rows, b.String())
			b.Reset()
		}
	}
	return rows
}

func TestPanelShowsEachCommandsOutcome(t *testing.T) {

	rec := cmdlog.New(50)
	rec.Note("context dev")
	rec.Begin("kubectl version", false)(nil)
	rec.Begin("kubectl version", false)(nil)
	rec.Begin("kubectl get pods -n shop --watch", true)
	rec.Begin("kubectl describe node n1", false)
	rec.Begin("kubectl logs api-0 -n shop -f", true)(context.Canceled)
	rec.Begin("kubectl delete pods api-0 -n shop", false)(errors.New("not allowed: you can't delete pods in shop"))
	rec.Begin("kubectl get configmap [x] -n shop", false)(nil)

	p := New(rec)
	text := strings.Join(draw(t, p, 120, 12), "\n")

	for _, want := range []string{
		" kubectl · 6 commands · H to hide ", // the note isn't a command
		"# context dev",
		"✓ kubectl version ×2",
		"● kubectl get pods -n shop --watch",
		"running",
		"kubectl describe node n1",
		"■ kubectl logs api-0 -n shop -f",
		"stopped after 0ms",
		"✗ kubectl delete pods api-0 -n shop",
		"not allowed: you can't delete pods in s…", // long errors are cut
		"kubectl get configmap [x] -n shop",        // escaped, so brackets aren't taken as colour tags
	} {
		if !strings.Contains(text, want) {
			t.Errorf("panel lacks %q:\n%s", want, text)
		}
	}
}

func TestPanelKeepsTheOutcomeVisibleBesideLongCommands(t *testing.T) {

	rec := cmdlog.New(10)
	rec.Begin("kubectl get pods -n shop -l "+strings.Repeat("app=x,", 30), true)

	rows := draw(t, New(rec), 80, 5)
	if row := rows[1]; !strings.Contains(row, "…") || !strings.Contains(row, "running") {
		t.Errorf("a long command should be cut so the outcome shows:\n%s", row)
	}
}

func TestPanelFollowsTheNewestCommands(t *testing.T) {

	rec := cmdlog.New(50)
	for i := 0; i < 20; i++ {
		rec.Begin("kubectl get pod p"+string(rune('a'+i)), false)(nil)
	}

	p := New(rec)
	p.Render()
	text := strings.Join(draw(t, p, 100, Height), "\n")
	if !strings.Contains(text, "kubectl get pod pt") || strings.Contains(text, "kubectl get pod pa ") {
		t.Errorf("the panel should show the newest commands:\n%s", text)
	}
}

func TestPanelNeverTakesFocusButScrolls(t *testing.T) {

	rec := cmdlog.New(50)
	for i := 0; i < 20; i++ {
		rec.Begin("kubectl get pod p"+string(rune('a'+i)), false)(nil)
	}
	p := New(rec)
	draw(t, p, 100, Height)

	handler := p.Primitive().MouseHandler()
	focused := false
	setFocus := func(tview.Primitive) { focused = true }

	for _, action := range []tview.MouseAction{tview.MouseLeftDown, tview.MouseLeftClick, tview.MouseLeftDoubleClick, tview.MouseRightClick} {
		handler(action, tcell.NewEventMouse(5, 3, tcell.Button1, 0), setFocus)
	}
	if focused {
		t.Error("clicking the panel focused it, taking the keys from the screen")
	}

	// The wheel scrolls back through older commands.
	for i := 0; i < 20; i++ {
		handler(tview.MouseScrollUp, tcell.NewEventMouse(5, 3, tcell.WheelUp, 0), setFocus)
	}
	if text := strings.Join(draw(t, p, 100, Height), "\n"); !strings.Contains(text, "kubectl get pod pa") {
		t.Errorf("scrolling up should show the oldest commands:\n%s", text)
	}
}

func TestWatchRendersChangesUntilCancelled(t *testing.T) {

	rec := cmdlog.New(10)
	p := New(rec)

	renders := make(chan func(), 10)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		p.Watch(ctx, func(f func()) { renders <- f })
		close(done)
	}()

	// Subscribing happens on Watch's goroutine: record until a render arrives.
	deadline := time.After(2 * time.Second)
	for got := false; !got; {
		rec.Note("context dev")
		select {
		case f := <-renders:
			f()
			got = true
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			t.Fatal("no render after a change")
		}
	}
	if !strings.Contains(strings.Join(draw(t, p, 80, Height), "\n"), "# context dev") {
		t.Error("the render didn't show the change")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Watch didn't stop when its context ended")
	}
}

func TestDuration(t *testing.T) {
	cases := map[time.Duration]string{
		38 * time.Millisecond:             "38ms",
		1250 * time.Millisecond:           "1.2s",
		62 * time.Second:                  "1m02s",
		2*time.Hour + 5*time.Minute + 9e9: "2h05m",
	}
	for d, want := range cases {
		if got := duration(d); got != want {
			t.Errorf("duration(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestShorten(t *testing.T) {
	if got := shorten("forbidden", 9); got != "forbidden" {
		t.Errorf("a message that fits was cut: %q", got)
	}
	if got := shorten("forbidden!", 9); got != "forbidde…" {
		t.Errorf("got %q", got)
	}
}
