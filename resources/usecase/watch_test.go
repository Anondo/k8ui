package usecase

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// fastWatches shortens the watch timings for a test.
func fastWatches(t *testing.T) {
	t.Helper()
	b, m, batch := watchBackoff, watchBackoffMax, watchBatch
	watchBackoff, watchBackoffMax, watchBatch = 5*time.Millisecond, 20*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { watchBackoff, watchBackoffMax, watchBatch = b, m, batch })
}

// watchCluster is a fake cluster for Watch: lists answer with the current rows, and each watch call runs
// the next scripted watch (the last one repeats).
type watchCluster struct {
	mu       sync.Mutex
	rows     []service.TableRowData
	rv       string
	listErr  error
	lists    int
	watches  []func(ctx context.Context, from *service.TableData, send func(service.TableEvent)) error
	watched  int
	watchRVs []string // the version each watch started from
}

func (c *watchCluster) svc() *fakeK8s {
	return &fakeK8s{
		table: func(context.Context, string, string, string, string, string, string) (*service.TableData, error) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.lists++
			if c.listErr != nil {
				return nil, c.listErr
			}
			return &service.TableData{Headers: []string{"NAME", "STATUS"}, Rows: append([]service.TableRowData(nil), c.rows...), ResourceVersion: c.rv}, nil
		},
		watchTable: func(ctx context.Context, _, _, _, _, _, _ string, from *service.TableData, onEvent func(service.TableEvent)) error {
			c.mu.Lock()
			c.watchRVs = append(c.watchRVs, from.ResourceVersion)
			script := c.watches[min(c.watched, len(c.watches)-1)]
			c.watched++
			c.mu.Unlock()
			return script(ctx, from, onEvent)
		},
	}
}

func (c *watchCluster) counts() (lists, watches int, rvs []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lists, c.watched, append([]string(nil), c.watchRVs...)
}

// block is a watch that waits for its context, sending nothing.
func block(ctx context.Context, _ *service.TableData, _ func(service.TableEvent)) error {
	<-ctx.Done()
	return nil
}

// fail is a watch that fails at once with err.
func fail(err error) func(context.Context, *service.TableData, func(service.TableEvent)) error {
	return func(context.Context, *service.TableData, func(service.TableEvent)) error { return err }
}

func row(ns, name, status string) service.TableRowData {
	return service.TableRowData{Namespace: ns, Name: name, Cells: []string{name, status}}
}

// updates runs Watch in the background and collects what it sends.
type updates struct {
	mu   sync.Mutex
	got  []domain.ListUpdate
	stop context.CancelFunc
	done chan struct{}
}

func startWatch(t *testing.T, c *watchCluster, query domain.Query, opts domain.WatchOptions) *updates {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	u := &updates{stop: cancel, done: make(chan struct{})}
	go func() {
		defer close(u.done)
		NewResources(c.svc()).Watch(ctx, domain.KindPod, query, opts, func(up domain.ListUpdate) {
			u.mu.Lock()
			defer u.mu.Unlock()
			u.got = append(u.got, up)
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-u.done:
		case <-time.After(5 * time.Second):
			t.Error("Watch didn't return after its context was cancelled")
		}
	})
	return u
}

// waitFor waits until an update satisfies cond, returning it.
func (u *updates) waitFor(t *testing.T, desc string, cond func(domain.ListUpdate) bool) domain.ListUpdate {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, up := range u.all() { // a copy: cond may look at the updates too
			if cond(up) {
				return up
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no update with %s; got %+v", desc, u.all())
	return domain.ListUpdate{}
}

func (u *updates) all() []domain.ListUpdate {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]domain.ListUpdate(nil), u.got...)
}

// names lists a table's rows as "name status".
func names(tbl *domain.Table) string {
	if tbl == nil {
		return "<none>"
	}
	var out []string
	for _, r := range tbl.Rows {
		out = append(out, strings.Join(r.Cells, " "))
	}
	return strings.Join(out, ", ")
}

func TestWatchListsThenFollowsChanges(t *testing.T) {

	fastWatches(t)

	c := &watchCluster{rows: []service.TableRowData{row("web", "a", "Running"), row("web", "b", "Running")}, rv: "10"}
	c.watches = append(c.watches, func(ctx context.Context, _ *service.TableData, send func(service.TableEvent)) error {
		send(service.TableEvent{Type: "ADDED", Row: row("web", "c", "Pending"), ResourceVersion: "11"})
		send(service.TableEvent{Type: "MODIFIED", Row: row("web", "a", "CrashLoopBackOff"), ResourceVersion: "12"})
		send(service.TableEvent{Type: "DELETED", Row: row("web", "b", "Running"), ResourceVersion: "13"})
		<-ctx.Done()
		return nil
	})

	u := startWatch(t, c, domain.Query{Namespace: "web"}, domain.WatchOptions{})

	// First the list, live; then the changes, batched into one update, in the server's order.
	first := u.waitFor(t, "the list", func(up domain.ListUpdate) bool { return up.Table != nil })
	if first.State != domain.WatchLive || first.Err != nil || names(first.Table) != "a Running, b Running" {
		t.Errorf("first update = %v %v %q, want the list, live", first.State, first.Err, names(first.Table))
	}
	u.waitFor(t, "the changes", func(up domain.ListUpdate) bool { return names(up.Table) == "a CrashLoopBackOff, c Pending" })

	if got := len(u.all()); got != 2 {
		t.Errorf("%d updates, want 2: the list and one batch of three changes", got)
	}
	if _, _, rvs := c.counts(); len(rvs) != 1 || rvs[0] != "10" {
		t.Errorf("watched from %v, want the list's version 10", rvs)
	}
}

func TestWatchAcrossNamespacesAddsTheColumn(t *testing.T) {

	fastWatches(t)

	c := &watchCluster{rows: []service.TableRowData{row("web", "b", "Running"), row("api", "z", "Running")}, watches: []func(context.Context, *service.TableData, func(service.TableEvent)) error{block}}
	u := startWatch(t, c, domain.Query{}, domain.WatchOptions{})

	up := u.waitFor(t, "the list", func(up domain.ListUpdate) bool { return up.Table != nil })
	if h := strings.Join(up.Table.Headers, ","); h != "NAMESPACE,NAME,STATUS" {
		t.Errorf("headers = %s, want NAMESPACE first", h)
	}
	if got := names(up.Table); got != "api z Running, web b Running" {
		t.Errorf("rows = %q, want by namespace then name", got)
	}
}

func TestWatchResumesFromTheLastVersion(t *testing.T) {

	fastWatches(t)

	// The server ends the first watch (as it does every half hour), after one change.
	c := &watchCluster{rows: []service.TableRowData{row("web", "a", "Running")}, rv: "10"}
	c.watches = append(c.watches,
		func(ctx context.Context, _ *service.TableData, send func(service.TableEvent)) error {
			send(service.TableEvent{Type: "MODIFIED", Row: row("web", "a", "Error"), ResourceVersion: "15"})
			time.Sleep(10 * time.Millisecond)
			return nil
		},
		block)

	u := startWatch(t, c, domain.Query{Namespace: "web"}, domain.WatchOptions{})
	u.waitFor(t, "the change", func(up domain.ListUpdate) bool { return names(up.Table) == "a Error" })

	deadline := time.Now().Add(5 * time.Second)
	for {
		lists, watches, rvs := c.counts()
		if watches >= 2 {
			if lists != 1 || rvs[1] != "15" {
				t.Errorf("lists %d, watched from %v; want no new list and the second watch from version 15", lists, rvs)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no second watch")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestWatchListsAgainWhenTheVersionIsTooOld(t *testing.T) {

	fastWatches(t)

	c := &watchCluster{rows: []service.TableRowData{row("web", "a", "Running")}, rv: "10"}
	c.watches = append(c.watches, fail(apierrors.NewResourceExpired("too old resource version: 10 (90)")), block)

	u := startWatch(t, c, domain.Query{Namespace: "web"}, domain.WatchOptions{})

	u.waitFor(t, "a second list", func(domain.ListUpdate) bool { lists, _, _ := c.counts(); return lists >= 2 })
	for _, up := range u.all() {
		if up.State != domain.WatchLive || up.Err != nil {
			t.Errorf("update %v %v: an expired version is routine, not a failure", up.State, up.Err)
		}
	}
}

func TestWatchFallsBackToPolling(t *testing.T) {

	fastWatches(t)

	forbidden := apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "", errors.New("cannot watch"))
	c := &watchCluster{rows: []service.TableRowData{row("web", "a", "Running")}, watches: []func(context.Context, *service.TableData, func(service.TableEvent)) error{fail(forbidden)}}

	u := startWatch(t, c, domain.Query{Namespace: "web"}, domain.WatchOptions{Poll: 10 * time.Millisecond})

	// Listed every Poll instead, and reported as polling, with the new rows.
	u.waitFor(t, "polling", func(up domain.ListUpdate) bool { return up.State == domain.WatchPolling && up.Table != nil })
	c.mu.Lock()
	c.rows = append(c.rows, row("web", "b", "Running"))
	c.mu.Unlock()
	u.waitFor(t, "a polled change", func(up domain.ListUpdate) bool {
		return up.State == domain.WatchPolling && names(up.Table) == "a Running, b Running"
	})
	if _, watches, _ := c.counts(); watches != 1 {
		t.Errorf("watched %d times, want once: after a refusal it stops trying", watches)
	}

	// A failed poll (e.g. expired credentials) is reported as reconnecting, with the rows kept.
	c.mu.Lock()
	c.listErr = apierrors.NewUnauthorized("Unauthorized")
	c.mu.Unlock()
	up := u.waitFor(t, "a failed poll", func(up domain.ListUpdate) bool { return up.Err != nil })
	if up.State != domain.WatchReconnecting || names(up.Table) != "a Running, b Running" {
		t.Errorf("failed poll = %v %q, want reconnecting with the last rows", up.State, names(up.Table))
	}

	// A refused poll is no access.
	c.mu.Lock()
	c.listErr = apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "", errors.New("cannot list"))
	c.mu.Unlock()
	u.waitFor(t, "a refused poll", func(up domain.ListUpdate) bool { return up.State == domain.WatchNoAccess })

	// Once a poll works again it's polling, with no error.
	c.mu.Lock()
	c.listErr = nil
	c.mu.Unlock()
	u.waitFor(t, "polling again", func(up domain.ListUpdate) bool { return up.State == domain.WatchPolling && up.Err == nil })
}

func TestWatchWithoutPollingListsOnce(t *testing.T) {

	fastWatches(t)

	c := &watchCluster{rows: []service.TableRowData{row("web", "a", "Running")}, watches: []func(context.Context, *service.TableData, func(service.TableEvent)) error{fail(apierrors.NewMethodNotSupported(schema.GroupResource{Resource: "pods"}, "watch"))}}
	u := startWatch(t, c, domain.Query{Namespace: "web"}, domain.WatchOptions{})

	select {
	case <-u.done:
	case <-time.After(5 * time.Second):
		t.Fatal("with no polling, Watch should return once it knows it can't watch")
	}
	if got := u.all(); got[len(got)-1].State != domain.WatchPolling {
		t.Errorf("last update = %+v, want polling (manual refresh only)", got[len(got)-1])
	}
}

func TestWatchReconnects(t *testing.T) {

	fastWatches(t)

	broken := errors.New("watch of pods broke off: unexpected EOF")
	c := &watchCluster{rows: []service.TableRowData{row("web", "a", "Running")}}
	c.watches = append(c.watches, fail(broken), block)

	u := startWatch(t, c, domain.Query{Namespace: "web"}, domain.WatchOptions{})

	// The drop is reported with the rows kept, then it lists again and is live.
	up := u.waitFor(t, "the drop", func(up domain.ListUpdate) bool { return up.State == domain.WatchReconnecting })
	if !errors.Is(up.Err, broken) || names(up.Table) != "a Running" {
		t.Errorf("drop = %v %q, want the error and the rows kept", up.Err, names(up.Table))
	}
	u.waitFor(t, "live again", func(domain.ListUpdate) bool {
		got := u.all()
		return got[len(got)-1].State == domain.WatchLive && len(got) >= 3
	})
}

func TestWatchRetriesAFailedList(t *testing.T) {

	fastWatches(t)

	c := &watchCluster{listErr: errors.New("connection refused"), watches: []func(context.Context, *service.TableData, func(service.TableEvent)) error{block}}
	u := startWatch(t, c, domain.Query{Namespace: "web"}, domain.WatchOptions{})

	up := u.waitFor(t, "the failure", func(up domain.ListUpdate) bool { return up.Err != nil })
	if up.State != domain.WatchReconnecting || up.Table != nil {
		t.Errorf("failed list = %v, table %v; want reconnecting and no table yet", up.State, up.Table)
	}

	c.mu.Lock()
	c.listErr, c.rows = nil, []service.TableRowData{row("web", "a", "Running")}
	c.mu.Unlock()
	u.waitFor(t, "the list", func(up domain.ListUpdate) bool { return up.State == domain.WatchLive && names(up.Table) == "a Running" })
}

func TestWatchReportsNoAccess(t *testing.T) {

	fastWatches(t)

	forbidden := apierrors.NewForbidden(schema.GroupResource{Resource: "namespaces"}, "", errors.New("cannot list"))
	c := &watchCluster{listErr: forbidden, watches: []func(context.Context, *service.TableData, func(service.TableEvent)) error{block}}
	u := startWatch(t, c, domain.Query{}, domain.WatchOptions{})

	// A refused list is no access, not a dropped connection.
	up := u.waitFor(t, "the refusal", func(up domain.ListUpdate) bool { return up.Err != nil })
	if up.State != domain.WatchNoAccess || !apierrors.IsForbidden(up.Err) {
		t.Errorf("refused list = %v %v, want no access with the server's error", up.State, up.Err)
	}

	// It's tried again, so access granted later shows up without a restart.
	c.mu.Lock()
	c.listErr, c.rows = nil, []service.TableRowData{row("", "web", "Active")}
	c.mu.Unlock()
	u.waitFor(t, "the list", func(up domain.ListUpdate) bool {
		return up.State == domain.WatchLive && names(up.Table) == "web Active"
	})
}

func TestWatchReportsATypeGone(t *testing.T) {

	fastWatches(t)

	gone := apierrors.NewNotFound(schema.GroupResource{Group: "example.com", Resource: "gadgets"}, "")
	c := &watchCluster{listErr: gone, watches: []func(context.Context, *service.TableData, func(service.TableEvent)) error{block}}
	u := startWatch(t, c, domain.Query{}, domain.WatchOptions{})

	// A type the server doesn't serve (its CRD deleted) is gone, not a dropped connection.
	up := u.waitFor(t, "the failure", func(up domain.ListUpdate) bool { return up.Err != nil })
	if up.State != domain.WatchTypeGone {
		t.Errorf("list of a missing type = %v %v, want the type gone", up.State, up.Err)
	}

	// It's tried again, so a CRD created again shows up without a restart.
	c.mu.Lock()
	c.listErr, c.rows = nil, []service.TableRowData{row("", "gizmo", "1m")}
	c.mu.Unlock()
	u.waitFor(t, "the list", func(up domain.ListUpdate) bool { return up.State == domain.WatchLive && names(up.Table) == "gizmo 1m" })
}

func TestWatchResyncs(t *testing.T) {

	fastWatches(t)

	c := &watchCluster{rows: []service.TableRowData{row("web", "a", "1m")}, watches: []func(context.Context, *service.TableData, func(service.TableEvent)) error{block}}
	u := startWatch(t, c, domain.Query{Namespace: "web"}, domain.WatchOptions{Resync: 30 * time.Millisecond})
	u.waitFor(t, "the list", func(up domain.ListUpdate) bool { return up.Table != nil })

	// Time-based columns move on although nothing changed: a periodic list picks that up.
	c.mu.Lock()
	c.rows = []service.TableRowData{row("web", "a", "2m")}
	c.mu.Unlock()
	u.waitFor(t, "the resync", func(up domain.ListUpdate) bool { return names(up.Table) == "a 2m" })
}

func TestWatchSendsNothingAfterItStops(t *testing.T) {

	fastWatches(t)
	watchBatch = time.Hour // a change would wait for its batch for ever

	c := &watchCluster{rows: []service.TableRowData{row("web", "a", "Running")}}
	c.watches = append(c.watches, func(ctx context.Context, _ *service.TableData, send func(service.TableEvent)) error {
		send(service.TableEvent{Type: "ADDED", Row: row("web", "b", "Running")})
		<-ctx.Done()
		return nil
	})

	u := startWatch(t, c, domain.Query{Namespace: "web"}, domain.WatchOptions{})
	u.waitFor(t, "the list", func(up domain.ListUpdate) bool { return up.Table != nil })
	time.Sleep(20 * time.Millisecond)

	u.stop()
	<-u.done
	n := len(u.all())
	time.Sleep(50 * time.Millisecond)
	if got := len(u.all()); got != n {
		t.Errorf("%d updates arrived after Watch returned", got-n)
	}
}

func TestWatchFlushesBeforeListingAgain(t *testing.T) {

	fastWatches(t)
	watchBatch = time.Hour // only a flush can send the change

	c := &watchCluster{rows: []service.TableRowData{row("web", "a", "Running")}}
	c.watches = append(c.watches,
		func(ctx context.Context, _ *service.TableData, send func(service.TableEvent)) error {
			send(service.TableEvent{Type: "MODIFIED", Row: row("web", "a", "Error")})
			return errors.New("network")
		},
		block)

	u := startWatch(t, c, domain.Query{Namespace: "web"}, domain.WatchOptions{})
	u.waitFor(t, "the change", func(up domain.ListUpdate) bool { return names(up.Table) == "a Error" })
}
