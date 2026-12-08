package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// fakeCluster is a ClusterUsecase with fixed answers.
type fakeCluster struct {
	info     *domain.ClusterInfo
	infoErr  error
	contexts []domain.ContextInfo
	version  string
	verErr   error
	calls    int // Version calls
}

func (f *fakeCluster) Info() (*domain.ClusterInfo, error) { return f.info, f.infoErr }
func (f *fakeCluster) Contexts() []domain.ContextInfo     { return f.contexts }
func (f *fakeCluster) Version(ctx context.Context) (string, error) {
	f.calls++
	if _, ok := ctx.Deadline(); !ok {
		return "", errors.New("Version called without a deadline")
	}
	return f.version, f.verErr
}

func testInfo() *domain.ClusterInfo {
	return &domain.ClusterInfo{
		CurrentContext: "dev",
		ClusterName:    "dev-cluster",
		APIServerURL:   "https://10.0.0.1:6443",
		User:           "[admin]",
	}
}

func TestClusterInfoBox(t *testing.T) {

	c := NewCluster(&fakeCluster{info: testInfo()})

	box, err := c.ClusterInfo()
	if err != nil {
		t.Fatalf("ClusterInfo() error = %v", err)
	}

	text := box.GetText(true)
	for _, want := range []string{
		"Context   : dev",
		"Cluster   : dev-cluster",
		"API URL   : https://10.0.0.1:6443",
		"User      : [admin]", // escaped, so not swallowed as a colour tag
		"Version   : loading...",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("info box missing %q:\n%s", want, text)
		}
	}

	if strings.Contains(text, "Namespace") {
		t.Errorf("no namespace line expected without a namespace:\n%s", text)
	}
}

func TestClusterInfoError(t *testing.T) {

	boom := errors.New("no current context")
	if _, err := NewCluster(&fakeCluster{infoErr: boom}).ClusterInfo(); !errors.Is(err, boom) {
		t.Errorf("ClusterInfo() error = %v, want %v", err, boom)
	}
}

func TestSetNamespace(t *testing.T) {

	info := testInfo()
	info.SelectedNamespace = "default"
	c := NewCluster(&fakeCluster{info: info})
	box, _ := c.ClusterInfo()

	if !strings.Contains(box.GetText(true), "Namespace : default") {
		t.Errorf("want the kubeconfig namespace:\n%s", box.GetText(true))
	}

	c.SetNamespace("payments")
	if !strings.Contains(box.GetText(true), "Namespace : payments") {
		t.Errorf("want the viewed namespace:\n%s", box.GetText(true))
	}

	c.SetNamespace("")
	if !strings.Contains(box.GetText(true), "Namespace : default") {
		t.Errorf("clearing should restore the kubeconfig namespace:\n%s", box.GetText(true))
	}
}

func TestLoadVersion(t *testing.T) {

	runNow := func(f func()) { f() }

	c := NewCluster(&fakeCluster{info: testInfo(), version: "v1.31.2"})
	box, _ := c.ClusterInfo()
	c.LoadVersion(runNow, nil)
	if !strings.Contains(box.GetText(true), "Version   : v1.31.2") {
		t.Errorf("want the server version:\n%s", box.GetText(true))
	}

	c = NewCluster(&fakeCluster{info: testInfo(), verErr: errors.New("dial tcp: i/o timeout")})
	box, _ = c.ClusterInfo()
	c.LoadVersion(runNow, nil)
	if !strings.Contains(box.GetText(true), "Version   : unreachable: dial tcp: i/o timeout") {
		t.Errorf("want the unreachable error:\n%s", box.GetText(true))
	}
}

func TestRefreshRetriesUnreachableVersion(t *testing.T) {

	// queue hands each finished fetch to the test, which runs it as the UI goroutine would.
	results := make(chan func(), 4)
	queue := func(f func()) { results <- f }
	finish := func() {
		t.Helper()
		select {
		case f := <-results:
			f()
		case <-time.After(5 * time.Second):
			t.Fatal("version fetch did not finish")
		}
	}
	noFetch := func(why string) {
		t.Helper()
		select {
		case <-results:
			t.Fatalf("a version fetch ran: %s", why)
		case <-time.After(50 * time.Millisecond):
		}
	}

	fake := &fakeCluster{info: testInfo(), verErr: errors.New("context deadline exceeded")}
	c := NewCluster(fake)
	box, _ := c.ClusterInfo()

	// Startup: the server is unreachable.
	go c.LoadVersion(queue, nil)
	finish()
	if !strings.Contains(box.GetText(true), "unreachable") {
		t.Fatalf("want the unreachable error:\n%s", box.GetText(true))
	}

	// The connection comes back: the next automatic refresh retries, and only once while it runs.
	fake.verErr, fake.version = nil, "v1.32.13"
	c.Refresh(false, queue, nil)
	c.Refresh(false, queue, nil)
	finish()
	noFetch("a second fetch started while one was running")
	if !strings.Contains(box.GetText(true), "Version   : v1.32.13") {
		t.Fatalf("want the version after recovery:\n%s", box.GetText(true))
	}
	if fake.calls != 2 {
		t.Errorf("Version called %d times, want 2", fake.calls)
	}

	// Reachable again: automatic refreshes leave the version alone.
	c.Refresh(false, queue, nil)
	noFetch("automatic refresh re-fetched a good version")

	// r always re-fetches, and is tracked in the refresh status.
	var tracked []error
	c.Refresh(true, queue, func() func(error) { return func(err error) { tracked = append(tracked, err) } })
	finish()
	if fake.calls != 3 || len(tracked) != 1 || tracked[0] != nil {
		t.Errorf("manual refresh: %d calls, tracked %v; want 3 calls and one nil result", fake.calls, tracked)
	}
}

// pickerFixture opens the context picker and returns its list.
func pickerFixture(t *testing.T, contexts []domain.ContextInfo, warning string) (*tview.List, *tview.Application, *[]string) {

	t.Helper()

	app := tview.NewApplication()
	c := NewCluster(&fakeCluster{info: testInfo(), contexts: contexts})
	box, _ := c.ClusterInfo()

	n := nav.New(app, box, 0)
	t.Cleanup(n.Close)
	main := tview.NewBox()
	n.Push(&nav.Screen{Name: "main", View: main, Focus: []tview.Primitive{main}}) // the picker gives focus back to it

	picked := &[]string{}
	c.ContextPicker(n, warning, func(name string) { *picked = append(*picked, name) })

	list, _ := app.GetFocus().(*tview.List)
	return list, app, picked
}

func TestContextPicker(t *testing.T) {

	list, app, picked := pickerFixture(t, []domain.ContextInfo{
		{Name: "dev", Cluster: "dev-cluster", User: "dev-user"},
		{Name: "prod", Cluster: "prod-cluster", User: "admin", Namespace: "payments", Current: true},
	}, "")

	if list == nil {
		t.Fatal("ContextPicker should open a focused list")
	}
	if list.GetItemCount() != 2 {
		t.Fatalf("list has %d items, want 2", list.GetItemCount())
	}

	if list.GetCurrentItem() != 1 {
		t.Errorf("current item = %d, want the current context (1) preselected", list.GetCurrentItem())
	}

	main, detail := list.GetItemText(1)
	if !strings.Contains(main, "prod (current)") {
		t.Errorf("current context label = %q", main)
	}
	if !strings.Contains(detail, "cluster prod-cluster · user admin · namespace payments") {
		t.Errorf("detail = %q", detail)
	}
	if _, detail := list.GetItemText(0); !strings.Contains(detail, "namespace default") {
		t.Errorf("a context without a namespace should show default, got %q", detail)
	}

	enter := tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone)

	// Enter on the current context just closes the dialog.
	list.InputHandler()(enter, func(p tview.Primitive) { app.SetFocus(p) })
	if len(*picked) != 0 {
		t.Errorf("picking the current context switched to %q", *picked)
	}

	list.SetCurrentItem(0)
	list.InputHandler()(enter, func(p tview.Primitive) { app.SetFocus(p) })
	if len(*picked) != 1 || (*picked)[0] != "dev" {
		t.Errorf("picked = %q, want [dev]", *picked)
	}
}

func TestContextPickerWarning(t *testing.T) {

	list, _, _ := pickerFixture(t, []domain.ContextInfo{{Name: "dev", Current: true}}, "[yellow]switching stops 2 port-forward(s)[-]")
	if list == nil {
		t.Fatal("ContextPicker should open a focused list")
	}
	if !strings.Contains(list.GetTitle(), "switching stops 2 port-forward(s)") {
		t.Errorf("title = %q, want the warning", list.GetTitle())
	}
}

func TestContextPickerEmpty(t *testing.T) {

	list, _, _ := pickerFixture(t, nil, "")
	if list != nil {
		t.Error("no contexts: the picker should not open")
	}
}

func TestContextPickerFilters(t *testing.T) {

	list, app, picked := pickerFixture(t, []domain.ContextInfo{
		{Name: "dev", Cluster: "dev-cluster", User: "dev-user"},
		{Name: "qa-viewer", Cluster: "kind", User: "viewer"},
		{Name: "prod", Cluster: "prod-cluster", User: "admin", Current: true},
	}, "")

	send := func(p tview.Primitive, k tcell.Key, r rune) {
		p.InputHandler()(tcell.NewEventKey(k, r, tcell.ModNone), func(p tview.Primitive) { app.SetFocus(p) })
	}
	esc := func() { app.GetInputCapture()(tcell.NewEventKey(tcell.KeyEsc, 0, tcell.ModNone)) }

	// / opens the box; typing narrows by name, cluster or user, and letters aren't taken as keys.
	send(list, tcell.KeyRune, '/')
	box, ok := app.GetFocus().(*tview.InputField)
	if !ok {
		t.Fatalf("/ focused %T, want the filter box", app.GetFocus())
	}
	for _, r := range "view" {
		send(box, tcell.KeyRune, r)
	}
	if main, _ := list.GetItemText(0); list.GetItemCount() != 1 || !strings.Contains(main, "qa-viewer") || !strings.Contains(list.GetTitle(), "(1 of 3) [yellow]/view") {
		t.Fatalf("filtered list: %d items, first %q, title %q", list.GetItemCount(), main, list.GetTitle())
	}

	// Esc in the box clears the filter and returns to the list, the current context selected again.
	esc()
	if app.GetFocus() != list || list.GetItemCount() != 3 || list.GetCurrentItem() != 2 {
		t.Fatalf("after Esc in the box: focus %T, %d items, current %d", app.GetFocus(), list.GetItemCount(), list.GetCurrentItem())
	}

	// Enter keeps the filter; then Esc clears it, a second Esc closes the picker, and nothing was picked.
	send(list, tcell.KeyRune, '/')
	box = app.GetFocus().(*tview.InputField)
	send(box, tcell.KeyRune, 'd')
	send(box, tcell.KeyRune, 'e')
	send(box, tcell.KeyEnter, 0)
	if app.GetFocus() != list || list.GetItemCount() != 1 {
		t.Fatalf("after Enter: focus %T, %d items; want the list with the filter kept", app.GetFocus(), list.GetItemCount())
	}
	esc()
	if list.GetItemCount() != 3 || app.GetFocus() != list {
		t.Fatalf("Esc on a filtered list: %d items, focus %T; want the filter cleared and the picker open", list.GetItemCount(), app.GetFocus())
	}
	esc()
	if _, back := app.GetFocus().(*tview.Box); !back || len(*picked) != 0 {
		t.Errorf("second Esc: focus %T, picked %q; want the picker closed and nothing picked", app.GetFocus(), *picked)
	}
}
