package domain

import "testing"

func TestForwardTarget(t *testing.T) {

	tests := []struct {
		name string
		f    Forward
		want string
	}{
		{"pod", Forward{ForwardRequest: ForwardRequest{Name: "web-0", RemotePort: 8080}}, "pod/web-0:8080"},
		{"service", Forward{ForwardRequest: ForwardRequest{Service: true, Name: "api", RemotePort: 80}}, "svc/api:80"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.f.Target(); got != tt.want {
				t.Errorf("Target() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestKindIsWorkload(t *testing.T) {

	want := map[string]bool{
		"Pods":         false,
		"Deployments":  true,
		"StatefulSets": true,
		"DaemonSets":   true,
		"Jobs":         true,
		"CronJobs":     false, // owns Jobs, not pods directly
		"Services":     false,
		"Ingresses":    false,
		"ConfigMaps":   false,
		"Secrets":      false,
		"PVCs":         false,
	}

	for _, k := range NamespacedKinds {
		w, ok := want[k.Title]
		if !ok {
			t.Errorf("unexpected kind %q in NamespacedKinds; add it to this test", k.Title)
			continue
		}
		if got := k.IsWorkload(); got != w {
			t.Errorf("%s.IsWorkload() = %v, want %v", k.Title, got, w)
		}
	}

	rs := Kind{Group: "apps", Version: "v1", Resource: "replicasets", Kind: "ReplicaSet"}
	if !rs.IsWorkload() {
		t.Error("ReplicaSet should be a workload")
	}

	// The group matters: a same-named kind from another API group isn't a workload.
	other := Kind{Group: "example.com", Kind: "Deployment"}
	if other.IsWorkload() {
		t.Error("example.com/Deployment should not be a workload")
	}
}
