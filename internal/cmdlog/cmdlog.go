// Package cmdlog records the kubectl commands equivalent to what k8ui asks the cluster, for the commands panel.
package cmdlog

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

// Status is where a recorded command is.
type Status int

// A command runs, then finishes, fails or is stopped (cancelled, or a stream or session ended).
const (
	Running Status = iota
	Done
	Failed
	Stopped
	Note // not a command: a marker such as the context in use
)

// Entry is one recorded command, as the panel shows it.
type Entry struct {
	Command string
	Status  Status
	Start   time.Time
	Took    time.Duration // how long it ran, once it isn't Running
	Err     string        // why it failed
	Count   int           // runs collapsed into this entry (identical one-shot commands close together)
	Long    bool          // runs until stopped, like --watch, logs -f, port-forward or exec
}

// collapseWindow is how many recent entries a repeated one-shot command is looked for in, to count it rather than add a line.
const collapseWindow = 8

// Recorder keeps the latest commands; safe for concurrent use.
type Recorder struct {
	mu      sync.Mutex
	max     int
	entries []*Entry
	subs    map[int]func()
	nextSub int
	now     func() time.Time
}

// New returns a recorder keeping the last max entries.
func New(max int) *Recorder {
	return &Recorder{max: max, subs: map[int]func(){}, now: time.Now}
}

// Begin records cmd as running and returns the function that ends it with the call's error; long marks a command that runs until stopped.
func (r *Recorder) Begin(cmd string, long bool) func(error) {

	r.mu.Lock()
	e := r.repeat(cmd, long)
	if e == nil {
		e = &Entry{Command: cmd, Long: long}
	}
	e.Count++
	e.Status, e.Start, e.Took, e.Err = Running, r.now(), 0, ""
	r.push(e)
	r.mu.Unlock()
	r.changed()

	var once sync.Once
	return func(err error) {
		once.Do(func() { r.end(e, err) })
	}
}

// Note adds a marker line, e.g. the context the commands that follow run against.
func (r *Recorder) Note(text string) {
	r.mu.Lock()
	r.push(&Entry{Command: text, Status: Note, Start: r.now()})
	r.mu.Unlock()
	r.changed()
}

// repeat takes out a recent finished entry for the same one-shot cmd, so it's counted again at the end; r.mu must be held.
func (r *Recorder) repeat(cmd string, long bool) *Entry {

	if long {
		return nil
	}

	for i := len(r.entries) - 1; i >= 0 && i >= len(r.entries)-collapseWindow; i-- {
		e := r.entries[i]
		if e.Command == cmd && !e.Long && e.Status != Running && e.Status != Note {
			r.entries = append(r.entries[:i], r.entries[i+1:]...)
			return e
		}
	}

	return nil
}

// push appends e, dropping the oldest entries beyond max; r.mu must be held.
func (r *Recorder) push(e *Entry) {
	r.entries = append(r.entries, e)
	if over := len(r.entries) - r.max; over > 0 {
		r.entries = append(r.entries[:0:0], r.entries[over:]...)
	}
}

// end settles e by err: cancelled calls and ended streams count as stopped.
func (r *Recorder) end(e *Entry, err error) {

	r.mu.Lock()
	e.Took = r.now().Sub(e.Start)
	switch {
	case errors.Is(err, context.Canceled):
		e.Status = Stopped
	case err != nil && (!e.Long || !errors.Is(err, io.EOF)):
		e.Status, e.Err = Failed, err.Error()
	case e.Long:
		e.Status = Stopped
	default:
		e.Status = Done
	}
	r.mu.Unlock()
	r.changed()
}

// Entries returns a copy of the recorded entries, oldest first.
func (r *Recorder) Entries() []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Entry, len(r.entries))
	for i, e := range r.entries {
		out[i] = *e
	}
	return out
}

// Subscribe calls f after every change, on the goroutine making it (which may be the UI's), so f must not block; it returns the unsubscribe func.
func (r *Recorder) Subscribe(f func()) func() {
	r.mu.Lock()
	r.nextSub++
	id := r.nextSub
	r.subs[id] = f
	r.mu.Unlock()

	return func() {
		r.mu.Lock()
		delete(r.subs, id)
		r.mu.Unlock()
	}
}

// changed tells subscribers, outside the lock.
func (r *Recorder) changed() {
	r.mu.Lock()
	subs := make([]func(), 0, len(r.subs))
	for _, f := range r.subs {
		subs = append(subs, f)
	}
	r.mu.Unlock()

	for _, f := range subs {
		f()
	}
}

// Source is a service that records its calls; Group finds the recorder through it.
type Source interface {
	CommandRecorder() *Recorder
}

// groupKey marks a context whose calls are already covered by one recorded command.
type groupKey struct{}

// Group records cmd for a step made of several calls (e.g. a drain), hiding the calls made with the returned context; a no-op if svc doesn't record or ctx is already grouped.
func Group(ctx context.Context, svc any, cmd string, long bool) (context.Context, func(error)) {

	src, ok := svc.(Source)
	if !ok || src.CommandRecorder() == nil || Grouped(ctx) {
		return ctx, func(error) {}
	}

	return context.WithValue(ctx, groupKey{}, true), src.CommandRecorder().Begin(cmd, long)
}

// Grouped reports whether ctx's calls are covered by a command recorded with Group.
func Grouped(ctx context.Context) bool {
	v, _ := ctx.Value(groupKey{}).(bool)
	return v
}
