package tui

import (
	"context"
	"strings"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// watchResync is how often watched lists are listed again anyway, to freshen text like RESTARTS "5m ago" that a watch only updates when the object changes.
const watchResync = time.Minute

// ageTick is how often a visible screen's AGE cells are worked out again from creation times.
var ageTick = time.Second

// liveScreen keeps a screen's lists up to date with watches while the screen is visible: they start with
// the screen, stop when another screen covers it, and start again (listing afresh) when it's shown. Its
// combined state is shown in the title: live, reconnecting, or polling. UI goroutine only.
type liveScreen struct {
	n        *nav.Navigator
	ctx      context.Context // the screen's: it ends when the screen closes or the app stops
	poll     time.Duration   // how often to list when the cluster won't allow watching
	screen   *nav.Screen     // set by attach
	watchers []*watcher
	visible  bool
	aged     []*ResourceTable   // tables whose AGE cells tick while the screen is visible
	stopTick context.CancelFunc // ends the AGE ticker; nil while it isn't running
}

// watcher is one watched list.
type watcher struct {
	uc     domain.ResourceUsecase
	kind   domain.Kind
	query  domain.Query
	apply  func(domain.ListUpdate) // what to do with each update
	cancel context.CancelFunc
	gen    int               // bumped per start, so updates from a stopped watch are dropped
	state  domain.WatchState // 0 until the first update
	track  func(error)       // a manual refresh waiting for the first update
}

// newLiveScreen starts a screen's live lists; ctx should end when the screen closes.
func newLiveScreen(n *nav.Navigator, ctx context.Context, d Deps) *liveScreen {
	return &liveScreen{n: n, ctx: ctx, poll: d.Poll, visible: true}
}

// watch keeps a list up to date, calling apply with each update on the UI goroutine. It starts at once
// if the screen is visible.
func (l *liveScreen) watch(uc domain.ResourceUsecase, kind domain.Kind, query domain.Query, apply func(domain.ListUpdate)) *watcher {

	w := &watcher{uc: uc, kind: kind, query: query, apply: apply}
	l.watchers = append(l.watchers, w)

	if l.visible {
		l.start(w, nil)
	}
	return w
}

// retarget makes w watch query instead, listing afresh.
func (l *liveScreen) retarget(w *watcher, query domain.Query) {
	l.stop(w)
	w.query, w.state = query, 0
	if l.visible {
		l.start(w, nil)
	}
}

// attach hooks the watches to the screen's visibility and shows their state in its title; it returns s.
func (l *liveScreen) attach(s *nav.Screen) *nav.Screen {

	l.screen = s

	s.OnHide = func() {
		l.visible = false
		for _, w := range l.watchers {
			l.stop(w)
		}
		l.tick(false)
	}

	s.OnShow = func() {
		l.visible = true
		for _, w := range l.watchers {
			l.start(w, nil)
		}
		l.tick(true)
	}

	l.status()
	return s
}

// ages keeps tables' AGE cells current while the screen is visible, as a watch only updates a row when its object changes.
func (l *liveScreen) ages(tables ...*ResourceTable) {
	l.aged = append(l.aged, tables...)
	l.tick(l.visible)
}

// tick starts or stops the AGE ticker.
func (l *liveScreen) tick(on bool) {

	if !on || len(l.aged) == 0 {
		if l.stopTick != nil {
			l.stopTick()
			l.stopTick = nil
		}
		return
	}
	if l.stopTick != nil {
		return
	}

	ctx, cancel := context.WithCancel(l.ctx)
	l.stopTick = cancel
	go func() {
		ticker := time.NewTicker(ageTick)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				l.n.Queue(func() {
					if ctx.Err() != nil {
						return
					}
					now := time.Now()
					for _, t := range l.aged {
						t.refreshAges(now)
					}
				})
			}
		}
	}()
}

// refresh lists everything again (the r key), tracking it in the title's refresh status.
func (l *liveScreen) refresh() {
	for _, w := range l.watchers {
		l.stop(w)
		l.start(w, l.n.Track())
	}
}

// start runs w's watch in the background; track, if set, gets the result of its first list.
func (l *liveScreen) start(w *watcher, track func(error)) {

	ctx, cancel := context.WithCancel(l.ctx)
	w.cancel, w.track = cancel, track
	w.gen++
	gen := w.gen

	opts := domain.WatchOptions{Resync: watchResync, Poll: l.poll}

	go w.uc.Watch(ctx, w.kind, w.query, opts, func(u domain.ListUpdate) {
		l.n.Queue(func() {
			if ctx.Err() != nil || gen != w.gen {
				return // stopped meanwhile
			}
			w.state = u.State
			if w.track != nil {
				w.track(u.Err)
				w.track = nil
			}
			w.apply(u)
			l.status()
		})
	})
}

// stop ends w's watch; a manual refresh waiting on it is settled.
func (l *liveScreen) stop(w *watcher) {

	if w.cancel != nil {
		w.cancel()
		w.cancel = nil
	}
	w.gen++
	if w.track != nil {
		w.track(nil)
		w.track = nil
	}
}

// status shows the watches' combined state in the title: no access if none may be listed, else type gone or reconnecting if any is, else polling if any
// is, else live once all have loaded (lists without access say so themselves).
func (l *liveScreen) status() {

	if l.screen == nil {
		return
	}

	reconnecting, polling, loaded, denied, gone := false, false, len(l.watchers) > 0, 0, false
	for _, w := range l.watchers {
		switch w.state {
		case domain.WatchReconnecting:
			reconnecting = true
		case domain.WatchTypeGone:
			gone = true
		case domain.WatchPolling:
			polling = true
		case domain.WatchNoAccess:
			denied++
		case 0:
			loaded = false
		}
	}

	text := ""
	switch {
	case loaded && denied == len(l.watchers):
		text = "[bad]no access[-]"
	case gone:
		text = "[bad]type gone[-]"
	case reconnecting:
		text = "[warn]⟳ reconnecting…[-]"
	case polling && l.poll > 0:
		text = "[muted]polling every " + l.poll.String() + "[-]"
	case polling:
		text = "[muted]not live: refresh with r[-]"
	case loaded:
		text = "[good]●[-]"
	}

	l.n.SetLive(l.screen, text)
}

// showIn returns an apply func that shows updates in t: the rows, or why they couldn't be loaded (rows
// already shown stay, marked stale). onLoaded, if set, gets each new listing.
func showIn(t *ResourceTable, kind domain.Kind, onLoaded func(*domain.Table)) func(domain.ListUpdate) {
	return func(u domain.ListUpdate) {
		if u.Table != nil {
			t.SetData(u.Table)
			if onLoaded != nil {
				onLoaded(u.Table)
			}
		}
		switch {
		case u.State == domain.WatchTypeGone:
			t.SetMessage("[bad]" + tview.Escape("The cluster no longer has "+kind.Title+": the type, or the CRD that defined it, was removed.") + "[-]")
		case u.Err != nil:
			t.SetError("failed to load "+strings.ToLower(kind.Title), u.Err)
		}
	}
}
