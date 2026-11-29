package tui

import (
	"context"
	"sync"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/rivo/tview"
)

// describeDebounce is how long the selection must rest before a describe request is sent.
const describeDebounce = 200 * time.Millisecond

// DescribePane shows `kubectl describe` output, debouncing requests and dropping stale results.
type DescribePane struct {
	view    *tview.TextView
	usecase domain.ResourceUsecase
	queue   func(func())

	mu     sync.Mutex
	seq    uint64             // bumped per request; results for older seqs are dropped
	timer  *time.Timer        // pending debounced request
	cancel context.CancelFunc // in-flight request
}

// NewDescribePane returns an empty description pane; queue must run funcs on the UI goroutine.
func NewDescribePane(uc domain.ResourceUsecase, queue func(func())) *DescribePane {

	d := &DescribePane{
		view: tview.NewTextView().
			SetDynamicColors(true).
			SetWrap(true).
			SetScrollable(true),
		usecase: uc,
		queue:   queue,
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

	d.view.SetTitle(" Description: " + tview.Escape(name) + " ")
	d.view.SetText("[yellow]fetching description...[-]")
	d.view.ScrollToBeginning()

	d.mu.Lock()
	d.timer = time.AfterFunc(describeDebounce, func() { d.fetch(seq, kind, namespace, name) })
	d.mu.Unlock()
}

// SetMessage cancels any pending request and shows msg (UI goroutine only).
func (d *DescribePane) SetMessage(msg string) {

	d.supersede()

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

// fetch runs one describe request and renders it if it is still current.
func (d *DescribePane) fetch(seq uint64, kind domain.Kind, namespace, name string) {

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	d.mu.Lock()
	if seq != d.seq {
		d.mu.Unlock()
		return
	}
	d.cancel = cancel
	d.mu.Unlock()

	text, err := d.usecase.Describe(ctx, kind, namespace, name)
	if err != nil {
		text = errorText("failed to describe "+name, err)
	} else {
		text = tview.Escape(text)
	}

	d.queue(func() {
		if !d.current(seq) {
			return
		}
		d.view.SetText(text)
		d.view.ScrollToBeginning()
	})
}
