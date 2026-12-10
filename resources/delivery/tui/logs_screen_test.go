package tui

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// pipeStreams makes every log stream a pipe whose writer is sent on the returned channel.
func pipeStreams(logs *fakeLogs) <-chan *io.PipeWriter {
	writers := make(chan *io.PipeWriter, 10)
	logs.stream = func(domain.LogOptions) (io.ReadCloser, error) {
		r, w := io.Pipe()
		writers <- w
		return r, nil
	}
	return writers
}

func logsScreen(n *navT, d Deps) *screenT { return LogsScreen(n, d, "web", "web-0") }

func TestLogsScreenStreams(t *testing.T) {

	deps, _, logs, _, _ := testDeps()
	logs.containers = []domain.Container{{Name: "app", State: "Running", Default: true}}
	writers := pipeStreams(logs)

	h := newHarness(t, deps)
	h.push(logsScreen)

	w := <-writers
	_, _ = io.WriteString(w, "first line\n\x1b[31mERROR\x1b[0m [db] down\n")
	h.waitFor("Logs: web-0 › app · following", "first line", "ERROR [db] down")

	_, _ = io.WriteString(w, "second line\n")
	h.waitFor("second line")

	_ = w.Close()
	h.waitFor("— stream ended (r to reconnect) —")

	opts := logs.streams()[0]
	if opts != (domain.LogOptions{Container: "app", Timestamps: true, TailLines: logTail}) {
		t.Errorf("stream options = %+v, want the default container with the last %d lines, timestamped", opts, logTail)
	}

	// r reconnects.
	h.rune('r')
	w = <-writers
	_, _ = io.WriteString(w, "reconnected\n")
	h.waitFor("reconnected", "✓ refreshed")
	h.waitGone("first line")
	_ = w.Close()
}

func TestLogsScreenKeys(t *testing.T) {

	deps, _, logs, _, _ := testDeps()
	logs.containers = []domain.Container{{Name: "app", State: "Running", Default: true}}
	logs.stream = func(o domain.LogOptions) (io.ReadCloser, error) {
		if o.Previous {
			return readCloser("crash before restart\n"), nil
		}
		return readCloser("current output\n"), nil
	}

	h := newHarness(t, deps)
	h.push(logsScreen)
	h.waitFor("current output", "following")

	h.rune('f')
	h.waitFor("Logs: web-0 › app · paused")
	h.rune('f')
	h.waitFor("Logs: web-0 › app · following")

	h.key(tcell.KeyUp) // scrolling up pauses
	h.waitFor("· paused")
	h.key(tcell.KeyEnd) // End resumes
	h.waitFor("· following")

	h.rune('w')
	h.waitFor("following · no wrap")
	h.rune('w')
	h.waitGone("no wrap")

	h.rune('p')
	h.waitFor("following · previous", "crash before restart", "— end of previous instance logs —")
	h.waitGone("current output")

	before := len(logs.streams())
	h.rune('t')
	h.waitFor("previous · timestamps")

	// Timestamps only show or hide: no new stream.
	got := logs.streams()
	last := got[len(got)-1]
	if len(got) != before || !last.Previous || last.Container != "app" {
		t.Errorf("streams = %+v, want t to keep the previous-instance stream", got)
	}

	h.rune('p')
	h.waitFor("current output")
	h.waitGone("previous ·")
}

func TestLogsScreenContainerPicker(t *testing.T) {

	deps, _, logs, _, _ := testDeps()
	logs.containers = []domain.Container{
		{Name: "migrate", Init: true, State: "Terminated: Completed (exit 0)"},
		{Name: "app", State: "Running", Default: true},
		{Name: "sidecar", State: "Waiting: CrashLoopBackOff", Restarts: 3},
	}
	logs.stream = func(o domain.LogOptions) (io.ReadCloser, error) {
		return readCloser("output of " + o.Container + "\n"), nil
	}

	h := newHarness(t, deps)
	h.push(logsScreen)

	// The picker lists every container with its full state and restarts, and the default one streams first.
	h.waitFor(" Containers ", "init:migrate", "Terminated: Completed (exit 0)", "Waiting: CrashLoopBackOff", "↻3", "↻0",
		"Logs: web-0 › app", "output of app")

	// Moving in the picker switches the stream.
	h.key(tcell.KeyTab)
	h.key(tcell.KeyDown)
	h.waitFor("Logs: web-0 › sidecar", "output of sidecar")

	got := logs.streams()
	if c := got[len(got)-1].Container; c != "sidecar" {
		t.Errorf("last stream for %q, want sidecar", c)
	}

	// Enter returns to the logs.
	h.key(tcell.KeyEnter)
	h.eventually("focus on the logs", func() bool { return h.focus() != nil && strings.Contains(h.text(), "sidecar") })
}

func TestLogsScreenPickerLongNames(t *testing.T) {

	deps, _, logs, _, _ := testDeps()
	logs.containers = []domain.Container{
		{Name: "a-very-long-container-name-that-goes-on-and-on", State: "Waiting: CreateContainerConfigError", Restarts: 12, Default: true},
		{Name: "app", State: "Running", Restarts: 7},
	}
	logs.stream = func(domain.LogOptions) (io.ReadCloser, error) { return readCloser("x\n"), nil }

	h := newHarness(t, deps)
	h.push(logsScreen)

	// Names and states are cut to fit, but the restart counts always show.
	s := h.waitFor(" Containers ", "↻12", "↻7", "a-very-long-container")
	if l := lineWith(s, "↻12"); !strings.Contains(l, "a-very-long") {
		t.Errorf("restarts should be on the container's own row: %q", l)
	}
}

func TestPickerWidth(t *testing.T) {

	tests := []struct {
		name       string
		containers []domain.Container
		want       int
	}{
		{"small rows use the minimum", []domain.Container{{Name: "a", State: "Running"}}, logPickerMinWidth},
		{
			"fits its rows",
			[]domain.Container{{Name: "migrate", Init: true, State: "Terminated: Completed (exit 0)", Restarts: 3}},
			len("init:migrate") + len("Terminated: Completed (exit 0)") + len([]rune("↻3")) + 4,
		},
		{
			"capped",
			[]domain.Container{{Name: strings.Repeat("n", 50), State: strings.Repeat("s", 50), Restarts: 100}},
			logPickerMaxWidth,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &logsView{containers: tt.containers}
			if got := l.pickerWidth(); got != tt.want {
				t.Errorf("pickerWidth() = %d, want %d", got, tt.want)
			}
			if name, _, _ := l.pickerColumns(); name > logPickerMaxName {
				t.Errorf("name column = %d, want at most %d", name, logPickerMaxName)
			}
		})
	}
}

func TestLogsScreenMessages(t *testing.T) {

	tests := []struct {
		name       string
		containers []domain.Container
		err        error
		stream     func(domain.LogOptions) (io.ReadCloser, error)
		want       string
	}{
		{"containers fail", nil, errors.New("pods \"web-0\" not found"), nil, `failed to load containers: pods "web-0" not found`},
		{"no containers", []domain.Container{}, nil, nil, "pod has no containers"},
		{
			"stream fails", []domain.Container{{Name: "app"}}, nil,
			func(domain.LogOptions) (io.ReadCloser, error) {
				return nil, errors.New("container is waiting to start")
			},
			"failed to stream logs: container is waiting to start",
		},
		{
			"no output", []domain.Container{{Name: "app"}}, nil,
			func(domain.LogOptions) (io.ReadCloser, error) { return readCloser(""), nil },
			"no log output",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			deps, _, logs, _, _ := testDeps()
			logs.containers, logs.err, logs.stream = tt.containers, tt.err, tt.stream

			h := newHarness(t, deps)
			h.push(logsScreen)
			h.waitFor(tt.want)
		})
	}
}

func TestLogsScreenFiltersContainers(t *testing.T) {

	deps, _, logs, _, _ := testDeps()
	logs.containers = []domain.Container{
		{Name: "migrate", Init: true, State: "Terminated: Completed (exit 0)"},
		{Name: "app", State: "Running", Default: true},
		{Name: "sidecar", State: "Waiting: CrashLoopBackOff", Restarts: 3},
	}
	logs.stream = func(o domain.LogOptions) (io.ReadCloser, error) {
		return readCloser("output of " + o.Container + "\n"), nil
	}

	h := newHarness(t, deps)
	h.push(func(*navT, Deps) *screenT { return &screenT{Name: "root", View: tview.NewBox()} })
	h.push(logsScreen)
	h.waitFor("init:migrate", "output of app")

	// / on the picker narrows it and streams the first match; typed letters don't act as keys.
	h.key(tcell.KeyTab)
	h.rune('/')
	h.waitFor("Filter:")
	h.typing("side")
	h.waitFor("(1 of 3) /side", "Logs: web-0 › sidecar", "output of sidecar")
	h.waitGone("init:migrate")

	// A filter matching the shown container keeps it.
	h.key(tcell.KeyCtrlU)
	h.typing("crash")
	h.waitFor("(1 of 3) /crash", "Logs: web-0 › sidecar")

	// Enter keeps it; Esc clears it and stays; a second Esc goes back.
	h.key(tcell.KeyEnter)
	h.waitGone("Filter:")
	h.key(tcell.KeyEsc)
	h.waitFor("init:migrate", "Logs: web-0 › sidecar")
	h.waitGone("of 3)")
	h.key(tcell.KeyEsc)
	h.waitTop("root")
}
