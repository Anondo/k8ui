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
			case "gray": // finished pods are never ready; that's expected
				color = ""
			case "yellow": // still starting: not ready yet isn't an error
				if color == "red" {
					color = "yellow"
				}
			}
		case "RESTARTS":
			color = restartsColor(v)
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
		return "red"
	case strings.Contains(v, "SchedulingDisabled"): // cordoned node, e.g. "Ready,SchedulingDisabled"
		return "yellow"
	case healthyStatuses[v]:
		return "green"
	case doneStatuses[v]:
		return "gray"
	case progressStatuses[v], strings.HasPrefix(v, "Init:"): // Init:0/2 while init containers run
		return "yellow"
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
		return "gray"
	case ready == 0:
		return "red"
	case ready < want:
		return "yellow"
	default:
		return ""
	}
}

// restartsColor flags any restarts yellow; values look like "0" or "3 (5m ago)".
func restartsColor(v string) string {

	count, _, _ := strings.Cut(v, " ")
	if n, err := strconv.Atoi(count); err == nil && n > 0 {
		return "yellow"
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
