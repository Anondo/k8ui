package tui

import "github.com/Anondo/k8ui/domain"

// Deps bundles the usecases the screens need.
type Deps struct {
	Resources domain.ResourceUsecase
	Nodes     domain.NodeUsecase
	Logs      domain.LogsUsecase
	Data      domain.DataUsecase
	Forwards  domain.ForwardUsecase
	Shell     domain.ShellUsecase
}
