package nav

import (
	"strings"
	"testing"

	"github.com/rivo/tview"
)

func TestHideAndShowHooks(t *testing.T) {

	n, _ := newTestNav(t)

	var events []string
	hooked := func(name string) *Screen {
		return &Screen{Name: name, View: tview.NewBox(),
			OnHide:  func() { events = append(events, "hide "+name) },
			OnShow:  func() { events = append(events, "show "+name) },
			OnClose: func() { events = append(events, "close "+name) },
		}
	}

	n.Push(hooked("main"))
	n.Push(hooked("web")) // covers main
	n.Push(hooked("logs"))
	n.Pop() // logs closes, web shows again
	n.Pop()

	want := "hide main, hide web, close logs, show web, close web, show main"
	if got := strings.Join(events, ", "); got != want {
		t.Errorf("events = %s\nwant %s", got, want)
	}

	// Screens without hooks are fine too.
	n.Push(&Screen{Name: "plain", View: tview.NewBox()})
	n.Push(&Screen{Name: "other", View: tview.NewBox()})
	n.Pop()
}

func TestContextEndsWithTheApp(t *testing.T) {

	n, _ := newTestNav(t)

	if n.Context().Err() != nil {
		t.Fatal("the context is cancelled before the app stopped")
	}
	n.Close()
	if n.Context().Err() == nil {
		t.Error("Close should cancel the context, so watches on the old cluster stop")
	}
	n.Close() // twice is fine
}

func TestLiveStatusFollowsTheTopScreen(t *testing.T) {

	n, _ := newTestNav(t)

	main := &Screen{Name: "", View: tview.NewBox()}
	n.Push(main)
	n.SetLive(main, "[green]●[-]")
	n.SetBadge("⇄ 1")
	if got := title(n); got != " K8UI · [green]●[-] · ⇄ 1 " {
		t.Errorf("title = %q, want the live status before the badge", got)
	}

	// A screen without a status covers it: the status goes with its screen.
	n.Push(&Screen{Name: "logs", View: tview.NewBox()})
	if got := title(n); strings.Contains(got, "●") {
		t.Errorf("title = %q, the covered screen's status shows", got)
	}
	n.Pop()
	if got := title(n); !strings.Contains(got, "●") {
		t.Errorf("title = %q, want the status back with its screen", got)
	}

	n.SetLive(main, "")
	if got := title(n); got != " K8UI · ⇄ 1 " {
		t.Errorf("title = %q, want the status gone", got)
	}
}
