package domain

// Kinds referenced directly by screens.
var (
	KindNode      = Kind{Title: "Nodes", Version: "v1", Resource: "nodes", Kind: "Node"}
	KindNamespace = Kind{Title: "Namespaces", Version: "v1", Resource: "namespaces", Kind: "Namespace"}
	KindPod       = Kind{Title: "Pods", Version: "v1", Resource: "pods", Kind: "Pod"}
	KindSecret    = Kind{Title: "Secrets", Version: "v1", Resource: "secrets", Kind: "Secret"}
	KindConfigMap = Kind{Title: "ConfigMaps", Version: "v1", Resource: "configmaps", Kind: "ConfigMap"}
	KindService   = Kind{Title: "Services", Version: "v1", Resource: "services", Kind: "Service"}
	KindEvent     = Kind{Title: "Events", Version: "v1", Resource: "events", Kind: "Event"}
)

// NamespacedKinds are the resource types shown on the namespace screen, in display order.
var NamespacedKinds = []Kind{
	KindPod,
	{Title: "Deployments", Group: "apps", Version: "v1", Resource: "deployments", Kind: "Deployment"},
	{Title: "StatefulSets", Group: "apps", Version: "v1", Resource: "statefulsets", Kind: "StatefulSet"},
	{Title: "DaemonSets", Group: "apps", Version: "v1", Resource: "daemonsets", Kind: "DaemonSet"},
	{Title: "Jobs", Group: "batch", Version: "v1", Resource: "jobs", Kind: "Job"},
	{Title: "CronJobs", Group: "batch", Version: "v1", Resource: "cronjobs", Kind: "CronJob"},
	KindService,
	{Title: "Ingresses", Group: "networking.k8s.io", Version: "v1", Resource: "ingresses", Kind: "Ingress"},
	KindConfigMap,
	KindSecret,
	{Title: "PVCs", Version: "v1", Resource: "persistentvolumeclaims", Kind: "PersistentVolumeClaim"},
}

// IsWorkload reports whether kind owns pods through a label selector (so it has pod logs).
func (k Kind) IsWorkload() bool {
	switch k.Group + "/" + k.Kind {
	case "apps/Deployment", "apps/StatefulSet", "apps/DaemonSet", "apps/ReplicaSet", "batch/Job":
		return true
	}
	return false
}
