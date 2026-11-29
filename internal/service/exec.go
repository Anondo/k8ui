package service

import (
	"context"
	"fmt"
	"io"
	"net/http"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
)

// TerminalSize is a TTY size for exec sessions.
type TerminalSize struct {
	Width, Height uint16
}

// sizeQueue adapts a size channel to remotecommand's TerminalSizeQueue; a closed channel ends it.
type sizeQueue <-chan TerminalSize

// Next blocks for the next size, returning nil once the channel is closed.
func (q sizeQueue) Next() *remotecommand.TerminalSize {
	s, ok := <-q
	if !ok {
		return nil
	}
	return &remotecommand.TerminalSize{Width: s.Width, Height: s.Height}
}

// Exec runs cmd in a container on a TTY, streaming stdin/stdout until it exits; exit codes come back as utilexec.ExitError.
func (ks *K8sSvc) Exec(ctx context.Context, namespace, pod, container string, cmd []string, stdin io.Reader, stdout io.Writer, sizes <-chan TerminalSize) error {

	req := ks.clientSet.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(namespace).
		Name(pod).
		SubResource("exec").
		VersionedParams(&v1.PodExecOptions{
			Container: container,
			Command:   cmd,
			Stdin:     true,
			Stdout:    true,
			Stderr:    false, // a TTY merges stderr into stdout
			TTY:       true,
		}, scheme.ParameterCodec)

	spdyExec, err := remotecommand.NewSPDYExecutor(ks.restCfg, http.MethodPost, req.URL())
	if err != nil {
		return fmt.Errorf("failed to set up exec: %v", err)
	}

	// Like kubectl: WebSockets first, falling back to SPDY on older servers or proxies.
	executor := spdyExec
	if ws, err := remotecommand.NewWebSocketExecutor(ks.restCfg, http.MethodGet, req.URL().String()); err == nil {
		if fb, err := remotecommand.NewFallbackExecutor(ws, spdyExec, func(err error) bool {
			return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err)
		}); err == nil {
			executor = fb
		}
	}

	return executor.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdin:             stdin,
		Stdout:            stdout,
		Tty:               true,
		TerminalSizeQueue: sizeQueue(sizes),
	})
}
