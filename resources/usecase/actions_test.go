package usecase

import (
	"context"
	"errors"
	"testing"

	"github.com/Anondo/k8ui/domain"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestPodController(t *testing.T) {

	pods := map[string]string{
		"managed":    `{"metadata":{"name":"web-0","ownerReferences":[{"kind":"Node","name":"n1"},{"kind":"ReplicaSet","name":"web-7d4f","controller":true}]}}`,
		"standalone": `{"metadata":{"name":"debug"}}`,
		"broken":     `not json`,
	}

	a := NewActions(&fakeK8s{get: func(_ context.Context, group, version, resource, namespace, name string) ([]byte, error) {
		if resource != "pods" || namespace != "web" {
			t.Errorf("Get(%s, %s) want pods in web", resource, namespace)
		}
		if name == "missing" {
			return nil, errors.New("not found")
		}
		return []byte(pods[name]), nil
	}})

	kind, name, err := a.PodController(context.Background(), "web", "managed")
	if kind != "ReplicaSet" || name != "web-7d4f" || err != nil {
		t.Errorf("managed pod: got %q %q %v, want the controller ReplicaSet web-7d4f", kind, name, err)
	}

	kind, name, err = a.PodController(context.Background(), "web", "standalone")
	if kind != "" || name != "" || err != nil {
		t.Errorf("standalone pod: got %q %q %v, want no controller", kind, name, err)
	}

	if _, _, err := a.PodController(context.Background(), "web", "broken"); err == nil {
		t.Error("undecodable pod: want an error")
	}
	if _, _, err := a.PodController(context.Background(), "web", "missing"); err == nil {
		t.Error("failed get: want an error")
	}
}

func TestDeleteAction(t *testing.T) {

	deploy := domain.NamespacedKinds[1]
	pods := schema.GroupResource{Resource: "pods"}

	var got []string
	result := error(nil)
	a := NewActions(&fakeK8s{delete: func(_ context.Context, group, version, resource, namespace, name string) error {
		got = append(got, group+"/"+version+"/"+resource+" "+namespace+"/"+name)
		return result
	}})

	if err := a.Delete(context.Background(), deploy, "web", "api"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	if len(got) != 1 || got[0] != "apps/v1/deployments web/api" {
		t.Errorf("deleted %v", got)
	}

	// Common failures in plain words; others as they are.
	for _, tc := range []struct {
		err       error
		kind      domain.Kind
		namespace string
		want      string
	}{
		{apierrors.NewForbidden(pods, "web-0", errors.New("rbac")), domain.KindPod, "web", "not allowed: you can't delete pods in web"},
		{apierrors.NewForbidden(pods, "n1", errors.New("rbac")), domain.KindNode, "", "not allowed: you can't delete nodes in this cluster"},
		{apierrors.NewNotFound(pods, "web-0"), domain.KindPod, "web", "pod/web-0 is already gone"},
		{errors.New("connection refused"), domain.KindPod, "web", "connection refused"},
	} {
		result = tc.err
		if err := a.Delete(context.Background(), tc.kind, tc.namespace, "web-0"); err == nil || err.Error() != tc.want {
			t.Errorf("Delete() with %v = %v, want %q", tc.err, err, tc.want)
		}
	}
}
