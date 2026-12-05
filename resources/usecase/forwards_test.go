package usecase

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
)

// fakeTunnel is a controllable port-forward: it becomes ready on demand and ends with the given error.
type fakeTunnel struct {
	ready chan struct{}
	end   chan error
}

func newFakeTunnel() *fakeTunnel {
	return &fakeTunnel{ready: make(chan struct{}), end: make(chan error, 1)}
}

// forwardsWith returns a Forwards whose PortForward calls run tunnels[pod], recording each call.
func forwardsWith(t *testing.T, tunnels map[string]*fakeTunnel, calls chan<- string) (*Forwards, *fakeK8s) {

	t.Helper()

	svc := &fakeK8s{portForward: func(ctx context.Context, namespace, pod string, local, remote int, ready func()) error {
		if calls != nil {
			calls <- fmt.Sprintf("%s/%s %d:%d", namespace, pod, local, remote)
		}
		tun, ok := tunnels[pod]
		if !ok {
			return errors.New("no such pod")
		}
		select {
		case <-tun.ready:
			ready()
		case <-ctx.Done():
			return nil
		}
		select {
		case err := <-tun.end:
			return err
		case <-ctx.Done():
			return nil
		}
	}}

	m := NewForwards(svc).(*Forwards)
	m.checkPort = func(int) error { return nil } // tests don't depend on what this machine listens on
	t.Cleanup(m.StopAll)

	return m, svc
}

// events subscribes to m and returns the change channel.
func events(t *testing.T, m *Forwards) <-chan domain.Forward {
	t.Helper()
	ch := make(chan domain.Forward, 100)
	unsub := m.Subscribe(func(f domain.Forward) { ch <- f })
	t.Cleanup(unsub)
	return ch
}

// waitFor reads events until one matches, failing after a timeout.
func waitFor(t *testing.T, ch <-chan domain.Forward, desc string, match func(domain.Forward) bool) domain.Forward {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		select {
		case f := <-ch:
			if match(f) {
				return f
			}
		case <-timeout:
			t.Fatalf("timed out waiting for %s", desc)
			return domain.Forward{}
		}
	}
}

func hasStatus(s domain.ForwardStatus) func(domain.Forward) bool {
	return func(f domain.Forward) bool { return f.Status == s }
}

func TestForwardPodLifecycle(t *testing.T) {

	tun := newFakeTunnel()
	calls := make(chan string, 1)
	m, _ := forwardsWith(t, map[string]*fakeTunnel{"web-0": tun}, calls)
	ch := events(t, m)

	f, err := m.Start(domain.ForwardRequest{Namespace: "ns", Name: "web-0", LocalPort: 8080, RemotePort: 80})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if f.ID == 0 || f.Status != domain.ForwardStarting || f.Pod != "web-0" || f.PodPort != 80 {
		t.Errorf("Start() = %+v, want a starting forward to web-0:80", f)
	}

	waitFor(t, ch, "starting event", hasStatus(domain.ForwardStarting))

	if got := <-calls; got != "ns/web-0 8080:80" {
		t.Errorf("PortForward called with %q", got)
	}

	close(tun.ready)
	waitFor(t, ch, "active event", hasStatus(domain.ForwardActive))

	if l := m.List(); len(l) != 1 || l[0].Status != domain.ForwardActive {
		t.Errorf("List() = %+v, want one active forward", l)
	}

	tun.end <- nil
	closed := waitFor(t, ch, "closed event", hasStatus(domain.ForwardClosed))
	if closed.Err != "connection closed" {
		t.Errorf("closed Err = %q, want %q", closed.Err, "connection closed")
	}

	// Ended forwards stay listed until removed.
	if l := m.List(); len(l) != 1 || l[0].Status != domain.ForwardClosed {
		t.Errorf("List() = %+v, want the closed forward", l)
	}
}

func TestForwardFailsBeforeReady(t *testing.T) {

	tun := newFakeTunnel()
	m, _ := forwardsWith(t, map[string]*fakeTunnel{"web-0": tun}, nil)
	ch := events(t, m)

	if _, err := m.Start(domain.ForwardRequest{Name: "missing", LocalPort: 9000, RemotePort: 80}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	f := waitFor(t, ch, "failed event", hasStatus(domain.ForwardFailed))
	if f.Err != "no such pod" {
		t.Errorf("failed Err = %q, want %q", f.Err, "no such pod")
	}
}

func TestForwardKeepsRootCause(t *testing.T) {

	tun := newFakeTunnel()
	m, _ := forwardsWith(t, map[string]*fakeTunnel{"web-0": tun}, nil)
	ch := events(t, m)

	if _, err := m.Start(domain.ForwardRequest{Namespace: "ns", Name: "web-0", LocalPort: 9100, RemotePort: 80}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	close(tun.ready)
	waitFor(t, ch, "active event", hasStatus(domain.ForwardActive))

	// client-go reports per-connection errors through its runtime error handlers; NewForwards routes them here.
	utilruntime.HandleError(errors.New("an error occurred forwarding 9100 -> 80: connection refused"))
	waitFor(t, ch, "connection error", func(f domain.Forward) bool { return strings.Contains(f.Err, "connection refused") })

	tun.end <- errors.New("lost connection to pod")
	f := waitFor(t, ch, "closed event", hasStatus(domain.ForwardClosed))

	if !strings.HasPrefix(f.Err, "lost connection to pod (after: ") || !strings.Contains(f.Err, "connection refused") {
		t.Errorf("closed Err = %q, want the final error followed by the earlier cause", f.Err)
	}
}

func TestForwardConnErrorOtherPortIgnored(t *testing.T) {

	tun := newFakeTunnel()
	m, _ := forwardsWith(t, map[string]*fakeTunnel{"web-0": tun}, nil)
	ch := events(t, m)

	if _, err := m.Start(domain.ForwardRequest{Name: "web-0", LocalPort: 9200, RemotePort: 80}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	close(tun.ready)
	waitFor(t, ch, "active event", hasStatus(domain.ForwardActive))

	m.connError(9999, errors.New("refused"))
	utilruntime.HandleError(errors.New("unrelated error"))

	if l := m.List(); l[0].Err != "" {
		t.Errorf("Err = %q, want empty: errors for other ports must be ignored", l[0].Err)
	}
}

func TestForwardDuplicateLocalPort(t *testing.T) {

	tun := newFakeTunnel()
	m, _ := forwardsWith(t, map[string]*fakeTunnel{"web-0": tun}, nil)
	ch := events(t, m)

	req := domain.ForwardRequest{Name: "web-0", LocalPort: 8080, RemotePort: 80}
	if _, err := m.Start(req); err != nil {
		t.Fatalf("first Start() error = %v", err)
	}

	_, err := m.Start(domain.ForwardRequest{Service: true, Name: "api", LocalPort: 8080, RemotePort: 80})
	if err == nil || !strings.Contains(err.Error(), "localhost:8080 is already forwarded to pod/web-0:80") {
		t.Errorf("second Start() error = %v, want an already-forwarded error", err)
	}
	if n := len(m.List()); n != 1 {
		t.Errorf("List() has %d forwards, want 1", n)
	}

	// Once the first one has ended, the port is free again.
	close(tun.ready)
	waitFor(t, ch, "active event", hasStatus(domain.ForwardActive))
	tun.end <- nil
	waitFor(t, ch, "closed event", hasStatus(domain.ForwardClosed))

	if _, err := m.Start(req); err != nil {
		t.Errorf("Start() after the first ended error = %v", err)
	}
}

func TestForwardLocalPortInUse(t *testing.T) {

	m, _ := forwardsWith(t, map[string]*fakeTunnel{"web-0": newFakeTunnel()}, nil)
	m.checkPort = func(p int) error { return fmt.Errorf("localhost:%d is already in use by another program", p) }

	_, err := m.Start(domain.ForwardRequest{Name: "web-0", LocalPort: 18082, RemotePort: 80})
	if err == nil || err.Error() != "localhost:18082 is already in use by another program" {
		t.Errorf("Start() error = %v, want the port-in-use error", err)
	}
	if n := len(m.List()); n != 0 {
		t.Errorf("List() has %d forwards, want none", n)
	}
}

func TestForwardFreeLocalPort(t *testing.T) {

	tun := newFakeTunnel()
	m, _ := forwardsWith(t, map[string]*fakeTunnel{"web-0": tun}, nil)
	busy := map[int]bool{8082: true}
	m.checkPort = func(p int) error {
		if busy[p] {
			return errors.New("in use")
		}
		return nil
	}

	if got := m.FreeLocalPort(8080); got != 8080 {
		t.Errorf("FreeLocalPort(8080) = %d with nothing forwarded, want 8080", got)
	}

	// Ports k8ui forwards and ports other programs use are skipped.
	if _, err := m.Start(domain.ForwardRequest{Name: "web-0", LocalPort: 8080, RemotePort: 80}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(domain.ForwardRequest{Name: "web-0", LocalPort: 8081, RemotePort: 80}); err != nil {
		t.Fatal(err)
	}
	if got := m.FreeLocalPort(8080); got != 8083 {
		t.Errorf("FreeLocalPort(8080) = %d, want 8083 (8080/8081 forwarded, 8082 busy)", got)
	}

	// With nothing free nearby it falls back to the asked port.
	m.checkPort = func(int) error { return errors.New("in use") }
	if got := m.FreeLocalPort(65530); got != 65530 {
		t.Errorf("FreeLocalPort(65530) = %d, want 65530 when nothing is free", got)
	}
}

func TestForwardServiceResolution(t *testing.T) {

	tun := newFakeTunnel()
	calls := make(chan string, 1)
	m, svc := forwardsWith(t, map[string]*fakeTunnel{"api-7d9f": tun}, calls)
	ch := events(t, m)

	svc.resolveServicePort = func(_ context.Context, namespace, name string, port int32) (string, int, error) {
		if namespace != "ns" || name != "api" || port != 80 {
			t.Errorf("ResolveServicePort(%s, %s, %d)", namespace, name, port)
		}
		return "api-7d9f", 8080, nil
	}

	f, err := m.Start(domain.ForwardRequest{Namespace: "ns", Service: true, Name: "api", LocalPort: 8000, RemotePort: 80})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if f.Pod != "" {
		t.Errorf("Pod = %q before resolution, want empty", f.Pod)
	}

	resolved := waitFor(t, ch, "resolved pod", func(f domain.Forward) bool { return f.Pod != "" })
	if resolved.Pod != "api-7d9f" || resolved.PodPort != 8080 {
		t.Errorf("resolved to %s:%d, want api-7d9f:8080", resolved.Pod, resolved.PodPort)
	}
	if got := <-calls; got != "ns/api-7d9f 8000:8080" {
		t.Errorf("PortForward called with %q", got)
	}
}

func TestForwardServiceResolutionFails(t *testing.T) {

	m, svc := forwardsWith(t, nil, nil)
	ch := events(t, m)

	svc.resolveServicePort = func(context.Context, string, string, int32) (string, int, error) {
		return "", 0, errors.New("service api has no ready pods")
	}

	if _, err := m.Start(domain.ForwardRequest{Service: true, Name: "api", LocalPort: 8001, RemotePort: 80}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	f := waitFor(t, ch, "failed event", hasStatus(domain.ForwardFailed))
	if f.Err != "service api has no ready pods" {
		t.Errorf("Err = %q", f.Err)
	}
}

func TestForwardStop(t *testing.T) {

	a, b := newFakeTunnel(), newFakeTunnel()
	m, _ := forwardsWith(t, map[string]*fakeTunnel{"a": a, "b": b}, nil)
	ch := events(t, m)

	fa, _ := m.Start(domain.ForwardRequest{Name: "a", LocalPort: 1, RemotePort: 1})
	fb, _ := m.Start(domain.ForwardRequest{Name: "b", LocalPort: 2, RemotePort: 2})

	var ids []int
	for _, f := range m.List() {
		ids = append(ids, f.ID)
	}
	if !reflect.DeepEqual(ids, []int{fa.ID, fb.ID}) {
		t.Errorf("List() IDs = %v, want start order %v", ids, []int{fa.ID, fb.ID})
	}

	m.Stop(fa.ID)

	removed := waitFor(t, ch, "removed event", func(f domain.Forward) bool { return f.Removed })
	if removed.ID != fa.ID {
		t.Errorf("removed event for %d, want %d", removed.ID, fa.ID)
	}

	if l := m.List(); len(l) != 1 || l[0].ID != fb.ID {
		t.Errorf("List() after Stop = %+v, want only %d", l, fb.ID)
	}

	// Stopping again (or an unknown ID) is a no-op.
	m.Stop(fa.ID)
	m.Stop(12345)

	m.StopAll()
	if l := m.List(); len(l) != 0 {
		t.Errorf("List() after StopAll = %+v, want empty", l)
	}
}

func TestForwardUnsubscribe(t *testing.T) {

	m, _ := forwardsWith(t, map[string]*fakeTunnel{"a": newFakeTunnel()}, nil)

	ch := make(chan domain.Forward, 10)
	unsub := m.Subscribe(func(f domain.Forward) { ch <- f })
	unsub()

	if _, err := m.Start(domain.ForwardRequest{Name: "a", LocalPort: 3, RemotePort: 3}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}

	select {
	case f := <-ch:
		t.Errorf("got event %+v after unsubscribing", f)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestForwardPorts(t *testing.T) {

	svc := &fakeK8s{
		podPorts: func(context.Context, string, string) ([]service.PortData, error) {
			return []service.PortData{{Name: "http", Port: 8080, Container: "app"}}, nil
		},
		servicePorts: func(context.Context, string, string) ([]service.PortData, error) {
			return nil, errors.New("not found")
		},
	}
	m := NewForwards(svc)

	got, err := m.PodPorts(context.Background(), "ns", "pod")
	if want := []domain.Port{{Name: "http", Port: 8080, Container: "app"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("PodPorts() = %+v, %v; want %+v", got, err, want)
	}

	if _, err := m.ServicePorts(context.Background(), "ns", "svc"); err == nil {
		t.Error("ServicePorts() error = nil, want the service error")
	}
}
