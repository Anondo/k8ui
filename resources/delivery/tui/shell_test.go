package tui

import (
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"golang.org/x/term"
)

// fakeSession replaces the shell session for one test, recording the container it was started in.
func fakeSession(t *testing.T, code int, err error) *[]string {
	t.Helper()
	var mu sync.Mutex
	started := &[]string{}
	saved := startShellSession
	startShellSession = func(_ Deps, namespace, pod, container string) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		*started = append(*started, namespace+"/"+pod+"/"+container)
		return code, err
	}
	t.Cleanup(func() { startShellSession = saved })
	return started
}

func TestShellOutcomes(t *testing.T) {

	tests := []struct {
		name string
		code int
		err  error
		want string
	}{
		{"clean exit", 0, nil, "shell in web-0/app closed"},
		{"non-zero exit", 3, nil, "shell in web-0/app exited with code 3"},
		{"command not found", 127, nil, "⚠ no usable shell in web-0/app (exit 127): the image may not include /bin/sh"},
		{"not executable", 126, nil, "⚠ no usable shell in web-0/app (exit 126)"},
		{"distroless", 0, errors.New(`exec: "/bin/sh": stat /bin/sh: no such file or directory`), "⚠ no shell in web-0/app: the image has no /bin/sh (e.g. distroless)"},
		{"other error", 0, errors.New("pods \"web-0\" is forbidden: cannot create pods/exec"), `⚠ shell in web-0/app failed: pods "web-0" is forbidden`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			started := fakeSession(t, tt.code, tt.err)

			deps, _, logs, _, _ := testDeps()
			logs.containers = []domain.Container{{Name: "migrate", Init: true}, {Name: "app", State: "Running"}}

			h := newHarness(t, deps)
			h.push(baseScreen)
			h.ui(func() { openShell(h.nav, h.deps, "web", "web-0") })

			// One regular container: no picker, the shell starts straight away.
			h.waitFor(tt.want)
			if strings.Join(*started, ",") != "web/web-0/app" {
				t.Errorf("sessions = %q, want one in web/web-0/app", *started)
			}
		})
	}
}

func TestShellPickedContainer(t *testing.T) {

	started := fakeSession(t, 0, nil)

	deps, _, logs, _, _ := testDeps()
	logs.containers = []domain.Container{{Name: "app", State: "Running", Default: true}, {Name: "sidecar", State: "Running"}}

	h := newHarness(t, deps)
	h.push(baseScreen)
	h.ui(func() { openShell(h.nav, h.deps, "web", "web-0") })

	h.waitFor("Shell: pick a container")
	h.key(tcell.KeyDown)
	h.key(tcell.KeyEnter)

	h.waitFor("shell in web-0/sidecar closed")
	if strings.Join(*started, ",") != "web/web-0/sidecar" {
		t.Errorf("sessions = %q, want one in the picked sidecar", *started)
	}
}

func TestShellKeyFromNamespaceScreen(t *testing.T) {

	started := fakeSession(t, 0, nil)

	deps, res, logs, _, _ := testDeps()
	res.set("pods", podTable("web-0"), nil)
	logs.containers = []domain.Container{{Name: "app", State: "Running"}}

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor("web-0")

	h.key(tcell.KeyEnter) // focus the pods
	h.waitFor("Described Pod web/web-0")
	h.rune('s')
	h.waitFor("shell in web-0/app closed")

	if len(*started) != 1 {
		t.Errorf("sessions = %q, want one", *started)
	}
}

func TestShellSessionWithoutTerminal(t *testing.T) {

	if term.IsTerminal(terminalFD()) {
		t.Skip("stdin is a terminal; this test must not switch it to raw mode")
	}

	// Without a terminal the session can't start, and says so instead of hanging.
	stdout := os.Stdout
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = devNull // keep the session banner out of the test output
	defer func() { os.Stdout = stdout; _ = devNull.Close() }()

	_, err = shellSession(Deps{}, "web", "web-0", "app")
	if err == nil || !strings.Contains(err.Error(), "failed to set up the terminal") {
		t.Errorf("shellSession() error = %v, want a terminal setup error", err)
	}
}

func TestShellContainerPickerFilters(t *testing.T) {

	started := fakeSession(t, 0, nil)

	deps, _, logs, _, _ := testDeps()
	logs.containers = []domain.Container{
		{Name: "app", State: "Running", Default: true},
		{Name: "sidecar", State: "Running"},
		{Name: "metrics", State: "Running"},
	}

	h := newHarness(t, deps)
	h.push(baseScreen)
	h.ui(func() { openShell(h.nav, h.deps, "web", "web-0") })
	h.waitFor("Shell: pick a container", "app  Running")

	// / narrows the containers; Enter in the box keeps the filter, Enter on the list starts the shell there.
	h.rune('/')
	h.waitFor("Filter:")
	h.typing("side")
	h.key(tcell.KeyEnter)
	h.waitFor("(1 of 3) /side", "sidecar  Running")
	h.waitGone("app  Running", "metrics", "Filter:")
	h.key(tcell.KeyEnter)
	h.waitFor("shell in web-0/sidecar closed")
	if strings.Join(*started, ",") != "web/web-0/sidecar" {
		t.Fatalf("sessions = %q, want one in the filtered sidecar", *started)
	}

	// Esc clears a kept filter first, then closes the picker without a shell.
	h.ui(func() { openShell(h.nav, h.deps, "web", "web-0") })
	h.waitFor("Shell: pick a container")
	h.rune('/')
	h.typing("met")
	h.key(tcell.KeyEnter)
	h.waitFor("(1 of 3) /met")
	h.key(tcell.KeyEsc)
	h.waitFor("app  Running", "sidecar  Running", "metrics  Running")
	h.waitGone("of 3)")
	h.key(tcell.KeyEsc)
	h.waitGone("Shell: pick a container")
	if len(*started) != 1 {
		t.Errorf("sessions = %q, want no second shell", *started)
	}
}
