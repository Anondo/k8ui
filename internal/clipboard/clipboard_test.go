package clipboard

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCandidates(t *testing.T) {

	first := func() string { return candidates()[0][0] }

	switch runtime.GOOS {
	case "darwin":
		if got := first(); got != "pbcopy" {
			t.Errorf("first candidate = %q, want pbcopy", got)
		}
	case "windows":
		if got := first(); got != "clip.exe" {
			t.Errorf("first candidate = %q, want clip.exe", got)
		}
	default:
		t.Setenv("WAYLAND_DISPLAY", "")
		if got := first(); got != "xclip" {
			t.Errorf("first candidate without Wayland = %q, want xclip", got)
		}

		t.Setenv("WAYLAND_DISPLAY", "wayland-0")
		if got := first(); got != "wl-copy" {
			t.Errorf("first candidate on Wayland = %q, want wl-copy", got)
		}

		last := candidates()[len(candidates())-1][0]
		if last != "clip.exe" {
			t.Errorf("last candidate = %q, want clip.exe (WSL)", last)
		}
	}
}

// fakeTool puts an executable shell script named like the platform's first clipboard tool on an otherwise empty PATH.
func fakeTool(t *testing.T, script string) {

	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the clipboard tool")
	}

	// A fresh script's first run can be slow (e.g. macOS scanning it) when the whole suite runs under -race.
	saved := copyTimeout
	copyTimeout = 30 * time.Second
	t.Cleanup(func() { copyTimeout = saved })

	dir := t.TempDir()
	path := filepath.Join(dir, candidates()[0][0])
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir)
}

func TestCopyPassesDataOnStdin(t *testing.T) {

	out := filepath.Join(t.TempDir(), "clipboard")
	t.Setenv("CLIP_OUT", out)
	t.Setenv("WAYLAND_DISPLAY", "")
	fakeTool(t, `/bin/cat > "$CLIP_OUT"; echo "$@" > "$CLIP_OUT.args"`)

	data := "password: hunter2\n$(not run)\n"
	if err := Copy([]byte(data)); err != nil {
		t.Fatalf("Copy() error = %v", err)
	}

	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != data {
		t.Errorf("clipboard got %q, want %q", got, data)
	}

	args, _ := os.ReadFile(out + ".args")
	if strings.Contains(string(args), "hunter2") {
		t.Errorf("data leaked into the tool's arguments: %q", args)
	}
}

func TestCopyToolFails(t *testing.T) {

	t.Setenv("WAYLAND_DISPLAY", "")
	fakeTool(t, "exit 1")

	err := Copy([]byte("x"))
	if err == nil || !strings.Contains(err.Error(), candidates()[0][0]+" failed") {
		t.Errorf("Copy() error = %v, want a failure naming the tool", err)
	}
}

func TestCopyNoTool(t *testing.T) {

	t.Setenv("PATH", t.TempDir())

	err := Copy([]byte("x"))
	if err == nil || !strings.Contains(err.Error(), "no clipboard tool found") {
		t.Errorf("Copy() error = %v, want no clipboard tool found", err)
	}
}
