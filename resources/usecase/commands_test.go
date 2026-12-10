package usecase

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/cmdlog"
	"github.com/Anondo/k8ui/internal/service"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// recordedFake wraps f so its calls are recorded as kubectl commands, as the app does.
func recordedFake(f *fakeK8s) (service.K8sService, *cmdlog.Recorder) {
	rec := cmdlog.New(50)
	return service.Recorded(f, rec), rec
}

// wantCommands checks the recorded commands and their statuses, e.g. "✓ kubectl version".
func wantCommands(t *testing.T, rec *cmdlog.Recorder, want ...string) {
	t.Helper()
	marks := map[cmdlog.Status]string{cmdlog.Running: "●", cmdlog.Done: "✓", cmdlog.Failed: "✗", cmdlog.Stopped: "■"}
	var got []string
	for _, e := range rec.Entries() {
		got = append(got, marks[e.Status]+" "+e.Command)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("recorded:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// eventually waits for cond, failing after a timeout.
func eventually(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", desc)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

var notFound = apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "x")

func TestActionsRecordTheirKubectlCommand(t *testing.T) {

	ctx := context.Background()
	deploy := domain.NamespacedKinds[1]

	svc, rec := recordedFake(&fakeK8s{
		get: func(_ context.Context, _, _, resource, _, _ string) ([]byte, error) {
			if resource == "pods" {
				return nil, notFound // deleted, so gone
			}
			return []byte(`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"api","namespace":"shop"},"spec":{}}`), nil
		},
		delete: func(context.Context, string, string, string, string, string) error { return nil },
		patch:  func(context.Context, string, string, string, string, string, string, []byte) error { return nil },
	})
	a := NewActions(svc)

	if _, err := a.Delete(ctx, domain.KindPod, "shop", "api-0"); err != nil {
		t.Fatal(err)
	}
	if err := a.RolloutRestart(ctx, deploy, "shop", "api"); err != nil {
		t.Fatal(err)
	}
	if err := a.Scale(ctx, deploy, "shop", "api", 3); err != nil {
		t.Fatal(err)
	}
	if err := a.Cordon(ctx, "n1", true); err != nil {
		t.Fatal(err)
	}
	if err := a.Cordon(ctx, "n1", false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.EditYAML(ctx, deploy, "shop", "api"); err != nil {
		t.Fatal(err)
	}
	if _, err := NewResources(svc).YAML(ctx, domain.KindNode, "", "n1", true); err != nil {
		t.Fatal(err)
	}

	// Each action is the one command a user would type, not the reads and patches behind it.
	wantCommands(t, rec,
		"✓ kubectl delete pods api-0 -n shop",
		"✓ kubectl rollout restart deployments api -n shop",
		"✓ kubectl scale deployments api -n shop --replicas=3",
		"✓ kubectl cordon n1",
		"✓ kubectl uncordon n1",
		"✓ kubectl get deployments api -n shop -o yaml",
		"✓ kubectl get nodes n1 -o yaml",
	)
}

func TestFailedActionRecordsTheFailure(t *testing.T) {

	svc, rec := recordedFake(&fakeK8s{
		patch: func(context.Context, string, string, string, string, string, string, []byte) error {
			return apierrors.NewForbidden(schema.GroupResource{Resource: "nodes"}, "n1", errors.New("rbac"))
		},
	})

	if err := NewActions(svc).Cordon(context.Background(), "n1", true); err == nil {
		t.Fatal("want the error")
	}
	wantCommands(t, rec, "✗ kubectl cordon n1")
	if e := rec.Entries()[0]; !strings.Contains(e.Err, "not allowed") {
		t.Errorf("the failure should carry the reworded error; got %q", e.Err)
	}
}

func TestDrainRecordsOneCommandWithItsFlags(t *testing.T) {

	svc, rec := recordedFake(&fakeK8s{
		patch: func(context.Context, string, string, string, string, string, string, []byte) error { return nil },
		evict: func(context.Context, string, string) error { return nil },
		get:   func(context.Context, string, string, string, string, string) ([]byte, error) { return nil, notFound },
		list: func(context.Context, string, string, string, string, string) ([]byte, error) {
			return []byte(`{"items":[]}`), nil
		},
	})

	pods := []domain.DrainPod{
		{Namespace: "kube-system", Name: "proxy", Skip: "DaemonSet"},
		{Namespace: "shop", Name: "cache", EmptyDir: true},
		{Namespace: "shop", Name: "bare", Unmanaged: true},
	}
	if _, err := NewActions(svc).Drain(context.Background(), "n1", pods, nil); err != nil {
		t.Fatal(err)
	}
	wantCommands(t, rec, "✓ kubectl drain n1 --ignore-daemonsets --delete-emptydir-data --force")

	// Flags only for what the node has: skipped pods don't count towards --force or emptyDir.
	cases := map[string][]domain.DrainPod{
		"kubectl drain n1":                     {{Name: "api"}},
		"kubectl drain n1 --ignore-daemonsets": {{Name: "proxy", Skip: "DaemonSet", EmptyDir: true}},
	}
	for want, pods := range cases {
		if got := drainCommand("n1", pods); got != want {
			t.Errorf("drainCommand(%+v) = %q, want %q", pods, got, want)
		}
	}
}

func TestWatchRecordsOneLongCommand(t *testing.T) {

	svc, rec := recordedFake(&fakeK8s{
		table: func(context.Context, string, string, string, string, string, string) (*service.TableData, error) {
			return &service.TableData{Headers: []string{"NAME"}}, nil
		},
		watchTable: func(ctx context.Context, _, _, _, _, _, _ string, _ *service.TableData, _ func(service.TableEvent)) error {
			<-ctx.Done()
			return nil
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		NewResources(svc).(*Resources).Watch(ctx, domain.KindPod, domain.Query{LabelSelector: "app=api"}, domain.WatchOptions{}, func(domain.ListUpdate) {})
		close(done)
	}()

	eventually(t, "the watch to be listed", func() bool { return len(rec.Entries()) == 1 })
	wantCommands(t, rec, "● kubectl get pods -A -l app=api --watch")

	cancel()
	<-done
	wantCommands(t, rec, "■ kubectl get pods -A -l app=api --watch")
}

func TestShellRecordsTheExec(t *testing.T) {

	for container, want := range map[string]string{
		"app": "■ kubectl exec -it api-0 -n shop -c app -- sh -c 'bash || sh'",
		"":    "■ kubectl exec -it api-0 -n shop -- sh -c 'bash || sh'",
	} {
		svc, rec := recordedFake(&fakeK8s{exec: func(context.Context, string, string, string, []string, io.Reader, io.Writer, <-chan service.TerminalSize) error {
			return nil
		}})

		sizes := make(chan domain.TerminalSize)
		close(sizes)
		if _, err := NewShell(svc).Exec(context.Background(), "shop", "api-0", container, "xterm", nil, nil, sizes); err != nil {
			t.Fatal(err)
		}
		wantCommands(t, rec, want)
	}
}

func TestServiceForwardRecordsOneCommand(t *testing.T) {

	resolveErr := error(nil)
	svc, rec := recordedFake(&fakeK8s{
		resolveServicePort: func(context.Context, string, string, int32) (string, int, error) {
			return "api-0", 8080, resolveErr
		},
		portForward: func(ctx context.Context, _, _ string, _, _ int, ready func()) error {
			ready()
			<-ctx.Done()
			return nil
		},
	})

	m := NewForwards(svc).(*Forwards)
	m.checkPort = func(int) error { return nil }
	t.Cleanup(m.StopAll)

	// Running while it forwards, stopped by the user.
	f, err := m.Start(domain.ForwardRequest{Namespace: "shop", Service: true, Name: "api", LocalPort: 9000, RemotePort: 80})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the forward to be active", func() bool { return len(m.List()) == 1 && m.List()[0].Status == domain.ForwardActive })
	wantCommands(t, rec, "● kubectl port-forward svc/api 9000:80 -n shop")
	m.Stop(f.ID)
	eventually(t, "the forward to stop", func() bool { return rec.Entries()[0].Status == cmdlog.Stopped })

	// A service without ready pods fails it.
	resolveErr = errors.New("service api has no ready pods")
	if _, err := m.Start(domain.ForwardRequest{Namespace: "shop", Service: true, Name: "api", LocalPort: 9001, RemotePort: 80}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the forward to fail", func() bool { return len(rec.Entries()) == 2 && rec.Entries()[1].Status == cmdlog.Failed })
	if e := rec.Entries()[1]; e.Command != "kubectl port-forward svc/api 9001:80 -n shop" || e.Err != "service api has no ready pods" {
		t.Errorf("got %+v", e)
	}
}

func TestFollowPodsRecordsOneLogsCommand(t *testing.T) {

	svc, rec := recordedFake(&fakeK8s{
		podContainers: func(context.Context, string, string) ([]service.ContainerData, error) { return nil, nil },
		streamLogs: func(context.Context, string, string, service.LogOptions) (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader("")), nil
		},
	})
	uc := NewLogs(svc)

	ctx, done := uc.FollowPods(context.Background(), "shop", "app=api", 100, 20)

	// The per-pod calls are covered by it.
	_, _ = uc.Containers(ctx, "shop", "api-0")
	rc, _ := uc.Stream(ctx, "shop", "api-0", domain.LogOptions{Container: "app", TailLines: 100})
	_ = rc.Close()

	wantCommands(t, rec, "● kubectl logs -n shop -l app=api --prefix -f --tail=100 --max-log-requests=20")
	done(nil)
	if e := rec.Entries()[0]; e.Status == cmdlog.Running || !e.Long {
		t.Errorf("after done: %+v, want a finished long command", e)
	}
}
