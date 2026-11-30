package usecase

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
	utilexec "k8s.io/client-go/util/exec"
)

func TestShellTermSanitised(t *testing.T) {

	tests := []struct {
		term string
		want string
	}{
		{"xterm-256color", "TERM=xterm-256color;"},
		{"screen.xterm+new_1", "TERM=screen.xterm+new_1;"},
		{"", "TERM=xterm;"},
		{"xterm; rm -rf /", "TERM=xterm;"},
		{"$(reboot)", "TERM=xterm;"},
		{"a b", "TERM=xterm;"},
	}

	for _, tt := range tests {
		t.Run(tt.term, func(t *testing.T) {

			var cmd []string
			svc := &fakeK8s{exec: func(_ context.Context, _, _, _ string, c []string, _ io.Reader, _ io.Writer, _ <-chan service.TerminalSize) error {
				cmd = c
				return nil
			}}

			sizes := make(chan domain.TerminalSize)
			defer close(sizes)

			if _, err := NewShell(svc).Exec(context.Background(), "ns", "pod", "app", tt.term, nil, io.Discard, sizes); err != nil {
				t.Fatalf("Exec() error = %v", err)
			}

			if len(cmd) != 3 || cmd[0] != "/bin/sh" || cmd[1] != "-c" {
				t.Fatalf("command = %q, want /bin/sh -c <script>", cmd)
			}
			if !strings.HasPrefix(cmd[2], tt.want) {
				t.Errorf("script = %q, want prefix %q", cmd[2], tt.want)
			}
			if !strings.Contains(cmd[2], "exec bash || exec sh") {
				t.Errorf("script = %q, want bash with sh fallback", cmd[2])
			}
		})
	}
}

func TestShellExitCode(t *testing.T) {

	tests := []struct {
		name     string
		err      error
		wantCode int
		wantErr  bool
	}{
		{"clean exit", nil, 0, false},
		{"non-zero exit is not an error", utilexec.CodeExitError{Err: errors.New("exit 3"), Code: 3}, 3, false},
		{"connection failure", errors.New("dial tcp: refused"), 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			svc := &fakeK8s{exec: func(context.Context, string, string, string, []string, io.Reader, io.Writer, <-chan service.TerminalSize) error {
				return tt.err
			}}

			sizes := make(chan domain.TerminalSize)
			defer close(sizes)

			code, err := NewShell(svc).Exec(context.Background(), "ns", "pod", "app", "xterm", nil, io.Discard, sizes)
			if code != tt.wantCode || (err != nil) != tt.wantErr {
				t.Errorf("Exec() = %d, %v; want %d, error=%v", code, err, tt.wantCode, tt.wantErr)
			}
		})
	}
}

func TestShellForwardsSizes(t *testing.T) {

	got := make(chan service.TerminalSize, 1)
	svc := &fakeK8s{exec: func(_ context.Context, _, _, _ string, _ []string, _ io.Reader, _ io.Writer, sizes <-chan service.TerminalSize) error {
		got <- <-sizes
		return nil
	}}

	sizes := make(chan domain.TerminalSize, 1)
	sizes <- domain.TerminalSize{Width: 120, Height: 40}

	if _, err := NewShell(svc).Exec(context.Background(), "ns", "pod", "app", "xterm", nil, io.Discard, sizes); err != nil {
		t.Fatalf("Exec() error = %v", err)
	}

	if s := <-got; s != (service.TerminalSize{Width: 120, Height: 40}) {
		t.Errorf("service got size %+v, want 120x40", s)
	}

	// After the session ends, further resizes must not block the caller (nothing reads them any more).
	done := make(chan struct{})
	go func() {
		sizes <- domain.TerminalSize{Width: 1, Height: 1}
		sizes <- domain.TerminalSize{Width: 2, Height: 2}
		close(sizes)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("sending sizes after the session ended blocked")
	}
}
