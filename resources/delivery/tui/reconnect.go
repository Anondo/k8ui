package tui

import (
	"context"
	"time"

	"github.com/Anondo/k8ui/internal/ui/nav"
)

// reloadBackoff and reloadBackoffMax pace the retries after a failed reload (vars so tests can shorten them).
var (
	reloadBackoff    = time.Second
	reloadBackoffMax = 30 * time.Second
)

// reconnector retries a screen's failed reload in the background, showing reconnecting in the title, until a reload works, the object is gone, or the screen closes (UI goroutine only).
type reconnector struct {
	n       *nav.Navigator
	ctx     context.Context // the screen's: retries end with it
	screen  *nav.Screen     // set once the screen is built
	retry   func()          // reloads without tracking, keeping the reading position
	backoff time.Duration
	pending bool
}

// newReconnector returns a reconnector that calls retry after failures; set its screen before the first failure can be reported.
func newReconnector(n *nav.Navigator, ctx context.Context, retry func()) *reconnector {
	return &reconnector{n: n, ctx: ctx, retry: retry, backoff: reloadBackoff}
}

// failed shows reconnecting and schedules a retry, backing off each time; one retry is pending at most.
func (r *reconnector) failed() {

	r.n.SetLive(r.screen, "[yellow]⟳ reconnecting…[-]")
	if r.pending {
		return
	}
	r.pending = true

	wait := r.backoff
	r.backoff = min(r.backoff*2, reloadBackoffMax)
	time.AfterFunc(wait, func() {
		r.n.Queue(func() {
			r.pending = false
			if r.ctx.Err() == nil {
				r.retry()
			}
		})
	})
}

// done ends reconnecting: the reload worked, or retrying is pointless (the object was deleted).
func (r *reconnector) done() {
	r.backoff = reloadBackoff
	r.n.SetLive(r.screen, "")
}
