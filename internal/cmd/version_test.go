package cmd

import (
	"bytes"
	"runtime/debug"
	"strings"
	"testing"
)

// buildInfo fakes what Go records about the build.
func buildInfo(t *testing.T, info *debug.BuildInfo) {
	t.Helper()
	saved := readBuildInfo
	readBuildInfo = func() (*debug.BuildInfo, bool) { return info, info != nil }
	t.Cleanup(func() { readBuildInfo = saved })
}

// stamp sets what GoReleaser would stamp in.
func stamp(t *testing.T, v, c, d string) {
	t.Helper()
	sv, sc, sd := version, commit, date
	version, commit, date = v, c, d
	t.Cleanup(func() { version, commit, date = sv, sc, sd })
}

func TestVersionString(t *testing.T) {

	vcs := []debug.BuildSetting{{Key: "vcs.revision", Value: "9f8e7d6c5b4a"}, {Key: "vcs.time", Value: "2026-11-30T10:00:00Z"}}

	for _, tc := range []struct {
		name          string
		version, c, d string
		info          *debug.BuildInfo
		want          string
	}{
		{"release build", "0.1.0", "1a2b3c4", "2026-12-01T09:30:00Z", nil, "v0.1.0 (commit 1a2b3c4, built 2026-12-01)"},
		{"release build wins over build info", "0.2.0", "1a2b3c4", "2026-12-01T09:30:00Z",
			&debug.BuildInfo{Main: debug.Module{Version: "v0.1.0"}, Settings: vcs}, "v0.2.0 (commit 1a2b3c4, built 2026-12-01)"},
		{"go install @version", "", "", "", &debug.BuildInfo{Main: debug.Module{Version: "v0.1.0"}}, "v0.1.0"},
		{"built from a checkout", "", "", "", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}, Settings: vcs}, "dev (commit 9f8e7d6, built 2026-11-30)"},
		{"untagged build (Go's pseudo-version)", "", "", "", &debug.BuildInfo{Main: debug.Module{Version: "v0.0.0-20261201113506-25b2dfaeb768+dirty"}, Settings: vcs},
			"dev (commit 9f8e7d6, built 2026-11-30)"},
		{"nothing known", "", "", "", nil, "dev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stamp(t, tc.version, tc.c, tc.d)
			buildInfo(t, tc.info)
			if got := versionString(); got != tc.want {
				t.Errorf("versionString() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestVersionFlag(t *testing.T) {

	var out bytes.Buffer
	rootCMD.SetOut(&out)
	rootCMD.SetArgs([]string{"--version"})
	t.Cleanup(func() { rootCMD.SetOut(nil); rootCMD.SetArgs(nil) })

	if err := rootCMD.Execute(); err != nil {
		t.Fatalf("k8ui --version: %v", err)
	}
	if got := out.String(); !strings.HasPrefix(got, "k8ui ") || !strings.HasSuffix(got, "\n") {
		t.Errorf("k8ui --version printed %q, want \"k8ui <version>\"", got)
	}
}
