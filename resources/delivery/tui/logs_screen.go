package tui

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/filter"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const (
	logTail          = 500                    // existing lines a stream starts with
	logMaxLines      = 10000                  // buffer cap so long streams don't grow without bound
	logFlushInterval = 100 * time.Millisecond // how often streamed lines are drawn
	logFlushLines    = 500                    // or sooner, once this many are pending
)

// ansiPattern matches ANSI escape sequences (CSI, OSC and two-byte) in log output.
var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;:?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]`)

// logsView holds the logs screen state; fields are only touched on the UI goroutine.
type logsView struct {
	n         *nav.Navigator
	d         Deps
	uc        domain.LogsUsecase
	ctx       context.Context // cancelled when the screen closes
	namespace string
	pod       string

	pane       *logPane
	view       *tview.TextView // the pane's
	list       *tview.Table
	listBox    *tview.Flex // the picker, with the filter box under it while editing
	filter     *filter.List
	listed     []int // the containers listed, by index: all, or those the filter matches
	containers []domain.Container
	container  string

	previous bool
	wrap     bool

	gen          int                // bumped per stream; output from older streams is dropped
	streamCancel context.CancelFunc // stops the current stream
}

// LogsScreen streams a pod's container logs; pods with several containers get a picker on the left.
func LogsScreen(n *nav.Navigator, d Deps, namespace, pod string) *nav.Screen {

	ctx, cancel := context.WithCancel(context.Background())

	l := &logsView{
		n:         n,
		d:         d,
		uc:        d.Logs,
		ctx:       ctx,
		namespace: namespace,
		pod:       pod,
		wrap:      true,
	}

	l.pane = newLogPane(n.SetFocus, l.renderTitle)
	l.view = l.pane.view
	l.pane.message("[warn]loading containers...[-]")
	l.view.SetInputCapture(l.handleKey)
	l.view.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if action == tview.MouseScrollUp {
			l.setFollow(false, false)
		}
		return action, event
	})

	l.list = newSelectableTable()
	l.list.
		SetBorder(true).
		SetTitle(" Containers ")
	l.listBox = tview.NewFlex().SetDirection(tview.FlexRow).AddItem(l.list, 0, 1, true)
	l.filter = filter.NewList(l.listBox, l.list, n.SetFocus, l.filterChanged)
	l.list.SetInputCapture(l.filter.Keys(nil))

	content := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(l.pane.layout, 0, 1, true)

	l.renderTitle()

	screen := &nav.Screen{
		Name:      "logs " + pod,
		Namespace: namespace,
		View:      content,
		Focus:     []tview.Primitive{l.view},
		Keys:      logsKeys,
		Help:      logsHelp,
		Refresh: func(manual bool) {
			if manual {
				l.start(true)
			}
		},
		OnEsc:   func() bool { return l.list.HasFocus() && l.filter.Clear() || l.view.HasFocus() && l.pane.clearFilter() },
		OnClose: cancel,
	}

	go l.loadContainers(content, screen)

	return screen
}

// loadContainers fetches the pod's containers, adds the picker when there are several, and starts streaming the default one.
func (l *logsView) loadContainers(content *tview.Flex, screen *nav.Screen) {

	ctx, cancel := context.WithTimeout(l.ctx, requestTimeout)
	defer cancel()

	cs, err := l.uc.Containers(ctx, l.namespace, l.pod)

	l.n.Queue(func() {

		if err != nil {
			l.pane.message(errorText("failed to load containers", err))
			return
		}

		if len(cs) == 0 {
			l.pane.message("[muted]pod has no containers[-]")
			return
		}

		l.containers = cs

		def := 0
		for i, c := range cs {
			if c.Default {
				def = i
			}
		}

		if len(cs) > 1 {
			l.fillList()
			l.list.Select(def, 0)

			// Switching containers (while the picker is focused) restarts the stream.
			l.list.SetSelectionChangedFunc(func(row, column int) {
				if l.list.HasFocus() && row >= 0 && row < len(l.listed) {
					l.show(l.containers[l.listed[row]].Name)
				}
			})
			l.list.SetSelectedFunc(func(row, column int) { l.n.SetFocus(l.view) })

			content.Clear()
			content.
				AddItem(l.listBox, l.pickerWidth(), 0, false).
				AddItem(l.pane.layout, 0, 1, true)
			screen.Focus = []tview.Primitive{l.view, l.list}
		}

		l.container = cs[def].Name
		l.start(false)
	})
}

// Container picker sizing: it fits its rows within these bounds, and long names never push the restarts off.
const (
	logPickerMinWidth = 30
	logPickerMaxWidth = 60
	logPickerMaxName  = 24
)

// pickerColumns returns the widths of the picker's name, state and restarts columns, capped to fit logPickerMaxWidth.
func (l *logsView) pickerColumns() (name, state, restarts int) {

	for _, c := range l.containers {
		n := len([]rune(c.Name))
		if c.Init {
			n += len("init:")
		}
		name = max(name, n)
		state = max(state, len([]rune(c.State)))
		restarts = max(restarts, len([]rune(restartsText(c))))
	}

	name = min(name, logPickerMaxName)

	// Borders (2) and column gaps (2) take the rest; the state column gives way first.
	state = min(state, logPickerMaxWidth-4-name-restarts)

	return name, state, restarts
}

// pickerWidth returns the picker's width: all columns plus borders and gaps, within the min/max bounds.
func (l *logsView) pickerWidth() int {
	name, state, restarts := l.pickerColumns()
	return max(logPickerMinWidth, name+state+restarts+4)
}

// show streams container name's logs, unless it's the one shown.
func (l *logsView) show(name string) {
	if name != l.container {
		l.container = name
		l.previous = false
		l.start(false)
	}
}

// filterChanged lists the containers the filter matches, keeping the shown one selected if listed, else showing the first.
func (l *logsView) filterChanged() {
	l.fillList()
	for row, i := range l.listed {
		if l.containers[i].Name == l.container {
			l.list.Select(row, 0)
			return
		}
	}
	if len(l.listed) > 0 {
		l.list.Select(0, 0)
		l.show(l.containers[l.listed[0]].Name)
	}
}

// fillList writes the picker rows the filter matches: name, state and restarts.
func (l *logsView) fillList() {

	l.list.Clear()
	l.listed = l.listed[:0]

	nameW, stateW, _ := l.pickerColumns()

	for i, c := range l.containers {

		if !l.filter.Matches(c.Name, c.State) {
			continue
		}
		row := len(l.listed)
		l.listed = append(l.listed, i)

		name := tview.Escape(c.Name)
		if c.Init {
			name = "[muted]init:[-]" + name
		}

		l.list.SetCell(row, 0, newCell(name, tcell.StyleDefault).SetMaxWidth(nameW))
		l.list.SetCell(row, 1, newCell(stateText(c.State), tcell.StyleDefault).SetMaxWidth(stateW))
		l.list.SetCell(row, 2, newCell(restartsText(c), tcell.StyleDefault).SetAlign(tview.AlignRight).SetExpansion(0))
	}
	l.list.SetTitle(l.filter.Title(" Containers ", len(l.listed), len(l.containers)))
}

// restartsText renders a container's restart count for the picker.
func restartsText(c domain.Container) string {
	return fmt.Sprintf("↻%d", c.Restarts)
}

// start (re)opens the log stream for the current container and options; manual starts show in the refresh status.
func (l *logsView) start(manual bool) {

	if l.container == "" {
		return
	}

	l.gen++
	gen := l.gen

	if l.streamCancel != nil {
		l.streamCancel()
	}
	ctx, cancel := context.WithCancel(l.ctx)
	l.streamCancel = cancel

	l.pane.reset("[warn]connecting...[-]")

	// Timestamps are always asked for: t only shows or hides them, without reconnecting.
	opts := domain.LogOptions{
		Container:  l.container,
		Previous:   l.previous,
		Timestamps: true,
		TailLines:  logTail,
	}

	go l.stream(ctx, cancel, gen, opts, trackIf(l.n, manual))
}

// stream connects (bounded by requestTimeout) and pumps the log stream into the view.
func (l *logsView) stream(ctx context.Context, cancel context.CancelFunc, gen int, opts domain.LogOptions, track func(error)) {

	// Bound only the connect; the stream itself is long-lived.
	timer := time.AfterFunc(requestTimeout, cancel)
	rc, err := l.uc.Stream(ctx, l.namespace, l.pod, opts)
	if !timer.Stop() && err == nil {
		_ = rc.Close()
		err = fmt.Errorf("timed out after %s", requestTimeout)
	}

	l.n.Queue(func() {

		if track != nil {
			if gen == l.gen {
				track(err)
			} else {
				track(nil)
			}
		}

		if gen != l.gen {
			return
		}

		if err != nil {
			l.pane.message(errorText("failed to stream logs", err))
		}
	})

	if err != nil {
		return
	}

	defer func() { _ = rc.Close() }()
	pumpLog(ctx, rc, true, func(batch []logLine) {
		l.n.Queue(func() {
			if gen == l.gen {
				l.pane.add(batch)
			}
		})
	})
	l.n.Queue(func() {
		if gen == l.gen && ctx.Err() == nil {
			l.ended()
		}
	})
}

// ended notes that the stream closed (container stopped, or a previous log was fully read).
func (l *logsView) ended() {

	if l.pane.received == 0 {
		l.pane.message("[muted]no log output[-]")
		return
	}

	msg := "[muted]— stream ended (r to reconnect) —[-]"
	if l.previous {
		msg = "[muted]— end of previous instance logs —[-]"
	}

	l.pane.note("", "", msg)
}

// handleKey implements the logs view keys; scrolling up pauses follow, End/G resumes it.
func (l *logsView) handleKey(event *tcell.EventKey) *tcell.EventKey {

	switch event.Key() {
	case tcell.KeyUp, tcell.KeyPgUp, tcell.KeyHome, tcell.KeyCtrlB:
		l.setFollow(false, false)
		return event
	case tcell.KeyEnd:
		l.setFollow(true, false)
		return event
	case tcell.KeyRune:
	default:
		return event
	}

	switch event.Rune() {
	case 'k', 'g':
		l.setFollow(false, false)
		return event
	case 'G':
		l.setFollow(true, false)
		return event
	case 'f':
		l.setFollow(!l.pane.follow, true)
		return nil
	case '/':
		l.pane.openFilter()
		return nil
	case 'S':
		openSaveLogs(l.n, l.d, l.namespace, l.pane, l.saveName())
		return nil
	case 'p':
		l.previous = !l.previous
		l.start(false)
		return nil
	case 't':
		l.pane.setTimestamps(!l.pane.timestamps)
		l.renderTitle()
		return nil
	case 'w':
		l.wrap = !l.wrap
		l.view.SetWrap(l.wrap)
		l.renderTitle()
		return nil
	}

	return event
}

// setFollow updates follow mode; apply also moves the view (to the end, or freezes it in place).
func (l *logsView) setFollow(on, apply bool) {

	l.pane.follow = on

	if apply {
		if on {
			l.view.ScrollToEnd()
		} else {
			row, col := l.view.GetScrollOffset()
			l.view.ScrollTo(row, col)
		}
	}

	l.renderTitle()
}

// saveName is the file name the save dialog suggests, e.g. web-0-api-20261211-1003.log.
func (l *logsView) saveName() string {
	name := l.pod
	if len(l.containers) > 1 && l.container != "" {
		name += "-" + l.container
	}
	return logFileName(name)
}

// renderTitle shows pod/container and the active modes in the logs border.
func (l *logsView) renderTitle() {

	head := l.pod
	if l.container != "" {
		head += " › " + l.container
	}

	var parts []string
	if l.pane.follow {
		parts = append(parts, "[good]following[-]")
	} else {
		parts = append(parts, "[warn]paused[-]")
	}
	if l.previous {
		parts = append(parts, "[warn]previous[-]")
	}
	if l.pane.timestamps {
		parts = append(parts, "timestamps")
	}
	if !l.wrap {
		parts = append(parts, "no wrap")
	}

	l.pane.setTitle(head, parts)
}

// formatLogLine escapes a raw log line for tview while translating its ANSI colours, resetting styles at the end.
func formatLogLine(s string) string {
	return formatLogText(strings.TrimRight(s, "\r\n")) + "[-:-:-]\n"
}

// formatLogText escapes a log line's text for tview, translating its ANSI colours.
func formatLogText(s string) string {

	var b strings.Builder
	last := 0
	for _, m := range ansiPattern.FindAllStringIndex(s, -1) {
		b.WriteString(tview.Escape(s[last:m[0]]))
		b.WriteString(tview.TranslateANSI(s[m[0]:m[1]]))
		last = m[1]
	}
	b.WriteString(tview.Escape(s[last:]))

	return b.String()
}

// stateText colours a container state: running green, waiting yellow (red when crashing), terminated gray (red on error).
func stateText(state string) string {

	color := "muted"
	switch {
	case state == "Running":
		color = "good"
	case strings.Contains(state, "CrashLoopBackOff"), strings.Contains(state, "Error"), strings.Contains(state, "ImagePull"):
		color = "bad"
	case strings.HasPrefix(state, "Waiting"):
		color = "warn"
	}

	return "[" + color + "]" + tview.Escape(state) + "[-]"
}
