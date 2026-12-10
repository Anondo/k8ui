package tui

import (
	"reflect"
	"testing"
)

func TestStatusColor(t *testing.T) {

	tests := map[string]string{
		"":                            "",
		"Running":                     "good",
		"Ready":                       "good",
		"Active":                      "good",
		"Bound":                       "good",
		"Completed":                   "muted",
		"Succeeded":                   "muted",
		"Complete":                    "muted",
		"Pending":                     "warn",
		"ContainerCreating":           "warn",
		"Terminating":                 "warn",
		"Init:0/2":                    "warn",
		"Ready,SchedulingDisabled":    "warn", // cordoned node
		"CrashLoopBackOff":            "bad",
		"ImagePullBackOff":            "bad",
		"ErrImagePull":                "bad",
		"Init:Error":                  "bad",
		"Init:CrashLoopBackOff":       "bad",
		"Error":                       "bad",
		"Failed":                      "bad",
		"OOMKilled":                   "bad",
		"Evicted":                     "bad",
		"Unknown":                     "bad",
		"NotReady":                    "bad",
		"NotReady,SchedulingDisabled": "bad", // failure wins over cordoned
		"DeadlineExceeded":            "bad",
		"SomethingNew":                "",
	}

	for in, want := range tests {
		if got := statusColor(in); got != want {
			t.Errorf("statusColor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReadyColor(t *testing.T) {

	tests := map[string]string{
		"1/1":   "",
		"3/3":   "",
		"1/2":   "warn",
		"0/2":   "bad",
		"0/0":   "muted",
		"Ready": "",
		"a/b":   "",
		"1/":    "",
	}

	for in, want := range tests {
		if got := readyColor(in); got != want {
			t.Errorf("readyColor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRestartsColor(t *testing.T) {

	tests := map[string]string{
		"0":          "",
		"":           "",
		"1":          "warn",
		"3 (5m ago)": "warn",
		"0 (1d ago)": "",
		"<none>":     "",
	}

	for in, want := range tests {
		if got := restartsColor(in); got != want {
			t.Errorf("restartsColor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestColorRow(t *testing.T) {

	headers := []string{"NAME", "READY", "STATUS", "RESTARTS"}

	tests := []struct {
		name  string
		cells []string
		want  []string
	}{
		{
			name:  "healthy pod",
			cells: []string{"web", "1/1", "Running", "0"},
			want:  []string{"web", "1/1", "[good]Running[-]", "0"},
		},
		{
			name:  "running but not ready is red",
			cells: []string{"web", "0/1", "Running", "2 (1m ago)"},
			want:  []string{"web", "[bad]0/1[-]", "[good]Running[-]", "[warn]2 (1m ago)[-]"},
		},
		{
			name:  "starting pods are only yellow",
			cells: []string{"web", "0/1", "ContainerCreating", "0"},
			want:  []string{"web", "[warn]0/1[-]", "[warn]ContainerCreating[-]", "0"},
		},
		{
			name:  "finished pods are never ready, and that's fine",
			cells: []string{"job-x", "0/1", "Completed", "0"},
			want:  []string{"job-x", "0/1", "[muted]Completed[-]", "0"},
		},
		{
			name:  "cells are escaped",
			cells: []string{"[red]evil", "1/1", "Running", "0"},
			want:  []string{"[red[]evil", "1/1", "[good]Running[-]", "0"},
		},
		{
			name:  "extra cells without headers are left alone",
			cells: []string{"web", "1/1", "Running", "0", "extra"},
			want:  []string{"web", "1/1", "[good]Running[-]", "0", "extra"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := colorRow(headers, tt.cells); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("colorRow() = %q, want %q", got, tt.want)
			}
		})
	}

	// Without a STATUS column, READY is judged on its own.
	got := colorRow([]string{"NAME", "READY"}, []string{"api", "0/3"})
	if want := []string{"api", "[bad]0/3[-]"}; !reflect.DeepEqual(got, want) {
		t.Errorf("colorRow() without STATUS = %q, want %q", got, want)
	}
}
