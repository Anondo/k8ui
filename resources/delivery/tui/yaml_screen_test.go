package tui

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestYAMLScreen(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.yaml = "apiVersion: apps/v1\nkind: Deployment\nspec:\n  replicas: 3\n"
	deployment := domain.NamespacedKinds[1]

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return YAMLScreen(n, d, deployment, "web", "api") })

	s := h.waitFor("YAML: deployment/api", "kind: Deployment", "replicas: 3")
	if containsAny(s, []string{"masked", "revealed"}) {
		t.Errorf("non-secret YAML should have no masking note:\n%s", s)
	}

	h.rune('w')
	h.waitFor("YAML: deployment/api · no wrap")

	// x does nothing for non-secrets.
	h.rune('x')
	h.settle()

	h.rune('r')
	h.waitFor("✓ refreshed")

	if got := res.yamlRedacts(); !reflect.DeepEqual(got, []bool{false, false}) {
		t.Errorf("YAML calls (redact) = %v, want two unredacted loads", got)
	}
}

func TestYAMLScreenSecretReveal(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.yaml = "kind: Secret\ndata:\n  password: ••••••••\n"

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return YAMLScreen(n, d, domain.KindSecret, "web", "db") })

	h.waitFor("YAML: secret/db · values masked (x to reveal)", "kind: Secret")

	h.rune('x')
	h.waitFor("YAML: secret/db · secret values revealed")

	h.rune('x')
	h.waitFor("values masked (x to reveal)")

	h.eventually("three loads", func() bool { return len(res.yamlRedacts()) == 3 })
	if got := res.yamlRedacts(); !reflect.DeepEqual(got, []bool{true, false, true}) {
		t.Errorf("YAML calls (redact) = %v, want masked, revealed, masked", got)
	}
}

func TestYAMLScreenErrors(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.yamlErr = errors.New("deployments.apps \"api\" not found")

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return YAMLScreen(n, d, domain.NamespacedKinds[1], "web", "api") })
	h.waitFor(`failed to load YAML: deployments.apps "api" not found`)
}

func TestYAMLScreenReloadFailureKeepsText(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.yaml = "kind: Deployment\n"

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return YAMLScreen(n, d, domain.NamespacedKinds[1], "web", "api") })
	h.waitFor("kind: Deployment")

	res.mu.Lock()
	res.yamlErr = errors.New("timeout")
	res.mu.Unlock()

	h.rune('r')
	h.waitFor("YAML: deployment/api (refresh failed: timeout)", "kind: Deployment")

	// The marker survives other title changes until a reload works.
	h.rune('w')
	h.waitFor("YAML: deployment/api · no wrap (refresh failed: timeout)")
	res.mu.Lock()
	res.yamlErr = nil
	res.mu.Unlock()
	h.rune('r')
	h.waitFor("YAML: deployment/api · no wrap ")
	h.waitGone("refresh failed")
}

func TestYAMLScreenSaysWhenTheObjectWasDeleted(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	res.yaml = "kind: ConfigMap\n"

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return YAMLScreen(n, d, domain.KindConfigMap, "web", "odd-keys") })
	h.waitFor("kind: ConfigMap")

	res.mu.Lock()
	res.yamlErr = fmt.Errorf("failed to get configmaps odd-keys: %w", apierrors.NewNotFound(schema.GroupResource{Resource: "configmaps"}, "odd-keys"))
	res.mu.Unlock()

	// The last copy stays, marked deleted, and the title says so.
	h.rune('r')
	h.waitFor("YAML: configmap/odd-keys (deleted: showing the last copy)", "kind: ConfigMap", "⚠ configmap/odd-keys was deleted")
	h.waitGone("was deleted")

	// Each further r answers with the same notice, never a generic refresh failure.
	for range 2 {
		h.rune('r')
		h.waitFor("⚠ configmap/odd-keys was deleted", "(deleted: showing the last copy)")
		h.waitGone("was deleted")
		if s := h.text(); strings.Contains(s, "refresh failed") {
			t.Errorf("r on a deleted object gave a generic refresh failure:\n%s", s)
		}
	}
}

func TestYAMLScreenCopyWithoutClipboardTool(t *testing.T) {

	t.Setenv("PATH", t.TempDir()) // never touch the real clipboard

	deps, res, _, _, _ := testDeps()
	res.yaml = "kind: Deployment\n"

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return YAMLScreen(n, d, domain.NamespacedKinds[1], "web", "api") })
	h.waitFor("kind: Deployment")

	h.rune('c')
	h.waitFor("⚠ copy failed: no clipboard tool found")
}

// fastReloads makes failed reloads retry quickly.
func fastReloads(t *testing.T) {
	t.Helper()
	b, m := reloadBackoff, reloadBackoffMax
	reloadBackoff, reloadBackoffMax = 10*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { reloadBackoff, reloadBackoffMax = b, m })
}

func TestYAMLScreenReconnectsAfterAFailedReload(t *testing.T) {

	fastReloads(t)
	deps, res, _, _, _ := testDeps()
	res.yaml = "kind: ConfigMap\ndata: {a: '1'}\n"

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return YAMLScreen(n, d, domain.KindConfigMap, "qa-shop", "app-config") })
	h.waitFor("kind: ConfigMap")
	if s := h.text(); strings.Contains(s, "reconnecting") {
		t.Fatalf("reconnecting while healthy:\n%s", s)
	}

	// The API goes away: r fails, the title says reconnecting, and it keeps trying without r.
	res.mu.Lock()
	res.yamlErr = errors.New(`failed to get configmaps app-config: Get "https://127.0.0.1:63876/api/v1/namespaces/qa-shop/configmaps/app-config": dial tcp 127.0.0.1:63876: connect: connection refused`)
	res.mu.Unlock()
	h.rune('r')
	h.waitFor("⟳ reconnecting…", "connect: connection refused)", "kind: ConfigMap")
	calls := len(res.yamlRedacts())
	h.eventually("retries without r", func() bool { return len(res.yamlRedacts()) >= calls+2 })

	// It's back: the reload completes on its own and the markers go.
	res.mu.Lock()
	res.yamlErr, res.yaml = nil, "kind: ConfigMap\ndata: {a: '2'}\n"
	res.mu.Unlock()
	h.waitFor("'2'")
	h.waitGone("reconnecting", "refresh failed")

	// Healthy again: no more background reloads.
	calls = len(res.yamlRedacts())
	time.Sleep(100 * time.Millisecond)
	if got := len(res.yamlRedacts()); got != calls {
		t.Errorf("%d reloads after recovering, want none until r", got-calls)
	}
}

func TestYAMLScreenDoesntReconnectToADeletedObject(t *testing.T) {

	fastReloads(t)
	deps, res, _, _, _ := testDeps()
	res.yaml = "kind: ConfigMap\n"

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return YAMLScreen(n, d, domain.KindConfigMap, "web", "odd-keys") })
	h.waitFor("kind: ConfigMap")

	res.mu.Lock()
	res.yamlErr = apierrors.NewNotFound(schema.GroupResource{Resource: "configmaps"}, "odd-keys")
	res.mu.Unlock()
	h.rune('r')
	h.waitFor("(deleted: showing the last copy)")

	calls := len(res.yamlRedacts())
	time.Sleep(100 * time.Millisecond)
	if s := h.text(); strings.Contains(s, "reconnecting") || len(res.yamlRedacts()) != calls {
		t.Errorf("a deleted object should not be retried (%d more loads):\n%s", len(res.yamlRedacts())-calls, s)
	}
}

func TestYAMLScreenRetriesAFailedFirstLoad(t *testing.T) {

	fastReloads(t)
	deps, res, _, _, _ := testDeps()
	res.yamlErr = errors.New("connection refused")

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return YAMLScreen(n, d, domain.KindConfigMap, "web", "cfg") })
	h.waitFor("failed to load YAML: connection refused", "⟳ reconnecting…")

	res.mu.Lock()
	res.yamlErr, res.yaml = nil, "kind: ConfigMap\n"
	res.mu.Unlock()
	h.waitFor("kind: ConfigMap")
	h.waitGone("reconnecting")
}
