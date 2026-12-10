package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
)

const mi = 1 << 20

// meteredPods lists web-0 (limits 300m / 256Mi), web-1 (requests only) and web-2 (neither), with a RESTARTS column after STATUS.
func meteredPods() *domain.Table {
	row := func(name string, res *domain.PodResources) domain.Row {
		return domain.Row{Namespace: "web", Name: name, Cells: []string{name, "Running", "0"}, Resources: res}
	}
	return &domain.Table{Headers: []string{"NAME", "STATUS", "RESTARTS"}, Rows: []domain.Row{
		row("web-0", &domain.PodResources{CPULimit: 300, CPURequest: 100, MemLimit: 256 * mi, MemRequest: 128 * mi}),
		row("web-1", &domain.PodResources{CPURequest: 100, MemRequest: 400 * mi}),
		row("web-2", &domain.PodResources{}),
	}}
}

// meteredUsage is web-0 and web-1 in use; web-2 has no metrics yet.
func meteredUsage() map[string]domain.PodMetric {
	return map[string]domain.PodMetric{
		"web/web-0": {CPU: 280, Memory: 200 * mi},
		"web/web-1": {CPU: 150, Memory: 100 * mi},
	}
}

func TestPodListsShowCPUAndMemory(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("pods", meteredPods(), nil)
	res.setMetrics(meteredUsage(), nil)
	res.set("deployments", &domain.Table{Headers: []string{"NAME", "READY"}, Rows: []domain.Row{{Namespace: "web", Name: "api", Cells: []string{"api", "1/1"}}}}, nil)

	h := newHarness(t, deps)
	s := h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })

	// Columns come right after STATUS: share of the limit, else of the request, else none.
	screen := h.waitFor("280m 93%", "200Mi 78%", "150m 150%", "100Mi 25%")
	header := ""
	for _, line := range strings.Split(screen, "\n") {
		if strings.Contains(line, "NAME") && strings.Contains(line, "CPU") {
			header = line
		}
	}
	order := []int{strings.Index(header, "STATUS"), strings.Index(header, "CPU"), strings.Index(header, "MEM"), strings.Index(header, "RESTARTS")}
	if !slices.IsSorted(order) || order[0] < 0 {
		t.Errorf("header = %q, want STATUS CPU MEM RESTARTS", header)
	}
	if line := lineWith(screen, "web-2"); strings.Count(line, noMetric) != 2 {
		t.Errorf("web-2 without metrics = %q, want – twice", line)
	}
	if q := res.metricQueries(); len(q) == 0 || q[0].Namespace != "web" {
		t.Errorf("metrics queries = %+v, want namespace web", q)
	}

	// Other kinds have no such columns, and aren't polled for them.
	h.key(tcell.KeyDown) // Deployments
	h.waitFor("api")
	h.waitGone("CPU")
	before := len(res.metricQueries())
	h.ui(func() { s.Refresh(false) })
	h.settle()
	if after := len(res.metricQueries()); after != before {
		t.Errorf("polled pod metrics %d times while Deployments were shown", after-before)
	}

	// Back on Pods they're polled again.
	h.key(tcell.KeyUp)
	h.waitFor("280m 93%")
	if after := len(res.metricQueries()); after == before {
		t.Error("switching back to Pods didn't poll the metrics")
	}
}

func TestPodMetricsFailureIsSaidOnce(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.set("pods", meteredPods(), nil)
	res.setMetrics(nil, errors.New("metrics-server unavailable: the server is currently unable to handle the request"))

	h := newHarness(t, deps)
	s := h.push(func(n *navT, d Deps) *screenT { return KindScreen(n, d, podsRes, "web") })
	h.waitFor("⚠ no pod metrics: metrics-server unavailable")
	if strings.Contains(h.text(), "unable to handle") {
		t.Error("the notice carries the whole error, crowding the title")
	}
	if line := lineWith(h.text(), "web-0"); strings.Count(line, noMetric) != 2 {
		t.Errorf("web-0 without metrics = %q, want – twice", line)
	}

	// Later failed polls stay quiet; a good one fills the columns.
	h.waitGone("no pod metrics")
	h.ui(func() { s.Refresh(false) })
	h.settle()
	if strings.Contains(h.text(), "no pod metrics") {
		t.Error("a second failed poll repeated the notice")
	}
	res.setMetrics(meteredUsage(), nil)
	h.ui(func() { s.Refresh(false) })
	h.waitFor("280m 93%")
}

func TestPodMetricsQueries(t *testing.T) {

	t.Run("node", func(t *testing.T) {
		deps, res, _, _, _ := testDeps()
		deps.Nodes = &fakeNodes{usage: testUsage()}
		res.set("pods", meteredPods(), nil)
		res.setMetrics(meteredUsage(), nil)
		h := newHarness(t, deps)
		h.push(func(n *navT, d Deps) *screenT { return NodeScreen(n, d, "node-1") })
		h.waitFor("280m 93%")
		if q := res.metricQueries(); q[0] != (domain.Query{}) {
			t.Errorf("node metrics query = %+v, want every namespace", q[0])
		}
	})

	t.Run("workload", func(t *testing.T) {
		deps, res, logs, _, _ := testDeps()
		logs.selector = "app=web"
		res.set("pods", meteredPods(), nil)
		res.setMetrics(meteredUsage(), nil)
		h := newHarness(t, deps)
		s := h.push(func(n *navT, d Deps) *screenT {
			return WorkloadPodsScreen(n, d, domain.NamespacedKinds[1], "web", "web")
		})
		h.waitFor("280m 93%")
		h.ui(func() { s.Refresh(false) })
		h.eventually("a second poll", func() bool { return len(res.metricQueries()) > 1 })
		for _, q := range res.metricQueries() {
			if q.Namespace != "web" || q.LabelSelector != "app=web" {
				t.Errorf("workload metrics query = %+v, want web, app=web", q)
			}
		}
	})

	t.Run("custom type", func(t *testing.T) {
		deps, res, _, _, _ := testDeps()
		res.set("widgets", widgetTable(), nil)
		h := newHarness(t, deps)
		h.push(func(n *navT, d Deps) *screenT { return KindScreen(n, d, widgets, "") })
		h.waitFor("w1")
		h.settle()
		if q := res.metricQueries(); len(q) != 0 || strings.Contains(h.text(), "CPU") {
			t.Errorf("a widget list polled pod metrics (%v) or shows CPU", q)
		}
	})
}

func TestUsageText(t *testing.T) {

	tests := []struct {
		u        domain.PodMetric
		res      *domain.PodResources
		cpu, mem string
	}{
		{domain.PodMetric{CPU: 280, Memory: 200 * mi}, &domain.PodResources{CPULimit: 300, MemLimit: 256 * mi}, "280m 93%", "200Mi 78%"},
		{domain.PodMetric{CPU: 50, Memory: 100 * mi}, &domain.PodResources{CPURequest: 100, MemRequest: 400 * mi}, "50m 50%", "100Mi 25%"},
		{domain.PodMetric{CPU: 3, Memory: mi + mi/2}, nil, "3m", "2Mi"},
	}
	for _, tc := range tests {
		if cpu, mem := usageText(tc.u, tc.res); cpu != tc.cpu || mem != tc.mem {
			t.Errorf("usageText(%+v) = %q, %q, want %q, %q", tc.u, cpu, mem, tc.cpu, tc.mem)
		}
	}
}

func TestUsageColour(t *testing.T) {
	for v, want := range map[string]string{"280m 93%": "bad", "200Mi 78%": "warn", "50m 50%": "", "3m": "", "3m x%": ""} {
		if got := usageColor(v); got != want {
			t.Errorf("usageColor(%q) = %q, want %q", v, got, want)
		}
	}
}

func TestMetricColumnsSortByUse(t *testing.T) {

	rows := []domain.Row{
		{Name: "a", Cells: []string{"a", "50m 10%"}},
		{Name: "b", Cells: []string{"b", noMetric}},
		{Name: "c", Cells: []string{"c", "1200m"}},
		{Name: "d", Cells: []string{"d", "280m 93%"}},
	}
	sortRows(rows, rows, tableSort{col: 1, desc: true}, nil)
	var got []string
	for _, r := range rows {
		got = append(got, r.Name)
	}
	if strings.Join(got, "") != "cdab" {
		t.Errorf("sorted by CPU = %v, want c d a, then b without a number", got)
	}
}

func TestPodMetricsRedrawOnlyForNewNumbers(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	pods := meteredPods()
	res.set("pods", pods, nil)
	res.setMetrics(meteredUsage(), nil)

	h := newHarness(t, deps)
	s := h.push(func(n *navT, d Deps) *screenT { return KindScreen(n, d, podsRes, "web") })
	h.waitFor("280m 93%")

	// The listing changes underneath, unseen until the table is drawn again.
	h.ui(func() { pods.Rows[2].Cells[0] = "redrawn" })

	poll := func() {
		t.Helper()
		before := len(res.metricQueries())
		h.ui(func() { s.Refresh(false) })
		h.eventually("a poll", func() bool { return len(res.metricQueries()) > before })
		h.settle()
	}

	// The same numbers: nothing is drawn again.
	poll()
	h.waitFor("web-2")
	if strings.Contains(h.text(), "redrawn") {
		t.Error("a poll with the same numbers redrew the list")
	}

	// New numbers: drawn.
	res.setMetrics(map[string]domain.PodMetric{"web/web-0": {CPU: 30, Memory: 200 * mi}}, nil)
	poll()
	h.waitFor("30m 10%", "redrawn")

	// Losing them is a change too.
	res.setMetrics(nil, errors.New("metrics-server unavailable: gone"))
	poll()
	h.waitGone("30m 10%")
}
