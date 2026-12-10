package tui

import (
	"strconv"
	"strings"

	"github.com/rivo/tview"
)

var (
	// healthyStatuses are shown green.
	healthyStatuses = map[string]bool{"Running": true, "Ready": true, "Active": true, "Bound": true, "Available": true}
	// doneStatuses finished normally and are shown grey.
	doneStatuses = map[string]bool{"Completed": true, "Succeeded": true, "Complete": true}
	// progressStatuses are transitional and shown yellow.
	progressStatuses = map[string]bool{
		"Pending": true, "ContainerCreating": true, "PodInitializing": true, "Terminating": true,
		"Released": true, "Suspended": true, "SuccessCriteriaMet": true, "FailureTarget": true,
	}
	// badStatusMarkers flag failure states (CrashLoopBackOff, ErrImagePull, Init:Error, ...) shown red.
	badStatusMarkers = []string{"BackOff", "Err", "Error", "Failed", "OOMKilled", "Evicted", "Lost", "Invalid", "Unknown", "NotReady", "DeadlineExceeded"}
)

// colorRow escapes a row's cells and colours STATUS, READY and RESTARTS; READY is judged against the row's STATUS.
func colorRow(headers, cells []string) []string {

	status := ""
	for i, h := range headers {
		if h == "STATUS" && i < len(cells) {
			status = statusColor(cells[i])
		}
	}

	out := make([]string, len(cells))
	for i, v := range cells {

		header := ""
		if i < len(headers) {
			header = headers[i]
		}

		var color string
		switch header {
		case "STATUS":
			color = status
		case "READY":
			color = readyColor(v)
			switch status {
			case "muted": // finished pods are never ready; that's expected
				color = ""
			case "warn": // still starting: not ready yet isn't an error
				if color == "bad" {
					color = "warn"
				}
			}
		case "RESTARTS":
			color = restartsColor(v)
		case metricCPU, metricMem:
			color = usageColor(v)
		case "TYPE": // an event's; other kinds' types (ClusterIP, Opaque…) stay plain
			switch v {
			case "Warning":
				color = "bad"
			case "Normal":
				color = "muted"
			}
		}

		out[i] = tview.Escape(v)
		if color != "" {
			out[i] = "[" + color + "]" + out[i] + "[-]"
		}
	}

	return out
}

// statusColor returns the colour for a STATUS value, or "" to leave it uncoloured.
func statusColor(v string) string {

	switch {
	case v == "":
		return ""
	case containsAny(v, badStatusMarkers):
		return "bad"
	case strings.Contains(v, "SchedulingDisabled"): // cordoned node, e.g. "Ready,SchedulingDisabled"
		return "warn"
	case healthyStatuses[v]:
		return "good"
	case doneStatuses[v]:
		return "muted"
	case progressStatuses[v], strings.HasPrefix(v, "Init:"): // Init:0/2 while init containers run
		return "warn"
	default:
		return ""
	}
}

// readyColor colours "a/b" readiness: all ready plain, some yellow, none red, zero wanted grey.
func readyColor(v string) string {

	a, b, ok := strings.Cut(v, "/")
	if !ok {
		return ""
	}

	ready, err1 := strconv.Atoi(a)
	want, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil {
		return ""
	}

	switch {
	case want == 0:
		return "muted"
	case ready == 0:
		return "bad"
	case ready < want:
		return "warn"
	default:
		return ""
	}
}

// restartsColor flags any restarts yellow; values look like "0" or "3 (5m ago)".
func restartsColor(v string) string {

	count, _, _ := strings.Cut(v, " ")
	if n, err := strconv.Atoi(count); err == nil && n > 0 {
		return "warn"
	}
	return ""
}

// usageColor flags a pod's use from 70% of its limit (or request) yellow and from 90% red, as the node bars do; values look like "280m 93%".
func usageColor(v string) string {
	_, pct, ok := strings.Cut(v, " ")
	if !ok {
		return ""
	}
	n, err := strconv.Atoi(strings.TrimSuffix(pct, "%"))
	switch {
	case err != nil:
		return ""
	case n >= 90:
		return "bad"
	case n >= 70:
		return "warn"
	}
	return ""
}

// containsAny reports whether s contains any of subs.
func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
