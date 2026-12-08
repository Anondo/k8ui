package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	rtui "github.com/Anondo/k8ui/resources/delivery/tui"
)

func TestShorten(t *testing.T) {

	tests := []struct {
		in   string
		max  int
		want string
	}{
		{"short", 10, "short"},
		{"exactly10!", 10, "exactly10!"},
		{"this is too long", 8, "this is…"},
		{"héllo wörld", 6, "héllo…"}, // counts runes, not bytes
	}

	for _, tt := range tests {
		got := shorten(tt.in, tt.max)
		if got != tt.want {
			t.Errorf("shorten(%q, %d) = %q, want %q", tt.in, tt.max, got, tt.want)
		}
		if n := len([]rune(got)); n > tt.max {
			t.Errorf("shorten(%q, %d) has %d runes", tt.in, tt.max, n)
		}
	}
}

// fakeForwards lists fixed forwards; other methods panic.
type fakeForwards struct {
	domain.ForwardUsecase
	list []domain.Forward
}

func (f fakeForwards) List() []domain.Forward { return f.list }

func TestRunningForwards(t *testing.T) {

	deps := rtui.Deps{Forwards: fakeForwards{list: []domain.Forward{
		{Status: domain.ForwardActive},
		{Status: domain.ForwardStarting},
		{Status: domain.ForwardFailed},
		{Status: domain.ForwardClosed},
		{Status: domain.ForwardActive},
	}}}

	if got := runningForwards(deps); got != 3 {
		t.Errorf("runningForwards() = %d, want 3 (active and starting only)", got)
	}

	if got := runningForwards(rtui.Deps{Forwards: fakeForwards{}}); got != 0 {
		t.Errorf("runningForwards() with none = %d, want 0", got)
	}
}

func TestGlobalHelp(t *testing.T) {

	for _, line := range strings.Split(globalHelp(), "\n") {
		if n := len([]rune(line)); n > nav.HelpWidth {
			t.Errorf("global help line is %d columns, over %d: %q", n, nav.HelpWidth, line)
		}
	}

	saved := refreshInterval
	t.Cleanup(func() { refreshInterval = saved })

	refreshInterval = 5 * time.Second
	if h := globalHelp(); !strings.Contains(h, "Node usage is polled every 5s") {
		t.Errorf("help with polling missing the interval:\n%s", h)
	}

	refreshInterval = 0
	if h := globalHelp(); !strings.Contains(h, "Node usage is polled only on r (--refresh 0)") {
		t.Errorf("help with polling off missing the manual note:\n%s", h)
	}

	for _, key := range []string{"Tab", "↑/↓ j/k", "Home/End g/G", "PgUp/PgDn", "r / Ctrl+R", "Esc", "F ", "K ", "? ", "q / Q", "Double-click", "Keys box"} {
		if !strings.Contains(globalHelp(), "  "+key) {
			t.Errorf("global help is missing key %q", key)
		}
	}
	if !strings.Contains(globalHelp(), "(also Ctrl+B / Ctrl+F)") {
		t.Error("global help is missing Ctrl+B / Ctrl+F")
	}
}

func TestFlags(t *testing.T) {

	f := rootCMD.PersistentFlags()

	tests := map[string]string{
		"refresh":    "5s",
		"kubeconfig": "",
		"context":    "",
		"namespace":  "",
		"read-only":  "false",
	}
	for name, def := range tests {
		flag := f.Lookup(name)
		if flag == nil {
			t.Errorf("flag --%s is missing", name)
			continue
		}
		if flag.DefValue != def {
			t.Errorf("--%s default = %q, want %q", name, flag.DefValue, def)
		}
	}

	if f.ShorthandLookup("n") == nil {
		t.Error("-n should be shorthand for --namespace")
	}
}

func TestUnknownFlagPointsToHelp(t *testing.T) {

	for _, args := range [][]string{{"--bogus"}, {"-x"}} {
		rootCMD.SetArgs(args)
		err := rootCMD.Execute()
		rootCMD.SetArgs(nil)

		if err == nil || !strings.HasSuffix(err.Error(), "\nrun 'k8ui --help' to see the flags") {
			t.Errorf("%v: error = %v, want a pointer to --help", args, err)
		}
	}
}

func TestReadOnlyHelpMentionsEditing(t *testing.T) {
	if usage := rootCMD.PersistentFlags().Lookup("read-only").Usage; !strings.Contains(usage, "no editing, deleting") {
		t.Errorf("--read-only help = %q, want editing listed", usage)
	}
}

func TestRefreshBelowOneSecondIsRefused(t *testing.T) {

	t.Cleanup(func() { refreshInterval, k8sOpts.Kubeconfig = 5*time.Second, "" })
	for value, ok := range map[string]bool{"1ns": false, "999ms": false, "-1s": false, "0": true, "1s": true, "100000h": true} {
		if err := rootCMD.PersistentFlags().Set("refresh", value); err != nil {
			t.Fatalf("set --refresh %s: %v", value, err)
		}
		err := checkFlags(rootCMD, nil)
		if ok != (err == nil) {
			t.Errorf("--refresh %s: error = %v, want ok %v", value, err, ok)
		}
		if err != nil && !strings.Contains(err.Error(), "must be 0 (off) or at least 1s\nrun 'k8ui --help' to see the flags") {
			t.Errorf("--refresh %s: error = %q, want the limit and a pointer to --help", value, err)
		}
	}

	// Before any UI starts: Execute stops at the check (a missing kubeconfig keeps a regression off the real one).
	rootCMD.SetArgs([]string{"--kubeconfig", filepath.Join(t.TempDir(), "none"), "--refresh", "1ns"})
	err := rootCMD.Execute()
	rootCMD.SetArgs(nil)
	if err == nil || !strings.Contains(err.Error(), `invalid argument "1ns" for "--refresh" flag`) {
		t.Errorf("Execute with --refresh 1ns: error = %v", err)
	}
}

func TestRunErrorSaysATerminalIsNeeded(t *testing.T) {

	// tcell fails to open the terminal when there's none, e.g. from cron, CI or ssh -T.
	noTTY := &fs.PathError{Op: "open", Path: "/dev/tty", Err: errors.New("device not configured")}
	got := runError(fmt.Errorf("init: %w", noTTY)).Error()
	if !strings.HasPrefix(got, "k8ui needs an interactive terminal: run it in a terminal window") || !strings.Contains(got, "open /dev/tty: device not configured") {
		t.Errorf("no terminal: %q, want what's needed, then the cause", got)
	}

	// Other failures keep their own words.
	if got := runError(errors.New("screen too small")).Error(); got != "failed to run app: screen too small" {
		t.Errorf("other error: %q", got)
	}
	other := &fs.PathError{Op: "open", Path: "/etc/terminfo", Err: errors.New("denied")}
	if got := runError(other).Error(); !strings.HasPrefix(got, "failed to run app: ") {
		t.Errorf("another path: %q", got)
	}
}
