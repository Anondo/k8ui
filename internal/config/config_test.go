package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// useDirs points the settings at temporary folders for one OS.
func useDirs(t *testing.T, os string) (home, appData string) {
	t.Helper()
	home, appData = t.TempDir(), t.TempDir()
	savedHome, savedConfig, savedOS := userHome, userConfigDir, goos
	t.Cleanup(func() { userHome, userConfigDir, goos = savedHome, savedConfig, savedOS })
	userHome = func() (string, error) { return home, nil }
	userConfigDir = func() (string, error) { return appData, nil }
	goos = os
	return home, appData
}

func TestPath(t *testing.T) {

	home, _ := useDirs(t, "darwin")
	if got, _ := Path(); got != filepath.Join(home, ".k8ui", "config.yaml") {
		t.Errorf("macOS path = %q", got)
	}

	home, _ = useDirs(t, "linux")
	if got, _ := Path(); got != filepath.Join(home, ".k8ui", "config.yaml") {
		t.Errorf("Linux path = %q", got)
	}

	_, appData := useDirs(t, "windows")
	if got, _ := Path(); got != filepath.Join(appData, "k8ui", "config.yaml") {
		t.Errorf("Windows path = %q", got)
	}
}

func TestPathErrors(t *testing.T) {

	useDirs(t, "linux")
	userHome = func() (string, error) { return "", errors.New("no $HOME") }
	if _, err := Path(); err == nil || !strings.Contains(err.Error(), "home folder") {
		t.Errorf("got %v", err)
	}
	if _, err := Load(); err == nil {
		t.Error("Load should fail without a path")
	}
	if err := SaveTheme("nord"); err == nil {
		t.Error("SaveTheme should fail without a path")
	}

	useDirs(t, "windows")
	userConfigDir = func() (string, error) { return "", errors.New("no %AppData%") }
	if _, err := Path(); err == nil || !strings.Contains(err.Error(), "settings folder") {
		t.Errorf("got %v", err)
	}
}

func TestLoadAndSave(t *testing.T) {

	home, _ := useDirs(t, "linux")
	path := filepath.Join(home, ".k8ui", "config.yaml")

	// No file yet: empty settings.
	if c, err := Load(); err != nil || c != (Config{}) {
		t.Fatalf("Load() = %+v, %v; want empty settings", c, err)
	}

	// Saving creates the folder and file, private to the user.
	if err := SaveTheme("nord"); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(); err != nil || c.Theme != "nord" {
		t.Fatalf("Load() = %+v, %v; want theme nord", c, err)
	}
	if info, err := os.Stat(path); err != nil || (os.PathSeparator == '/' && info.Mode().Perm() != 0o600) {
		t.Errorf("settings file: %v, %v; want mode 0600", info, err)
	}

	// Other settings in the file are kept.
	if err := os.WriteFile(path, []byte("theme: nord\neditor: vim\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveTheme("batman"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if got := string(b); !strings.Contains(got, "theme: batman") || !strings.Contains(got, "editor: vim") {
		t.Errorf("file = %q; want the new theme and the other setting kept", got)
	}

	// An empty file is empty settings.
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveTheme("nord"); err != nil {
		t.Fatalf("saving over an empty file: %v", err)
	}
}

func TestBrokenFile(t *testing.T) {

	home, _ := useDirs(t, "linux")
	path := filepath.Join(home, ".k8ui", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("theme: [nord\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "isn't valid YAML") {
		t.Errorf("Load() error = %v", err)
	}

	// A broken file is never overwritten: the user may be in the middle of editing it.
	if err := SaveTheme("batman"); err == nil || err.Error() != "isn't valid YAML (line 1)" {
		t.Errorf("SaveTheme() error = %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "theme: [nord\n" {
		t.Errorf("the broken file was changed: %q", b)
	}

	// A folder where the file should be can't be read.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Error("Load() should fail when the path is a folder")
	}
}

// Saving changes only the theme line: hand-written comments, other settings and their order stay.
func TestSaveKeepsTheRestOfTheFile(t *testing.T) {

	home, _ := useDirs(t, "linux")
	path := filepath.Join(home, ".k8ui", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name, before, after string
	}{
		{"replaces the theme in place", "# my notes\neditor: vim\ntheme: nord # dark\nfuture:\n  a: 1\n", "# my notes\neditor: vim\ntheme: batman # dark\nfuture:\n  a: 1\n"},
		{"adds the theme at the end", "# my notes\neditor: vim\n", "# my notes\neditor: vim\ntheme: batman\n"},
		{"comment-only file", "# just a comment\n", "# just a comment\ntheme: batman\n"},
		{"empty file", "", "theme: batman\n"},
		{"a name YAML would read as a bool", "theme: nord\n", "theme: batman\n"},
	}
	for _, c := range cases {
		if err := os.WriteFile(path, []byte(c.before), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := SaveTheme("batman"); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if b, _ := os.ReadFile(path); string(b) != c.after {
			t.Errorf("%s: file = %q, want %q", c.name, b, c.after)
		}
	}

	// A theme named like a YAML keyword is still saved as a string.
	if err := SaveTheme("yes"); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(); err != nil || c.Theme != "yes" {
		t.Errorf("Load() = %+v, %v; want the name read back as text", c, err)
	}

	// Settings that aren't key: value lines aren't overwritten.
	if err := os.WriteFile(path, []byte("- nord\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveTheme("batman"); err == nil || !strings.Contains(err.Error(), "isn't a list of settings") {
		t.Errorf("SaveTheme() over a list = %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "- nord\n" {
		t.Errorf("a file of another shape was changed: %q", b)
	}
}

// Errors give the reason without the file name, which callers show in a shorter form.
func TestErrorsAreShort(t *testing.T) {

	home, _ := useDirs(t, "linux")
	path := filepath.Join(home, ".k8ui", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte("a: 1\ntheme: [nord\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil || err.Error() != "isn't valid YAML (line 2)" {
		t.Errorf("Load() error = %v, want the line", err)
	}

	if os.Getuid() == 0 || os.PathSeparator != '/' {
		t.Skip("permissions don't stop root, and differ on Windows")
	}

	// A folder that can't be written.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(path), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o700) })
	if err := SaveTheme("batman"); err == nil || err.Error() != "can't be written: permission denied" {
		t.Errorf("SaveTheme() error = %v", err)
	}

	// A file that can't be read.
	if err := os.Chmod(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("theme: nord\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil || err.Error() != "can't be read: permission denied" {
		t.Errorf("Load() error = %v", err)
	}
	if err := SaveTheme("batman"); err == nil || err.Error() != "can't be read: permission denied" {
		t.Errorf("SaveTheme() error = %v", err)
	}

	// A folder where the settings folder should be.
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Dir(path), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveTheme("batman"); err == nil || !strings.HasPrefix(err.Error(), "can't be") {
		t.Errorf("SaveTheme() with a file for a folder = %v", err)
	}
}

func TestPanelsAndRefreshSettings(t *testing.T) {

	home, _ := useDirs(t, "linux")
	path := filepath.Join(home, ".k8ui", "config.yaml")

	// Saving each panel's state adds or changes only its own line; the theme, comments and order stay.
	if err := SaveTheme("nord"); err != nil {
		t.Fatal(err)
	}
	if err := SaveShowCommands(true); err != nil {
		t.Fatal(err)
	}
	if err := SaveHideDescription(true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("# mine\ntheme: nord\nshow-commands: true # on\nhide-description: true\nrefresh: 10s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveShowCommands(false); err != nil {
		t.Fatal(err)
	}
	want := "# mine\ntheme: nord\nshow-commands: false # on\nhide-description: true\nrefresh: 10s\n"
	if b, _ := os.ReadFile(path); string(b) != want {
		t.Errorf("file = %q, want %q", b, want)
	}

	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Theme != "nord" || c.ShowCommands == nil || *c.ShowCommands || c.HideDescription == nil || !*c.HideDescription || c.Refresh != "10s" {
		t.Errorf("Load() = %+v, want nord, commands off, description hidden, refresh 10s", c)
	}

	// Unsaved panels read as unset, not off; refresh takes a bare number (refresh: 0 turns polling off).
	for in, want := range map[string]Text{"refresh: 0\n": "0", "refresh: 10\n": "10", "refresh: \"30s\"\n": "30s", "theme: nord\n": ""} {
		if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := Load()
		if err != nil || c.Refresh != want || c.ShowCommands != nil || c.HideDescription != nil {
			t.Errorf("%q: Load() = %+v, %v; want refresh %q and the panels unset", in, c, err, want)
		}
	}
}

func TestBadValuesSayWhichSettingAndWhatItTakes(t *testing.T) {

	home, _ := useDirs(t, "linux")
	path := filepath.Join(home, ".k8ui", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	cases := map[string]string{
		"show-commands: maybe\n":     "has a bad show-commands: true or false expected",
		"hide-description: \"no\"\n": "has a bad hide-description: true or false expected",
		"refresh: true\n":            "has a bad refresh: a duration like 10s, or 0 expected",
		"refresh: [10s]\n":           "has a bad refresh: a duration like 10s, or 0 expected",
		"theme: [nord]\n":            "has a bad theme: a theme name expected",
	}
	for in, want := range cases {
		if err := os.WriteFile(path, []byte(in), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(); err == nil || err.Error() != want {
			t.Errorf("%q: Load() error = %v, want %q", in, err, want)
		}
	}
}
