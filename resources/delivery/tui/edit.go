package tui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
	"sigs.k8s.io/yaml"
)

// Editing an object works like kubectl edit: the YAML opens in your editor, and saving and quitting
// continues. k8ui then checks the edit on the server (a dry run), shows the diff, and saves it once you
// confirm. Most refusals reopen the editor with the reason on top and your edit intact.

// diffShown is how many changed lines the save dialog shows before "and N more".
const diffShown = 12

// noteMark starts the comment k8ui puts on top of the file when it reopens the editor.
const noteMark = "# k8ui: "

// runEditor edits the file at path in the user's editor; tests replace it.
var runEditor = editFile

// editFile runs $KUBE_EDITOR, else $EDITOR, else vi (notepad on Windows) on path, on the real terminal.
func editFile(path string) error {

	args := editorCommand()
	cmd := exec.Command(args[0], append(args[1:], path)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr

	return cmd.Run()
}

// editorCommand returns the editor to run, split into words (e.g. "code --wait").
func editorCommand() []string {

	for _, env := range []string{"KUBE_EDITOR", "EDITOR"} {
		if args := strings.Fields(os.Getenv(env)); len(args) > 0 {
			return args
		}
	}

	if runtime.GOOS == "windows" {
		return []string{"notepad"}
	}
	return []string{"vi"}
}

// editSession is one object being edited (UI goroutine only).
type editSession struct {
	n         *nav.Navigator
	d         Deps
	kind      domain.Kind
	namespace string
	name      string
	ref       string // e.g. "deployment/api"
	original  string // the YAML the edit started from
	done      func() // after a save
}

// editObject opens the object in the editor; for a Secret it first says its values will be visible.
func editObject(n *nav.Navigator, d Deps, kind domain.Kind, namespace, name string, done func()) {

	e := &editSession{n: n, d: d, kind: kind, namespace: namespace, name: name, ref: objectRef(kind, name), done: done}

	if kind != domain.KindSecret {
		e.start()
		return
	}

	showConfirm(n, d, confirmation{
		title:     "Edit " + e.ref,
		namespace: namespace,
		details: []string{
			"Its values will be visible in your editor, base64-encoded as stored.",
			"The temporary file only you can read is deleted afterwards.",
		},
		verb: "Edit",
		run:  e.start,
	})
}

// start fetches the object fresh, so the edit starts from the latest version, and opens the editor.
func (e *editSession) start() {

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()

		text, err := e.d.Actions.EditYAML(ctx, e.kind, e.namespace, e.name)

		e.n.Queue(func() {
			if err != nil {
				e.n.Notify("[bad]✗ " + tview.Escape(err.Error()) + "[-]")
				return
			}
			e.original = text
			e.open(text, "")
		})
	}()
}

// open hands text to the editor, with note (why it's back, if it is) as a comment on top, then checks
// what comes back.
func (e *editSession) open(text, note string) {

	edited, err := e.edit(noteComment(note) + text)
	if err != nil {
		e.n.Notify("[bad]✗ couldn't run your editor: " + tview.Escape(shorten(err.Error(), 90)+editorHint(err)) + "[-]")
		return
	}
	edited = stripNote(edited)

	switch {
	case strings.TrimSpace(edited) == "":
		e.n.Notify("[muted]edit of " + tview.Escape(e.ref) + " cancelled[-]")
	case edited == text && note != "":
		e.n.Notify("[muted]edit of " + tview.Escape(e.ref) + " cancelled: nothing saved[-]")
	case sameYAML(edited, e.original):
		e.n.Notify("[muted]no changes to " + tview.Escape(e.ref) + "[-]")
	default:
		e.check(edited)
	}
}

// sameYAML reports whether a and b hold the same data, as kubectl edit judges it: comments, spacing and key order don't count.
func sameYAML(a, b string) bool {
	if a == b {
		return true
	}
	var x, y any
	if yaml.Unmarshal([]byte(a), &x) != nil || yaml.Unmarshal([]byte(b), &y) != nil {
		return false // the server's check reports what's wrong
	}
	return reflect.DeepEqual(x, y)
}

// edit writes content to a private temporary file, runs the editor on it while k8ui steps aside, and
// returns what was saved. The file is deleted afterwards: it may hold Secret values.
func (e *editSession) edit(content string) (string, error) {

	f, err := os.CreateTemp("", "k8ui-edit-*.yaml") // only the user can read it (0600)
	if err != nil {
		return "", err
	}
	path := f.Name()
	defer func() { _ = os.Remove(path) }()

	_, err = f.WriteString(content)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}

	var runErr error
	if !e.n.Suspend(func() { runErr = runEditor(path) }) {
		return "", errors.New("couldn't hand over the terminal")
	}
	if runErr != nil {
		return "", runErr
	}

	b, err := os.ReadFile(path)
	return string(b), err
}

// check validates the edit on the server without saving it, then shows the diff to confirm.
func (e *editSession) check(edited string) {

	e.n.Notify("[warn]⟳ checking the edit of " + tview.Escape(e.ref) + "…[-]")

	e.apply(edited, true, func() {
		e.n.Notify("") // checked: the dialog takes over
		showConfirm(e.n, e.d, confirmation{
			title:     "Save " + e.ref,
			namespace: e.namespace,
			details:   diffDetails(e.original, edited),
			verb:      "Save",
			run:       func() { e.save(edited) },
		})
	})
}

// save saves the edit for real.
func (e *editSession) save(edited string) {

	e.apply(edited, false, func() {
		e.n.Notify("[good]✓ saved " + tview.Escape(e.ref) + "[-]")
		if e.done != nil {
			e.done()
		}
	})
}

// apply sends the edit (a dry run, or for real) and calls ok if it was accepted. A conflict reopens the
// editor on the latest version; no permission or a deleted object ends the edit; any other refusal reopens it on the edit, with the reason on top.
func (e *editSession) apply(edited string, dryRun bool, ok func()) {

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()

		err := e.d.Actions.ApplyYAML(ctx, e.kind, e.namespace, e.name, edited, dryRun)

		e.n.Queue(func() {
			switch {
			case errors.Is(err, domain.ErrConflict):
				e.conflict(edited)
			case errors.Is(err, domain.ErrCantEdit):
				e.n.Notify("[bad]✗ " + tview.Escape(err.Error()) + ": nothing saved[-]")
			case err != nil:
				e.open(edited, "your edit couldn't be saved:\n"+err.Error())
			default:
				ok()
			}
		})
	}()
}

// conflict reopens the editor on the latest version, with the edit's changes listed on top to redo.
func (e *editSession) conflict(edited string) {

	changes := diffLines(e.original, edited)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()

		latest, err := e.d.Actions.EditYAML(ctx, e.kind, e.namespace, e.name)

		e.n.Queue(func() {
			if err != nil {
				e.n.Notify("[bad]✗ " + tview.Escape(e.ref) + " changed since you opened it, and reloading it failed: " + tview.Escape(err.Error()) + "[-]")
				return
			}

			var note strings.Builder
			note.WriteString(e.ref + " changed since you opened it, so your edit wasn't saved.\n")
			note.WriteString("Below is the latest version. Your changes were:\n")
			for _, l := range changes {
				note.WriteString(string(l.op) + " " + l.text + "\n")
			}

			e.original = latest
			e.open(latest, note.String())
		})
	}()
}

// noteComment turns note into the comment block put on top of the file ("" for none).
func noteComment(note string) string {

	if note == "" {
		return ""
	}

	var b strings.Builder
	for i, line := range strings.Split(strings.TrimRight(note, "\n"), "\n") {
		if i == 0 {
			b.WriteString(noteMark + line + "\n")
		} else {
			b.WriteString("#   " + line + "\n")
		}
	}
	b.WriteString("# Save to try again, or quit without saving to cancel. This comment is ignored.\n#\n")

	return b.String()
}

// stripNote removes k8ui's comment block from the top of an edited file.
func stripNote(text string) string {

	if !strings.HasPrefix(text, noteMark) {
		return text
	}

	lines := strings.SplitAfter(text, "\n")
	i := 0
	for i < len(lines) && strings.HasPrefix(lines[i], "#") {
		i++
	}

	return strings.Join(lines[i:], "")
}

// diffLine is one line of a diff: ' ' unchanged, '-' removed, '+' added.
type diffLine struct {
	op   byte
	text string
}

// diffLines returns the lines that differ between a and b, in order.
func diffLines(a, b string) []diffLine {

	var out []diffLine
	for _, l := range lineDiff(a, b) {
		if l.op != ' ' {
			out = append(out, l)
		}
	}

	return out
}

// lineDiff compares a and b line by line (longest common subsequence), returning every line.
func lineDiff(a, b string) []diffLine {

	x := strings.Split(strings.TrimRight(a, "\n"), "\n")
	y := strings.Split(strings.TrimRight(b, "\n"), "\n")

	// Skip the common start and end: edits are usually small, which keeps the table below small too.
	pre := 0
	for pre < len(x) && pre < len(y) && x[pre] == y[pre] {
		pre++
	}
	suf := 0
	for suf < len(x)-pre && suf < len(y)-pre && x[len(x)-1-suf] == y[len(y)-1-suf] {
		suf++
	}
	mx, my := x[pre:len(x)-suf], y[pre:len(y)-suf]

	// lcs[i][j] is the longest common subsequence of mx[i:] and my[j:].
	lcs := make([][]int32, len(mx)+1)
	for i := range lcs {
		lcs[i] = make([]int32, len(my)+1)
	}
	for i := len(mx) - 1; i >= 0; i-- {
		for j := len(my) - 1; j >= 0; j-- {
			if mx[i] == my[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}

	var out []diffLine
	for _, l := range x[:pre] {
		out = append(out, diffLine{' ', l})
	}
	i, j := 0, 0
	for i < len(mx) || j < len(my) {
		switch {
		case i < len(mx) && j < len(my) && mx[i] == my[j]:
			out = append(out, diffLine{' ', mx[i]})
			i, j = i+1, j+1
		case i < len(mx) && (j == len(my) || lcs[i+1][j] >= lcs[i][j+1]):
			out = append(out, diffLine{'-', mx[i]}) // removals before additions, as in diff
			i++
		default:
			out = append(out, diffLine{'+', my[j]})
			j++
		}
	}
	for _, l := range x[len(x)-suf:] {
		out = append(out, diffLine{' ', l})
	}

	return out
}

// diffDetails renders the diff for the save dialog: each run of changes, after the line above it for
// context, coloured; at most diffShown changed lines.
func diffDetails(a, b string) []string {

	all := lineDiff(a, b)

	var out []string
	shown, total := 0, 0
	for i, l := range all {

		if l.op == ' ' {
			continue
		}
		total++
		if shown == diffShown {
			continue
		}

		// The line above a run of changes says where it is.
		if i > 0 && all[i-1].op == ' ' {
			if len(out) > 0 {
				out = append(out, "[muted]…[-]")
			}
			out = append(out, "[muted]  "+tview.Escape(all[i-1].text)+"[-]")
		}

		color := "good"
		if l.op == '-' {
			color = "bad"
		}
		out = append(out, "["+color+"]"+string(l.op)+" "+tview.Escape(l.text)+"[-]")
		shown++
	}

	if total > shown {
		out = append(out, fmt.Sprintf("[muted]… and %d more changed lines[-]", total-shown))
	}

	return out
}

// editorHint says how to pick an editor when err shows the editor couldn't be started at all (not found, not runnable).
func editorHint(err error) string {
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return " · set $KUBE_EDITOR or $EDITOR to one you have"
	}
	return ""
}
