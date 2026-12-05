package tui

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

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
