package tui

import (
	"time"

	"github.com/Anondo/k8ui/domain"
)

// Deps bundles the usecases the screens need.
type Deps struct {
	Resources domain.ResourceUsecase
	Nodes     domain.NodeUsecase
	Logs      domain.LogsUsecase
	Data      domain.DataUsecase
	Forwards  domain.ForwardUsecase
	Shell     domain.ShellUsecase
	Actions   domain.ActionsUsecase // nil with --read-only: no action menu or action keys
	Context   string                // kubeconfig context in use, shown in confirmation dialogs
	Namespace string                // -n, else the context's namespace, else "default"; offered when namespaces can't be listed
	Poll      time.Duration         // how often to list what can't be watched (--refresh; 0: only on r)
}
