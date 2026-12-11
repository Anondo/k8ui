package tui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
)

const deployYAML = "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: api\nspec:\n  replicas: 2\n"

// fakeEditor replaces the editor: each run gets the next edit, which turns the file's content into what
// is "saved". It returns what each run was shown.
func fakeEditor(t *testing.T, edits ...func(string) string) func() []string {

	t.Helper()

	var mu sync.Mutex
	var seen []string
	saved := runEditor
	runEditor = func(path string) error {
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// It may hold Secret values: only the user can read it, and it's gone afterwards.
		if info, err := os.Stat(path); err == nil && runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Errorf("the temp file is %v, want -rw-------", info.Mode().Perm())
		}
		t.Cleanup(func() {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Errorf("the temp file %s is still there", path)
			}
		})
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, string(b))
		if len(seen) > len(edits) {
			t.Errorf("the editor opened %d times, want %d", len(seen), len(edits))
			return nil
		}
		return os.WriteFile(path, []byte(edits[len(seen)-1](string(b))), 0o600)
	}
	t.Cleanup(func() { runEditor = saved })

	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

// replace returns an edit replacing old with new.
func replace(old, new string) func(string) string {
	return func(s string) string { return strings.Replace(s, old, new, 1) }
}

// replaceLast returns an edit replacing the last old with new (past any note on top that quotes it).
func replaceLast(old, new string) func(string) string {
	return func(s string) string {
		i := strings.LastIndex(s, old)
		if i < 0 {
			return s
		}
		return s[:i] + new + s[i+len(old):]
	}
}

// unchanged is an edit that quits without saving.
func unchanged(s string) string { return s }

// yamlHarness opens the YAML screen of deployment/api with actions on.
func yamlHarness(t *testing.T, act *fakeActions) (*harness, *fakeResources) {

	t.Helper()

	deps, res, _, _, _ := testDeps()
	deps.Actions, deps.Context = act, "prod-cluster"
	res.yaml = deployYAML

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return YAMLScreen(n, d, domain.NamespacedKinds[1], "web", "api") })
	h.waitFor("replicas", "e         Edit")

	return h, res
}

func TestEditAndSave(t *testing.T) {

	act := &fakeActions{yamls: []string{deployYAML}}
	h, res := yamlHarness(t, act)
	seen := fakeEditor(t, replace("replicas: 2", "replicas: 3"))
	loads := len(res.yamlRedacts())

	// e opens the fresh YAML in the editor; after it, the edit is checked and the diff shown.
	h.rune('e')
	h.waitFor("Save deployment/api?", "Context    prod-cluster", "Namespace  web",
		"  spec:", "-   replicas: 2", "+   replicas: 3", "y confirms")
	if got := seen(); len(got) != 1 || got[0] != deployYAML {
		t.Errorf("the editor was shown %q, want the fresh YAML", got)
	}
	if s := h.text(); strings.Contains(s, "checking the edit") {
		t.Errorf("the check passed, but the title still says it's checking:\n%s", s)
	}

	// y saves it, after the dry run, and the YAML screen reloads.
	h.rune('y')
	h.waitFor("✓ saved deployment/api")
	edited := strings.Replace(deployYAML, "replicas: 2", "replicas: 3", 1)
	if got := act.applies(); len(got) != 2 || got[0] != "dry-run: "+edited || got[1] != "save: "+edited {
		t.Errorf("applies = %q, want a dry run then the save", got)
	}
	h.eventually("YAML reloaded", func() bool { return len(res.yamlRedacts()) > loads })
}

func TestEditDiffDefaultsToCancel(t *testing.T) {

	act := &fakeActions{yamls: []string{deployYAML}}
	h, _ := yamlHarness(t, act)
	fakeEditor(t, replace("replicas: 2", "replicas: 3"))

	h.rune('e')
	h.waitFor("Save deployment/api?")
	h.key(tcell.KeyEnter)
	h.waitGone("Save deployment/api?")
	h.settle()
	if got := act.applies(); len(got) != 1 {
		t.Errorf("applies = %q, want only the dry run", got)
	}
}

func TestEditWithoutChanges(t *testing.T) {

	for name, tc := range map[string]struct {
		edit func(string) string
		want string
	}{
		"unchanged": {unchanged, "no changes to deployment/api"},
		"emptied":   {func(string) string { return "\n" }, "edit of deployment/api cancelled"},
		// Like kubectl edit: a comment, trailing spaces or blank lines change nothing.
		"comment and spaces": {func(s string) string {
			return "# a comment by qa\n" + strings.Replace(s, "kind: Deployment", "kind: Deployment   ", 1) + "\n\n"
		}, "no changes to deployment/api"},
	} {
		t.Run(name, func(t *testing.T) {
			act := &fakeActions{yamls: []string{deployYAML}}
			h, _ := yamlHarness(t, act)
			fakeEditor(t, tc.edit)

			h.rune('e')
			h.waitFor(tc.want)
			if got := act.applies(); len(got) != 0 {
				t.Errorf("applies = %q, want none", got)
			}
		})
	}
}

func TestEditRejectedReopensWithTheReason(t *testing.T) {

	act := &fakeActions{yamls: []string{deployYAML}, applyErrs: []error{errors.New("spec.replicas: Invalid value: -1: must be >= 0")}}
	h, _ := yamlHarness(t, act)
	seen := fakeEditor(t,
		replace("replicas: 2", "replicas: -1"),
		replace("replicas: -1", "replicas: 4"))

	// The dry run refuses it: the editor comes back with the reason on top and the edit kept.
	h.rune('e')
	h.waitFor("Save deployment/api?", "+   replicas: 4")
	second := seen()[1]
	for _, want := range []string{"# k8ui: your edit couldn't be saved:", "#   spec.replicas: Invalid value: -1", "replicas: -1"} {
		if !strings.Contains(second, want) {
			t.Errorf("the reopened file lacks %q:\n%s", want, second)
		}
	}

	// The comment isn't part of what's saved.
	h.rune('y')
	h.waitFor("✓ saved deployment/api")
	if got := act.applies(); strings.Contains(got[len(got)-1], "k8ui") {
		t.Errorf("the note was saved: %q", got[len(got)-1])
	}
}

func TestEditRejectedThenAbandoned(t *testing.T) {

	act := &fakeActions{yamls: []string{deployYAML}, applyErrs: []error{errors.New("bad")}}
	h, _ := yamlHarness(t, act)
	fakeEditor(t, replace("replicas: 2", "replicas: x"), unchanged)

	h.rune('e')
	h.waitFor("edit of deployment/api cancelled: nothing saved")
}

// cantEditErr is a refusal matching domain.ErrCantEdit, as the edit use case returns one.
type cantEditErr string

func (e cantEditErr) Error() string        { return string(e) }
func (e cantEditErr) Is(target error) bool { return target == domain.ErrCantEdit }

func TestEditNotAllowedEndsWithTheReason(t *testing.T) {

	refused := cantEditErr("not allowed: you can't edit deployments in web")
	act := &fakeActions{yamls: []string{deployYAML}, applyErrs: []error{refused}}
	h, _ := yamlHarness(t, act)
	fakeEditor(t, replace("replicas: 2", "replicas: 3")) // opened once: no reopening

	h.rune('e')
	h.waitFor("✗ not allowed: you can't edit deployments in web: nothing saved")
}

func TestEditConflictReopensOnTheLatest(t *testing.T) {

	latest := strings.Replace(deployYAML, "spec:", "spec:\n  paused: true", 1)
	act := &fakeActions{
		yamls:     []string{deployYAML, latest},
		applyErrs: []error{nil, fmt.Errorf("deployment/api %w", domain.ErrConflict)},
	}
	h, _ := yamlHarness(t, act)
	seen := fakeEditor(t,
		replace("replicas: 2", "replicas: 3"),
		replaceLast("replicas: 2", "replicas: 5"))

	h.rune('e')
	h.waitFor("Save deployment/api?")
	h.rune('y')

	// Someone changed it meanwhile: the editor reopens on the latest version, listing the lost changes.
	h.waitFor("Save deployment/api?", "+   replicas: 5")
	second := seen()[1]
	for _, want := range []string{"# k8ui: deployment/api changed since you opened it", "#   +   replicas: 3", "paused: true"} {
		if !strings.Contains(second, want) {
			t.Errorf("the reopened file lacks %q:\n%s", want, second)
		}
	}

	// The diff is against the latest version: the other change is context, not one of yours.
	if s := h.text(); strings.Contains(s, "+   paused") || strings.Contains(s, "-   paused") {
		t.Errorf("the diff shows the other change as yours:\n%s", s)
	}
	h.rune('y')
	h.waitFor("✓ saved deployment/api")
}

func TestEditSecretWarnsFirst(t *testing.T) {

	deps, res, _, _, _ := testDeps()
	act := &fakeActions{yamls: []string{"kind: Secret\ndata:\n  password: c2VjcmV0\n"}}
	deps.Actions = act
	res.yaml = "kind: Secret\n"

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return YAMLScreen(n, d, domain.KindSecret, "web", "db") })
	h.waitFor("e         Edit")
	seen := fakeEditor(t, unchanged)

	// The values will be in the clear: it asks first, and Esc backs out.
	h.rune('e')
	h.waitFor("Edit secret/db?", "visible in your editor, base64-encoded")
	h.key(tcell.KeyEsc)
	h.waitGone("Edit secret/db?")
	h.settle()
	if got := seen(); len(got) != 0 {
		t.Fatalf("the editor opened without asking: %q", got)
	}

	h.rune('e')
	h.waitFor("Edit secret/db?")
	h.rune('y')
	h.waitFor("no changes to secret/db")
	if got := seen(); len(got) != 1 || !strings.Contains(got[0], "password: c2VjcmV0") {
		t.Errorf("the editor was shown %q, want the stored value", got)
	}
}

func TestEditFailures(t *testing.T) {

	// The object can't be read.
	act := &fakeActions{yamlErr: errors.New("not allowed: you can't read deployments in web")}
	h, _ := yamlHarness(t, act)
	h.rune('e')
	h.waitFor("✗ not allowed: you can't read deployments in web")

	// The editor doesn't run.
	act.mu.Lock()
	act.yamlErr, act.yamls = nil, []string{deployYAML}
	act.mu.Unlock()
	saved := runEditor
	runEditor = func(string) error { return errors.New(`exec: "nano": executable file not found in $PATH`) }
	t.Cleanup(func() { runEditor = saved })
	h.rune('e')
	h.waitFor(`✗ couldn't run your editor: exec: "nano": executable file not found`)
}

func TestEditorHint(t *testing.T) {

	missing := exec.Command(filepath.Join(t.TempDir(), "no-such-editor")).Run()
	notFound := exec.Command("k8ui-no-such-editor-on-path").Run()
	failed := exec.Command("sh", "-c", "exit 1").Run()

	for name, tc := range map[string]struct {
		err  error
		hint bool
	}{
		"path that doesn't exist": {missing, true},
		"not on $PATH":            {notFound, true},
		"editor exits with 1":     {failed, false},
	} {
		if got := editorHint(tc.err) != ""; got != tc.hint {
			t.Errorf("%s (%v): hint = %v, want %v", name, tc.err, got, tc.hint)
		}
	}
}

func TestMissingEditorSaysHowToSetOne(t *testing.T) {

	act := &fakeActions{yamls: []string{deployYAML}}
	h, _ := yamlHarness(t, act)

	saved := runEditor
	runEditor = func(string) error { return exec.Command("/nonexistent/editor").Run() }
	t.Cleanup(func() { runEditor = saved })

	h.rune('e')
	h.waitFor("✗ couldn't run your editor: ", "/nonexistent/editor", "set $KUBE_EDITOR or $EDITOR to one you have")
}

func TestEditFromAList(t *testing.T) {

	act := &fakeActions{yamls: []string{"kind: Pod\n"}}
	h, _ := actionsHarness(t, act)
	fakeEditor(t, unchanged)

	h.rune('a')
	h.waitFor("(e) Edit YAML…")
	h.rune('e')
	h.waitFor("no changes to pod/web-0")
}

func TestReadOnlyCantEdit(t *testing.T) {

	deps, res, _, _, _ := testDeps() // no Actions: --read-only
	res.yaml = deployYAML

	h := newHarness(t, deps)
	h.push(func(n *navT, d Deps) *screenT { return YAMLScreen(n, d, domain.NamespacedKinds[1], "web", "api") })
	if s := h.waitFor("replicas"); strings.Contains(s, "Edit") {
		t.Errorf("read-only Keys box offers editing:\n%s", s)
	}

	seen := fakeEditor(t)
	h.rune('e')
	h.settle()
	if got := seen(); len(got) != 0 {
		t.Errorf("the editor opened in read-only mode")
	}
}

func TestDiffDetails(t *testing.T) {

	a := "a\nb\nc\nd\ne\n"
	b := "a\nB\nc\nd\ne\nf\n"

	got := colourTag.ReplaceAllString(strings.Join(diffDetails(a, b), "\n"), "")
	want := "  a\n- b\n+ B\n…\n  e\n+ f"
	if got != want {
		t.Errorf("diffDetails:\n got %q\nwant %q", got, want)
	}

	// Long diffs are cut short.
	var long []string
	for i := 0; i < 20; i++ {
		long = append(long, fmt.Sprint(i))
	}
	got = strings.Join(diffDetails("", strings.Join(long, "\n")), "\n")
	if !strings.Contains(got, "… and 9 more changed lines") {
		t.Errorf("long diff: %q", got)
	}
}

func TestLineDiff(t *testing.T) {

	render := func(ls []diffLine) string {
		var b strings.Builder
		for _, l := range ls {
			b.WriteString(string(l.op) + l.text + ",")
		}
		return b.String()
	}

	for _, tc := range []struct{ a, b, want string }{
		{"x\ny\n", "x\ny\n", " x, y,"},
		{"x\ny\nz", "x\nz", " x,-y, z,"},
		{"x\nz", "x\ny\nz", " x,+y, z,"},
		{"k: 1\nm: 2\nn: 3", "k: 1\nm: 9\nn: 3\no: 4", " k: 1,-m: 2,+m: 9, n: 3,+o: 4,"},
	} {
		if got := render(lineDiff(tc.a, tc.b)); got != tc.want {
			t.Errorf("lineDiff(%q, %q) = %q, want %q", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestNoteRoundTrip(t *testing.T) {

	note := noteComment("first line\nsecond line")
	if !strings.HasPrefix(note, "# k8ui: first line\n#   second line\n") {
		t.Errorf("noteComment = %q", note)
	}
	if got := stripNote(note + deployYAML); got != deployYAML {
		t.Errorf("stripNote left %q", got)
	}

	// The user's own comments stay.
	own := "# mine\n" + deployYAML
	if got := stripNote(own); got != own {
		t.Errorf("stripNote removed the user's comment: %q", got)
	}
	if noteComment("") != "" {
		t.Error("no note should add nothing")
	}
}

func TestEditorCommand(t *testing.T) {

	t.Setenv("KUBE_EDITOR", "")
	t.Setenv("EDITOR", "")
	if got := editorCommand(); len(got) != 1 || (got[0] != "vi" && got[0] != "notepad") {
		t.Errorf("default editor = %q", got)
	}

	t.Setenv("EDITOR", "code --wait")
	if got := strings.Join(editorCommand(), " "); got != "code --wait" {
		t.Errorf("$EDITOR: %q", got)
	}

	// $KUBE_EDITOR wins, as with kubectl.
	t.Setenv("KUBE_EDITOR", "nano")
	if got := strings.Join(editorCommand(), " "); got != "nano" {
		t.Errorf("$KUBE_EDITOR: %q", got)
	}
}

func TestEditFile(t *testing.T) {

	path := t.TempDir() + "/x.yaml"
	if err := os.WriteFile(path, []byte("a: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// A real run of a real command: "true" leaves the file as it is (there's no "true" on Windows).
	if runtime.GOOS != "windows" {
		t.Setenv("KUBE_EDITOR", "true")
		if err := editFile(path); err != nil {
			t.Errorf("editFile() error = %v", err)
		}
	}

	t.Setenv("KUBE_EDITOR", "k8ui-no-such-editor")
	if err := editFile(path); err == nil {
		t.Error("a missing editor: want an error")
	}
}

func TestSameYAML(t *testing.T) {

	for name, tc := range map[string]struct {
		edited string
		same   bool
	}{
		"identical":       {deployYAML, true},
		"key order":       {"kind: Deployment\napiVersion: apps/v1\nspec:\n  replicas: 2\nmetadata:\n  name: api\n", true},
		"quoted the same": {strings.Replace(deployYAML, "name: api", `name: "api"`, 1), true},
		"a real change":   {strings.Replace(deployYAML, "replicas: 2", "replicas: 3", 1), false},
		"inline comment":  {strings.Replace(deployYAML, "name: api", "name: api # by qa", 1), true},
		"broken":          {deployYAML + "  bad: [\n", false},
	} {
		if got := sameYAML(tc.edited, deployYAML); got != tc.same {
			t.Errorf("%s: sameYAML = %v, want %v", name, got, tc.same)
		}
	}
}
