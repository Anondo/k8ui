//go:build unix

package tui

import (
	"io"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
)

// pipe returns a connected reader and writer, closed when the test ends.
func pipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close(); _ = w.Close() })
	return r, w
}

func TestShellStdinReads(t *testing.T) {

	r, w := pipe(t)
	in := newShellStdin(int(r.Fd()))
	defer func() { _ = in.Close() }()

	if _, err := w.Write([]byte("ls\n")); err != nil {
		t.Fatal(err)
	}

	buf := make([]byte, 16)
	n, err := in.Read(buf)
	if err != nil || string(buf[:n]) != "ls\n" {
		t.Errorf("Read() = %q, %v; want ls\\n", buf[:n], err)
	}
}

func TestShellStdinCloseUnblocksRead(t *testing.T) {

	r, _ := pipe(t)
	in := newShellStdin(int(r.Fd()))

	got := make(chan error, 1)
	go func() {
		_, err := in.Read(make([]byte, 16))
		got <- err
	}()

	// No input arrives; closing must end the pending read so it can't swallow a later keypress.
	time.Sleep(2 * stdinPollMillis * time.Millisecond)
	if err := in.Close(); err != nil {
		t.Fatal(err)
	}
	_ = in.Close() // idempotent

	select {
	case err := <-got:
		if err != io.EOF {
			t.Errorf("Read() after Close = %v, want io.EOF", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Read() stayed blocked after Close")
	}
}

func TestShellStdinReadError(t *testing.T) {

	r, _ := pipe(t)
	fd := int(r.Fd())
	in := newShellStdin(fd)
	defer func() { _ = in.Close() }()

	_ = r.Close() // the descriptor is now invalid

	if _, err := in.Read(make([]byte, 1)); err == nil {
		t.Error("Read() on a closed descriptor should fail")
	}
}

func TestWatchTerminalSizeStops(t *testing.T) {

	// A pipe has no terminal size, so nothing is sent, but resizes and stop must still be handled.
	r, _ := pipe(t)
	sizes := make(chan domain.TerminalSize, 1)

	stop := watchTerminalSize(int(r.Fd()), sizes)

	if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)

	done := make(chan struct{})
	go func() { stop(); close(done) }()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stop() blocked")
	}

	if _, ok := <-sizes; ok {
		t.Error("no size expected for a non-terminal")
	}
	if _, ok := <-sizes; ok {
		t.Error("sizes should be closed after stop()")
	}
}

func TestTerminalFD(t *testing.T) {
	if got := terminalFD(); got != int(os.Stdin.Fd()) {
		t.Errorf("terminalFD() = %d, want stdin", got)
	}
}
