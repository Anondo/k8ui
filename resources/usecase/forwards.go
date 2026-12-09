package usecase

import (
	"cmp"
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/cmdlog"
	"github.com/Anondo/k8ui/internal/service"
)

// resolveTimeout bounds finding a service's pod before forwarding.
const resolveTimeout = 10 * time.Second

// Forwards runs port-forwards in the background; safe for concurrent use.
type Forwards struct {
	k8sSvc    service.K8sService
	checkPort func(port int) error // why a local port can't be listened on; tests replace it

	mu      sync.Mutex
	nextID  int
	entries map[int]*forwardEntry
	order   []int // IDs in start order
	subs    map[int]func(domain.Forward)
	nextSub int
}

// forwardEntry is a running (or ended) forward and how to stop it.
type forwardEntry struct {
	f      domain.Forward
	cancel context.CancelFunc
}

// NewForwards returns a forward manager and routes client-go's connection errors to it (and away from stderr).
func NewForwards(ksvc service.K8sService) domain.ForwardUsecase {

	m := &Forwards{
		k8sSvc:    ksvc,
		checkPort: service.CheckLocalPort,
		entries:   map[int]*forwardEntry{},
		subs:      map[int]func(domain.Forward){},
	}

	service.RouteRuntimeErrors(m.connError)

	return m
}

// PodPorts lists the pod's forwardable ports.
func (m *Forwards) PodPorts(ctx context.Context, namespace, pod string) ([]domain.Port, error) {
	ps, err := m.k8sSvc.PodPorts(ctx, namespace, pod)
	return toPorts(ps, err)
}

// ServicePorts lists the service's forwardable ports.
func (m *Forwards) ServicePorts(ctx context.Context, namespace, svc string) ([]domain.Port, error) {
	ps, err := m.k8sSvc.ServicePorts(ctx, namespace, svc)
	return toPorts(ps, err)
}

// Start begins a forward in the background; it fails fast if k8ui or another program already uses the local port.
func (m *Forwards) Start(req domain.ForwardRequest) (domain.Forward, error) {

	m.mu.Lock()

	if e := m.forwarding(req.LocalPort); e != nil {
		m.mu.Unlock()
		return domain.Forward{}, fmt.Errorf("localhost:%d is already forwarded to %s", req.LocalPort, e.f.Target())
	}
	if err := m.checkPort(req.LocalPort); err != nil {
		m.mu.Unlock()
		return domain.Forward{}, err
	}

	m.nextID++
	ctx, cancel := context.WithCancel(context.Background())

	f := domain.Forward{
		ID:             m.nextID,
		ForwardRequest: req,
		Status:         domain.ForwardStarting,
		Started:        time.Now(),
	}
	if !req.Service {
		f.Pod, f.PodPort = req.Name, req.RemotePort
	}

	m.entries[f.ID] = &forwardEntry{f: f, cancel: cancel}
	m.order = append(m.order, f.ID)
	m.mu.Unlock()

	// Start is called from the UI goroutine, and subscribers may wait on it, so notify asynchronously.
	go m.emit(f)
	go m.run(ctx, f.ID, req)

	return f, nil
}

// FreeLocalPort returns the first port from `from` up that k8ui doesn't forward and nothing else listens on; from itself if none of the next 100 is.
func (m *Forwards) FreeLocalPort(from int) int {

	m.mu.Lock()
	defer m.mu.Unlock()

	for p := from; p < from+100 && p <= 65535; p++ {
		if m.forwarding(p) == nil && m.checkPort(p) == nil {
			return p
		}
	}
	return from
}

// forwarding returns the starting or active forward on local port, if any; m.mu must be held.
func (m *Forwards) forwarding(port int) *forwardEntry {
	for _, e := range m.entries {
		if e.f.LocalPort == port && (e.f.Status == domain.ForwardStarting || e.f.Status == domain.ForwardActive) {
			return e
		}
	}
	return nil
}

// run resolves the target pod (for services) and forwards until stopped or the connection ends.
func (m *Forwards) run(ctx context.Context, id int, req domain.ForwardRequest) {

	pod, podPort := req.Name, req.RemotePort
	var err error

	if req.Service {
		var end func(error)
		ctx, end = cmdlog.Group(ctx, m.k8sSvc, cmdlog.Kubectl("port-forward", "svc/"+req.Name, fmt.Sprintf("%d:%d", req.LocalPort, req.RemotePort), "-n", req.Namespace), true)
		defer func() { end(cmp.Or(ctx.Err(), err)) }()

		rctx, cancel := context.WithTimeout(ctx, resolveTimeout)
		var p string
		var port int
		p, port, err = m.k8sSvc.ResolveServicePort(rctx, req.Namespace, req.Name, int32(req.RemotePort))
		cancel()
		if err != nil {
			m.update(id, func(f *domain.Forward) { f.Status, f.Err = domain.ForwardFailed, err.Error() })
			return
		}
		pod, podPort = p, port
		m.update(id, func(f *domain.Forward) { f.Pod, f.PodPort = pod, podPort })
	}

	err = m.k8sSvc.PortForward(ctx, req.Namespace, pod, req.LocalPort, podPort, func() {
		m.update(id, func(f *domain.Forward) { f.Status, f.Started, f.Err = domain.ForwardActive, time.Now(), "" })
	})

	if ctx.Err() != nil {
		return // stopped by the user; the entry is already removed
	}

	m.update(id, func(f *domain.Forward) {
		msg := "connection closed"
		if err != nil {
			msg = err.Error()
		}
		// Keep the root cause: a refused connection in the pod ends the whole forward as "lost connection".
		if f.Err != "" && f.Err != msg {
			msg += " (after: " + f.Err + ")"
		}

		if f.Status == domain.ForwardActive {
			f.Status = domain.ForwardClosed
		} else {
			f.Status = domain.ForwardFailed
		}
		f.Err = msg
	})
}

// Stop ends a forward and removes it from the list.
func (m *Forwards) Stop(id int) {

	m.mu.Lock()
	e, ok := m.entries[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	delete(m.entries, id)
	for i, oid := range m.order {
		if oid == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	m.mu.Unlock()

	e.cancel()

	f := e.f
	f.Removed = true
	go m.emit(f) // Stop is called from the UI goroutine; see Start
}

// StopAll ends every forward (on quit).
func (m *Forwards) StopAll() {

	m.mu.Lock()
	entries := m.entries
	m.entries = map[int]*forwardEntry{}
	m.order = nil
	m.mu.Unlock()

	for _, e := range entries {
		e.cancel()
	}
}

// List returns all forwards in start order.
func (m *Forwards) List() []domain.Forward {

	m.mu.Lock()
	defer m.mu.Unlock()

	out := make([]domain.Forward, 0, len(m.order))
	for _, id := range m.order {
		out = append(out, m.entries[id].f)
	}
	return out
}

// Subscribe registers f for every forward change; f always runs on a background goroutine (never the caller's).
func (m *Forwards) Subscribe(f func(domain.Forward)) func() {

	m.mu.Lock()
	m.nextSub++
	id := m.nextSub
	m.subs[id] = f
	m.mu.Unlock()

	return func() {
		m.mu.Lock()
		delete(m.subs, id)
		m.mu.Unlock()
	}
}

// connError records a per-connection error (e.g. nothing listening in the pod) on the active forward using localPort.
func (m *Forwards) connError(localPort int, err error) {

	m.mu.Lock()
	id := 0
	for _, e := range m.entries {
		if e.f.LocalPort == localPort && e.f.Status == domain.ForwardActive {
			id = e.f.ID
		}
	}
	m.mu.Unlock()

	if id != 0 {
		m.update(id, func(f *domain.Forward) { f.Err = err.Error() })
	}
}

// update mutates a forward (if it still exists) and notifies subscribers.
func (m *Forwards) update(id int, mutate func(*domain.Forward)) {

	m.mu.Lock()
	e, ok := m.entries[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	mutate(&e.f)
	f := e.f
	m.mu.Unlock()

	m.emit(f)
}

// emit calls every subscriber with f, outside the lock.
func (m *Forwards) emit(f domain.Forward) {

	m.mu.Lock()
	subs := make([]func(domain.Forward), 0, len(m.subs))
	for _, s := range m.subs {
		subs = append(subs, s)
	}
	m.mu.Unlock()

	for _, s := range subs {
		s(f)
	}
}

// toPorts maps service ports to the domain type.
func toPorts(ps []service.PortData, err error) ([]domain.Port, error) {

	if err != nil {
		return nil, err
	}

	out := make([]domain.Port, 0, len(ps))
	for _, p := range ps {
		out = append(out, domain.Port{Name: p.Name, Port: p.Port, Target: p.Target, Container: p.Container})
	}

	return out, nil
}
