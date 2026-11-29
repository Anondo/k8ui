//go:build unix

package tui

import (
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/Anondo/k8ui/domain"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// stdinPollMillis is how often a pending stdin read checks whether the session has ended.
const stdinPollMillis = 100

// shellStdin reads the terminal but returns io.EOF once stopped, so no read is left blocked to swallow
// the first keypress after k8ui resumes.
type shellStdin struct {
	fd   int
	stop chan struct{}
	once sync.Once
}

// newShellStdin wraps the terminal's stdin for one shell session.
func newShellStdin(fd int) *shellStdin {
	return &shellStdin{fd: fd, stop: make(chan struct{})}
}

// Read waits (polling) for input or for Close, whichever comes first.
func (s *shellStdin) Read(p []byte) (int, error) {
	for {
		select {
		case <-s.stop:
			return 0, io.EOF
		default:
		}

		fds := []unix.PollFd{{Fd: int32(s.fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, stdinPollMillis)
		if err == unix.EINTR || n == 0 {
			continue
		}
		if err != nil {
			return 0, err
		}

		return unix.Read(s.fd, p)
	}
}

// Close ends the session's reads.
func (s *shellStdin) Close() error {
	s.once.Do(func() { close(s.stop) })
	return nil
}

// watchTerminalSize sends the terminal size now and on every resize until the returned stop func runs,
// which also closes sizes.
func watchTerminalSize(fd int, sizes chan domain.TerminalSize) (stop func()) {

	send := func() {
		w, h, err := term.GetSize(fd)
		if err != nil {
			return
		}
		// Keep only the latest size if the previous one hasn't been taken yet.
		select {
		case <-sizes:
		default:
		}
		sizes <- domain.TerminalSize{Width: uint16(w), Height: uint16(h)}
	}

	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)

	done := make(chan struct{})
	finished := make(chan struct{})

	send()
	go func() {
		defer close(finished)
		for {
			select {
			case <-done:
				return
			case <-winch:
				send()
			}
		}
	}()

	return func() {
		signal.Stop(winch)
		close(done)
		<-finished
		close(sizes)
	}
}

// terminalFD is the descriptor the shell session reads from and resizes with.
func terminalFD() int {
	return int(os.Stdin.Fd())
}
