package usecase

import (
	"context"
	"errors"
	"io"
	"regexp"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/cmdlog"
	"github.com/Anondo/k8ui/internal/service"
	utilexec "k8s.io/client-go/util/exec"
)

// termPattern accepts only safe TERM values, since TERM is put into a shell command.
var termPattern = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)

// Shell ...
type Shell struct {
	k8sSvc service.K8sService
}

// NewShell ...
func NewShell(ksvc service.K8sService) domain.ShellUsecase {
	return &Shell{
		k8sSvc: ksvc,
	}
}

// Exec starts bash (falling back to sh) with the local TERM, returning the shell's exit code.
func (s *Shell) Exec(ctx context.Context, namespace, pod, container, term string, stdin io.Reader, stdout io.Writer, sizes <-chan domain.TerminalSize) (int, error) {

	if !termPattern.MatchString(term) {
		term = "xterm"
	}

	script := "TERM=" + term + "; export TERM; command -v bash >/dev/null 2>&1 && exec bash || exec sh"

	// Bridge the domain size channel to the service type. Once the session ends nothing reads svcSizes,
	// so stop forwarding then (but keep draining sizes until the caller closes it).
	svcSizes := make(chan service.TerminalSize, 1)
	done := make(chan struct{})
	go func() {
		defer close(svcSizes)
		for sz := range sizes {
			select {
			case svcSizes <- service.TerminalSize{Width: sz.Width, Height: sz.Height}:
			case <-done:
			}
		}
	}()

	var c []string
	if container != "" {
		c = []string{"-c", container}
	}
	ctx, end := cmdlog.Group(ctx, s.k8sSvc, cmdlog.Kubectl("exec", "-it", pod, "-n", namespace, c, "--", "sh", "-c", "bash || sh"), true)

	err := s.k8sSvc.Exec(ctx, namespace, pod, container, []string{"/bin/sh", "-c", script}, stdin, stdout, svcSizes)
	close(done)
	end(err)

	var exitErr utilexec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitStatus(), nil
	}

	return 0, err
}
