package tui

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestHighlight(t *testing.T) {
	for _, c := range []struct{ s, want, out string }{
		{"GET /Timeout and timeout", "timeout", "GET /[::r]Timeout[::-] and [::r]timeout[::-]"},
		{"no match [here]", "zzz", "no match [here[]"},
		{"[a] x", "x", "[a[] [::r]x[::-]"},
		{"İstanbul x", "x", "İstanbul x"}, // lowercasing changes the length: shown plain
	} {
		if got := highlight(c.s, c.want); got != c.out {
			t.Errorf("highlight(%q, %q) = %q, want %q", c.s, c.want, got, c.out)
		}
	}
}

func TestNewLogLine(t *testing.T) {

	l := newLogLine("2026-12-11T10:00:01.123456789Z \x1b[31mERROR\x1b[0m down\r\n", true)
	if l.stamp != "2026-12-11T10:00:01.123456789Z" || l.plain != "ERROR down" || !strings.Contains(l.text, "ERROR") {
		t.Errorf("stamped line = %+v", l)
	}

	// Not a timestamp, or not asked for: all text.
	for _, raw := range []string{"hello world", "nospace"} {
		if l := newLogLine(raw, true); l.stamp != "" || l.plain != raw {
			t.Errorf("newLogLine(%q) = %+v, want no stamp", raw, l)
		}
	}
	if l := newLogLine("2026-12-11T10:00:01Z x", false); l.stamp != "" {
		t.Errorf("unstamped stream split a stamp: %+v", l)
	}
}

func TestLogPaneKeepsTheLastLines(t *testing.T) {

	p := newLogPane(func(tview.Primitive) {}, func() {})
	p.reset("waiting")

	var lines []logLine
	for i := range logMaxLines + 5 {
		lines = append(lines, logLine{text: fmt.Sprint("line ", i), plain: fmt.Sprint("line ", i)})
	}
	p.add(lines[:5])
	p.note("", "", "— note —")
	p.setFilter("line 1")
	p.add(lines[5:])

	// The 6 oldest entries go: lines 0 to 4 and the note.
	if len(p.lines) != logMaxLines || p.dropped != 5 || p.received != logMaxLines+5 {
		t.Errorf("kept %d, dropped %d, received %d; want %d kept, 5 dropped", len(p.lines), p.dropped, p.received, logMaxLines)
	}

	// line 10..19, 100..199, 1000..1999 and 10000..10004; line 1 was dropped.
	if want := 10 + 100 + 1000 + 5; p.matched != want {
		t.Errorf("matched = %d, want %d", p.matched, want)
	}
	if got := p.filterTitle(false); !strings.Contains(got, fmt.Sprintf("(%d of %d)", 1115, logMaxLines)) {
		t.Errorf("filter title = %q", got)
	}

	// Empty adds change nothing; a filter set again is a no-op.
	p.add(nil)
	p.setFilter("line 1")
	if got := len(p.shown()); got != 1115 {
		t.Errorf("shown %d lines, want 1115", got)
	}
}

func TestPodLogsFilterAndSave(t *testing.T) {

	now := logNow
	logNow = func() time.Time { return time.Date(2026, 12, 11, 10, 3, 5, 0, time.UTC) }
	t.Cleanup(func() { logNow = now })

	deps, _, logs, _, _ := testDeps()
	logs.containers = []domain.Container{{Name: "app", Default: true}, {Name: "sidecar"}}
	logs.stream = func(o domain.LogOptions) (io.ReadCloser, error) {
		return openLog("2026-12-11T10:00:01Z ok\n2026-12-11T10:00:02Z \x1b[31mERROR\x1b[0m db down\n"), nil
	}

	h := newHarness(t, deps)
	h.push(logsScreen)
	h.waitFor("ERROR db down", "Logs: web-0 › app")

	h.rune('/')
	h.typing("error")
	h.key(tcell.KeyEnter)
	h.waitFor("/error (1 of 2)")
	h.waitGone(" ok ")

	h.rune('t')
	h.waitFor("2026-12-11T10:00:02Z ERROR db down")

	h.rune('S')
	h.waitFor("Save logs", "1 lines matching /error", "web-0-app-20261211-100305.log")

	dir := t.TempDir()
	path := filepath.Join(dir, "out.log")
	if err := os.WriteFile(path, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// An existing file asks first; a second Enter replaces it.
	setField(h, path)
	h.key(tcell.KeyEnter)
	h.waitFor("out.log exists: Enter again replaces it")
	if got, _ := os.ReadFile(path); string(got) != "old\n" {
		t.Errorf("replaced without asking: %q", got)
	}
	h.key(tcell.KeyEnter)
	h.waitFor("✓ saved 1 lines to " + cutMiddle(path, savedPathWidth))
	if got, _ := os.ReadFile(path); string(got) != "2026-12-11T10:00:02Z ERROR db down\n" {
		t.Errorf("saved %q", got)
	}

	// Esc clears the filter before going back.
	h.key(tcell.KeyEscape)
	h.waitFor(" ok")
	h.waitGone("/error")
	h.waitTop("logs web-0")
}

func TestSaveLogsErrors(t *testing.T) {

	home := homeDir
	t.Cleanup(func() { homeDir = home })

	deps, _, logs, _, _ := testDeps()
	logs.containers = []domain.Container{{Name: "app", Default: true}}
	logs.stream = func(domain.LogOptions) (io.ReadCloser, error) { return openLog("hello\n"), nil }

	h := newHarness(t, deps)
	h.push(logsScreen)
	h.waitFor("hello")

	h.rune('S')
	h.waitFor("Save logs", "1 lines as shown, without colours")

	setField(h, "  ")
	h.key(tcell.KeyEnter)
	h.waitFor("⚠ type a file name")

	// Typing again clears the reason.
	setField(h, filepath.Join(t.TempDir(), "missing", "dir", "x.log"))
	h.waitGone("type a file name")
	h.key(tcell.KeyEnter)
	h.waitFor("⚠ open ")

	// From the Save button too: the reason shows and focus is back in the file name, so typing fixes it.
	setField(h, "  ")
	h.key(tcell.KeyTab)
	h.key(tcell.KeyTab)
	h.waitFor("▸ Save ◂")
	h.key(tcell.KeyEnter)
	h.waitFor("⚠ type a file name")
	h.waitGone("▸ Save ◂")
	h.typing("y")
	h.waitGone("type a file name")

	h.ui(func() { homeDir = func() (string, error) { return "", errors.New("$HOME is not defined") } })
	setField(h, "~/x.log")
	h.key(tcell.KeyEnter)
	h.waitFor("⚠ no home directory for ~: $HOME is not defined")

	h.key(tcell.KeyEscape)
	h.waitGone("Save logs")
}

func TestSaveLogsNothingToSave(t *testing.T) {

	deps, _, logs, _, _ := testDeps()
	logs.containers = []domain.Container{{Name: "app", Default: true}}
	logs.stream = func(domain.LogOptions) (io.ReadCloser, error) { return openLog("hello\n"), nil }

	h := newHarness(t, deps)
	h.push(logsScreen)
	h.waitFor("hello")

	h.rune('/')
	h.typing("nothing")
	h.key(tcell.KeyEnter)
	h.waitFor("(0 of 1)")

	h.rune('S')
	h.waitFor("⚠ no log lines to save")
}

func TestSaveLogsSaysWhatWasDropped(t *testing.T) {

	deps, _, _, _, _ := testDeps()
	h := newHarness(t, deps)

	p := newLogPane(h.nav.SetFocus, func() {})
	h.ui(func() {
		p.add([]logLine{{plain: "kept"}})
		p.dropped = 42
		openSaveLogs(h.nav, deps, "", p, "x.log")
	})
	h.waitFor("1 lines as shown", fmt.Sprintf("The first 42 lines aren't kept: k8ui holds the last %d.", logMaxLines))
}

func TestExpandHome(t *testing.T) {

	home := homeDir
	t.Cleanup(func() { homeDir = home })
	homeDir = func() (string, error) { return filepath.Join("base", "me"), nil }

	for in, want := range map[string]string{
		"~":                      filepath.Join("base", "me"),
		"~/logs/a.log":           filepath.Join("base", "me", "logs", "a.log"),
		"a.log":                  "a.log",
		"~other/a.log":           "~other/a.log",
		filepath.Join("x", "~y"): filepath.Join("x", "~y"),
	} {
		if got, err := expandHome(in); err != nil || got != want {
			t.Errorf("expandHome(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestLogFileName(t *testing.T) {

	now := logNow
	t.Cleanup(func() { logNow = now })
	logNow = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

	if got := logFileName(`a/b\c:d`); got != "a-b-c-d-20260102-030405.log" {
		t.Errorf("logFileName = %q", got)
	}
}

func TestLogTitleFitsItsWidth(t *testing.T) {

	p := newLogPane(func(tview.Primitive) {}, func() {})
	p.filter, p.matched, p.received = "timeout", 28, 154
	modes := []string{"2 pods", "[good]following[-]", "timestamps"}

	for _, c := range []struct {
		width int
		want  string
	}{
		{0, " Logs: deployment/talker · 2 pods · following · timestamps · /timeout (28 of 154) "},
		{200, " Logs: deployment/talker · 2 pods · following · timestamps · /timeout (28 of 154) "},
		{80, " deployment/talker · 2 pods · following · timestamps · /timeout (28 of 154) "},
		{76, " deployment/talker · 2 pods · following · timestamps · /timeout 28/154 "},
		{68, " deplo…talker · 2 pods · following · timestamps · /timeout 28/154 "},
	} {
		p.head, p.modes = "deployment/talker", modes
		p.fitTitle(c.width)
		got := stripTags(p.view.GetTitle())
		if got != c.want {
			t.Errorf("width %d: title %q, want %q", c.width, got, c.want)
		}
		if c.width > 0 && len([]rune(got)) > c.width-2 {
			t.Errorf("width %d: title %q is %d wide", c.width, got, len([]rune(got)))
		}
	}
}

// stripTags drops tview's colour tags.
func stripTags(s string) string {
	for _, tag := range []string{"[accent]", "[good]", "[-]"} {
		s = strings.ReplaceAll(s, tag, "")
	}
	return s
}
