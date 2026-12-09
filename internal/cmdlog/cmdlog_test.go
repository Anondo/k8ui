package cmdlog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"
)

// clock is a fake time source that moves only when told.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

// newTestRecorder returns a recorder on a fake clock.
func newTestRecorder(max int) (*Recorder, *clock) {
	c := &clock{t: time.Date(2026, 12, 9, 14, 2, 11, 0, time.UTC)}
	r := New(max)
	r.now = c.now
	return r, c
}

// only returns the single recorded entry, failing otherwise.
func only(t *testing.T, r *Recorder) Entry {
	t.Helper()
	es := r.Entries()
	if len(es) != 1 {
		t.Fatalf("got %d entries, want 1: %+v", len(es), es)
	}
	return es[0]
}

func TestBeginEndStatuses(t *testing.T) {

	cases := []struct {
		name    string
		long    bool
		err     error
		want    Status
		wantErr string
	}{
		{"one-shot ok", false, nil, Done, ""},
		{"one-shot fails", false, errors.New("forbidden"), Failed, "forbidden"},
		{"one-shot cancelled", false, fmt.Errorf("list: %w", context.Canceled), Stopped, ""},
		{"one-shot times out", false, context.DeadlineExceeded, Failed, "context deadline exceeded"},
		{"long ends", true, nil, Stopped, ""},
		{"long stream ends", true, io.EOF, Stopped, ""},
		{"long cancelled", true, context.Canceled, Stopped, ""},
		{"long breaks", true, errors.New("connection reset"), Failed, "connection reset"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {

			r, c := newTestRecorder(10)
			end := r.Begin("kubectl get pods", tc.long)

			e := only(t, r)
			if e.Status != Running || e.Long != tc.long || e.Count != 1 || e.Command != "kubectl get pods" {
				t.Fatalf("while running got %+v", e)
			}

			c.advance(1500 * time.Millisecond)
			end(tc.err)
			end(errors.New("ignored: a call ends once"))

			e = only(t, r)
			if e.Status != tc.want || e.Err != tc.wantErr || e.Took != 1500*time.Millisecond {
				t.Errorf("got status %v err %q took %v, want %v %q 1.5s", e.Status, e.Err, e.Took, tc.want, tc.wantErr)
			}
		})
	}
}

func TestRepeatedCommandsCollapse(t *testing.T) {

	r, c := newTestRecorder(100)

	r.Begin("kubectl version", false)(errors.New("unreachable"))
	r.Begin("kubectl get nodes", false)(nil)
	c.advance(time.Second)

	// Run again: counted on the earlier line, which moves to the end and loses its old error.
	end := r.Begin("kubectl version", false)
	es := r.Entries()
	if len(es) != 2 || es[1].Command != "kubectl version" || es[1].Count != 2 || es[1].Status != Running || es[1].Err != "" || !es[1].Start.Equal(c.now()) {
		t.Fatalf("a repeat should move the line to the end, running, counted twice; got %+v", es)
	}
	end(nil)
	if e := r.Entries()[1]; e.Status != Done {
		t.Fatalf("got %+v, want done", e)
	}

	// A running command isn't collapsed into: two concurrent runs are two lines.
	r.Begin("kubectl get pods -n a", false)
	r.Begin("kubectl get pods -n a", false)
	if n := len(r.Entries()); n != 4 {
		t.Fatalf("got %d entries, want 4 (concurrent runs apart)", n)
	}

	// Long commands are never collapsed: each watch is its own line.
	r.Begin("kubectl get pods --watch", true)(nil)
	r.Begin("kubectl get pods --watch", true)
	if n := len(r.Entries()); n != 6 {
		t.Fatalf("got %d entries, want 6 (each long command apart)", n)
	}
}

func TestRepeatOutsideWindowIsANewLine(t *testing.T) {

	r, _ := newTestRecorder(100)

	r.Begin("kubectl version", false)(nil)
	for i := 0; i < collapseWindow; i++ {
		r.Begin(fmt.Sprintf("kubectl get pod p%d", i), false)(nil)
	}
	r.Begin("kubectl version", false)(nil)

	es := r.Entries()
	if len(es) != collapseWindow+2 || es[0].Count != 1 || es[len(es)-1].Count != 1 {
		t.Fatalf("a repeat beyond the window should be a new line; got %+v", es)
	}
}

func TestNotesAndHistoryLimit(t *testing.T) {

	r, _ := newTestRecorder(3)

	r.Note("context dev")
	r.Begin("kubectl version", false)(nil)
	r.Begin("kubectl get nodes", false)(nil)
	end := r.Begin("kubectl get namespaces", false)

	es := r.Entries()
	if len(es) != 3 || es[0].Command != "kubectl version" || es[2].Command != "kubectl get namespaces" {
		t.Fatalf("want the 3 newest entries; got %+v", es)
	}

	// An entry that fell out of the history can still end without trouble.
	end(nil)

	// A note is never counted as a repeat of a command.
	r.Note("kubectl get nodes")
	r.Begin("kubectl get nodes", false)(nil)
	es = r.Entries()
	if es[1].Status != Note || es[2].Count != 2 {
		t.Fatalf("got %+v", es)
	}
}

func TestSubscribe(t *testing.T) {

	r, _ := newTestRecorder(10)

	calls := 0
	unsubscribe := r.Subscribe(func() { calls++ })

	end := r.Begin("kubectl version", false)
	end(nil)
	r.Note("context dev")
	if calls != 3 {
		t.Fatalf("got %d change calls, want 3 (begin, end, note)", calls)
	}

	unsubscribe()
	r.Note("context prod")
	if calls != 3 {
		t.Fatalf("an unsubscribed func was called")
	}
}

// source is a service that records into rec.
type source struct{ rec *Recorder }

func (s source) CommandRecorder() *Recorder { return s.rec }

func TestGroup(t *testing.T) {

	r, _ := newTestRecorder(10)
	ctx := context.Background()

	gctx, end := Group(ctx, source{r}, "kubectl drain node-1", false)
	if !Grouped(gctx) || Grouped(ctx) {
		t.Fatal("only the returned context should be grouped")
	}

	// Inside a group, another group is a no-op: the outer command covers it.
	inner, innerEnd := Group(gctx, source{r}, "kubectl cordon node-1", false)
	innerEnd(nil)
	if inner != gctx {
		t.Error("a nested group should return the context unchanged")
	}

	end(errors.New("refused"))
	if e := only(t, r); e.Command != "kubectl drain node-1" || e.Status != Failed {
		t.Fatalf("got %+v", e)
	}

	// Services that don't record make it a no-op.
	for _, svc := range []any{nil, struct{}{}, source{nil}} {
		got, end := Group(ctx, svc, "kubectl get pods", false)
		end(nil)
		if got != ctx {
			t.Errorf("Group with %#v should return ctx unchanged", svc)
		}
	}
	if n := len(r.Entries()); n != 1 {
		t.Fatalf("got %d entries, want 1", n)
	}
}
