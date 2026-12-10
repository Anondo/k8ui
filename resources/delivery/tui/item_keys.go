package tui

import (
	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
)

// bindItemKeys gives a list of kind's objects its keys: Enter (pods) and l (logs) on workloads, l s f on pods, f on services, x on Secrets and ConfigMaps, y and E on all; rows without a namespace use namespace.
func bindItemKeys(n *nav.Navigator, d Deps, items *ResourceTable, kind func() domain.Kind, namespace string) {

	ns := func(r domain.Row) string {
		if r.Namespace != "" {
			return r.Namespace
		}
		return namespace
	}

	// Enter on a workload (Deployment, StatefulSet, DaemonSet, ReplicaSet, Job) opens its pods.
	items.OnEnter(func(r domain.Row) {
		if k := kind(); k.IsWorkload() {
			n.Push(WorkloadPodsScreen(n, d, k, ns(r), r.Name))
		}
	})

	// l opens logs for a pod, or those of all a workload's pods together.
	items.OnKey('l', func(r domain.Row) {
		switch k := kind(); {
		case k == domain.KindPod:
			n.Push(LogsScreen(n, d, ns(r), r.Name))
		case k.IsWorkload():
			n.Push(WorkloadLogsScreen(n, d, k, ns(r), r.Name))
		}
	})

	// E lists the events about the item (a workload's include its pods').
	items.OnKey('E', func(r domain.Row) {
		n.Push(EventsScreen(n, d, eventScope{namespace: ns(r), kind: kind(), name: r.Name}))
	})

	// s opens a shell in a pod.
	items.OnKey('s', func(r domain.Row) {
		if kind() == domain.KindPod {
			openShell(n, d, ns(r), r.Name)
		}
	})

	// y shows any item's YAML.
	items.OnKey('y', func(r domain.Row) {
		n.Push(YAMLScreen(n, d, kind(), ns(r), r.Name))
	})

	// f port-forwards a pod or service.
	items.OnKey('f', func(r domain.Row) {
		switch kind() {
		case domain.KindPod:
			openForwardDialog(n, d, ns(r), r.Name, false)
		case domain.KindService:
			openForwardDialog(n, d, ns(r), r.Name, true)
		}
	})

	// x opens a secret's values (masked until revealed) or a configmap's values.
	items.OnKey('x', func(r domain.Row) {
		switch kind() {
		case domain.KindSecret:
			n.Push(SecretScreen(n, d, ns(r), r.Name))
		case domain.KindConfigMap:
			n.Push(ConfigMapScreen(n, d, ns(r), r.Name))
		}
	})
}
