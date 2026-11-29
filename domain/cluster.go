package domain

import "context"

// ClusterInfo ...
type ClusterInfo struct {
	CurrentContext    string
	ClusterName       string
	APIServerURL      string
	User              string
	SelectedNamespace string
}

// ClusterUsecase ...
type ClusterUsecase interface {
	Info() (*ClusterInfo, error)
	Version(context.Context) (string, error)
}
