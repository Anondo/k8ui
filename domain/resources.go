package domain

import "context"

// Kind identifies a resource type the UI can list and describe.
type Kind struct {
	Title    string // display name, e.g. "Deployments"
	Group    string // API group, "" for core
	Version  string // API version, e.g. "v1"
	Resource string // plural REST name, e.g. "deployments"
	Kind     string // object kind, e.g. "Deployment"
}

// Table is a kubectl-get style listing of one kind.
type Table struct {
	Headers []string
	Rows    []Row
}

// Row is one listed object with its display cells.
type Row struct {
	Namespace string
	Name      string
	Cells     []string
}

// Query narrows a listing; empty fields mean all namespaces / no filter.
type Query struct {
	Namespace     string
	FieldSelector string // e.g. "spec.nodeName=node-1"
	LabelSelector string // e.g. "app=api"
}

// ResourceUsecase lists and describes resources of any Kind.
type ResourceUsecase interface {
	List(ctx context.Context, kind Kind, query Query) (*Table, error)
	Describe(ctx context.Context, kind Kind, namespace, name string) (string, error)
	YAML(ctx context.Context, kind Kind, namespace, name string, redactSecretData bool) (string, error)
}
