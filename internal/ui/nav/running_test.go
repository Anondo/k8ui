package nav

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// runningNav runs a navigator's app on a simulated screen, with a short status linger.
func runningNav(t *testing.T, interval time.Duration) (*Navigator, *tview.Application) {

	t.Helper()

	saved := statusLinger
	statusLinger = 50 * time.Millisecond
	t.Cleanup(func() { statusLinger = saved })

	screen := tcell.NewSimulationScreen("UTF-8")
	app := tview.NewApplication().SetScreen(screen)
	screen.SetSize(100, 30)

	n := New(app, tview.NewBox(), interval)
	app.SetRoot(n.Root(), true)

	done := make(chan struct{})
	go func() {
		_ = app.Run()
		close(done)
	}()

	t.Cleanup(func() {
		n.Stop()
		<-done
		n.Close()
	})

	// Queue waits for the event loop, so this also waits for the app to start.
	n.Queue(func() {})

	return n, app
}

// uiTitle reads the frame title on the UI goroutine.
func uiTitle(n *Navigator) string {
	var s string
	n.Queue(func() { s = title(n) })
	return s
}

// eventually polls cond until it holds or the test times out.
func eventually(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", desc)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestQueueRunsOnUIGoroutine(t *testing.T) {

	n, _ := runningNav(t, 0)

	ran := false
	n.Queue(func() { ran = true })
	if !ran {
		t.Error("Queue should return only after f has run")
	}
}

func TestNoticeClearsAfterLinger(t *testing.T) {

	n, _ := runningNav(t, 0)
	n.Queue(func() {
		n.Push(&Screen{Name: "main", View: tview.NewBox()})
		n.Notify("hello there")
	})

	if !strings.Contains(uiTitle(n), "hello there") {
		t.Fatalf("title = %q, want the notice", uiTitle(n))
	}
	eventually(t, "notice to clear", func() bool { return !strings.Contains(uiTitle(n), "hello there") })

	// A newer notice isn't cleared by an older one's timer.
	n.Queue(func() { n.Notify("first") })
	n.Queue(func() { n.Notify("second") })
	eventually(t, "second notice to clear", func() bool { return !strings.Contains(uiTitle(n), "second") })
}

func TestRefreshStatusClearsAfterLinger(t *testing.T) {

	n, _ := runningNav(t, 0)

	n.Queue(func() {
		n.Push(&Screen{Name: "main", View: tview.NewBox()})
		done := n.Track()
		done(nil)
	})

	if !strings.Contains(uiTitle(n), "✓ refreshed") {
		t.Fatalf("title = %q, want the refreshed status", uiTitle(n))
	}
	eventually(t, "status to clear", func() bool { return !strings.Contains(uiTitle(n), "refreshed") })
}

func TestAutoRefresh(t *testing.T) {

	n, _ := runningNav(t, 20*time.Millisecond)

	var auto, manual atomic.Int32
	n.Queue(func() {
		n.Push(&Screen{Name: "main", View: tview.NewBox(), Refresh: func(m bool) {
			if m {
				manual.Add(1)
			} else {
				auto.Add(1)
			}
		}})
	})

	eventually(t, "automatic refreshes", func() bool { return auto.Load() >= 3 })
	if manual.Load() != 0 {
		t.Errorf("timer refreshes counted as manual: %d", manual.Load())
	}
}

func TestAutoRefreshStopsOnClose(t *testing.T) {

	app := tview.NewApplication()
	n := New(app, tview.NewBox(), 10*time.Millisecond)

	var count atomic.Int32
	n.stack = append(n.stack, &Screen{Refresh: func(bool) { count.Add(1) }})

	// The app never runs, so ticks only queue; Close must still stop the timer goroutine promptly.
	n.Close()
	time.Sleep(50 * time.Millisecond)
	if count.Load() != 0 {
		t.Errorf("refresh ran %d times on an app that never started", count.Load())
	}
}

func TestSuspendAndFocus(t *testing.T) {

	n, app := runningNav(t, 0)

	ran := false
	var ok bool
	n.Queue(func() { ok = n.Suspend(func() { ran = true }) })
	if !ok || !ran {
		t.Errorf("Suspend() = %v, ran = %v; want the function run with the terminal handed over", ok, ran)
	}

	box := tview.NewBox()
	n.Queue(func() { n.SetFocus(box) })
	var focused tview.Primitive
	n.Queue(func() { focused = app.GetFocus() })
	if focused != box {
		t.Error("SetFocus should move keyboard focus")
	}
}

func TestQuitKeyStopsApp(t *testing.T) {

	screen := tcell.NewSimulationScreen("UTF-8")
	app := tview.NewApplication().SetScreen(screen)
	n := New(app, tview.NewBox(), 0)
	defer n.Close()
	app.SetRoot(n.Root(), true)
	n.Push(&Screen{Name: "main", View: tview.NewBox()})

	done := make(chan struct{})
	go func() {
		_ = app.Run()
		close(done)
	}()
	n.Queue(func() {})

	screen.InjectKey(tcell.KeyRune, 'q', tcell.ModNone)

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		app.Stop()
		t.Fatal("q did not stop the app")
	}
}
