package domain

import "context"

// ClusterInfo ...
type ClusterInfo struct {
	CurrentContext    string
	ClusterName       string
	APIServerURL      string
	K8sVersion        string
	User              string
	SelectedNamespace string
}

// ClusterUsecase ...
type ClusterUsecase interface {
	Info(context.Context) (*ClusterInfo, error)
}
