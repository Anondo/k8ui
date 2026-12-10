package tui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// fastWorkloadLogs shortens the retries; call it before newHarness so they're restored after the app stops.
func fastWorkloadLogs(t *testing.T) {
	retry, retryMax := logRetry, logRetryMax
	logRetry, logRetryMax = 20*time.Millisecond, 40*time.Millisecond
	t.Cleanup(func() { logRetry, logRetryMax = retry, retryMax })
}

// openLog returns a stream that yields content, then stays open until closed, like a followed log.
func openLog(content string) io.ReadCloser {
	r, w := io.Pipe()
	go func() { _, _ = io.WriteString(w, content) }()
	return r
}

// podLogs serves each pod's first stream from content (by pod name) and blocks later ones; it records the options per pod.
type podLogs struct {
	mu      sync.Mutex
	content map[string]string
	opts    map[string][]domain.LogOptions
}

func (p *podLogs) stream(pod string, o domain.LogOptions) (io.ReadCloser, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.opts[pod] = append(p.opts[pod], o)
	if len(p.opts[pod]) > 1 {
		return openLog(""), nil
	}
	return openLog(p.content[pod]), nil
}

func (p *podLogs) of(pod string) []domain.LogOptions {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]domain.LogOptions(nil), p.opts[pod]...)
}

// deployment is the kind the workload logs tests follow.
var deployment = domain.Kind{Title: "Deployments", Group: "apps", Version: "v1", Resource: "deployments", Kind: "Deployment"}

const (
	podA = "api-7cd7959ccd-ckjwt"
	podB = "api-7cd7959ccd-x9k2p"
)

// workloadLogsSetup serves two api pods whose first lines interleave in time.
func workloadLogsSetup(t *testing.T) (*harness, *fakeResources, *fakeLogs, *podLogs) {

	fastWorkloadLogs(t)

	deps, res, logs, _, _ := testDeps()
	res.set("pods", podTable(podA, podB), nil)
	logs.selector = "app=api"
	logs.containers = []domain.Container{{Name: "init", Init: true}, {Name: "app", Default: true}, {Name: "sidecar"}}
	pl := &podLogs{
		content: map[string]string{
			podA: "2026-12-11T10:00:02Z second from a\n2026-12-11T10:00:04Z GET /timeout\n",
			podB: "2026-12-11T10:00:01Z first from b\n2026-12-11T10:00:03Z third from b\n",
		},
		opts: map[string][]domain.LogOptions{},
	}
	logs.podStream = pl.stream

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return WorkloadLogsScreen(n, d, deployment, "web", "api") })

	return h, res, logs, pl
}

func TestWorkloadLogsMergesPodsInTimeOrder(t *testing.T) {

	h, _, logs, pl := workloadLogsSetup(t)

	text := h.waitFor("Logs: deployment/api · 2 pods · following", "[ckjwt] second from a", "[x9k2p] first from b")

	order := []string{"first from b", "second from a", "third from b", "GET /timeout"}
	for i := 1; i < len(order); i++ {
		if strings.Index(text, order[i-1]) > strings.Index(text, order[i]) {
			t.Errorf("%q shows after %q, want time order:\n%s", order[i-1], order[i], text)
		}
	}

	// Each pod streams its default container, timestamped, from its last lines.
	for _, pod := range []string{podA, podB} {
		got := pl.of(pod)
		if len(got) != 1 || got[0] != (domain.LogOptions{Container: "app", Timestamps: true, TailLines: workloadLogTail}) {
			t.Errorf("%s streams %+v, want app's last %d lines", pod, got, workloadLogTail)
		}
	}

	// One kubectl command covers them all.
	logs.mu.Lock()
	follows := append([]string(nil), logs.follows...)
	logs.mu.Unlock()
	if len(follows) != 1 || follows[0] != "web -l app=api" {
		t.Errorf("FollowPods calls = %v, want one for web -l app=api", follows)
	}

	// t shows the timestamps, without reconnecting.
	h.rune('t')
	h.waitFor("following · timestamps", "[x9k2p] 2026-12-11T10:00:01Z first from b")
	if got := pl.of(podA); len(got) != 1 {
		t.Errorf("t reconnected: %+v", got)
	}

	h.rune('w')
	h.waitFor("timestamps · no wrap")
	h.rune('f')
	h.waitFor("2 pods · paused")
	h.key(tcell.KeyEnd)
	h.waitFor("2 pods · following")
	h.rune('k')
	h.waitFor("2 pods · paused")
	h.rune('G')
	h.waitFor("2 pods · following")
}

func TestWorkloadLogsFollowRollouts(t *testing.T) {

	h, res, _, pl := workloadLogsSetup(t)
	h.waitFor("[ckjwt] second from a")

	pl.mu.Lock()
	pl.content["api-7cd7959ccd-n3wpd"] = "2026-12-11T10:01:00Z hello from new\n"
	pl.mu.Unlock()

	res.push("pods", domain.ListUpdate{Table: podTable(podB, "api-7cd7959ccd-n3wpd"), State: domain.WatchLive})

	h.waitFor("[ckjwt] — pod deleted —", "[n3wpd] — new pod —", "[n3wpd] hello from new", "Logs: deployment/api · 2 pods")

	// No pods left.
	res.push("pods", domain.ListUpdate{Table: podTable(), State: domain.WatchLive})
	h.waitFor("[x9k2p] — pod deleted —", "Logs: deployment/api · 0 pods")
}

func TestWorkloadLogsFilter(t *testing.T) {

	h, _, _, _ := workloadLogsSetup(t)
	h.waitFor("[ckjwt] GET /timeout")

	h.rune('/')
	h.typing("TIMEOUT")
	h.waitFor("/TIMEOUT (1 of 4)")
	h.waitGone("first from b", "second from a")

	// Enter keeps the filter; Esc in the logs shows all lines again, then goes back.
	h.key(tcell.KeyEnter)
	h.waitFor("/TIMEOUT (1 of 4)")
	h.key(tcell.KeyEscape)
	h.waitFor("first from b", "GET /timeout")
	h.waitGone("(1 of 4)")
	h.waitTop("logs deployment/api")

	// Filtering by pod tag works too; Esc in the box clears it.
	h.rune('/')
	h.typing("x9k2p")
	h.waitFor("(2 of 4)")
	h.waitGone("second from a")
	h.key(tcell.KeyEscape)
	h.waitFor("second from a")
	h.waitGone("(2 of 4)")
}

func TestWorkloadLogsSave(t *testing.T) {

	now := logNow
	logNow = func() time.Time { return time.Date(2026, 12, 11, 10, 3, 5, 0, time.UTC) }
	t.Cleanup(func() { logNow = now })

	h, _, _, _ := workloadLogsSetup(t)
	h.waitFor("[ckjwt] GET /timeout")

	h.rune('/')
	h.typing("from")
	h.key(tcell.KeyEnter)
	h.waitFor("(3 of 4)")

	h.rune('S')
	h.waitFor("Save logs", "Namespace  web", "3 lines matching /from, without colours", "File:  deployment-api-20261211-100305.log")

	path := filepath.Join(t.TempDir(), "api.log")
	setField(h, path)
	h.key(tcell.KeyEnter)
	h.waitFor("✓ saved 3 lines to " + cutMiddle(path, savedPathWidth))

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := "[x9k2p] first from b\n[ckjwt] second from a\n[x9k2p] third from b\n"; string(got) != want {
		t.Errorf("saved %q, want %q", got, want)
	}
}

// setField replaces the text of the focused dialog field at once: typing a long path key by key can outlast a wait on a slow machine.
func setField(h *harness, text string) {
	h.t.Helper()
	field, ok := h.focus().(*tview.InputField)
	if !ok {
		h.t.Fatalf("focus is on %T, not a field", h.focus())
	}
	h.ui(func() { field.SetText(text) })
}

func TestWorkloadLogsTooManyPods(t *testing.T) {

	fastWorkloadLogs(t)

	deps, res, logs, _, _ := testDeps()
	var names []string
	for i := range workloadLogMaxPods + 5 {
		names = append(names, fmt.Sprintf("api-7cd7959ccd-p%04d", i))
	}
	res.set("pods", podTable(names...), nil)
	logs.selector = "app=api"
	logs.containers = []domain.Container{{Name: "app", Default: true}}
	logs.stream = func(domain.LogOptions) (io.ReadCloser, error) { return openLog(""), nil }

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return WorkloadLogsScreen(n, d, deployment, "web", "api") })

	h.waitFor("Logs: deployment/api · 20 of 25 pods", "no log output yet")
}

func TestWorkloadLogsFailures(t *testing.T) {

	t.Run("selector", func(t *testing.T) {
		deps, _, logs, _, _ := testDeps()
		logs.selErr = errors.New("deployments.apps \"api\" not found")
		h := newHarness(t, deps)
		h.push(func(n *navT, d Deps) *screenT { return WorkloadLogsScreen(n, d, deployment, "web", "api") })
		h.waitFor(`failed to find pods: deployments.apps "api" not found`)
	})

	t.Run("empty selector", func(t *testing.T) {
		deps, _, _, _, _ := testDeps()
		h := newHarness(t, deps)
		h.push(func(n *navT, d Deps) *screenT {
			return WorkloadLogsScreen(n, d, domain.Kind{Group: "batch", Resource: "jobs", Kind: "Job"}, "web", "once")
		})
		h.waitFor("job/once has an empty selector")
	})

	t.Run("no pods", func(t *testing.T) {
		fastWorkloadLogs(t)
		deps, res, logs, _, _ := testDeps()
		res.set("pods", podTable(), nil)
		logs.selector = "app=api"
		h := newHarness(t, deps)
		h.push(func(n *navT, d Deps) *screenT { return WorkloadLogsScreen(n, d, deployment, "web", "api") })
		h.waitFor("no pods yet: they show up here when they start", "0 pods")
	})

	t.Run("stream waits, then reconnects from the last line", func(t *testing.T) {

		fastWorkloadLogs(t)
		deps, res, logs, _, _ := testDeps()
		res.set("pods", podTable(podA), nil)
		logs.selector = "app=api"
		logs.containers = []domain.Container{{Name: "app"}}

		var (
			mu   sync.Mutex
			opts []domain.LogOptions
		)
		logs.stream = func(o domain.LogOptions) (io.ReadCloser, error) {
			mu.Lock()
			defer mu.Unlock()
			opts = append(opts, o)
			switch len(opts) {
			case 1:
				return nil, errors.New("container \"app\" is waiting to start: ContainerCreating")
			case 2:
				return readCloser("2026-12-11T10:00:07Z up at last\n"), nil
			}
			return openLog(""), nil
		}

		h := newHarness(t, deps)
		h.push(func(n *navT, d Deps) *screenT { return WorkloadLogsScreen(n, d, deployment, "web", "api") })

		h.waitFor("[ckjwt] — waiting: container \"app\" is waiting to start —", "[ckjwt] up at last", "[ckjwt] — stream ended, reconnecting —")
		h.eventually("a third stream", func() bool { mu.Lock(); defer mu.Unlock(); return len(opts) >= 3 })

		mu.Lock()
		third := opts[2]
		mu.Unlock()
		if want := time.Date(2026, 12, 11, 10, 0, 8, 0, time.UTC); third.TailLines != 0 || !third.Since.Equal(want) || third.Container != "app" {
			t.Errorf("reconnect options = %+v, want app since %s without a tail", third, want)
		}

		// r follows every pod afresh.
		h.rune('r')
		h.eventually("a fourth stream", func() bool { mu.Lock(); defer mu.Unlock(); return len(opts) >= 4 })
	})

	t.Run("containers", func(t *testing.T) {
		fastWorkloadLogs(t)
		deps, res, logs, _, _ := testDeps()
		res.set("pods", podTable(podA), nil)
		logs.selector = "app=api"
		logs.err = errors.New("boom")
		h := newHarness(t, deps)
		h.push(func(n *navT, d Deps) *screenT { return WorkloadLogsScreen(n, d, deployment, "web", "api") })
		h.waitFor("1 pod · following", "no log output yet")
	})
}

func TestPodTag(t *testing.T) {
	for pod, want := range map[string]string{
		"api-7cd7959ccd-ckjwt": "ckjwt",
		"db-0":                 "db-0",
		"node-exporter-x2b9q":  "x2b9q",
		"plain":                "plain",
	} {
		if got := podTag(pod); got != want {
			t.Errorf("podTag(%q) = %q, want %q", pod, got, want)
		}
	}
}
