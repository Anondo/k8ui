package domain

import (
	"context"
	"io"
)

// TerminalSize is the local terminal's size, sent to the remote TTY on start and resize.
type TerminalSize struct {
	Width, Height uint16
}

// ShellUsecase runs interactive shells in containers.
type ShellUsecase interface {
	// Exec runs a shell (bash, else sh) on a TTY until it exits; the exit code is returned without an error.
	Exec(ctx context.Context, namespace, pod, container, term string, stdin io.Reader, stdout io.Writer, sizes <-chan TerminalSize) (int, error)
}
