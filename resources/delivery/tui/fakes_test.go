package tui

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"

	"github.com/Anondo/k8ui/domain"
)

// fakeResources serves fixed tables, descriptions and YAML, recording queries; safe for concurrent use.
type fakeResources struct {
	mu        sync.Mutex
	tables    map[string]*domain.Table // by kind.Resource
	listErr   map[string]error         // by kind.Resource
	queries   map[string][]domain.Query
	yaml      string
	yamlErr   error
	yamlCalls []bool // redact flag per YAML call
	watchers  map[string][]chan domain.ListUpdate
	descErr   error         // returned by Describe while set
	descBlock chan struct{} // while set, Describe waits for it to close
	descCalls int
	nameBlock chan struct{}        // while set, a List narrowed to one name waits for it to close
	types     []domain.APIResource // APIResources returns these
	typesErr  error
	lastTypes []domain.APIResource        // what LastAPIResources returns
	noAccess  map[string]bool             // by kind.Resource and namespace ("" = all): Watch reports no access
	metrics   map[string]domain.PodMetric // PodMetrics returns these
	metricErr error
	metricQs  []domain.Query
}

func newFakeResources() *fakeResources {
	return &fakeResources{tables: map[string]*domain.Table{}, listErr: map[string]error{}, queries: map[string][]domain.Query{}, watchers: map[string][]chan domain.ListUpdate{}}
}

func (f *fakeResources) set(resource string, t *domain.Table, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tables[resource], f.listErr[resource] = t, err
}

func (f *fakeResources) List(_ context.Context, kind domain.Kind, q domain.Query) (*domain.Table, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries[kind.Resource] = append(f.queries[kind.Resource], q)
	if block := f.nameBlock; block != nil && strings.HasPrefix(q.FieldSelector, "metadata.name=") {
		f.mu.Unlock()
		<-block
		f.mu.Lock()
	}
	if err := f.listErr[kind.Resource]; err != nil {
		return nil, err
	}
	t, ok := f.tables[kind.Resource]
	if !ok {
		t = &domain.Table{Headers: []string{"NAME"}}
	}
	if name, ok := strings.CutPrefix(q.FieldSelector, "metadata.name="); ok {
		one := &domain.Table{Headers: t.Headers} // narrowed to one name, as the server does
		for _, r := range t.Rows {
			if r.Name == name {
				one.Rows = append(one.Rows, r)
			}
		}
		return one, nil
	}
	return t, nil
}

// Watch lists once and reports it live (or reconnecting, if the list fails), then passes on whatever
// push sends for the kind until ctx ends.
func (f *fakeResources) Watch(ctx context.Context, kind domain.Kind, q domain.Query, _ domain.WatchOptions, update func(domain.ListUpdate)) {

	// Registered before the first list is shown, so a push made once a test sees that list is never lost.
	ch := make(chan domain.ListUpdate, 8)
	f.mu.Lock()
	f.watchers[kind.Resource] = append(f.watchers[kind.Resource], ch)
	f.mu.Unlock()

	f.mu.Lock()
	denied := f.noAccess[kind.Resource+"/"+q.Namespace]
	f.mu.Unlock()

	t, err := f.List(ctx, kind, q)
	if denied {
		update(domain.ListUpdate{Err: errors.New("forbidden"), State: domain.WatchNoAccess})
	} else if err != nil {
		update(domain.ListUpdate{Err: err, State: domain.WatchReconnecting})
	} else {
		update(domain.ListUpdate{Table: t, State: domain.WatchLive})
	}

	defer func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		list := f.watchers[kind.Resource]
		for i, c := range list {
			if c == ch {
				f.watchers[kind.Resource] = append(list[:i], list[i+1:]...)
				break
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case u := <-ch:
			update(u)
		}
	}
}

func (f *fakeResources) APIResources(context.Context) ([]domain.APIResource, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.types != nil {
		f.lastTypes = f.types
	}
	return f.types, f.typesErr
}

func (f *fakeResources) PodMetrics(_ context.Context, q domain.Query) (map[string]domain.PodMetric, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.metricQs = append(f.metricQs, q)
	return f.metrics, f.metricErr
}

// setMetrics sets what PodMetrics returns.
func (f *fakeResources) setMetrics(m map[string]domain.PodMetric, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.metrics, f.metricErr = m, err
}

// metricQueries returns the PodMetrics queries so far.
func (f *fakeResources) metricQueries() []domain.Query {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.Query(nil), f.metricQs...)
}

func (f *fakeResources) LastAPIResources() []domain.APIResource {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastTypes
}

// setTypes sets what APIResources returns.
func (f *fakeResources) setTypes(types []domain.APIResource, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.types, f.typesErr = types, err
}

// deny makes watches of resource in namespace ("" = all) report no access.
func (f *fakeResources) deny(resource, namespace string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.noAccess == nil {
		f.noAccess = map[string]bool{}
	}
	f.noAccess[resource+"/"+namespace] = true
}

// push sends u to every open watch of resource, as a change in the cluster would.
func (f *fakeResources) push(resource string, u domain.ListUpdate) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, ch := range f.watchers[resource] {
		ch <- u
	}
}

// watching counts the open watches of resource.
func (f *fakeResources) watching(resource string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.watchers[resource])
}

func (f *fakeResources) lastQuery(resource string) (domain.Query, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	qs := f.queries[resource]
	if len(qs) == 0 {
		return domain.Query{}, 0
	}
	return qs[len(qs)-1], len(qs)
}

func (f *fakeResources) Describe(_ context.Context, kind domain.Kind, namespace, name string) (string, error) {
	f.mu.Lock()
	block := f.descBlock
	f.descCalls++
	f.mu.Unlock()
	if block != nil {
		<-block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.descErr != nil {
		return "", f.descErr
	}
	return "Described " + kind.Kind + " " + namespace + "/" + name, nil
}

// setDescribeErr makes Describe fail with err (nil: succeed), returning the calls so far.
func (f *fakeResources) setDescribeErr(err error) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.descErr = err
	return f.descCalls
}

func (f *fakeResources) describeCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.descCalls
}

func (f *fakeResources) YAML(_ context.Context, _ domain.Kind, _, _ string, redact bool) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.yamlCalls = append(f.yamlCalls, redact)
	return f.yaml, f.yamlErr
}

func (f *fakeResources) yamlRedacts() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.yamlCalls...)
}

// fakeNodes returns fixed usage.
type fakeNodes struct {
	usage *domain.NodeUsage
	err   error
}

func (f *fakeNodes) Usage(context.Context, string) (*domain.NodeUsage, error) { return f.usage, f.err }

// fakeLogs serves fixed containers and per-test streams, recording stream options.
type fakeLogs struct {
	mu         sync.Mutex
	containers []domain.Container
	err        error
	stream     func(opts domain.LogOptions) (io.ReadCloser, error)
	opts       []domain.LogOptions
	selector   string
	selErr     error
	podStream  func(pod string, opts domain.LogOptions) (io.ReadCloser, error) // used instead of stream when set
	follows    []string                                                        // FollowPods calls, as "namespace -l selector"
}

func (f *fakeLogs) Containers(context.Context, string, string) ([]domain.Container, error) {
	return f.containers, f.err
}

func (f *fakeLogs) Stream(_ context.Context, _, pod string, opts domain.LogOptions) (io.ReadCloser, error) {
	f.mu.Lock()
	f.opts = append(f.opts, opts)
	stream, podStream := f.stream, f.podStream
	f.mu.Unlock()
	if podStream != nil {
		return podStream(pod, opts)
	}
	if stream == nil {
		return nil, errors.New("no stream")
	}
	return stream(opts)
}

func (f *fakeLogs) streams() []domain.LogOptions {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.LogOptions(nil), f.opts...)
}

func (f *fakeLogs) FollowPods(ctx context.Context, namespace, sel string, _ int64, _ int) (context.Context, func(error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.follows = append(f.follows, namespace+" -l "+sel)
	return ctx, func(error) {}
}

func (f *fakeLogs) PodSelector(context.Context, domain.Kind, string, string) (string, error) {
	return f.selector, f.selErr
}

// fakeData serves a fixed secret and configmap.
type fakeData struct {
	mu        sync.Mutex
	secret    *domain.KeyData
	configMap *domain.KeyData
	err       error
}

func (f *fakeData) Secret(context.Context, string, string) (*domain.KeyData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.secret, f.err
}

func (f *fakeData) ConfigMap(context.Context, string, string) (*domain.KeyData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configMap, f.err
}

func (f *fakeData) setErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// fakeForwards is an in-memory ForwardUsecase recording starts and stops.
type fakeForwards struct {
	mu       sync.Mutex
	list     []domain.Forward
	ports    []domain.Port
	portsErr error
	startErr error
	busy     map[int]bool // local ports FreeLocalPort skips
	started  []domain.ForwardRequest
	stopped  []int
	subs     map[int]func(domain.Forward)
	nextSub  int
}

func (f *fakeForwards) PodPorts(context.Context, string, string) ([]domain.Port, error) {
	return f.ports, f.portsErr
}

func (f *fakeForwards) ServicePorts(context.Context, string, string) ([]domain.Port, error) {
	return f.ports, f.portsErr
}

func (f *fakeForwards) Start(req domain.ForwardRequest) (domain.Forward, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return domain.Forward{}, f.startErr
	}
	f.started = append(f.started, req)
	return domain.Forward{ID: len(f.started), ForwardRequest: req, Status: domain.ForwardStarting}, nil
}

func (f *fakeForwards) FreeLocalPort(from int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := from
	for f.busy[p] {
		p++
	}
	return p
}

func (f *fakeForwards) Stop(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopped = append(f.stopped, id)
}

func (f *fakeForwards) StopAll() {}

func (f *fakeForwards) List() []domain.Forward {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.Forward(nil), f.list...)
}

func (f *fakeForwards) Subscribe(fn func(domain.Forward)) func() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.subs == nil {
		f.subs = map[int]func(domain.Forward){}
	}
	f.nextSub++
	id := f.nextSub
	f.subs[id] = fn
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.subs, id)
	}
}

// update replaces the list and notifies subscribers, as the real manager does on a change.
func (f *fakeForwards) update(list []domain.Forward) {
	f.mu.Lock()
	f.list = list
	subs := make([]func(domain.Forward), 0, len(f.subs))
	for _, s := range f.subs {
		subs = append(subs, s)
	}
	f.mu.Unlock()
	for _, s := range subs {
		go s(domain.Forward{})
	}
}

func (f *fakeForwards) subscribers() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.subs)
}

func (f *fakeForwards) startedReqs() []domain.ForwardRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]domain.ForwardRequest(nil), f.started...)
}

func (f *fakeForwards) stoppedIDs() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.stopped...)
}

// testDeps returns use cases with empty fakes.
func testDeps() (Deps, *fakeResources, *fakeLogs, *fakeData, *fakeForwards) {
	res, logs, data, fwd := newFakeResources(), &fakeLogs{}, &fakeData{}, &fakeForwards{}
	return Deps{Resources: res, Nodes: &fakeNodes{}, Logs: logs, Data: data, Forwards: fwd}, res, logs, data, fwd
}
