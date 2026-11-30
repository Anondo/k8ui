package tui

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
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
	if opts != (domain.LogOptions{Container: "app", TailLines: logTail}) {
		t.Errorf("stream options = %+v, want the default container with the last %d lines", opts, logTail)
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

	h.rune('t')
	h.waitFor("previous · timestamps")

	got := logs.streams()
	last := got[len(got)-1]
	if !last.Previous || !last.Timestamps || last.Container != "app" {
		t.Errorf("last stream options = %+v, want previous with timestamps", last)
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

	// The picker lists every container and the default one streams first.
	// (The ↻ restarts column doesn't fit the 44-column picker today, so it isn't asserted.)
	h.waitFor(" Containers ", "init:migrate", "Waiting: CrashLoopBackOff", "Logs: web-0 › app", "output of app")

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
