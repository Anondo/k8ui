//go:build !unix

package tui

import (
	"io"
	"os"

	"github.com/Anondo/k8ui/domain"
	"golang.org/x/term"
)

// shellStdin is plain stdin where cancellable reads aren't implemented; the first keypress after
// returning from a shell may be consumed by the finished session.
type shellStdin struct{ io.Reader }

// newShellStdin wraps stdin for one shell session.
func newShellStdin(int) *shellStdin { return &shellStdin{os.Stdin} }

// Close is a no-op here.
func (s *shellStdin) Close() error { return nil }

// watchTerminalSize sends the size once (no resize signal on this platform); stop closes sizes.
func watchTerminalSize(fd int, sizes chan domain.TerminalSize) (stop func()) {
	if w, h, err := term.GetSize(fd); err == nil {
		sizes <- domain.TerminalSize{Width: uint16(w), Height: uint16(h)}
	}
	return func() { close(sizes) }
}

// terminalFD is the descriptor the shell session reads from and resizes with.
func terminalFD() int {
	return int(os.Stdin.Fd())
}
