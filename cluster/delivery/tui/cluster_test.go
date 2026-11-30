package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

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
}

func (f *fakeCluster) Info() (*domain.ClusterInfo, error) { return f.info, f.infoErr }
func (f *fakeCluster) Contexts() []domain.ContextInfo     { return f.contexts }
func (f *fakeCluster) Version(ctx context.Context) (string, error) {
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
	c.LoadVersion(runNow)
	if !strings.Contains(box.GetText(true), "Version   : v1.31.2") {
		t.Errorf("want the server version:\n%s", box.GetText(true))
	}

	c = NewCluster(&fakeCluster{info: testInfo(), verErr: errors.New("dial tcp: i/o timeout")})
	box, _ = c.ClusterInfo()
	c.LoadVersion(runNow)
	if !strings.Contains(box.GetText(true), "Version   : unreachable: dial tcp: i/o timeout") {
		t.Errorf("want the unreachable error:\n%s", box.GetText(true))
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
	n.Push(&nav.Screen{Name: "main", View: tview.NewBox()})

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
