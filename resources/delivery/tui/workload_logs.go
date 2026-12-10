package tui

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const (
	workloadLogTail    = 100 // existing lines each pod's stream starts with
	workloadLogMaxPods = 20  // pods followed at once, like kubectl's --max-log-requests
)

// Timings of workload logs (vars so tests can shorten them).
var (
	logMergeMax = 3 * time.Second  // the longest the pods' first lines are gathered before they're shown in time order
	logRetry    = 2 * time.Second  // the first wait before reconnecting a pod's stream; it doubles...
	logRetryMax = 30 * time.Second // ...up to this
)

// podTagColors cycle over pods so neighbouring pods' lines look different; the tag's text tells them apart in any theme.
var podTagColors = []string{"[info]", "[accent]", "[::b]"}

// podFollow is one pod whose logs are followed.
type podFollow struct {
	cancel     context.CancelFunc
	tag, color string
}

// workloadLogs follows the logs of all a workload's pods; fields are UI goroutine only.
type workloadLogs struct {
	n         *nav.Navigator
	d         Deps
	ctx       context.Context // the screen's
	follow    context.Context // covered by the one recorded kubectl logs -l command
	pane      *logPane
	ref       string // e.g. deployment/api
	namespace string
	pods      map[string]*podFollow
	total     int             // pods the workload has
	colors    int             // tag colours handed out
	started   bool            // the first pod list has arrived
	merging   bool            // the first lines are being gathered to show in time order
	awaiting  map[string]bool // pods whose first lines are still awaited while merging
	pending   []logLine
	wrap      bool
}

// WorkloadLogsScreen follows the logs of every pod of a workload together, each line tagged with its pod.
func WorkloadLogsScreen(n *nav.Navigator, d Deps, kind domain.Kind, namespace, name string) *nav.Screen {

	ctx, cancel := context.WithCancel(n.Context())

	w := &workloadLogs{
		n: n, d: d, ctx: ctx, follow: ctx,
		ref:       strings.ToLower(kind.Kind) + "/" + name,
		namespace: namespace,
		pods:      map[string]*podFollow{},
		awaiting:  map[string]bool{},
		wrap:      true,
	}
	w.pane = newLogPane(n.SetFocus, w.renderTitle)
	w.pane.message("[warn]finding pods…[-]")
	w.pane.view.SetInputCapture(w.handleKey)
	w.pane.view.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if action == tview.MouseScrollUp {
			w.setFollow(false, false)
		}
		return action, event
	})

	live := newLiveScreen(n, ctx, d)
	endFollow := func(error) {}

	// The pods are found by the workload's label selector, then watched so new ones join and deleted ones leave.
	go func() {
		reqCtx, reqCancel := context.WithTimeout(ctx, requestTimeout)
		selector, err := d.Logs.PodSelector(reqCtx, kind, namespace, name)
		reqCancel()
		if err == nil && selector == "" {
			err = fmt.Errorf("%s has an empty selector", w.ref)
		}

		n.Queue(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				w.pane.message(errorText("failed to find pods", err))
				return
			}
			w.follow, endFollow = d.Logs.FollowPods(ctx, namespace, selector, workloadLogTail, workloadLogMaxPods)
			live.watch(d.Resources, domain.KindPod, domain.Query{Namespace: namespace, LabelSelector: selector}, w.podsChanged)
		})
	}()

	return live.attach(&nav.Screen{
		Name:      "logs " + w.ref,
		Namespace: namespace,
		View:      w.pane.layout,
		Focus:     []tview.Primitive{w.pane.view},
		Keys:      workloadLogsKeys,
		Help:      workloadLogsHelp,
		Refresh: func(manual bool) {
			if manual {
				w.restart()
				live.refresh()
			}
		},
		OnEsc: w.pane.clearFilter,
		OnClose: func() {
			cancel()
			endFollow(nil)
		},
	})
}

// podsChanged follows new pods (up to the limit) and lets deleted ones go.
func (w *workloadLogs) podsChanged(u domain.ListUpdate) {

	if u.Table == nil {
		return // the title says why
	}

	names := make([]string, 0, len(u.Table.Rows))
	for _, r := range u.Table.Rows {
		names = append(names, r.Name)
	}
	sort.Strings(names)
	w.total = len(names)

	first := !w.started
	if first {
		w.started, w.merging = true, true
		time.AfterFunc(logMergeMax, func() { w.n.Queue(w.flushMerge) })
	}

	for pod, f := range w.pods {
		if !slices.Contains(names, pod) {
			f.cancel()
			delete(w.pods, pod)
			w.firstIn(pod)
			w.deliver([]logLine{{tag: f.tag, color: f.color, text: "[muted]— pod deleted —[-]", marker: true}})
		}
	}

	for _, pod := range names {
		if _, ok := w.pods[pod]; !ok && len(w.pods) < workloadLogMaxPods {
			w.start(pod, !first)
		}
	}

	if first && len(w.awaiting) == 0 {
		w.flushMerge()
	}
	if w.total == 0 && w.pane.waiting {
		w.pane.message("[muted]no pods yet: they show up here when they start[-]")
	}
	w.renderTitle()
}

// start follows pod's logs; announce notes that it's a new pod.
func (w *workloadLogs) start(pod string, announce bool) {

	f := &podFollow{tag: "[" + podTag(pod) + "] ", color: podTagColors[w.colors%len(podTagColors)]}
	w.colors++

	var ctx context.Context
	ctx, f.cancel = context.WithCancel(w.follow)
	w.pods[pod] = f
	if w.merging {
		w.awaiting[pod] = true
	}

	if announce {
		w.deliver([]logLine{{tag: f.tag, color: f.color, text: "[muted]— new pod —[-]", marker: true}})
	}

	go w.run(ctx, pod, f)
}

// podTag shortens a pod name to what tells it apart: the random suffix (api-7cd7959ccd-ckjwt → ckjwt), else the whole name (db-0).
func podTag(pod string) string {
	if i := strings.LastIndex(pod, "-"); i >= 0 && len(pod)-i-1 >= 5 {
		return pod[i+1:]
	}
	return pod
}

// firstIn notes that pod's first lines are in (or won't come), showing the merged lines once no pod is awaited.
func (w *workloadLogs) firstIn(pod string) {
	delete(w.awaiting, pod)
	if w.merging && len(w.awaiting) == 0 {
		w.flushMerge()
	}
}

// run streams one pod's default container until ctx ends, reconnecting (backing off) when the stream ends or fails.
func (w *workloadLogs) run(ctx context.Context, pod string, f *podFollow) {

	note := func(text string) {
		w.n.Queue(func() {
			if ctx.Err() == nil {
				w.deliver([]logLine{{tag: f.tag, color: f.color, text: text, marker: true}})
			}
		})
	}

	// The merge waits for each pod's first lines, or a moment after connecting if it has none.
	var once sync.Once
	firstIn := func() {
		once.Do(func() {
			w.n.Queue(func() {
				if ctx.Err() == nil {
					w.firstIn(pod)
				}
			})
		})
	}

	wait := logRetry
	pause := func() bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(wait):
			wait = min(wait*2, logRetryMax)
			return true
		}
	}

	container := ""
	for container == "" {
		reqCtx, cancel := context.WithTimeout(ctx, requestTimeout)
		cs, err := w.d.Logs.Containers(reqCtx, w.namespace, pod)
		cancel()
		for _, c := range cs {
			if c.Default || container == "" && !c.Init {
				container = c.Name
			}
		}
		if err == nil && container == "" {
			firstIn()
			return // nothing to stream
		}
		if err != nil {
			firstIn()
		}
		if container == "" && !pause() {
			return
		}
	}

	opts := domain.LogOptions{Container: container, Timestamps: true, TailLines: workloadLogTail}
	waiting := false
	for {
		// Bound only the connect: the stream itself reads on streamCtx for as long as it runs.
		streamCtx, cancel := context.WithCancel(ctx)
		timer := time.AfterFunc(requestTimeout, cancel)
		rc, err := w.d.Logs.Stream(streamCtx, w.namespace, pod, opts)
		if !timer.Stop() && err == nil {
			_ = rc.Close()
			err = fmt.Errorf("timed out after %s", requestTimeout)
		}
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				return
			}
			if !waiting {
				waiting = true
				note("[warn]— waiting: " + tview.Escape(headline(err)) + " —[-]")
			}
			firstIn()
			if !pause() {
				return
			}
			continue
		}
		waiting = false

		quiet := time.AfterFunc(2*logFlushInterval, firstIn)
		got := 0
		var last time.Time
		pumpLog(ctx, rc, true, func(batch []logLine) {
			for i := range batch {
				batch[i].tag, batch[i].color = f.tag, f.color
				if t, err := time.Parse(time.RFC3339Nano, batch[i].stamp); err == nil {
					last = t
				}
			}
			got += len(batch)
			w.n.Queue(func() {
				if ctx.Err() == nil {
					w.deliver(batch)
				}
			})
			firstIn()
		})
		quiet.Stop()
		firstIn()
		_ = rc.Close()
		cancel()

		if ctx.Err() != nil {
			return
		}
		if got > 0 {
			wait = logRetry
			note("[muted]— stream ended, reconnecting —[-]")
		}

		// Carry on from the last line, e.g. after the container restarted.
		opts.TailLines, opts.Since = 0, time.Now()
		if !last.IsZero() {
			opts.Since = last.Add(time.Second) // the API takes whole seconds
		}
		if !pause() {
			return
		}
	}
}

// deliver shows lines, or holds them while the first lines are gathered.
func (w *workloadLogs) deliver(lines []logLine) {
	if w.merging {
		w.pending = append(w.pending, lines...)
		return
	}
	w.pane.add(lines)
}

// flushMerge shows the gathered first lines in time order, then lets lines through as they come.
func (w *workloadLogs) flushMerge() {

	if !w.merging || w.ctx.Err() != nil {
		return
	}
	w.merging = false

	stamp := func(l logLine) time.Time {
		t, _ := time.Parse(time.RFC3339Nano, l.stamp)
		return t
	}
	sort.SliceStable(w.pending, func(i, j int) bool { return stamp(w.pending[i]).Before(stamp(w.pending[j])) })

	lines := w.pending
	w.pending = nil
	w.pane.add(lines)
	if w.pane.waiting && w.total > 0 {
		w.pane.message("[muted]no log output yet[-]")
	}
}

// restart follows every pod afresh (the r key): the pod list is fetched again.
func (w *workloadLogs) restart() {
	for pod, f := range w.pods {
		f.cancel()
		delete(w.pods, pod)
	}
	w.started, w.merging, w.pending, w.colors = false, false, nil, 0
	clear(w.awaiting)
	w.pane.reset("[warn]connecting…[-]")
}

// handleKey implements the workload logs keys; scrolling up pauses following, End/G resumes it.
func (w *workloadLogs) handleKey(event *tcell.EventKey) *tcell.EventKey {

	switch event.Key() {
	case tcell.KeyUp, tcell.KeyPgUp, tcell.KeyHome, tcell.KeyCtrlB:
		w.setFollow(false, false)
		return event
	case tcell.KeyEnd:
		w.setFollow(true, false)
		return event
	case tcell.KeyRune:
	default:
		return event
	}

	switch event.Rune() {
	case 'k', 'g':
		w.setFollow(false, false)
		return event
	case 'G':
		w.setFollow(true, false)
		return event
	case 'f':
		w.setFollow(!w.pane.follow, true)
	case '/':
		w.pane.openFilter()
	case 'S':
		openSaveLogs(w.n, w.d, w.namespace, w.pane, logFileName(strings.ReplaceAll(w.ref, "/", "-")))
	case 't':
		w.pane.setTimestamps(!w.pane.timestamps)
	case 'w':
		w.wrap = !w.wrap
		w.pane.view.SetWrap(w.wrap)
		w.renderTitle()
	default:
		return event
	}
	return nil
}

// setFollow updates following; apply also moves the view (to the end, or freezes it where it is).
func (w *workloadLogs) setFollow(on, apply bool) {
	w.pane.follow = on
	if apply {
		if on {
			w.pane.view.ScrollToEnd()
		} else {
			row, col := w.pane.view.GetScrollOffset()
			w.pane.view.ScrollTo(row, col)
		}
	}
	w.renderTitle()
}

// renderTitle shows the workload, how many pods are followed and the active modes.
func (w *workloadLogs) renderTitle() {

	pods := fmt.Sprintf("%d pods", w.total)
	switch {
	case w.total == 1:
		pods = "1 pod"
	case w.total > len(w.pods) && len(w.pods) == workloadLogMaxPods:
		pods = fmt.Sprintf("[warn]%d of %d pods[-]", len(w.pods), w.total)
	}

	parts := []string{pods}
	if w.pane.follow {
		parts = append(parts, "[good]following[-]")
	} else {
		parts = append(parts, "[warn]paused[-]")
	}
	if w.pane.timestamps {
		parts = append(parts, "timestamps")
	}
	if !w.wrap {
		parts = append(parts, "no wrap")
	}

	w.pane.setTitle(w.ref, parts)
}
