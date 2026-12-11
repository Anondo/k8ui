package usecase

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/cmdlog"
	"github.com/Anondo/k8ui/internal/service"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

// Timings of watches (vars so tests can shorten them).
var (
	watchBackoff    = time.Second      // the first wait after a failure; it doubles each time...
	watchBackoffMax = 30 * time.Second // ...up to this
	watchBatch      = 250 * time.Millisecond
)

// Watch lists, then watches from the list's version, keeping the rows in memory and handing out the whole
// listing (batched, at most every watchBatch). How it recovers:
//   - the server closes the watch (it does every half hour or so): watch again from the last version;
//   - the version is too old to watch from (410 Gone): list again;
//   - the cluster doesn't allow watching (403, 405): list every opts.Poll instead, reporting a failed poll like a failed list;
//   - the user may not list it (403): report no access and try again, backing off;
//   - the type is gone (404, e.g. its CRD was deleted): report it and try again, backing off;
//   - anything else (e.g. the network): report it, wait (backing off), and list again.
//
// Every opts.Resync it lists again anyway, so time-based columns (AGE, "5m ago") don't go stale.
func (r *Resources) Watch(ctx context.Context, kind domain.Kind, query domain.Query, opts domain.WatchOptions, update func(domain.ListUpdate)) {

	ctx, end := cmdlog.Group(ctx, r.k8sSvc, cmdlog.Kubectl("get", cmdlog.Resource(kind.Group, kind.Resource),
		cmdlog.Scope(kind.Resource, query.Namespace), cmdlog.Selectors(query.LabelSelector, query.FieldSelector), "--watch"), true)
	defer func() { end(ctx.Err()) }()

	w := &listWatch{svc: r.k8sSvc, kind: kind, query: query, opts: opts, update: update}
	defer w.stop()

	backoff := watchBackoff
	for ctx.Err() == nil {

		td, err := w.svc.Table(ctx, kind.Group, kind.Version, kind.Resource, query.Namespace, query.FieldSelector, query.LabelSelector)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			w.send(failedState(err), err)
			sleep(ctx, &backoff)
			continue
		}

		backoff = watchBackoff
		w.replace(td)
		w.send(domain.WatchLive, nil)

		err = w.follow(ctx, td)
		switch {
		case ctx.Err() != nil:
			return
		case err == nil, apierrors.IsResourceExpired(err), apierrors.IsGone(err):
			// Time to resync, or the version is too old to watch from: list again now.
		case apierrors.IsForbidden(err), apierrors.IsMethodNotSupported(err):
			w.poll(ctx)
			return
		default:
			w.send(domain.WatchReconnecting, err)
			sleep(ctx, &backoff)
		}
	}
}

// failedState is how a failed list is reported: no access when the server refuses (403), the type gone when it isn't served (404), else reconnecting (e.g. network, expired credentials).
func failedState(err error) domain.WatchState {
	switch {
	case apierrors.IsForbidden(err):
		return domain.WatchNoAccess
	case apierrors.IsNotFound(err):
		return domain.WatchTypeGone
	}
	return domain.WatchReconnecting
}

// listWatch is one watched listing.
type listWatch struct {
	svc    service.K8sService
	kind   domain.Kind
	query  domain.Query
	opts   domain.WatchOptions
	update func(domain.ListUpdate)

	mu      sync.Mutex
	headers []string
	rows    map[string]service.TableRowData // by namespace/name
	listed  bool
	pending *time.Timer // a batched update waiting to go out
	stopped bool
}

// follow applies changes from td's version until the resync time, watching again from the last version
// whenever the server closes the watch. It returns nil at the resync time (or when ctx ends), else the
// error that ended the watch.
func (w *listWatch) follow(ctx context.Context, td *service.TableData) error {

	wctx, cancel := context.WithCancel(ctx)
	if w.opts.Resync > 0 {
		wctx, cancel = context.WithTimeout(ctx, w.opts.Resync)
	}
	defer cancel()

	k, q := w.kind, w.query
	backoff := watchBackoff
	for {
		started := time.Now()
		err := w.svc.WatchTable(wctx, k.Group, k.Version, k.Resource, q.Namespace, q.FieldSelector, q.LabelSelector, td, func(ev service.TableEvent) {
			w.apply(ev)
			if ev.ResourceVersion != "" {
				td.ResourceVersion = ev.ResourceVersion
			}
		})

		switch {
		case wctx.Err() != nil:
			w.flush()
			return nil
		case err != nil:
			w.flush()
			return err
		case time.Since(started) < watchBackoff:
			// Closed straight away: don't hammer a server that keeps doing that.
			sleep(wctx, &backoff)
		}
	}
}

// poll lists every opts.Poll, for clusters that allow listing but not watching.
func (w *listWatch) poll(ctx context.Context) {

	w.send(domain.WatchPolling, nil)

	for w.opts.Poll > 0 {
		interval := w.opts.Poll
		if !sleep(ctx, &interval) {
			return
		}

		td, err := w.svc.Table(ctx, w.kind.Group, w.kind.Version, w.kind.Resource, w.query.Namespace, w.query.FieldSelector, w.query.LabelSelector)
		switch {
		case err == nil:
			w.replace(td)
			w.send(domain.WatchPolling, nil)
		case ctx.Err() != nil:
			return
		default:
			w.send(failedState(err), err)
		}
	}
}

// replace takes a fresh list as the rows.
func (w *listWatch) replace(td *service.TableData) {

	w.mu.Lock()
	defer w.mu.Unlock()

	w.headers, w.listed = td.Headers, true
	w.rows = make(map[string]service.TableRowData, len(td.Rows))
	for _, row := range td.Rows {
		w.rows[row.Namespace+"/"+row.Name] = row
	}
}

// apply applies one change and schedules an update, batching changes that come close together.
func (w *listWatch) apply(ev service.TableEvent) {

	w.mu.Lock()
	defer w.mu.Unlock()

	key := ev.Row.Namespace + "/" + ev.Row.Name
	if ev.Type == "DELETED" {
		delete(w.rows, key)
	} else {
		w.rows[key] = ev.Row
	}

	if w.pending == nil && !w.stopped {
		w.pending = time.AfterFunc(watchBatch, func() { w.send(domain.WatchLive, nil) })
	}
}

// flush sends a batched update now, if one is waiting.
func (w *listWatch) flush() {

	w.mu.Lock()
	waiting := w.pending != nil && w.pending.Stop()
	w.mu.Unlock()

	if waiting {
		w.send(domain.WatchLive, nil)
	}
}

// send hands out the listing as it now is, with the state and error.
func (w *listWatch) send(state domain.WatchState, err error) {

	w.mu.Lock()
	w.pending = nil
	if w.stopped {
		w.mu.Unlock()
		return
	}
	u := domain.ListUpdate{State: state, Err: err}
	if w.listed {
		u.Table = w.snapshot()
	}
	w.mu.Unlock()

	w.update(u)
}

// snapshot builds the listing in the server's own order (by namespace, then name). Callers hold mu.
func (w *listWatch) snapshot() *domain.Table {

	rows := make([]service.TableRowData, 0, len(w.rows))
	for _, row := range w.rows {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Namespace != rows[j].Namespace {
			return rows[i].Namespace < rows[j].Namespace
		}
		return rows[i].Name < rows[j].Name
	})

	return toTable(w.headers, rows, w.query)
}

// stop ends the watch's updates: nothing is sent after Watch returns.
func (w *listWatch) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopped = true
	if w.pending != nil {
		w.pending.Stop()
	}
}

// sleep waits *d (then doubles it, up to watchBackoffMax), reporting false if ctx ended first.
func sleep(ctx context.Context, d *time.Duration) bool {

	t := time.NewTimer(*d)
	defer t.Stop()

	*d = min(*d*2, watchBackoffMax)

	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
