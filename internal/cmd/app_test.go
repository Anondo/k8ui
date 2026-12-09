package cmd

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Anondo/k8ui/internal/service"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const waitTimeout = 5 * time.Second

// simApp is one run's application and the simulated screen it draws on.
type simApp struct {
	t      *testing.T
	app    *tview.Application
	screen tcell.SimulationScreen
}

// fakeCluster starts an API server that answers /version and returns empty tables for every listing.
func fakeCluster(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(`{"major":"1","minor":"31","gitVersion":"v1.31.2"}`))
			return
		}
		_, _ = w.Write([]byte(`{"kind":"Table","apiVersion":"meta.k8s.io/v1","columnDefinitions":[{"name":"Name","type":"string","priority":0}],"rows":[]}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// kubeconfig writes a kubeconfig with "dev" (current) and "prod" contexts on server, and a "broken" one.
func kubeconfig(t *testing.T, server string) string {
	t.Helper()
	cfg := `apiVersion: v1
kind: Config
current-context: dev
clusters:
- name: dev-cluster
  cluster: {server: ` + server + `, insecure-skip-tls-verify: true}
- name: prod-cluster
  cluster: {server: ` + server + `, insecure-skip-tls-verify: true}
users:
- name: admin
  user: {token: t}
contexts:
- name: dev
  context: {cluster: dev-cluster, user: admin}
- name: prod
  context: {cluster: prod-cluster, user: admin, namespace: payments}
- name: broken
  context: {cluster: gone, user: admin}
`
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// runK8ui runs the k8ui command in the background with opts, each run on a simulated screen sent to the returned channel.
func runK8ui(t *testing.T, opts service.Options) (<-chan *simApp, <-chan error) {

	t.Helper()
	t.Setenv("KUBECONFIG", "")

	savedOpts, savedRefresh, savedNewApp := k8sOpts, refreshInterval, newApp
	t.Cleanup(func() { k8sOpts, refreshInterval, newApp = savedOpts, savedRefresh, savedNewApp })

	k8sOpts, refreshInterval = opts, 0

	apps := make(chan *simApp, 10)
	newApp = func() *tview.Application {
		screen := tcell.NewSimulationScreen("UTF-8")
		app := tview.NewApplication().SetScreen(screen)
		screen.SetSize(160, 50)
		apps <- &simApp{t: t, app: app, screen: screen}
		return app
	}

	done := make(chan error, 1)
	go func() { done <- k8ui(rootCMD, nil) }()

	return apps, done
}

// next waits for the next run's app.
func next(t *testing.T, apps <-chan *simApp) *simApp {
	t.Helper()
	select {
	case a := <-apps:
		t.Cleanup(a.app.Stop) // in case the test fails before quitting
		return a
	case <-time.After(waitTimeout):
		t.Fatal("k8ui did not start an app")
		return nil
	}
}

// text draws the app and returns what is on screen.
func (a *simApp) text() string {
	a.t.Helper()
	a.app.QueueUpdateDraw(func() {})
	out := make(chan string, 1)
	a.app.QueueUpdate(func() {
		cells, w, _ := a.screen.GetContents()
		var b strings.Builder
		for i, c := range cells {
			if len(c.Runes) > 0 {
				b.WriteString(string(c.Runes))
			} else {
				b.WriteByte(' ')
			}
			if (i+1)%w == 0 {
				b.WriteByte('\n')
			}
		}
		out <- b.String()
	})
	select {
	case s := <-out:
		return s
	case <-time.After(waitTimeout):
		a.t.Fatal("app is not running")
		return ""
	}
}

// waitFor waits until the screen shows every want.
func (a *simApp) waitFor(want ...string) {
	a.t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for {
		s := a.text()
		ok := true
		for _, w := range want {
			ok = ok && strings.Contains(s, w)
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			a.t.Fatalf("timed out waiting for %q; screen:\n%s", want, s)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (a *simApp) key(k tcell.Key) { a.screen.InjectKey(k, 0, tcell.ModNone) }
func (a *simApp) rune(r rune)     { a.screen.InjectKey(tcell.KeyRune, r, tcell.ModNone) }

// wantExit waits for k8ui to return and checks its error.
func wantExit(t *testing.T, done <-chan error, wantErr string) {
	t.Helper()
	select {
	case err := <-done:
		switch {
		case wantErr == "" && err != nil:
			t.Errorf("k8ui returned %v, want nil", err)
		case wantErr != "" && (err == nil || !strings.Contains(err.Error(), wantErr)):
			t.Errorf("k8ui returned %v, want an error containing %q", err, wantErr)
		}
	case <-time.After(waitTimeout):
		t.Fatal("k8ui did not exit")
	}
}

func TestRunQuit(t *testing.T) {

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})

	a := next(t, apps)
	a.waitFor("Context   : dev", "Version   : v1.31.2", "Namespace : default", "Nodes (Enter to open)")

	a.rune('q')
	wantExit(t, done, "")
}

// The API server is unreachable at startup (e.g. a bastion tunnel is down), then comes back:
// a refresh must bring the version back, not just the tables.
func TestRunVersionRecoversOnRefresh(t *testing.T) {

	var down atomic.Bool
	down.Store(true)
	healthy := fakeCluster(t)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(w, "tunnel down", http.StatusServiceUnavailable)
			return
		}
		healthy.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})

	a := next(t, apps)
	a.waitFor("Version   : unreachable")

	down.Store(false)
	a.rune('r')
	a.waitFor("Version   : v1.31.2")

	a.rune('q')
	wantExit(t, done, "")
}

func TestRunSwitchContext(t *testing.T) {

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL), Namespace: "ops"})

	a := next(t, apps)
	a.waitFor("Context   : dev", "Namespace : ops")

	// c is copy on the values and YAML screens, so it doesn't open the context picker.
	a.rune('c')
	time.Sleep(200 * time.Millisecond)
	if strings.Contains(a.text(), "Switch context") {
		t.Fatal("c opened the context picker, so it would steal copy on the values and YAML screens")
	}

	// K lists the contexts (broken, dev, prod) with dev current; pick prod.
	a.rune('K')
	a.waitFor("Switch context", "dev (current)", "prod")
	a.key(tcell.KeyDown)
	a.key(tcell.KeyEnter)

	// The UI is rebuilt for prod, using prod's own namespace rather than --namespace.
	b := next(t, apps)
	b.waitFor("Context   : prod", "Namespace : payments", "✓ switched to context prod")

	b.rune('q')
	wantExit(t, done, "")
}

func TestRunSwitchFailureFallsBack(t *testing.T) {

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})

	a := next(t, apps)
	a.waitFor("Context   : dev")

	// broken can't load: k8ui comes back on dev and says why.
	a.rune('K')
	a.waitFor("Switch context", "broken")
	a.key(tcell.KeyUp)
	a.key(tcell.KeyEnter)

	b := next(t, apps)
	b.waitFor("Context   : dev", `⚠ couldn't switch to broken: context "broken" refers to cluster "gone"`)

	b.rune('q')
	wantExit(t, done, "")
}

func TestRunPickingCurrentContextStays(t *testing.T) {

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})

	a := next(t, apps)
	a.waitFor("Context   : dev")

	a.rune('K')
	a.waitFor("dev (current)")
	a.key(tcell.KeyEnter) // the current context is preselected
	a.waitFor("Nodes (Enter to open)")

	select {
	case <-apps:
		t.Fatal("picking the current context should not restart the UI")
	case <-time.After(200 * time.Millisecond):
	}

	a.rune('q')
	wantExit(t, done, "")
}

func TestRunForwardsKeyAndHelp(t *testing.T) {

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})

	a := next(t, apps)
	a.waitFor("Nodes (Enter to open)")

	a.rune('F')
	a.waitFor("K8UI › port-forwards", "no port-forwards")
	a.rune('F') // already open: no second copy
	a.key(tcell.KeyEsc)
	a.waitFor("Nodes (Enter to open)")

	a.rune('?')
	a.waitFor("Switch kubeconfig context (stops port-forwards)", "Show / hide the kubectl commands k8ui runs", "only on r (--refresh 0)")
	a.key(tcell.KeyEsc)

	a.rune('q')
	wantExit(t, done, "")
}

func TestRunStartupError(t *testing.T) {

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL), Context: "broken"})

	wantExit(t, done, `context "broken" refers to cluster "gone"`)

	select {
	case <-apps:
		t.Error("no UI should start when the first context can't load")
	default:
	}
}

func TestRunReadOnlySaysSoInTheTitle(t *testing.T) {

	saved := readOnly
	t.Cleanup(func() { readOnly = saved })

	// Without --read-only the title doesn't say it.
	readOnly = false
	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})
	a := next(t, apps)
	a.waitFor("Context   : dev", " K8UI · ● ")
	if strings.Contains(a.text(), "read-only") {
		t.Fatalf("title says read-only without --read-only:\n%s", a.text())
	}
	a.rune('q')
	wantExit(t, done, "")

	// With it, the title says read-only right after the breadcrumb, and still does after a context switch.
	readOnly = true
	apps, done = runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})
	a = next(t, apps)
	a.waitFor("Context   : dev", " K8UI · read-only · ● ")
	a.rune('K')
	a.waitFor("Switch context", "prod")
	a.key(tcell.KeyDown)
	a.key(tcell.KeyEnter)
	b := next(t, apps)
	b.waitFor("Context   : prod", " K8UI · read-only")
	b.rune('q')
	wantExit(t, done, "")
}

func TestRunCommandsPanel(t *testing.T) {

	saved := showCommands
	t.Cleanup(func() { showCommands = saved })
	showCommands = false

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})

	// Hidden by default; H shows what ran so far, the main screen's watches still running.
	a := next(t, apps)
	a.waitFor("Nodes (Enter to open)")
	if strings.Contains(a.text(), " kubectl · ") {
		t.Fatalf("the commands panel shows without --show-commands:\n%s", a.text())
	}
	a.rune('H')
	a.waitFor(" kubectl · ", "# context dev", "✓ kubectl version", "● kubectl get nodes --watch", "running", "H to hide")
	if os.Getenv("K8UI_DUMP") != "" {
		t.Log("\n" + a.text())
	}

	// The choice survives a context switch, whose watches stop.
	a.rune('K')
	a.waitFor("Switch context", "prod")
	a.key(tcell.KeyDown)
	a.key(tcell.KeyEnter)
	b := next(t, apps)
	b.waitFor("# context prod", "■ kubectl get nodes --watch", "stopped after")

	b.rune('H')
	time.Sleep(100 * time.Millisecond)
	if strings.Contains(b.text(), " kubectl · ") {
		t.Fatalf("H didn't hide the commands panel:\n%s", b.text())
	}

	b.rune('q')
	wantExit(t, done, "")
}

func TestRunShowCommandsStartsWithThePanelOpen(t *testing.T) {

	saved := showCommands
	t.Cleanup(func() { showCommands = saved })
	showCommands = true

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})

	a := next(t, apps)
	a.waitFor(" kubectl · ", "kubectl get namespaces --watch")

	a.rune('q')
	wantExit(t, done, "")
}

func TestRunClickingHInTheKeysBoxTogglesTheCommandsPanel(t *testing.T) {

	saved := showCommands
	t.Cleanup(func() { showCommands = saved })
	showCommands = false

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})

	a := next(t, apps)
	a.waitFor("F / K / H Forwards / Context / Cmds")

	// Click the H, then its name: each toggles the panel (apart, so they aren't a double-click).
	a.clickText("F / K / H", 8)
	a.waitFor(" kubectl · ")
	time.Sleep(tview.DoubleClickInterval + 100*time.Millisecond)
	a.clickText("Forwards / Context / Cmds", 21)
	deadline := time.Now().Add(waitTimeout)
	for strings.Contains(a.text(), " kubectl · ") {
		if time.Now().After(deadline) {
			t.Fatal("clicking Cmds in the Keys box didn't hide the panel")
		}
		time.Sleep(20 * time.Millisecond)
	}

	a.rune('q')
	wantExit(t, done, "")
}

// clickText clicks offset columns into the first place text shows on screen.
func (a *simApp) clickText(text string, offset int) {
	a.t.Helper()
	for y, line := range strings.Split(a.text(), "\n") {
		if i := strings.Index(line, text); i >= 0 {
			x := len([]rune(line[:i])) + offset
			a.screen.InjectMouse(x, y, tcell.ButtonPrimary, tcell.ModNone)
			a.screen.InjectMouse(x, y, tcell.ButtonNone, tcell.ModNone)
			return
		}
	}
	a.t.Fatalf("%q isn't on screen", text)
}
