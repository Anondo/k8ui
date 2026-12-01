package cmd

import (
	"regexp"
	"runtime/debug"
	"strings"
)

// Set by GoReleaser at build time (-ldflags -X); empty in other builds.
var (
	version = "" // e.g. "0.1.0"
	commit  = "" // short commit hash
	date    = "" // build time, RFC 3339
)

// pseudoVersion matches Go's made-up versions for untagged builds, e.g.
// "v0.0.0-20261201113506-25b2dfaeb768+dirty": shown as "dev" instead.
var pseudoVersion = regexp.MustCompile(`\d{14}-[0-9a-f]{12}`)

// readBuildInfo is debug.ReadBuildInfo; tests replace it.
var readBuildInfo = debug.ReadBuildInfo

// versionString describes this build, e.g. "v0.1.0 (commit 1a2b3c4, built 2026-12-01)". Release builds
// carry what GoReleaser stamped in; `go install …@v0.1.0` builds fall back to the module version Go
// records; anything else is "dev", with the commit when built from a git checkout.
func versionString() string {

	v, c, d := version, commit, date

	if info, ok := readBuildInfo(); ok {
		if mv := info.Main.Version; v == "" && mv != "" && mv != "(devel)" && !pseudoVersion.MatchString(mv) {
			v = mv
		}
		for _, s := range info.Settings {
			switch {
			case s.Key == "vcs.revision" && c == "":
				c = s.Value
			case s.Key == "vcs.time" && d == "":
				d = s.Value
			}
		}
	}

	switch {
	case v == "":
		v = "dev"
	case !strings.HasPrefix(v, "v"):
		v = "v" + v
	}

	var details []string
	if c != "" {
		details = append(details, "commit "+c[:min(7, len(c))])
	}
	if d != "" {
		details = append(details, "built "+d[:min(10, len(d))]) // the date part of RFC 3339
	}
	if len(details) > 0 {
		v += " (" + strings.Join(details, ", ") + ")"
	}

	return v
}
