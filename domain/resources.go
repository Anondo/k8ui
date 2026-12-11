package domain

import (
	"context"
	"time"
)

// Kind identifies a resource type the UI can list and describe.
type Kind struct {
	Title    string // display name, e.g. "Deployments"
	Group    string // API group, "" for core
	Version  string // API version, e.g. "v1"
	Resource string // plural REST name, e.g. "deployments"
	Kind     string // object kind, e.g. "Deployment"
	NoDelete bool   // the server doesn't allow deleting these
}

// APIResource is a resource type the cluster offers, built-in or from a CRD.
type APIResource struct {
	Kind       Kind
	Namespaced bool
	ShortNames []string // e.g. "deploy" for Deployments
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
	Created   time.Time     // creationTimestamp, so AGE can be kept current; zero if unknown
	Resources *PodResources // a pod's requests and limits; nil for other kinds
	Event     *Event        // what an event says; nil for other kinds
}

// Event is what an event says about an object.
type Event struct {
	Type, Reason, Message string // Type is Normal or Warning
	Object                EventObject
	Count                 int32
	First, Last           time.Time // when it was first and last seen
	Source                string    // who reported it, e.g. "kubelet on node-1"
}

// EventObject is the object an event is about.
type EventObject struct {
	Kind, APIVersion, Namespace, Name string
	FieldPath                         string // the part of it, e.g. spec.containers{main}
}

// PodResources are a pod's summed requests and limits: millicores and bytes, 0 when unset.
type PodResources struct {
	CPURequest, CPULimit, MemRequest, MemLimit int64
}

// PodMetric is a pod's live use: millicores and bytes.
type PodMetric struct {
	CPU, Memory int64
}

// Query narrows a listing; empty fields mean all namespaces / no filter.
type Query struct {
	Namespace     string
	FieldSelector string // e.g. "spec.nodeName=node-1"
	LabelSelector string // e.g. "app=api"
}

// WatchState says how a watched listing is being kept up to date.
type WatchState int

const (
	WatchLive         WatchState = iota + 1 // changes arrive as they happen
	WatchReconnecting                       // the connection dropped; trying again
	WatchPolling                            // the cluster doesn't allow watching it: listed every WatchOptions.Poll
	WatchNoAccess                           // the user may not list it (403); tried again now and then in case that changes
	WatchTypeGone                           // the cluster no longer serves the type (404), e.g. its CRD was deleted; tried again now and then in case it's back
)

// ListUpdate is the latest state of a watched listing.
type ListUpdate struct {
	Table *Table // the whole listing as it now is; nil until a list has succeeded
	Err   error  // why the last list or watch failed; nil when all is well
	State WatchState
}

// WatchOptions tunes Watch.
type WatchOptions struct {
	Resync time.Duration // list again this often, to freshen time-based columns like AGE (0: never)
	Poll   time.Duration // how often to list when the cluster won't allow a watch (0: list once)
}

// ResourceUsecase lists and describes resources of any Kind.
type ResourceUsecase interface {
	List(ctx context.Context, kind Kind, query Query) (*Table, error)
	// Watch lists kind, then follows its changes, calling update with the whole listing whenever it
	// changes (at most a few times a second). It reconnects by itself, and blocks until ctx is done.
	Watch(ctx context.Context, kind Kind, query Query, opts WatchOptions, update func(ListUpdate))
	Describe(ctx context.Context, kind Kind, namespace, name string) (string, error)
	YAML(ctx context.Context, kind Kind, namespace, name string, redactSecretData bool) (string, error)
	// APIResources lists the resource types the cluster offers, sorted by title; on a partial failure it returns those it got with an error.
	APIResources(ctx context.Context) ([]APIResource, error)
	// PodMetrics returns the live use of the pods query's namespace and labels cover, by "namespace/name".
	PodMetrics(ctx context.Context, query Query) (map[string]PodMetric, error)
	// LastAPIResources returns what APIResources last got, nil before it has got any.
	LastAPIResources() []APIResource
}
