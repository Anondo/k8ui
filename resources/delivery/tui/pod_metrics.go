package tui

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// Pod metric columns: their headers, and the cell when there's no number.
const (
	metricCPU = "CPU"
	metricMem = "MEM"
	noMetric  = "–"
)

// podMetrics adds live CPU and MEM columns to a pod table, polled from metrics-server; UI goroutine only.
type podMetrics struct {
	n        *nav.Navigator
	ctx      context.Context
	uc       domain.ResourceUsecase
	table    *ResourceTable
	query    func() domain.Query // the pods listed, e.g. a namespace or a workload's labels
	active   func() bool         // whether the table shows pods now; nil for always
	usage    map[string]domain.PodMetric
	inflight bool
	warned   bool // the failure notice was shown; reset by a good poll
}

// addPodMetrics gives table CPU and MEM columns after STATUS; call poll to fetch them, e.g. on each refresh.
func addPodMetrics(n *nav.Navigator, ctx context.Context, d Deps, table *ResourceTable, query func() domain.Query, active func() bool) *podMetrics {
	m := &podMetrics{n: n, ctx: ctx, uc: d.Resources, table: table, query: query, active: active}
	table.SetDecorator(m.decorate)
	return m
}

// on reports whether the table shows pods now.
func (m *podMetrics) on() bool {
	return m.active == nil || m.active()
}

// poll fetches the pods' use in the background, unless the table doesn't show pods or a poll is running.
func (m *podMetrics) poll() {

	if !m.on() || m.inflight {
		return
	}
	m.inflight = true
	query := m.query()

	go func() {
		ctx, cancel := context.WithTimeout(m.ctx, requestTimeout)
		usage, err := m.uc.PodMetrics(ctx, query)
		cancel()

		m.n.Queue(func() {
			m.inflight = false
			if m.ctx.Err() != nil {
				return
			}
			before := m.usage
			switch {
			case err == nil:
				m.usage, m.warned = usage, false
			case !m.warned:
				m.usage, m.warned = nil, true
				m.n.Notify("[warn]⚠ no pod metrics: " + tview.Escape(headline(err)) + "[-]")
			default:
				m.usage = nil
			}
			// Redraw only for new numbers: a pod list can be long, and polls come every few seconds.
			if m.on() && !maps.Equal(before, m.usage) {
				m.table.Redecorate()
			}
		})
	}()
}

// headline is an error's first part, e.g. "metrics-server unavailable", short enough to leave the title its breadcrumb.
func headline(err error) string {
	text, _, _ := strings.Cut(err.Error(), ": ")
	return cutMiddle(text, 40)
}

// decorate adds the CPU and MEM columns to a listing of pods, right after STATUS.
func (m *podMetrics) decorate(t *domain.Table) *domain.Table {

	if !m.on() || slices.Contains(t.Headers, metricCPU) {
		return t
	}

	at := slices.Index(t.Headers, "STATUS") + 1
	if at == 0 {
		at = len(t.Headers)
	}

	out := &domain.Table{Headers: slices.Insert(slices.Clone(t.Headers), at, metricCPU, metricMem)}
	for _, r := range t.Rows {
		cpu, mem := noMetric, noMetric
		if u, ok := m.usage[r.Namespace+"/"+r.Name]; ok {
			cpu, mem = usageText(u, r.Resources)
		}
		r.Cells = slices.Insert(slices.Clone(r.Cells), min(at, len(r.Cells)), cpu, mem)
		out.Rows = append(out.Rows, r)
	}

	return out
}

// usageText renders a pod's CPU and memory use, each with its share of the limit, else of the request.
func usageText(u domain.PodMetric, res *domain.PodResources) (cpu, mem string) {

	var cpuLimit, cpuRequest, memLimit, memRequest int64
	if res != nil {
		cpuLimit, cpuRequest, memLimit, memRequest = res.CPULimit, res.CPURequest, res.MemLimit, res.MemRequest
	}

	cpu = fmt.Sprintf("%dm", u.CPU) + share(u.CPU, cpuLimit, cpuRequest)
	mem = fmt.Sprintf("%dMi", (u.Memory+1<<19)>>20) + share(u.Memory, memLimit, memRequest)
	return cpu, mem
}

// share is " N%" of used against limit, else request, else "".
func share(used, limit, request int64) string {
	base := limit
	if base <= 0 {
		base = request
	}
	if base <= 0 {
		return ""
	}
	return fmt.Sprintf(" %d%%", used*100/base)
}
