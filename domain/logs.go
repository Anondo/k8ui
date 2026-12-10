package domain

import (
	"context"
	"io"
	"time"
)

// Container is one container of a pod, as listed in the logs screen.
type Container struct {
	Name     string
	Init     bool   // init container
	State    string // e.g. "Running", "Waiting: CrashLoopBackOff"
	Restarts int32
	Default  bool // kubectl's default container for logs/exec
}

// LogOptions selects which log stream to open.
type LogOptions struct {
	Container  string
	Previous   bool      // the previous (terminated) instance, like kubectl logs -p
	Timestamps bool      // prefix each line with its timestamp
	TailLines  int64     // start from the last N lines; 0 means all
	Since      time.Time // only lines from then on; zero for no limit
}

// LogsUsecase opens container log streams.
type LogsUsecase interface {
	Containers(ctx context.Context, namespace, pod string) ([]Container, error)
	Stream(ctx context.Context, namespace, pod string, opts LogOptions) (io.ReadCloser, error)
	PodSelector(ctx context.Context, kind Kind, namespace, name string) (string, error)
	// FollowPods records one `kubectl logs -l` command for following many pods' logs; calls made with the returned context are covered by it.
	FollowPods(ctx context.Context, namespace, labelSelector string, tail int64, maxPods int) (context.Context, func(error))
}
