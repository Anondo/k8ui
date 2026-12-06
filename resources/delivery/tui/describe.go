package tui

import (
	"context"
	"sync"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// describeDebounce is how long the selection must rest before a describe request is sent.
const describeDebounce = 200 * time.Millisecond

// DescribePane shows `kubectl describe` output, debouncing requests and dropping stale results.
type DescribePane struct {
	view    *tview.TextView
	usecase domain.ResourceUsecase
	nav     *nav.Navigator

	last     *describeTarget // object currently shown, for Refresh (UI goroutine only)
	failed   bool            // the shown text is a failed fetch's error (UI goroutine only)
	retrying bool            // a RetryFailed fetch is in flight (UI goroutine only)

	mu     sync.Mutex
	seq    uint64             // bumped per request; results for older seqs are dropped
	timer  *time.Timer        // pending debounced request
	cancel context.CancelFunc // in-flight request
}

// describeTarget identifies the object a description is for.
type describeTarget struct {
	kind      domain.Kind
	namespace string
	name      string
}

// NewDescribePane returns an empty description pane.
func NewDescribePane(uc domain.ResourceUsecase, n *nav.Navigator) *DescribePane {

	d := &DescribePane{
		view: tview.NewTextView().
			SetDynamicColors(true).
			SetWrap(true).
			SetScrollable(true),
		usecase: uc,
		nav:     n,
	}

	d.view.SetBorder(true)
	d.SetMessage("No Resource Selected")

	return d
}

// View returns the underlying text view.
func (d *DescribePane) View() *tview.TextView {
	return d.view
}

// Show describes an object after the debounce, superseding any earlier request (UI goroutine only).
func (d *DescribePane) Show(kind domain.Kind, namespace, name string) {

	seq := d.supersede()
	target := describeTarget{kind: kind, namespace: namespace, name: name}
	d.last = &target

	d.view.SetTitle(" Description: " + tview.Escape(name) + " ")
	d.view.SetText("[yellow]fetching description...[-]")
	d.view.ScrollToBeginning()

	d.mu.Lock()
	d.timer = time.AfterFunc(describeDebounce, func() { d.fetch(seq, target, false, nil) })
	d.mu.Unlock()
}

// Refresh refetches the shown object immediately, keeping the scroll position; it counts toward the manual refresh status (UI goroutine only).
func (d *DescribePane) Refresh() {

	if d.last == nil {
		return
	}

	seq := d.supersede()
	go d.fetch(seq, *d.last, true, d.nav.Track())
}

// RetryFailed refetches the shown object, keeping the scroll position, only when its last fetch failed; for automatic refreshes (UI goroutine only).
func (d *DescribePane) RetryFailed() {

	if d.last == nil || !d.failed || d.retrying {
		return
	}

	d.retrying = true
	seq := d.supersede()
	go d.fetch(seq, *d.last, true, func(error) { d.retrying = false })
}

// SetMessage cancels any pending request and shows msg (UI goroutine only).
func (d *DescribePane) SetMessage(msg string) {

	d.supersede()
	d.last = nil

	d.view.SetTitle(" Description ")
	d.view.SetText(msg)
	d.view.ScrollToBeginning()
}

// Stop cancels any pending or in-flight request.
func (d *DescribePane) Stop() {
	d.supersede()
}

// supersede invalidates earlier requests, stopping their timer and context, and returns the new seq.
func (d *DescribePane) supersede() uint64 {

	d.mu.Lock()
	defer d.mu.Unlock()

	d.seq++
	if d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}

	return d.seq
}

// current reports whether seq is still the latest request.
func (d *DescribePane) current(seq uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return seq == d.seq
}

// fetch runs one describe request and renders it if still current; keepScroll preserves the reading position,
// and done (optional) gets the result on the UI goroutine, nil if superseded.
func (d *DescribePane) fetch(seq uint64, target describeTarget, keepScroll bool, done func(error)) {

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	d.mu.Lock()
	if seq != d.seq {
		d.mu.Unlock()
		if done != nil {
			d.nav.Queue(func() { done(nil) })
		}
		return
	}
	d.cancel = cancel
	d.mu.Unlock()

	text, err := d.usecase.Describe(ctx, target.kind, target.namespace, target.name)
	if err != nil {
		text = errorText("failed to describe "+target.name, err)
	} else {
		text = tview.Escape(text)
	}

	d.nav.Queue(func() {
		if !d.current(seq) {
			if done != nil {
				done(nil)
			}
			return
		}

		if done != nil {
			done(err)
		}
		d.failed = err != nil

		// Read the offset now, not at request time, so scrolling during the fetch is kept.
		row, col := d.view.GetScrollOffset()
		d.view.SetText(text)
		if keepScroll {
			d.view.ScrollTo(row, col)
		} else {
			d.view.ScrollToBeginning()
		}
	})
}
