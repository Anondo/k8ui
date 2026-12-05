package domain

import (
	"context"
	"fmt"
	"time"
)

// Port is a forwardable TCP port of a pod's container or of a service.
type Port struct {
	Name      string
	Port      int32  // container port (pods) or service port (services)
	Target    string // service targetPort; empty for pods
	Container string // owning container; empty for services
}

// ForwardRequest asks to forward localhost:LocalPort to a pod or service port.
type ForwardRequest struct {
	Namespace  string
	Service    bool   // target is a service (forwarded to one of its ready pods)
	Name       string // pod or service name
	LocalPort  int
	RemotePort int // container port for pods, service port for services
}

// ForwardStatus is a port-forward's lifecycle state.
type ForwardStatus string

// Port-forward states.
const (
	ForwardStarting ForwardStatus = "starting"
	ForwardActive   ForwardStatus = "active"
	ForwardFailed   ForwardStatus = "failed" // never became active
	ForwardClosed   ForwardStatus = "closed" // was active, then ended (e.g. pod went away)
)

// Forward is one port-forward and its current state.
type Forward struct {
	ID int
	ForwardRequest
	Pod     string // pod actually forwarded to (resolved for services)
	PodPort int    // container port actually forwarded to
	Status  ForwardStatus
	Err     string // why it failed/closed, or the latest connection error while active
	Started time.Time
	Removed bool // set on the event emitted when a forward is stopped and removed
}

// Target renders the forwarded target, e.g. "svc/api:80" or "pod/web-0:8080".
func (f Forward) Target() string {
	prefix := "pod/"
	if f.Service {
		prefix = "svc/"
	}
	return fmt.Sprintf("%s%s:%d", prefix, f.Name, f.RemotePort)
}

// ForwardUsecase runs port-forwards in the background, independent of screens.
type ForwardUsecase interface {
	PodPorts(ctx context.Context, namespace, pod string) ([]Port, error)
	ServicePorts(ctx context.Context, namespace, service string) ([]Port, error)
	Start(req ForwardRequest) (Forward, error)
	FreeLocalPort(from int) int // the first local port from `from` up that's free to forward
	Stop(id int)
	StopAll()
	List() []Forward
	Subscribe(f func(Forward)) (unsubscribe func())
}
