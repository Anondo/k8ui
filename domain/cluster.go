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

// ContextInfo is one kubeconfig context.
type ContextInfo struct {
	Name      string
	Cluster   string
	User      string
	Namespace string
	Current   bool // the context k8ui is using
}

// ClusterUsecase ...
type ClusterUsecase interface {
	Info() (*ClusterInfo, error)
	Contexts() []ContextInfo
	Version(context.Context) (string, error)
}
