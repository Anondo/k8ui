package cmd

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Anondo/k8ui/internal/config"
	"github.com/Anondo/k8ui/internal/service"
	"github.com/Anondo/k8ui/internal/ui/theme"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// waitTimeout bounds every wait for the app to reach a state; generous, as CI's macOS runner under -race can take seconds to catch up.
const waitTimeout = 20 * time.Second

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
func runK8ui(t *testing.T, opts service.Options, before ...func()) (<-chan *simApp, <-chan error) {

	t.Helper()
	t.Setenv("KUBECONFIG", "")

	// Settings go to a temporary home, never the real ~/.k8ui; each test starts on the default theme.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AppData", home)

	savedOpts, savedRefresh, savedNewApp := k8sOpts, refreshInterval, newApp
	t.Cleanup(func() {
		k8sOpts, refreshInterval, newApp, themeName = savedOpts, savedRefresh, savedNewApp, ""
		theme.Apply(theme.Default)
	})

	k8sOpts, refreshInterval = opts, 0

	apps := make(chan *simApp, 10)
	newApp = func() *tview.Application {
		screen := tcell.NewSimulationScreen("UTF-8")
		app := tview.NewApplication().SetScreen(screen)
		screen.SetSize(160, 50)
		apps <- &simApp{t: t, app: app, screen: screen}
		return app
	}

	for _, f := range before {
		f()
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

// waitGone waits until the screen shows none of gone.
func (a *simApp) waitGone(gone ...string) {
	a.t.Helper()
	deadline := time.Now().Add(waitTimeout)
	for {
		s := a.text()
		ok := true
		for _, g := range gone {
			ok = ok && !strings.Contains(s, g)
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			a.t.Fatalf("timed out waiting for %q to go; screen:\n%s", gone, s)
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
	a.waitFor("Switch kubeconfig context (stops port-forwards)", "only on r (--refresh 0)")
	a.key(tcell.KeyEnd) // the help scrolls; its last lines are below the fold
	a.waitFor("Show / hide the kubectl commands k8ui runs")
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
	a.waitFor("H / I     Cmds / Description")

	// Click the H, then its name: each toggles the panel (apart, so they aren't a double-click).
	a.clickText("H / I     Cmds", 0)
	a.waitFor(" kubectl · ")
	time.Sleep(tview.DoubleClickInterval + 100*time.Millisecond)
	a.clickText("Cmds / Description", 0)
	a.waitGone(" kubectl · ")

	a.rune('q')
	wantExit(t, done, "")
}

func TestRunIHidesTheDescriptions(t *testing.T) {

	saved := hideDescription
	t.Cleanup(func() { hideDescription = saved })
	hideDescription = true // --hide-description

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})

	// Started hidden: the lists have the screen, and Tab skips the hidden panel.
	a := next(t, apps)
	a.waitFor("Nodes (Enter to open)")
	a.waitGone("No Resource Selected")

	// I shows them, and I again hides them; so does clicking I or Description in the Keys box.
	a.rune('I')
	a.waitFor("No Resource Selected")
	a.rune('I')
	a.waitGone("No Resource Selected")
	a.clickText("H / I     Cmds", 4)
	a.waitFor("No Resource Selected")
	time.Sleep(tview.DoubleClickInterval + 100*time.Millisecond)
	a.clickText("Cmds / Description", 7)
	a.waitGone("No Resource Selected")
	if !hideDescription {
		t.Error("hidden with I, but a context switch would show them again")
	}

	// On a screen without a description panel, I says what it did, as nothing on screen changes.
	a.rune('F')
	a.waitFor("K8UI › port-forwards")
	a.rune('I')
	a.waitFor("description panels shown")
	a.rune('I')
	a.waitFor("description panels hidden · I shows them")
	a.key(tcell.KeyEsc)
	a.waitFor("Nodes (Enter to open)")
	a.waitGone("No Resource Selected")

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

// settingsFile is the settings file under the test's home (runK8ui sets it): ~/.k8ui, or %AppData%\k8ui on Windows.
func settingsFile(t *testing.T) string {
	t.Helper()
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRunPickingAThemeRebuildsAndSavesIt(t *testing.T) {

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})

	a := next(t, apps)
	a.waitFor("Nodes (Enter to open)", "Tab / T   Next panel / Theme")

	// T lists the themes, the current one marked, with a preview.
	a.rune('T')
	a.waitFor(" Theme ", "default (current)", "batman", "captain-america", "Pods (shop)", "CrashLoop", "Enter apply")

	// Pick batman (right after default): the UI is rebuilt in it, says so, and saves it.
	a.key(tcell.KeyDown)
	a.key(tcell.KeyEnter)

	b := next(t, apps)
	b.waitFor("Nodes (Enter to open)", "✓ theme batman")
	if theme.Current().Name != "batman" {
		t.Errorf("current theme = %q, want batman", theme.Current().Name)
	}
	if got, err := os.ReadFile(settingsFile(t)); err != nil || !strings.Contains(string(got), "theme: batman") {
		t.Errorf("settings file = %q, %v; want the theme saved", got, err)
	}

	// The panel's background is the theme's, not the terminal's.
	b.app.QueueUpdate(func() {})
	for _, text := range []string{"Nodes (Enter to open)", "no resources found"} {
		if fg, bg, _ := cellStyle(b, text).Decompose(); bg != theme.Current().Background || fg == tcell.ColorDefault {
			t.Errorf("%q is %v on %v, want batman's colours, not the terminal's", text, fg, bg)
		}
	}

	// The cluster connection carried on: no new context marker in the command history.
	b.rune('H')
	b.waitFor(" kubectl · ")
	if n := strings.Count(b.text(), "# context dev"); n != 1 {
		t.Errorf("found %d context markers, want 1 (a new theme isn't a new connection)", n)
	}

	b.rune('q')
	wantExit(t, done, "")
}

// cellStyle returns the style of the first cell of text on screen.
func cellStyle(a *simApp, text string) tcell.Style {
	a.t.Helper()
	for y, line := range strings.Split(a.text(), "\n") {
		if i := strings.Index(line, text); i >= 0 {
			_, style, _ := a.screen.Get(len([]rune(line[:i])), y)
			return style
		}
	}
	a.t.Fatalf("%q isn't on screen", text)
	return tcell.StyleDefault
}

func TestRunPickingTheCurrentThemeChangesNothing(t *testing.T) {

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})

	a := next(t, apps)
	a.waitFor("Nodes (Enter to open)")
	a.rune('T')
	a.waitFor("default (current)")
	a.key(tcell.KeyEnter)

	select {
	case <-apps:
		t.Fatal("picking the current theme should not rebuild the UI")
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := os.Stat(settingsFile(t)); err == nil {
		t.Error("picking the current theme shouldn't write the settings")
	}

	a.rune('q')
	wantExit(t, done, "")
}

func TestRunThemeSaveFailureStillApplies(t *testing.T) {

	saved := saveTheme
	t.Cleanup(func() { saveTheme = saved })
	saveTheme = func(string) error { return errors.New("can't be written: read-only file system") }

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)})

	a := next(t, apps)
	a.waitFor("Nodes (Enter to open)")
	a.rune('T')
	a.waitFor("default (current)")
	a.key(tcell.KeyDown)
	a.key(tcell.KeyEnter)

	b := next(t, apps)
	b.waitFor("⚠ theme batman, not saved: " + settingsPath() + " can't be written: read-only file system")

	b.rune('q')
	wantExit(t, done, "")
}

func TestRunStartsWithTheSavedOrFlaggedTheme(t *testing.T) {

	srv := fakeCluster(t)

	// writeSettings saves content as the settings file, once the test's home is set.
	writeSettings := func(content string) func() {
		return func() {
			path := settingsFile(t)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Error(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Error(err)
			}
		}
	}

	cases := []struct {
		name      string
		flag      string
		settings  string
		wantTheme string
		wantText  string
	}{
		{"saved theme", "", "theme: nord\n", "nord", ""},
		{"flag beats the saved one", "dracula", "theme: nord\n", "dracula", ""},
		{"unknown saved theme", "", "theme: joker\n", "default", "⚠ no theme joker ({path}): using default; T picks one"},
		{"broken settings", "", "theme: [nord\n", "default", "⚠ {path} isn't valid YAML (line 1): using the defaults"},
		{"broken settings, theme flag", "dracula", "theme: [nord\n", "dracula", "⚠ {path} isn't valid YAML (line 1): using the defaults"},
		{"a bad value", "", "theme: nord\nshow-commands: maybe\n", "default", "⚠ {path} has a bad show-commands: true or false expected: using the defaults"},
		{"no settings", "", "", "default", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {

			var before []func()
			if tc.settings != "" {
				before = append(before, writeSettings(tc.settings))
			}
			before = append(before, func() { themeName = tc.flag })

			apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)}, before...)
			a := next(t, apps)
			a.waitFor("Nodes (Enter to open)", strings.ReplaceAll(tc.wantText, "{path}", settingsPath()))

			if got := theme.Current().Name; got != tc.wantTheme {
				t.Errorf("theme = %q, want %q", got, tc.wantTheme)
			}

			a.rune('q')
			wantExit(t, done, "")
		})
	}
}

func TestThemeFlagIsChecked(t *testing.T) {

	t.Cleanup(func() { themeName = "" })

	themeName = "joker"
	if err := checkFlags(nil, nil); err == nil || !strings.Contains(err.Error(), "pick one of default, batman") {
		t.Errorf("checkFlags() = %v, want the theme names listed", err)
	}

	themeName = "Batman"
	if err := checkFlags(nil, nil); err != nil {
		t.Errorf("checkFlags() = %v, want theme names to ignore case", err)
	}
}

// useSettings writes content as the settings file once the test's home is set, and marks the flags given; the panels and flags are put back after.
func useSettings(t *testing.T, content string, given ...string) func() {
	savedGiven, savedCmds, savedDesc, savedFailed := flagGiven, showCommands, hideDescription, saveFailed
	t.Cleanup(func() {
		flagGiven, showCommands, hideDescription, saveFailed = savedGiven, savedCmds, savedDesc, savedFailed
	})
	return func() {
		showCommands, hideDescription, saveFailed = false, false, false
		flagGiven = func(name string) bool { return slices.Contains(given, name) }
		if content == "" {
			return
		}
		path := settingsFile(t)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Error(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Error(err)
		}
	}
}

func TestRunUsesTheSavedPanelsAndRefreshUnderTheFlags(t *testing.T) {

	srv := fakeCluster(t)
	saved := "show-commands: true\nhide-description: true\nrefresh: 10s\n"

	cases := []struct {
		name, settings string
		flags          func()
		given          []string
		cmds, desc     bool
		polled, notice string
	}{
		{"saved", saved, nil, nil, true, false, "every 10s", ""},
		{"flags beat the saved ones", saved, func() { showCommands, hideDescription, refreshInterval = false, false, 3*time.Second },
			[]string{"show-commands", "hide-description", "refresh"}, false, true, "every 3s", ""},
		{"nothing saved", "", nil, nil, false, true, "only on r (--refresh 0)", ""},
		{"polling off", "refresh: 0\n", nil, nil, false, true, "only on r (--refresh 0)", ""},
		{"no unit", "refresh: 10\n", nil, nil, false, true, "only on r (--refresh 0)", "⚠ refresh 10 ({path}) isn't a duration like 10s: using 0s"},
		{"too often", "refresh: 500ms\n", nil, nil, false, true, "only on r (--refresh 0)", "⚠ refresh 500ms ({path}) must be 0 or at least 1s: using 0s"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {

			before := []func(){useSettings(t, tc.settings, tc.given...)}
			if tc.flags != nil {
				before = append(before, tc.flags)
			}
			apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)}, before...)
			a := next(t, apps)
			a.waitFor("Nodes (Enter to open)", strings.ReplaceAll(tc.notice, "{path}", settingsPath()))

			if tc.cmds {
				a.waitFor(" kubectl · ")
			} else {
				a.waitGone(" kubectl · ")
			}
			if tc.desc {
				a.waitFor("No Resource Selected")
			} else {
				a.waitGone("No Resource Selected")
			}
			a.rune('?')
			a.key(tcell.KeyEnd)
			a.waitFor("Node usage is polled " + tc.polled)
			a.key(tcell.KeyEsc)

			a.rune('q')
			wantExit(t, done, "")
		})
	}
}

func TestRunRemembersThePanels(t *testing.T) {

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)}, useSettings(t, "# mine\ntheme: nord\n"))
	a := next(t, apps)
	a.waitFor("Nodes (Enter to open)")

	// H and I save their state as they change it, leaving the rest of the file alone.
	a.rune('H')
	a.waitFor(" kubectl · ")
	a.rune('I')
	a.waitGone("No Resource Selected")
	a.rune('H')
	a.waitGone(" kubectl · ")
	want := "# mine\ntheme: nord\nshow-commands: false\nhide-description: true\n"
	deadline := time.Now().Add(waitTimeout)
	for {
		b, _ := os.ReadFile(settingsFile(t))
		if string(b) == want {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("settings file = %q, want %q", b, want)
		}
		time.Sleep(20 * time.Millisecond)
	}

	a.rune('q')
	wantExit(t, done, "")
}

func TestRunSaysOnceThatThePanelsCantBeSaved(t *testing.T) {

	savedCmds, savedDesc := saveShowCommands, saveHideDescription
	t.Cleanup(func() { saveShowCommands, saveHideDescription = savedCmds, savedDesc })
	failing := func(bool) error { return errors.New("can't be written: read-only file system") }
	saveShowCommands, saveHideDescription = failing, failing

	srv := fakeCluster(t)
	apps, done := runK8ui(t, service.Options{Kubeconfig: kubeconfig(t, srv.URL)}, useSettings(t, ""))
	a := next(t, apps)
	a.waitFor("Nodes (Enter to open)")

	// The toggle still works for this run, and the title says why it won't last.
	a.rune('H')
	a.waitFor(" kubectl · ", "⚠ not saved for next time: "+settingsPath()+" can't be written: read-only file system")

	a.rune('q')
	wantExit(t, done, "")
}

func TestRememberWarnsOnce(t *testing.T) {

	saved := saveFailed
	t.Cleanup(func() { saveFailed = saved })
	saveFailed = false

	var got []string
	notify := func(s string) { got = append(got, s) }
	remember(notify, nil)
	remember(notify, errors.New("can't be written: read-only file system"))
	remember(notify, errors.New("can't be written: read-only file system"))
	if len(got) != 1 || !strings.Contains(got[0], "not saved for next time") {
		t.Errorf("notices = %q, want one", got)
	}
}
