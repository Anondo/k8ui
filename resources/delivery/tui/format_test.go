package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
)

func TestPortOption(t *testing.T) {

	tests := []struct {
		port domain.Port
		want string
	}{
		{domain.Port{Port: 8080, Name: "http", Container: "app"}, "8080 · http (app)"},
		{domain.Port{Port: 9090, Container: "metrics"}, "9090 (metrics)"},
		{domain.Port{Port: 80, Name: "http", Target: "web"}, "80 · http → web"},
		{domain.Port{Port: 80, Name: "http", Target: "8080"}, "80 · http → 8080"},
		{domain.Port{Port: 80, Target: "80"}, "80"}, // same target isn't repeated
		{domain.Port{Port: 80, Name: "[x]"}, "80 · [x[]"},
	}

	for _, tt := range tests {
		if got := portOption(tt.port); got != tt.want {
			t.Errorf("portOption(%+v) = %q, want %q", tt.port, got, tt.want)
		}
	}
}

func TestSuggestLocalPort(t *testing.T) {

	tests := map[int]int{80: 8080, 443: 8443, 22: 8022, 1023: 9023, 1024: 1024, 3000: 3000, 8080: 8080}
	for remote, want := range tests {
		if got := suggestLocalPort(remote); got != want {
			t.Errorf("suggestLocalPort(%d) = %d, want %d", remote, got, want)
		}
	}
}

func TestParsePort(t *testing.T) {

	ok := map[string]int{"1": 1, "8080": 8080, " 65535 ": 65535, "+80": 80}
	for text, want := range ok {
		if got, err := parsePort("local port", text, true); err != nil || got != want {
			t.Errorf("parsePort(%q) = %d, %v; want %d", text, got, err, want)
		}
	}

	bad := map[string]string{
		"":                     "local port: type a port",
		"0":                    "local port: must be between 1 and 65535",
		"-1":                   "local port: must be between 1 and 65535",
		"65536":                "local port: must be between 1 and 65535",
		"99999999999999999999": "local port: must be between 1 and 65535",
		"80 80":                "local port: not a whole number",
		"1.5":                  "local port: not a whole number",
		"abc":                  "local port: not a whole number",
	}
	for text, want := range bad {
		if _, err := parsePort("local port", text, true); err == nil || err.Error() != want {
			t.Errorf("parsePort(%q) error = %v, want %q", text, err, want)
		}
	}

	// An empty field isn't a problem until Forward.
	if p, err := parsePort("local port", " ", false); err != nil || p != 0 {
		t.Errorf("optional empty port = %d, %v; want 0, nil", p, err)
	}
}

func TestPreviewValue(t *testing.T) {

	long := strings.Repeat("x", secretPreviewLen+5)
	longRunes := strings.Repeat("é", secretPreviewLen+1)

	tests := []struct {
		name string
		in   []byte
		want string
	}{
		{"plain", []byte("hunter2"), "hunter2"},
		{"empty", []byte(""), ""},
		{"multi-line shows first line", []byte("line1\nline2"), "line1[gray]…[-]"},
		{"CRLF", []byte("a\r\nb"), "a[gray]…[-]"},
		{"truncated", []byte(long), strings.Repeat("x", secretPreviewLen) + "[gray]…[-]"},
		{"truncated by runes, not bytes", []byte(longRunes), strings.Repeat("é", secretPreviewLen) + "[gray]…[-]"},
		{"escaped", []byte("[red]x"), "[red[]x"},
		{"NUL byte", []byte{'a', 0, 'b'}, "[gray]binary data[-]"},
		{"invalid UTF-8", []byte{0xff, 0xfe}, "[gray]binary data[-]"},
	}

	for _, tt := range tests {
		if got := previewValue(tt.in); got != tt.want {
			t.Errorf("%s: previewValue() = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestSameData(t *testing.T) {

	base := func() *domain.KeyData {
		return &domain.KeyData{Type: "Opaque", Entries: []domain.DataEntry{{Key: "a", Value: []byte("1")}, {Key: "b", Value: []byte("2")}}}
	}

	if !sameData(base(), base()) {
		t.Error("identical data should be the same")
	}

	changed := []func(*domain.KeyData){
		func(k *domain.KeyData) { k.Type = "kubernetes.io/tls" },
		func(k *domain.KeyData) { k.Entries = k.Entries[:1] },
		func(k *domain.KeyData) { k.Entries[1].Key = "c" },
		func(k *domain.KeyData) { k.Entries[1].Value = []byte("3") },
	}
	for i, change := range changed {
		b := base()
		change(b)
		if sameData(base(), b) {
			t.Errorf("change %d: sameData() = true, want false", i)
		}
	}
}

func TestPercent(t *testing.T) {

	tests := []struct {
		a, b int64
		want int
	}{
		{1, 3, 33},
		{2, 3, 67},
		{1, 2, 50},
		{0, 0, 0},
		{5, 0, 0},
		{150, 100, 150},
	}

	for _, tt := range tests {
		if got := percent(tt.a, tt.b); got != tt.want {
			t.Errorf("percent(%d, %d) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestFormatCPU(t *testing.T) {
	for in, want := range map[int64]string{0: "0m", 250: "250m", 999: "999m", 1000: "1", 1500: "1.5", 4000: "4", 1250: "1.25"} {
		if got := formatCPU(in); got != want {
			t.Errorf("formatCPU(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestFormatBytes(t *testing.T) {

	tests := map[int64]string{
		0:          "0B",
		512:        "512B",
		1023:       "1023B",
		1024:       "1.0Ki",
		1536:       "1.5Ki",
		256 << 20:  "256.0Mi",
		2362232012: "2.2Gi",
		1 << 40:    "1.0Ti",
		1 << 50:    "1.0Pi",
		1 << 60:    "1024.0Pi", // Pi is the largest unit
	}

	for in, want := range tests {
		if got := formatBytes(in); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestBar(t *testing.T) {

	tests := []struct {
		pct    int
		color  string
		filled int
	}{
		{0, "green", 0},
		{50, "green", 10},
		{69, "green", 13},
		{70, "yellow", 14},
		{89, "yellow", 17},
		{90, "red", 18},
		{100, "red", 20},
		{150, "red", 20}, // over-committed limits don't overflow the bar
		{-5, "green", 0},
	}

	for _, tt := range tests {
		want := "[" + tt.color + "]" + strings.Repeat("█", tt.filled) + "[-][gray]" + strings.Repeat("░", barWidth-tt.filled) + "[-]"
		if got := bar(tt.pct); got != want {
			t.Errorf("bar(%d) = %q, want %q", tt.pct, got, want)
		}
	}
}

func TestComputeLine(t *testing.T) {

	r := domain.ResourceUsage{Total: 4000, Requests: 1000, Limits: 2000, Used: -1}

	got := computeLine(r, nil, formatCPU)
	if want := bar(25) + " requests 1 (25%) · limits 2 (50%) · allocatable 4"; got != want {
		t.Errorf("without live usage:\n got %q\nwant %q", got, want)
	}

	r.Used = 3000
	got = computeLine(r, nil, formatCPU)
	if want := bar(75) + " used 3 (75%) · requests 1 (25%) · limits 2 (50%) · allocatable 4"; got != want {
		t.Errorf("with live usage (bar follows use):\n got %q\nwant %q", got, want)
	}

	r.Used = -1
	got = computeLine(r, errors.New("no metrics-server"), formatCPU)
	if !strings.HasSuffix(got, " · [gray]live usage unavailable[-]") {
		t.Errorf("with a metrics error: %q", got)
	}
}

func TestDiskLine(t *testing.T) {

	tests := []struct {
		name string
		d    domain.ResourceUsage
		err  error
		want string
	}{
		{"used", domain.ResourceUsage{Total: 1024, Used: 256}, nil, bar(25) + " used 256B of 1.0Ki (25%) · free 768B"},
		{"error with capacity", domain.ResourceUsage{Total: 1024, Used: -1}, errors.New("forbidden"), "capacity 1.0Ki · [gray]usage unavailable[-]"},
		{"error without capacity", domain.ResourceUsage{Used: -1}, errors.New("forbidden"), "[gray]usage unavailable[-]"},
		{"unknown use", domain.ResourceUsage{Total: 1024, Used: -1}, nil, "capacity 1.0Ki · [gray]usage unavailable[-]"},
	}

	for _, tt := range tests {
		if got := diskLine(tt.d, tt.err); got != tt.want {
			t.Errorf("%s: diskLine() = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestStatusLine(t *testing.T) {

	tests := []struct {
		u    domain.NodeUsage
		want string
	}{
		{domain.NodeUsage{Ready: true, Schedulable: true, KubeletVersion: "v1.31.2"}, "[green]Ready[-] · [green]Schedulable[-] · kubelet v1.31.2"},
		{domain.NodeUsage{Ready: false, Schedulable: false, KubeletVersion: "v1.30.0"}, "[red]NotReady[-] · [yellow]Cordoned[-] · kubelet v1.30.0"},
	}

	for _, tt := range tests {
		if got := statusLine(&tt.u); got != tt.want {
			t.Errorf("statusLine(%+v) = %q, want %q", tt.u, got, tt.want)
		}
	}
}

func TestRenderUsage(t *testing.T) {

	u := &domain.NodeUsage{
		Ready: true, Schedulable: true, KubeletVersion: "v1.31.2",
		CPU:    domain.ResourceUsage{Total: 2000, Requests: 500, Limits: 1000, Used: -1},
		Memory: domain.ResourceUsage{Total: 4 << 30, Requests: 1 << 30, Limits: 2 << 30, Used: -1},
		Pods:   domain.ResourceUsage{Total: 110, Used: 12},
		Disk:   domain.ResourceUsage{Total: 1024, Used: 512},
	}

	lines := strings.Split(renderUsage(u), "\n")
	if len(lines) != 5 {
		t.Fatalf("renderUsage() has %d lines, want 5:\n%s", len(lines), strings.Join(lines, "\n"))
	}

	prefixes := []string{"CPU     ", "Memory  ", "Disk    ", "Pods    ", "Status  "}
	for i, p := range prefixes {
		if !strings.HasPrefix(lines[i], p) {
			t.Errorf("line %d = %q, want prefix %q (labels aligned)", i, lines[i], p)
		}
	}

	if !strings.HasSuffix(lines[3], " 12 of 110") {
		t.Errorf("pods line = %q, want the pod count", lines[3])
	}
}

func TestFormatLogLine(t *testing.T) {

	tests := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "hello\n", "hello[-:-:-]\n"},
		{"CRLF trimmed", "hello\r\n", "hello[-:-:-]\n"},
		{"brackets escaped", "level=[INFO] ok", "level=[INFO[] ok[-:-:-]\n"},
		{"empty", "", "[-:-:-]\n"},
	}

	for _, tt := range tests {
		if got := formatLogLine(tt.in); got != tt.want {
			t.Errorf("%s: formatLogLine(%q) = %q, want %q", tt.name, tt.in, got, tt.want)
		}
	}

	// ANSI colours become tview tags; escape bytes never reach the screen.
	got := formatLogLine("\x1b[31merror\x1b[0m [x] \x1b]0;title\x07done")
	if strings.Contains(got, "\x1b") {
		t.Errorf("formatLogLine() left escape bytes: %q", got)
	}
	for _, want := range []string{"error", "[x[]", "done"} {
		if !strings.Contains(got, want) {
			t.Errorf("formatLogLine() = %q, missing %q", got, want)
		}
	}
	if strings.Contains(got, "title") {
		t.Errorf("formatLogLine() = %q, the OSC title sequence should be dropped", got)
	}
	if !strings.HasSuffix(got, "[-:-:-]\n") {
		t.Errorf("formatLogLine() = %q, want styles reset at the end", got)
	}
}

func TestStateText(t *testing.T) {

	tests := map[string]string{
		"Running":                        "[green]Running[-]",
		"Waiting: ContainerCreating":     "[yellow]Waiting: ContainerCreating[-]",
		"Waiting: CrashLoopBackOff":      "[red]Waiting: CrashLoopBackOff[-]",
		"Waiting: ErrImagePull":          "[red]Waiting: ErrImagePull[-]",
		"Waiting: ImagePullBackOff":      "[red]Waiting: ImagePullBackOff[-]",
		"Terminated: Error (exit 1)":     "[red]Terminated: Error (exit 1)[-]",
		"Terminated: Completed (exit 0)": "[gray]Terminated: Completed (exit 0)[-]",
		"Unknown":                        "[gray]Unknown[-]",
	}

	for in, want := range tests {
		if got := stateText(in); got != want {
			t.Errorf("stateText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestForwardStatusText(t *testing.T) {

	tests := []struct {
		f    domain.Forward
		want string
	}{
		{domain.Forward{Status: domain.ForwardActive}, "[green]active[-]"},
		{domain.Forward{Status: domain.ForwardStarting}, "[yellow]starting[-]"},
		{domain.Forward{Status: domain.ForwardFailed, Err: "pod [x] gone"}, "[red]failed[-] [gray]pod [x[] gone[-]"},
		{domain.Forward{Status: domain.ForwardClosed, Err: "lost"}, "[red]closed[-] [gray]lost[-]"},
		{domain.Forward{Status: domain.ForwardActive, Err: "refused"}, "[green]active[-] [gray]refused[-]"},
	}

	for _, tt := range tests {
		if got := forwardStatusText(tt.f); got != tt.want {
			t.Errorf("forwardStatusText(%+v) = %q, want %q", tt.f, got, tt.want)
		}
	}
}

func TestSinceText(t *testing.T) {

	tests := []struct {
		ago  time.Duration
		want string
	}{
		{0, "0s"},
		{5 * time.Second, "5s"},
		{59 * time.Second, "59s"},
		{90 * time.Second, "1m"},
		{59 * time.Minute, "59m"},
		{2*time.Hour + 5*time.Minute, "2h5m"},
		{26 * time.Hour, "26h0m"},
	}

	for _, tt := range tests {
		if got := sinceText(time.Now().Add(-tt.ago)); got != tt.want {
			t.Errorf("sinceText(-%v) = %q, want %q", tt.ago, got, tt.want)
		}
	}
}

func TestNoShell(t *testing.T) {

	tests := map[string]bool{
		`exec: "/bin/sh": stat /bin/sh: no such file or directory`:            true,
		`OCI runtime exec failed: exec: "/bin/sh": executable file not found`: true,
		`exec: "sh": executable file not found in $PATH`:                      true,
		`/bin/sh: not found in $PATH`:                                         true,
		`pods "web" is forbidden: User cannot create pods/exec`:               false,
		`container not running`:                                               false,
	}

	for msg, want := range tests {
		if got := noShell(errors.New(msg)); got != want {
			t.Errorf("noShell(%q) = %v, want %v", msg, got, want)
		}
	}
}

func TestShorten(t *testing.T) {

	tests := []struct {
		in   string
		max  int
		want string
	}{
		{"short", 10, "short"},
		{"exactly10!", 10, "exactly10!"},
		{"this is too long", 8, "this is…"},
		{"héllo wörld", 6, "héllo…"},
	}

	for _, tt := range tests {
		if got := shorten(tt.in, tt.max); got != tt.want {
			t.Errorf("shorten(%q, %d) = %q, want %q", tt.in, tt.max, got, tt.want)
		}
	}
}

func TestHighlightYAML(t *testing.T) {

	in := strings.Join([]string{
		"# a comment",
		"apiVersion: v1",
		"metadata:",
		"  name: web",
		"  labels:",
		"    app: \"[api]\"",
		"spec:",
		"  replicas: 3",
		"  paused: false",
		"  ratio: -0.5",
		"  empty: null",
		"  url: http://example.com:8080/x",
		"  containers:",
		"  - name: app",
		"    args:",
		"    - --verbose",
		"    - 42",
		"data:",
		"  script: |",
		"    echo [hi]",
		"",
	}, "\n")

	want := strings.Join([]string{
		"[gray]# a comment[-]",
		"[aqua]apiVersion[-]: v1",
		"[aqua]metadata[-]:",
		"  [aqua]name[-]: web",
		"  [aqua]labels[-]:",
		"    [aqua]app[-]: \"[api[]\"",
		"[aqua]spec[-]:",
		"  [aqua]replicas[-]: [yellow]3[-]",
		"  [aqua]paused[-]: [yellow]false[-]",
		"  [aqua]ratio[-]: [yellow]-0.5[-]",
		"  [aqua]empty[-]: [yellow]null[-]",
		"  [aqua]url[-]: http://example.com:8080/x",
		"  [aqua]containers[-]:",
		"  [gray]-[-] [aqua]name[-]: app",
		"    [aqua]args[-]:",
		"    [gray]-[-] --verbose",
		"    [gray]-[-] [yellow]42[-]",
		"[aqua]data[-]:",
		"  [aqua]script[-]: [gray]|[-]",
		"    echo [hi[]",
		"",
	}, "\n")

	got := highlightYAML(in)
	gotLines, wantLines := strings.Split(got, "\n"), strings.Split(want, "\n")

	for i := 0; i < len(gotLines) || i < len(wantLines); i++ {
		var g, w string
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if g != w {
			t.Errorf("line %d:\n got %q\nwant %q", i+1, g, w)
		}
	}
}

func TestYAMLValue(t *testing.T) {

	tests := map[string]string{
		"":      "",
		"3":     "[yellow]3[-]",
		"-1.5":  "[yellow]-1.5[-]",
		"true":  "[yellow]true[-]",
		"~":     "[yellow]~[-]",
		"|-":    "[gray]|-[-]",
		">+":    "[gray]>+[-]",
		"hello": "hello",
		"1.2.3": "1.2.3", // a version, not a number
		"[a]":   "[a[]",
	}

	for in, want := range tests {
		if got := yamlValue(in); got != want {
			t.Errorf("yamlValue(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCountText(t *testing.T) {

	tests := []struct {
		r    *kindResult
		want string
	}{
		{&kindResult{err: errors.New("forbidden")}, "[red]![-]"},
		{&kindResult{data: &domain.Table{}}, "[gray]0[-]"},
		{&kindResult{data: podTable("a", "b", "c")}, "3"},
	}

	for _, tt := range tests {
		if got := countText(tt.r); got != tt.want {
			t.Errorf("countText() = %q, want %q", got, tt.want)
		}
	}
}
