package tui

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// baseScreen is an empty first screen for dialogs to open over.
func baseScreen(*navT, Deps) *screenT {
	return &screenT{Name: "base", View: tview.NewBox()}
}

func TestForwardsScreen(t *testing.T) {

	deps, _, _, _, fwd := testDeps()
	started := time.Now().Add(-90 * time.Second)
	fwd.list = []domain.Forward{
		{
			ID:             1,
			ForwardRequest: domain.ForwardRequest{Namespace: "web", Name: "web-0", LocalPort: 8080, RemotePort: 80},
			Pod:            "web-0", PodPort: 80, Status: domain.ForwardActive, Started: started,
		},
		{
			ID:             2,
			ForwardRequest: domain.ForwardRequest{Namespace: "web", Service: true, Name: "api", LocalPort: 9000, RemotePort: 80},
			Status:         domain.ForwardFailed, Err: "service api has no ready pods", Started: started,
		},
	}

	h := newHarness(t, deps)
	h.push(baseScreen)
	h.push(ForwardsScreen)

	h.waitFor("Port-forwards", "localhost:8080", "web/pod/web-0:80", "web-0:80", "active", "1m",
		"Local:    localhost:8080", "Pod:      web-0:80")

	h.key(tcell.KeyDown)
	h.waitFor("web/svc/api:80", "resolving...", "Error:    service api has no ready pods")

	// d stops the selected forward.
	h.rune('d')
	h.eventually("Stop(2)", func() bool { return reflect.DeepEqual(fwd.stoppedIDs(), []int{2}) })

	// Changes from the manager re-render the list.
	fwd.update(fwd.list[:1])
	h.waitGone("web/svc/api:80")

	// Closing the screen unsubscribes.
	if n := fwd.subscribers(); n != 1 {
		t.Errorf("subscribers = %d while open, want 1", n)
	}
	h.key(tcell.KeyEsc)
	h.waitTop("base")
	if n := fwd.subscribers(); n != 0 {
		t.Errorf("subscribers = %d after closing, want 0", n)
	}
}

func TestForwardsScreenTakesKeysWhenTheLastForwardGoes(t *testing.T) {

	deps, _, _, _, fwd := testDeps()
	for id := 1; id <= 3; id++ {
		fwd.list = append(fwd.list, domain.Forward{ID: id, Status: domain.ForwardActive, Started: time.Now(),
			ForwardRequest: domain.ForwardRequest{Namespace: "web", Name: fmt.Sprintf("web-%d", id), LocalPort: 8080 + id, RemotePort: 80}})
	}

	h := newHarness(t, deps)
	h.push(baseScreen)
	h.push(ForwardsScreen)
	h.waitFor("localhost:8083")
	h.key(tcell.KeyDown)
	h.key(tcell.KeyDown)
	h.waitFor("Local:    localhost:8083")

	// The selected (third) forward and the rest go: ↓ on the message must not freeze the UI.
	fwd.update(nil)
	h.waitFor("no port-forwards")
	h.key(tcell.KeyDown)
	h.key(tcell.KeyEsc)
	h.waitTop("base")
}

func TestForwardsScreenEmpty(t *testing.T) {
	deps, _, _, _, _ := testDeps()
	h := newHarness(t, deps)
	h.push(ForwardsScreen)
	h.waitFor("no port-forwards: press f on a pod or service")
}

// openDialog opens the port-forward dialog for web/<name> over a base screen.
func openDialog(t *testing.T, deps Deps, name string, service bool) *harness {
	t.Helper()
	h := newHarness(t, deps)
	h.push(baseScreen)
	h.ui(func() { openForwardDialog(h.nav, h.deps, "web", name, service) })
	return h
}

func TestForwardDialogPickPort(t *testing.T) {

	deps, _, _, _, fwd := testDeps()
	fwd.ports = []domain.Port{
		{Name: "http", Port: 80, Container: "app"},
		{Name: "metrics", Port: 9090, Container: "app"},
	}

	h := openDialog(t, deps, "web-0", false)

	// The first port is preselected with a suggested unprivileged local port.
	h.waitFor("Port-forward pod/web-0", "80 · http (app)", "8080")

	// Picking another port updates the suggestion.
	h.key(tcell.KeyDown) // opens the drop-down on the next port (Enter on the closed one forwards)
	h.key(tcell.KeyEnter)
	h.waitFor("9090 · metrics (app)")

	h.key(tcell.KeyTab) // Local port
	h.key(tcell.KeyTab) // Forward
	h.key(tcell.KeyEnter)

	h.waitFor("⇄ starting localhost:9090 → pod/web-0:9090")
	h.waitGone("Port-forward pod/web-0")

	want := []domain.ForwardRequest{{Namespace: "web", Name: "web-0", LocalPort: 9090, RemotePort: 9090}}
	if got := fwd.startedReqs(); !reflect.DeepEqual(got, want) {
		t.Errorf("started %+v, want %+v", got, want)
	}
}

func TestForwardDialogSuggestsAFreePort(t *testing.T) {

	deps, _, _, _, fwd := testDeps()
	fwd.ports = []domain.Port{
		{Name: "http", Port: 80, Container: "app"},
		{Name: "metrics", Port: 9090, Container: "app"},
	}
	fwd.busy = map[int]bool{8080: true, 8081: true, 9090: true}

	h := openDialog(t, deps, "web-0", false)

	// 8080 and 8081 are taken, so 80 suggests 8082.
	h.waitFor("Port-forward pod/web-0", "Local port 8082")

	// Picking another port skips its taken number too.
	h.key(tcell.KeyDown)
	h.key(tcell.KeyEnter)
	h.waitFor("9090 · metrics (app)", "Local port 9091")
}

func TestForwardDialogTypedPorts(t *testing.T) {

	deps, _, _, _, fwd := testDeps()

	// A pod that declares no ports asks for the remote port.
	h := openDialog(t, deps, "db-0", false)
	h.waitFor("Port-forward pod/db-0", "Remote port")

	h.typing("5432")
	h.key(tcell.KeyTab)
	h.typing("15432")
	h.key(tcell.KeyTab)
	h.key(tcell.KeyEnter)

	h.waitFor("⇄ starting localhost:15432 → pod/db-0:5432")

	want := []domain.ForwardRequest{{Namespace: "web", Name: "db-0", LocalPort: 15432, RemotePort: 5432}}
	if got := fwd.startedReqs(); !reflect.DeepEqual(got, want) {
		t.Errorf("started %+v, want %+v", got, want)
	}
}

func TestForwardDialogInvalidPort(t *testing.T) {

	deps, _, _, _, fwd := testDeps()

	h := openDialog(t, deps, "db-0", false)
	h.waitFor("Remote port")

	h.key(tcell.KeyTab) // leave both empty
	h.key(tcell.KeyTab)
	h.key(tcell.KeyEnter)

	h.waitFor("⚠ remote port: type a port", "Port-forward pod/db-0") // the dialog stays open
	if got := fwd.startedReqs(); len(got) != 0 {
		t.Errorf("started %+v with invalid ports", got)
	}

	// Esc closes it.
	h.key(tcell.KeyEsc)
	h.waitGone("Port-forward pod/db-0")
	if h.topName() != "base" {
		t.Error("Esc should close the dialog, not the screen")
	}
}

func TestForwardDialogRejectsTypedJunk(t *testing.T) {

	cases := map[string]string{
		"80 80": "local port: not a whole number",
		"1.5":   "local port: not a whole number",
		"0x10":  "local port: not a whole number",
		"0":     "local port: must be between 1 and 65535",
		"-1":    "local port: must be between 1 and 65535",
		"65536": "local port: must be between 1 and 65535",
		// Shown whole, not just its last characters.
		"12345678901": "local port: must be between 1 and 65535",
	}

	for typed, why := range cases {
		t.Run(typed, func(t *testing.T) {

			deps, _, _, _, fwd := testDeps()
			fwd.ports = []domain.Port{{Name: "http", Port: 80, Container: "app"}}

			h := openDialog(t, deps, "web-0", false)
			h.waitFor("Port-forward pod/web-0", "8080")

			// The text stays as typed and the reason shows inside the dialog as you type.
			h.key(tcell.KeyTab) // Local port
			for range 4 {
				h.key(tcell.KeyBackspace2)
			}
			h.typing(typed)
			h.waitFor("⚠ "+why, "Local port "+typed)

			// Forward starts nothing and the dialog stays open with the reason.
			h.key(tcell.KeyTab)
			h.key(tcell.KeyEnter)
			h.settle()
			if got := fwd.startedReqs(); len(got) != 0 {
				t.Fatalf("started %+v for %q", got, typed)
			}
			h.waitFor("Port-forward pod/web-0", "⚠ "+why)
		})
	}
}

func TestForwardDialogReasonClearsWhenFixed(t *testing.T) {

	deps, _, _, _, fwd := testDeps()

	h := openDialog(t, deps, "db-0", false)
	h.waitFor("Remote port")

	h.typing("54x")
	h.waitFor("⚠ remote port: not a whole number")
	h.key(tcell.KeyBackspace2)
	h.waitGone("not a whole number")

	h.key(tcell.KeyTab)
	h.typing("15432")
	h.key(tcell.KeyTab)
	h.key(tcell.KeyEnter)
	h.waitFor("⇄ starting localhost:15432 → pod/db-0:54")
	if got := fwd.startedReqs(); len(got) != 1 {
		t.Errorf("started %+v, want one forward", got)
	}
}

func TestForwardDialogEnterForwards(t *testing.T) {

	deps, _, _, _, fwd := testDeps()
	fwd.ports = []domain.Port{{Name: "http", Port: 80, Container: "app"}}

	h := openDialog(t, deps, "web-0", false)
	h.waitFor("Port-forward pod/web-0", "Local port 8080")

	// Enter in the Local port field forwards, no Tab to the button needed.
	h.key(tcell.KeyTab)
	h.key(tcell.KeyEnter)
	h.waitFor("⇄ starting localhost:8080 → pod/web-0:80")
	h.waitGone("Port-forward pod/web-0")
	if got := fwd.startedReqs(); len(got) != 1 || got[0].LocalPort != 8080 {
		t.Fatalf("started %+v, want one forward on 8080", got)
	}

	// The Enter that closed the dialog didn't strand the focus in it.
	h.rune('?')
	h.waitFor("Global", "q  Quit")
}

func TestForwardDialogEnterOnThePortForwards(t *testing.T) {

	deps, _, _, _, fwd := testDeps()
	fwd.ports = []domain.Port{{Name: "http", Port: 80, Container: "app"}, {Name: "metrics", Port: 9090, Container: "app"}}

	h := openDialog(t, deps, "web-0", false)
	h.waitFor("Port-forward pod/web-0", "Local port 8080")

	// The dialog opens on the port list; Enter there forwards the port shown, as in the port fields.
	h.key(tcell.KeyEnter)
	h.waitFor("⇄ starting localhost:8080 → pod/web-0:80")
	if got := fwd.startedReqs(); len(got) != 1 || got[0].RemotePort != 80 {
		t.Fatalf("started %+v, want one forward of port 80", got)
	}
}

func TestForwardDialogEnterWithABadPortStaysInTheField(t *testing.T) {

	deps, _, _, _, fwd := testDeps()

	h := openDialog(t, deps, "db-0", false)
	h.waitFor("Remote port")

	// Enter in Remote port with no local port: the reason shows and typing goes on in place.
	h.typing("5432")
	h.key(tcell.KeyEnter)
	h.waitFor("⚠ local port: type a port", "Port-forward pod/db-0")
	h.typing("1")
	h.waitFor("Remote port 54321")
	if got := fwd.startedReqs(); len(got) != 0 {
		t.Fatalf("started %+v before the ports were valid", got)
	}

	// Fix it and Enter from the Local port field.
	h.key(tcell.KeyTab)
	h.typing("15432")
	h.key(tcell.KeyEnter)
	h.waitFor("⇄ starting localhost:15432 → pod/db-0:54321")
}

func TestForwardDialogStartError(t *testing.T) {

	deps, _, _, _, fwd := testDeps()
	fwd.ports = []domain.Port{{Name: "http", Port: 8080}}
	fwd.startErr = errors.New("localhost:8080 is already forwarded to pod/other:8080")

	h := openDialog(t, deps, "web-0", false)
	h.waitFor("Port-forward pod/web-0")

	h.key(tcell.KeyTab)
	h.key(tcell.KeyTab)
	h.key(tcell.KeyEnter)

	h.waitFor("⚠ localhost:8080 is already forwarded to pod/other:8080", "Port-forward pod/web-0")

	// The refusal came from the Forward button: focus is in the local port, so typing changes it.
	h.waitGone("▸ Forward ◂")
	h.typing("1")
	h.waitFor("Local port 80801")
}

func TestForwardDialogNotices(t *testing.T) {

	tests := []struct {
		name    string
		ports   []domain.Port
		err     error
		service bool
		want    string
	}{
		{"service without TCP ports", nil, nil, true, "⚠ svc/api has no TCP ports to forward"},
		{"ports lookup fails", nil, errors.New("services \"api\" not found"), true, `⚠ services "api" not found`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, _, _, _, fwd := testDeps()
			fwd.ports, fwd.portsErr = tt.ports, tt.err

			h := openDialog(t, deps, "api", tt.service)
			s := h.waitFor(tt.want)
			if containsAny(s, []string{"Port-forward svc/api"}) {
				t.Errorf("no dialog expected:\n%s", s)
			}
		})
	}
}

func TestShellNotices(t *testing.T) {

	tests := []struct {
		name       string
		containers []domain.Container
		err        error
		want       string
	}{
		{"containers fail", nil, errors.New("pods \"web-0\" not found"), `⚠ pods "web-0" not found`},
		{"only init containers", []domain.Container{{Name: "migrate", Init: true}}, nil, "⚠ web-0 has no containers to shell into"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, _, logs, _, _ := testDeps()
			logs.containers, logs.err = tt.containers, tt.err

			h := newHarness(t, deps)
			h.push(baseScreen)
			h.ui(func() { openShell(h.nav, h.deps, "web", "web-0") })
			h.waitFor(tt.want)
		})
	}
}

func TestShellContainerPicker(t *testing.T) {

	deps, _, logs, _, _ := testDeps()
	logs.containers = []domain.Container{
		{Name: "migrate", Init: true, State: "Terminated: Completed (exit 0)"},
		{Name: "app", State: "Running"},
		{Name: "sidecar", State: "Running", Default: true},
	}

	h := newHarness(t, deps)
	h.push(baseScreen)
	h.ui(func() { openShell(h.nav, h.deps, "web", "web-0") })

	// Init containers can't be exec'd into, so only the regular ones are offered, default preselected.
	s := h.waitFor("Shell: pick a container", "app  Running", "sidecar  Running")
	if containsAny(s, []string{"migrate"}) {
		t.Errorf("init containers should not be offered:\n%s", s)
	}

	list, ok := h.focus().(*tview.List)
	if !ok {
		t.Fatal("the picker should be focused")
	}
	var current int
	h.ui(func() { current = list.GetCurrentItem() })
	if current != 1 {
		t.Errorf("preselected item %d, want the default container (1)", current)
	}

	// Esc cancels without starting a shell (which would take over the terminal).
	h.key(tcell.KeyEsc)
	h.waitGone("Shell: pick a container")
}

func TestForwardDialogShowsALongRemotePortWhole(t *testing.T) {

	deps, _, _, _, _ := testDeps()
	h := openDialog(t, deps, "db-0", false)
	h.waitFor("Remote port")

	h.typing("12345678901")
	h.waitFor("Remote port 12345678901", "⚠ remote port: must be between 1 and 65535")
}

func TestForwardsScreenFilters(t *testing.T) {

	deps, _, _, _, fwd := testDeps()
	fwd.list = []domain.Forward{
		{ID: 1, ForwardRequest: domain.ForwardRequest{Namespace: "web", Name: "web-0", LocalPort: 8080, RemotePort: 80},
			Pod: "web-0", PodPort: 80, Status: domain.ForwardActive, Started: time.Now()},
		{ID: 2, ForwardRequest: domain.ForwardRequest{Namespace: "web", Service: true, Name: "api", LocalPort: 9000, RemotePort: 80},
			Status: domain.ForwardFailed, Err: "service api has no ready pods", Started: time.Now()},
	}

	h := newHarness(t, deps)
	h.push(baseScreen)
	h.push(ForwardsScreen)
	h.waitFor("localhost:8080", "localhost:9000", "/         Filter")

	// / opens the box; typed letters, d included, go to it and narrow the list.
	h.rune('/')
	h.waitFor("Filter:")
	h.typing("dead")
	h.waitFor("(0 of 2) /dead", "nothing matches · Esc clears the filter")
	h.key(tcell.KeyEsc)
	h.waitFor("localhost:8080", "localhost:9000")
	h.waitGone("Filter:", "of 2)")
	if got := fwd.stoppedIDs(); len(got) != 0 {
		t.Fatalf("typing in the filter stopped forwards %v", got)
	}

	// Enter keeps the filter on the list, where d acts on the forward listed.
	h.rune('/')
	h.typing("no ready")
	h.key(tcell.KeyEnter)
	h.waitFor("(1 of 2) /no ready", "web/svc/api:80", "Local:    localhost:9000")
	h.waitGone("localhost:8080", "Filter:")
	h.rune('d')
	h.eventually("Stop(2)", func() bool { return reflect.DeepEqual(fwd.stoppedIDs(), []int{2}) })

	// Esc clears the filter before it leaves the screen.
	h.key(tcell.KeyEsc)
	h.waitFor("localhost:8080", "localhost:9000")
	h.waitGone("of 2)")
	if top := h.topName(); top != ForwardsScreenName {
		t.Fatalf("Esc with a filter left the screen for %q", top)
	}
	h.key(tcell.KeyEsc)
	h.waitTop("base")
}
