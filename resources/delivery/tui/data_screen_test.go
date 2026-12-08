package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func secretScreen(n *navT, d Deps) *screenT    { return SecretScreen(n, d, "web", "db") }
func configMapScreen(n *navT, d Deps) *screenT { return ConfigMapScreen(n, d, "web", "cfg") }

func testSecret() *domain.KeyData {
	return &domain.KeyData{Type: "Opaque", Entries: []domain.DataEntry{
		{Key: "password", Value: []byte("hunter2")},
		{Key: "user", Value: []byte("admin")},
	}}
}

func TestSecretScreenMaskedUntilRevealed(t *testing.T) {

	deps, _, _, data, _ := testDeps()
	data.secret = testSecret()

	h := newHarness(t, deps)
	h.push(secretScreen)

	s := h.waitFor("Secret: db (Opaque)", "password", "user", secretMask, "7B", "Enter to reveal, c to copy without revealing")
	if containsAny(s, []string{"hunter2", "admin"}) {
		t.Fatalf("secret values visible before revealing:\n%s", s)
	}

	// Enter reveals the selected key only.
	h.key(tcell.KeyEnter)
	s = h.waitFor("hunter2", "· 1 revealed", "Value: password")
	if containsAny(s, []string{"admin"}) {
		t.Errorf("revealing one key showed another:\n%s", s)
	}

	h.key(tcell.KeyEnter)
	h.waitGone("hunter2", "revealed")

	// x reveals all, then hides all.
	h.rune('x')
	h.waitFor("hunter2", "admin", "· 2 revealed")
	h.rune('x')
	h.waitGone("hunter2", "admin", "revealed")

	h.key(tcell.KeyDown)
	h.waitFor("Value: user")
}

func TestSecretScreenStates(t *testing.T) {

	tests := []struct {
		name   string
		secret *domain.KeyData
		err    error
		want   string
	}{
		{"load error", nil, errors.New("secrets \"db\" is forbidden"), `failed to load secret: secrets "db" is forbidden`},
		{"no data", &domain.KeyData{Type: "Opaque"}, nil, "secret has no data"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			deps, _, _, data, _ := testDeps()
			data.secret, data.err = tt.secret, tt.err

			h := newHarness(t, deps)
			h.push(secretScreen)
			h.waitFor(tt.want)
		})
	}
}

func TestSecretScreenRefreshFailureKeepsValues(t *testing.T) {

	deps, _, _, data, _ := testDeps()
	data.secret = testSecret()

	h := newHarness(t, deps)
	h.push(secretScreen)
	h.waitFor("password")

	data.setErr(errors.New("connection refused"))
	h.rune('r')

	// The values stay on screen, marked stale.
	h.waitFor("Secret: db (Opaque) (refresh failed: connection refused)", "password", "user")

	// The marker survives re-renders (revealing a value) until a refresh succeeds.
	h.key(tcell.KeyEnter)
	h.waitFor("Secret: db (Opaque) · 1 revealed (refresh failed: connection refused)", "hunter2")

	data.setErr(nil)
	h.rune('r')
	h.waitFor("Secret: db (Opaque) · 1 revealed ")
	h.waitGone("(refresh failed")
}

func TestConfigMapScreenSaysWhenItWasDeleted(t *testing.T) {

	deps, _, _, data, _ := testDeps()
	data.configMap = &domain.KeyData{Entries: []domain.DataEntry{{Key: "big", Value: []byte("value")}}}

	h := newHarness(t, deps)
	scr := h.push(func(n *navT, d Deps) *screenT { return ConfigMapScreen(n, d, "web", "big-value") })
	h.waitFor("big")

	data.setErr(fmt.Errorf("failed to get configmap: %w", apierrors.NewNotFound(schema.GroupResource{Resource: "configmaps"}, "big-value")))
	h.rune('r')

	// The last values stay, marked deleted, with the notice and never a generic refresh failure.
	h.waitFor("ConfigMap: big-value (deleted: showing the last copy)", "big", "⚠ configmap/big-value was deleted")
	h.waitGone("was deleted")
	if s := h.text(); strings.Contains(s, "refresh failed") {
		t.Errorf("a generic refresh failure after the deleted notice:\n%s", s)
	}

	// Automatic polls don't repeat the notice.
	h.ui(func() { scr.Refresh(false) })
	h.settle()
	if s := h.text(); strings.Contains(s, "was deleted") {
		t.Errorf("a poll repeated the deleted notice:\n%s", s)
	}

	// Each r answers with the same notice, not "refresh failed".
	h.rune('r')
	h.waitFor("⚠ configmap/big-value was deleted", "ConfigMap: big-value (deleted: showing the last copy)")
	h.waitGone("was deleted")
	if s := h.text(); strings.Contains(s, "refresh failed") {
		t.Errorf("r on a deleted object gave a generic refresh failure:\n%s", s)
	}
}

func TestSecretScreenTakesKeysWhenItsDataGoes(t *testing.T) {

	deps, _, _, data, _ := testDeps()
	data.secret = &domain.KeyData{Type: "Opaque", Entries: []domain.DataEntry{
		{Key: "a", Value: []byte("1")}, {Key: "b", Value: []byte("2")}, {Key: "c", Value: []byte("3")},
	}}

	h := newHarness(t, deps)
	h.push(baseScreen)
	h.push(secretScreen)
	h.waitFor("Value: a")
	h.key(tcell.KeyDown)
	h.key(tcell.KeyDown)
	h.waitFor("Value: c")

	// The Secret loses its keys while the third is selected: ↓ on the message must not freeze the UI.
	data.mu.Lock()
	data.secret = &domain.KeyData{Type: "Opaque"}
	data.mu.Unlock()
	h.rune('r')
	h.waitFor("secret has no data")
	h.key(tcell.KeyDown)
	h.key(tcell.KeyEsc)
	h.waitTop("base")
}

func TestSecretScreenCopyWithoutClipboardTool(t *testing.T) {

	t.Setenv("PATH", t.TempDir()) // never touch the real clipboard

	deps, _, _, data, _ := testDeps()
	data.secret = testSecret()

	h := newHarness(t, deps)
	h.push(secretScreen)
	h.waitFor("password")

	h.rune('c')
	h.waitFor("⚠ copy failed: no clipboard tool found")
}

func TestConfigMapScreen(t *testing.T) {

	deps, _, _, data, _ := testDeps()
	data.configMap = &domain.KeyData{Entries: []domain.DataEntry{
		{Key: "app.conf", Value: []byte("mode=prod\nworkers=4")},
		{Key: "logo.png", Value: []byte{0x89, 'P', 0}},
	}}

	h := newHarness(t, deps)
	h.push(configMapScreen)

	// ConfigMaps are visible by default: the table previews the first line, the pane shows it all.
	s := h.waitFor("ConfigMap: cfg ", "mode=prod…", "workers=4", "binary data")
	if containsAny(s, []string{secretMask, "revealed"}) {
		t.Errorf("ConfigMap values should not be masked:\n%s", s)
	}

	h.key(tcell.KeyDown)
	h.waitFor("Value: logo.png", "binary data (3 bytes): c copies the raw bytes")

	// They can still be hidden.
	h.rune('x')
	h.waitGone("mode=prod")
}

func TestValuesScreenReconnectsAfterAFailedRefresh(t *testing.T) {

	fastReloads(t)
	deps, _, _, data, _ := testDeps()
	data.configMap = &domain.KeyData{Entries: []domain.DataEntry{{Key: "greeting", Value: []byte("hello")}}}

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return ConfigMapScreen(n, d, "qa-shop", "app-config") })
	h.waitFor("greeting")

	data.setErr(errors.New("dial tcp 127.0.0.1:63876: connect: connection refused"))
	h.rune('r')
	h.waitFor("⟳ reconnecting…", "(refresh failed: dial tcp", "greeting")

	// Back: it refreshes on its own and the markers go.
	data.mu.Lock()
	data.err, data.configMap = nil, &domain.KeyData{Entries: []domain.DataEntry{{Key: "farewell", Value: []byte("bye")}}}
	data.mu.Unlock()
	h.waitFor("farewell")
	h.waitGone("reconnecting", "refresh failed")
}

func TestSecretScreenFilterNeverRevealsWhileTyping(t *testing.T) {

	deps, _, _, data, _ := testDeps()
	data.secret = &domain.KeyData{Type: "Opaque", Entries: []domain.DataEntry{
		{Key: "api-token", Value: []byte("QA-CANARY")},
		{Key: "binary-blob", Value: []byte("blob-value")},
		{Key: "user", Value: []byte("admin")},
	}}

	h := newHarness(t, deps)
	h.push(func(*navT, Deps) *screenT { return &screenT{Name: "root", View: tview.NewBox()} })
	h.push(secretScreen)
	h.waitFor("api-token", "binary-blob", "Value: api-token")

	// / narrows the keys; typed letters and Enter go to the box, so nothing is revealed or copied.
	h.rune('/')
	h.waitFor("Filter:")
	h.typing("binary")
	h.key(tcell.KeyEnter)
	s := h.waitFor("(1 of 3) /binary", "binary-blob", "Value: binary-blob")
	h.waitGone("Filter:", "api-token")
	if containsAny(s, []string{"QA-CANARY", "blob-value", "revealed"}) {
		t.Fatalf("filtering revealed a value:\n%s", s)
	}

	// Back on the list, Enter reveals the listed key; x reveals only the keys listed.
	h.key(tcell.KeyEnter)
	h.waitFor("blob-value", "· 1 revealed")
	h.key(tcell.KeyEnter)
	h.waitGone("blob-value")
	h.rune('x')
	h.waitFor("blob-value", "· 1 revealed")
	h.rune('x')
	h.waitGone("revealed")

	// No key matches: nothing to reveal or copy.
	h.rune('/')
	h.typing("zz")
	h.key(tcell.KeyEnter)
	h.waitFor("(0 of 3)")
	h.key(tcell.KeyEnter)
	h.rune('x')
	h.settle()
	if s := h.text(); containsAny(s, []string{"revealed", "QA-CANARY", "blob-value", "admin"}) {
		t.Fatalf("revealed with nothing listed:\n%s", s)
	}

	// Esc clears the filter and stays; a second Esc goes back.
	h.key(tcell.KeyEsc)
	h.waitFor("api-token", "binary-blob", "user")
	h.waitGone("of 3)")
	h.key(tcell.KeyEsc)
	h.waitTop("root")
}

func manyKeys(n int) *domain.KeyData {
	kd := &domain.KeyData{Type: fmt.Sprintf("%d keys", n)}
	for i := 1; i <= n; i++ {
		kd.Entries = append(kd.Entries, domain.DataEntry{Key: fmt.Sprintf("KEY_%03d", i), Value: []byte("v")})
	}
	return kd
}

func TestValuesScreenOpensAtTheSelectedFirstKey(t *testing.T) {

	deps, _, _, data, _ := testDeps()
	data.setErr(errors.New("connection refused"))

	h := newHarness(t, deps)
	h.push(secretScreen)
	h.waitFor("connection refused")

	// The keys arrive after a one-row message was drawn: the list starts at the selected first key.
	data.mu.Lock()
	data.err, data.secret = nil, manyKeys(200)
	data.mu.Unlock()
	h.rune('r')
	s := h.waitFor("KEY_001", "Value: KEY_001")
	if strings.Contains(s, "KEY_200") {
		t.Fatalf("the list opened at its end while KEY_001 is selected:\n%s", s)
	}
}

func TestValuesScreenKeepsTheSelectionInViewWhenKeysAreAdded(t *testing.T) {

	deps, _, _, data, _ := testDeps()
	data.secret = manyKeys(3)

	h := newHarness(t, deps)
	h.push(secretScreen)
	h.waitFor("KEY_003", "Value: KEY_001")

	// A refresh that adds keys keeps KEY_001 selected and on screen.
	data.mu.Lock()
	data.secret = manyKeys(200)
	data.mu.Unlock()
	h.rune('r')
	s := h.waitFor("(200 keys)", "KEY_001", "Value: KEY_001")
	if strings.Contains(s, "KEY_200") {
		t.Fatalf("the list jumped to its end while KEY_001 is selected:\n%s", s)
	}
}
