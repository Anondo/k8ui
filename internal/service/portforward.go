package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/tools/portforward"
	"k8s.io/client-go/transport/spdy"
)

// PortData is a forwardable TCP port of a pod's container or of a service.
type PortData struct {
	Name      string
	Port      int32
	Target    string
	Container string
}

// forwardErrPattern pulls the local port out of client-go's per-connection forwarding errors.
var forwardErrPattern = regexp.MustCompile(`forwarding (\d+) -> \d+`)

// RouteRuntimeErrors stops client-go from logging runtime errors to stderr (which would corrupt the TUI)
// and passes port-forward connection errors to onForward, keyed by local port.
func RouteRuntimeErrors(onForward func(localPort int, err error)) {
	utilruntime.ErrorHandlers = []utilruntime.ErrorHandler{
		func(_ context.Context, err error, _ string, _ ...interface{}) {
			if m := forwardErrPattern.FindStringSubmatch(err.Error()); m != nil {
				if port, convErr := strconv.Atoi(m[1]); convErr == nil {
					onForward(port, err)
				}
			}
		},
	}
}

// PodPorts lists the TCP ports the pod's containers declare.
func (ks *K8sSvc) PodPorts(ctx context.Context, namespace, pod string) ([]PortData, error) {

	p, err := ks.clientSet.CoreV1().Pods(namespace).Get(ctx, pod, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get pod: %v", err)
	}

	var ports []PortData
	for _, c := range p.Spec.Containers {
		for _, cp := range c.Ports {
			if isTCP(cp.Protocol) {
				ports = append(ports, PortData{Name: cp.Name, Port: cp.ContainerPort, Container: c.Name})
			}
		}
	}

	return ports, nil
}

// ServicePorts lists the service's TCP ports.
func (ks *K8sSvc) ServicePorts(ctx context.Context, namespace, service string) ([]PortData, error) {

	svc, err := ks.clientSet.CoreV1().Services(namespace).Get(ctx, service, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get service: %v", err)
	}

	var ports []PortData
	for _, sp := range svc.Spec.Ports {
		if isTCP(sp.Protocol) {
			ports = append(ports, PortData{Name: sp.Name, Port: sp.Port, Target: sp.TargetPort.String()})
		}
	}

	return ports, nil
}

// ResolveServicePort picks a ready pod behind the service and the container port its servicePort targets, like kubectl does.
func (ks *K8sSvc) ResolveServicePort(ctx context.Context, namespace, service string, servicePort int32) (string, int, error) {

	svc, err := ks.clientSet.CoreV1().Services(namespace).Get(ctx, service, metav1.GetOptions{})
	if err != nil {
		return "", 0, fmt.Errorf("failed to get service: %v", err)
	}

	var sp *v1.ServicePort
	for i := range svc.Spec.Ports {
		if svc.Spec.Ports[i].Port == servicePort {
			sp = &svc.Spec.Ports[i]
		}
	}
	if sp == nil {
		return "", 0, fmt.Errorf("service %s has no port %d", service, servicePort)
	}

	if len(svc.Spec.Selector) == 0 {
		return "", 0, fmt.Errorf("service %s has no selector, so it has no pods to forward to", service)
	}

	pods, err := ks.clientSet.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: metav1.FormatLabelSelector(&metav1.LabelSelector{MatchLabels: svc.Spec.Selector}),
	})
	if err != nil {
		return "", 0, fmt.Errorf("failed to list service pods: %v", err)
	}

	// Deterministic choice: the first ready pod by name.
	sort.Slice(pods.Items, func(i, j int) bool { return pods.Items[i].Name < pods.Items[j].Name })

	for i := range pods.Items {
		pod := &pods.Items[i]
		if !podReady(pod) {
			continue
		}

		port, err := containerPortFor(pod, sp)
		if err != nil {
			return "", 0, err
		}
		return pod.Name, port, nil
	}

	return "", 0, fmt.Errorf("service %s has no ready pods", service)
}

// PortForward forwards localhost:local to pod:remote until ctx is done or the connection is lost; ready runs once listening.
func (ks *K8sSvc) PortForward(ctx context.Context, namespace, pod string, local, remote int, ready func()) error {

	url := ks.clientSet.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(namespace).
		Name(pod).
		SubResource("portforward").
		URL()

	transport, upgrader, err := spdy.RoundTripperFor(ks.restCfg)
	if err != nil {
		return fmt.Errorf("failed to set up port-forward transport: %v", err)
	}

	// Like kubectl: WebSockets first, falling back to SPDY on older servers or proxies.
	dialer := spdy.NewDialer(upgrader, &http.Client{Transport: transport}, http.MethodPost, url)
	if tunneling, err := portforward.NewSPDYOverWebsocketDialer(url, ks.restCfg); err == nil {
		dialer = portforward.NewFallbackDialer(tunneling, dialer, func(err error) bool {
			return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err)
		})
	}

	stopCh := make(chan struct{})
	readyCh := make(chan struct{})

	fw, err := portforward.NewOnAddresses(dialer, []string{"localhost"}, []string{fmt.Sprintf("%d:%d", local, remote)}, stopCh, readyCh, io.Discard, io.Discard)
	if err != nil {
		return fmt.Errorf("failed to set up port-forward: %v", err)
	}

	go func() {
		select {
		case <-readyCh:
			ready()
		case <-ctx.Done():
		}
	}()

	go func() {
		<-ctx.Done()
		close(stopCh)
	}()

	return fw.ForwardPorts()
}

// containerPortFor resolves a service port's targetPort (number or name) to a container port on pod.
func containerPortFor(pod *v1.Pod, sp *v1.ServicePort) (int, error) {

	if sp.TargetPort.StrVal == "" {
		if sp.TargetPort.IntVal == 0 {
			return int(sp.Port), nil // targetPort defaults to port
		}
		return int(sp.TargetPort.IntVal), nil
	}

	for _, c := range pod.Spec.Containers {
		for _, cp := range c.Ports {
			if cp.Name == sp.TargetPort.StrVal {
				return int(cp.ContainerPort), nil
			}
		}
	}

	return 0, fmt.Errorf("pod %s has no container port named %q", pod.Name, sp.TargetPort.StrVal)
}

// podReady reports whether a pod is running, not terminating, and Ready.
func podReady(pod *v1.Pod) bool {

	if pod.Status.Phase != v1.PodRunning || pod.DeletionTimestamp != nil {
		return false
	}

	for _, c := range pod.Status.Conditions {
		if c.Type == v1.PodReady {
			return c.Status == v1.ConditionTrue
		}
	}

	return false
}

// isTCP reports whether a port protocol is TCP (the default); port-forwarding only supports TCP.
func isTCP(p v1.Protocol) bool {
	return p == "" || p == v1.ProtocolTCP
}
