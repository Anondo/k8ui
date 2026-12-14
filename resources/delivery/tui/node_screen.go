package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// barWidth is the number of cells in a usage bar.
const barWidth = 20

// NodeScreen shows a node's usage and the pods scheduled on it, with a description pane.
func NodeScreen(n *nav.Navigator, d Deps, node string) *nav.Screen {

	uc, nuc := d.Resources, d.Nodes

	ctx, cancel := context.WithCancel(n.Context())

	desc := NewDescribePane(uc, n)

	title := " Pods on " + tview.Escape(node) + " "
	pods := NewResourceTable(title, n.SetFocus)
	pods.OnNotice(n.Notify)
	pods.OnChange(func(r domain.Row) { desc.Show(domain.KindPod, r.Namespace, r.Name) })
	pods.OnNone(func() { desc.SetMessage("No Resource Selected") })
	pods.OnKey('l', func(r domain.Row) { n.Push(LogsScreen(n, d, r.Namespace, r.Name)) })
	pods.OnKey('f', func(r domain.Row) { openForwardDialog(n, d, r.Namespace, r.Name, false) })
	pods.OnKey('y', func(r domain.Row) { n.Push(YAMLScreen(n, d, domain.KindPod, r.Namespace, r.Name)) })
	pods.OnKey('s', func(r domain.Row) { openShell(n, d, r.Namespace, r.Name) })
	pods.OnKey('E', func(r domain.Row) {
		n.Push(EventsScreen(n, d, eventScope{namespace: r.Namespace, kind: domain.KindPod, name: r.Name}))
	})

	usage := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(false).
		SetText("[warn]loading...[-]")
	usage.
		SetBorder(true).
		SetTitle(" Usage ")

	var usageGuard guard
	hasUsage := false // UI goroutine only

	// loadUsage refreshes the Usage box; a failure after a good load only marks it stale.
	loadUsage := func(manual bool) {

		if !usageGuard.start(trackIf(n, manual)) {
			return
		}

		go func() {

			reqCtx, reqCancel := context.WithTimeout(ctx, requestTimeout)
			defer reqCancel()

			u, err := nuc.Usage(reqCtx, node)

			n.Queue(func() {
				usageGuard.finish(loadErr(ctx, err))
				switch {
				case err == nil:
					hasUsage = true
					usage.SetTitle(" Usage ")
					usage.SetText(renderUsage(u))
				case hasUsage:
					usage.SetTitle(" Usage [bad](refresh failed)[-] ")
				default:
					usage.SetText(errorText("failed to load node usage", err))
				}
			})
		}()
	}

	// The pods update live; usage comes from metrics, which can't be watched, so it's polled.
	live := newLiveScreen(n, ctx, d)
	live.ages(pods)
	live.watch(uc, domain.KindPod, domain.Query{FieldSelector: "spec.nodeName=" + node}, showIn(pods, domain.KindPod,
		func(data *domain.Table) {
			pods.SetTitle(fmt.Sprintf("%s(%d) ", title, len(data.Rows)))
		}))
	loadUsage(false)

	// Pod use is polled with the node's; metrics can't be narrowed to one node, so every namespace's are fetched.
	metrics := addPodMetrics(n, ctx, d, pods, func() domain.Query { return domain.Query{} }, nil)
	metrics.poll()

	refresh := func(manual bool) {
		loadUsage(manual)
		metrics.poll()
		if manual {
			live.refresh()
			desc.Refresh()
		} else {
			desc.RetryFailed()
		}
	}

	bindActions(n, d, pods, func() domain.Kind { return domain.KindPod }, nil)

	view := &nodeLayout{Flex: tview.NewFlex().SetDirection(tview.FlexRow), usage: usage, pods: pods.Layout(), desc: desc.View(), pane: desc}
	view.
		AddItem(usage, usageRows, 0, false).
		AddItem(pods.Layout(), 0, 3, true).
		AddItem(desc.View(), 0, 2, false)

	return live.attach(&nav.Screen{
		Name:    node,
		View:    view,
		Focus:   []tview.Primitive{pods.View(), desc.View()},
		Details: desc.View(),
		Keys:    podListKeys(d.Actions != nil),
		Help:    nodeHelp(d.Actions != nil),
		Refresh: refresh,
		OnEsc:   func() bool { return clearFocusedFilter(pods) },
		OnClose: func() {
			cancel()
			desc.Stop()
		},
	})
}

// renderUsage formats the Usage box: CPU, memory, disk and pod bars plus a status line.
func renderUsage(u *domain.NodeUsage) string {

	var b strings.Builder

	fmt.Fprintf(&b, "%-7s %s\n", "CPU", computeLine(u.CPU, u.MetricsErr, formatCPU))
	fmt.Fprintf(&b, "%-7s %s\n", "Memory", computeLine(u.Memory, u.MetricsErr, formatBytes))
	fmt.Fprintf(&b, "%-7s %s\n", "Disk", diskLine(u.Disk, u.DiskErr))
	fmt.Fprintf(&b, "%-7s %s %d of %d\n", "Pods", bar(percent(u.Pods.Used, u.Pods.Total)), u.Pods.Used, u.Pods.Total)
	fmt.Fprintf(&b, "%-7s %s", "Status", statusLine(u))

	return b.String()
}

// computeLine renders CPU/memory: the bar shows live use when known, else requests.
func computeLine(r domain.ResourceUsage, metricsErr error, format func(int64) string) string {

	parts := []string{}
	barPct := percent(r.Requests, r.Total)

	if r.Used >= 0 {
		barPct = percent(r.Used, r.Total)
		parts = append(parts, fmt.Sprintf("used %s (%d%%)", format(r.Used), barPct))
	}

	parts = append(parts,
		fmt.Sprintf("requests %s (%d%%)", format(r.Requests), percent(r.Requests, r.Total)),
		fmt.Sprintf("limits %s (%d%%)", format(r.Limits), percent(r.Limits, r.Total)),
		fmt.Sprintf("allocatable %s", format(r.Total)),
	)

	line := bar(barPct) + " " + strings.Join(parts, " · ")
	if metricsErr != nil {
		line += " · [muted]live usage unavailable[-]"
	}

	return line
}

// diskLine renders the node root filesystem use, or why it is unavailable.
func diskLine(d domain.ResourceUsage, diskErr error) string {

	if diskErr != nil || d.Used < 0 {
		line := "[muted]usage unavailable[-]"
		if d.Total > 0 {
			line = fmt.Sprintf("capacity %s · %s", formatBytes(d.Total), line)
		}
		return line
	}

	pct := percent(d.Used, d.Total)
	return fmt.Sprintf("%s used %s of %s (%d%%) · free %s",
		bar(pct), formatBytes(d.Used), formatBytes(d.Total), pct, formatBytes(d.Total-d.Used))
}

// statusLine renders readiness, schedulability and kubelet version.
func statusLine(u *domain.NodeUsage) string {

	ready := "[good]Ready[-]"
	if !u.Ready {
		ready = "[bad]NotReady[-]"
	}

	sched := "[good]Schedulable[-]"
	if !u.Schedulable {
		sched = "[warn]Cordoned[-]"
	}

	return ready + " · " + sched + " · kubelet " + tview.Escape(u.KubeletVersion)
}

// bar renders a usage bar coloured green/yellow/red by percentage.
func bar(pct int) string {

	filled := pct * barWidth / 100
	if filled > barWidth {
		filled = barWidth
	}
	if filled < 0 {
		filled = 0
	}

	color := "good"
	switch {
	case pct >= 90:
		color = "bad"
	case pct >= 70:
		color = "warn"
	}

	return "[" + color + "]" + strings.Repeat("█", filled) + "[-][muted]" + strings.Repeat("░", barWidth-filled) + "[-]"
}

// percent returns a/b as a rounded integer percentage (0 when b is 0).
func percent(a, b int64) int {
	if b <= 0 {
		return 0
	}
	return int((float64(a)/float64(b))*100 + 0.5)
}

// formatCPU renders millicores like kubectl: "800m", or cores ("1.5") at 1000m and above.
func formatCPU(m int64) string {
	if m < 1000 {
		return fmt.Sprintf("%dm", m)
	}
	return strconv.FormatFloat(float64(m)/1000, 'f', -1, 64)
}

// formatBytes renders bytes with binary units, e.g. "2.2Gi".
func formatBytes(b int64) string {

	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%dB", b)
	}

	div, exp := int64(unit), 0
	for n := b / unit; n >= unit && exp < 4; n /= unit {
		div *= unit
		exp++
	}

	return fmt.Sprintf("%.1f%ci", float64(b)/float64(div), "KMGTP"[exp])
}

// usageRows is the Usage box's height: its five lines and borders.
const usageRows = 7

// nodeLayout gives the Usage box fewer rows on a short screen, down to one line, and the pod list its header and a row before the description gets any.
type nodeLayout struct {
	*tview.Flex
	usage, pods, desc tview.Primitive
	pane              *DescribePane // nil in tests of the sizes alone: the description always shows
}

// listRows is the least a list needs: its header, a row and borders.
const listRows = 4

// detailLayout is a list over a detail box of up to rows rows, which shrinks on short screens so the list keeps its selected row.
type detailLayout struct {
	*tview.Flex
	detail tview.Primitive
	rows   int
}

// listOverDetail lays list over detail, giving detail up to rows rows.
func listOverDetail(list, detail tview.Primitive, rows int) *detailLayout {
	l := &detailLayout{Flex: tview.NewFlex().SetDirection(tview.FlexRow), detail: detail, rows: rows}
	l.AddItem(list, 0, 1, true).AddItem(detail, rows, 0, false)
	return l
}

// Draw sizes the detail box for the height, then draws.
func (l *detailLayout) Draw(screen tcell.Screen) {
	_, _, _, h := l.GetRect()
	detail := min(l.rows, max(3, h-listRows)) // 3: borders and a line
	if h-detail < listRows {
		detail = 0 // too short for both: the list takes it all
	}
	l.ResizeItem(l.detail, detail, 0)
	l.Flex.Draw(screen)
}

// Draw sizes the boxes for the height, then draws.
func (l *nodeLayout) Draw(screen tcell.Screen) {
	_, _, _, h := l.GetRect()
	if l.pane != nil && !l.pane.nav.DetailsShown() {
		l.ResizeItem(l.usage, max(3, min(usageRows, h-listRows)), 0) // no description: the pods get the rest
		l.ResizeItem(l.pods, 0, 1)
		l.ResizeItem(l.desc, 0, 0)
		l.Flex.Draw(screen)
		return
	}
	if l.pane != nil {
		l.pane.Wake()
	}
	usage := max(3, min(usageRows, h-listRows-3)) // 3: the description's borders and a line
	l.ResizeItem(l.usage, usage, 0)
	if rest := h - usage; rest*3/5 < listRows {
		pods := listRows
		if rest-listRows < 3 {
			pods = rest // too little left to show a description: the list takes it
		}
		l.ResizeItem(l.pods, pods, 0)
		l.ResizeItem(l.desc, 0, 1)
	} else {
		l.ResizeItem(l.pods, 0, 3)
		l.ResizeItem(l.desc, 0, 2)
	}
	l.Flex.Draw(screen)
}
