package cmdlog

import (
	"regexp"
	"strings"
	"sync"
)

// builtinGroups are API groups whose resources kubectl knows by their plural alone; others are spelled resource.group.
var builtinGroups = map[string]bool{
	"": true, "apps": true, "batch": true, "autoscaling": true, "policy": true,
	"networking.k8s.io": true, "rbac.authorization.k8s.io": true, "storage.k8s.io": true,
	"metrics.k8s.io": true, "coordination.k8s.io": true, "discovery.k8s.io": true,
	"scheduling.k8s.io": true, "node.k8s.io": true, "admissionregistration.k8s.io": true,
	"apiextensions.k8s.io": true, "certificates.k8s.io": true, "events.k8s.io": true,
	"apiregistration.k8s.io": true,
}

// clusterScoped are the built-in resources that have no namespace, so a list of them takes no -A.
var clusterScoped = map[string]bool{
	"nodes": true, "namespaces": true, "persistentvolumes": true, "storageclasses": true,
	"clusterroles": true, "clusterrolebindings": true, "customresourcedefinitions": true,
	"priorityclasses": true, "ingressclasses": true, "csidrivers": true, "csinodes": true,
	"volumeattachments": true, "runtimeclasses": true, "apiservices": true,
	"certificatesigningrequests": true, "mutatingwebhookconfigurations": true,
	"validatingwebhookconfigurations": true,
}

// scopeMu guards clusterScoped, which discovery adds to.
var scopeMu sync.RWMutex

// ClusterScoped records resources found to have no namespace (e.g. a CRD's), so their lists take no -A.
func ClusterScoped(resources ...string) {
	scopeMu.Lock()
	defer scopeMu.Unlock()
	for _, r := range resources {
		clusterScoped[r] = true
	}
}

// Resource names a resource as kubectl takes it, e.g. "deployments" or "widgets.example.com".
func Resource(group, resource string) string {
	if builtinGroups[group] {
		return resource
	}
	return resource + "." + group
}

// Scope is the namespace flag for a list: -n ns, -A for every namespace, nothing for cluster-scoped resources.
func Scope(resource, namespace string) []string {
	scopeMu.RLock()
	cluster := clusterScoped[resource]
	scopeMu.RUnlock()

	switch {
	case namespace != "":
		return []string{"-n", namespace}
	case cluster:
		return nil
	default:
		return []string{"-A"}
	}
}

// Namespace is -n ns for one named object, nothing for a cluster-scoped one.
func Namespace(namespace string) []string {
	if namespace == "" {
		return nil
	}
	return []string{"-n", namespace}
}

// Selectors are the -l and --field-selector flags for the non-empty selectors.
func Selectors(labelSelector, fieldSelector string) []string {
	var out []string
	if labelSelector != "" {
		out = append(out, "-l", labelSelector)
	}
	if fieldSelector != "" {
		out = append(out, "--field-selector", fieldSelector)
	}
	return out
}

// Kubectl builds a kubectl command line from parts, each a word or a slice of words, quoting words a shell would split.
func Kubectl(parts ...any) string {
	words := []string{"kubectl"}
	for _, p := range parts {
		switch v := p.(type) {
		case string:
			if v != "" {
				words = append(words, quote(v))
			}
		case []string:
			for _, w := range v {
				words = append(words, quote(w))
			}
		}
	}
	return strings.Join(words, " ")
}

// plainWord is what a shell takes as one word unquoted.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./:=,@%+-]+$`)

// quote single-quotes w if a shell would split or expand it.
func quote(w string) string {
	if plainWord.MatchString(w) {
		return w
	}
	return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
}
