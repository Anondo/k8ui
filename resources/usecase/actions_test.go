package usecase

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Anondo/k8ui/domain"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestPodController(t *testing.T) {

	pods := map[string]string{
		"managed":    `{"metadata":{"name":"web-0","ownerReferences":[{"kind":"Node","name":"n1"},{"kind":"ReplicaSet","name":"web-7d4f","controller":true}]},"status":{"phase":"Running"}}`,
		"standalone": `{"metadata":{"name":"debug"},"status":{"phase":"Succeeded"}}`,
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

	kind, name, phase, err := a.PodController(context.Background(), "web", "managed")
	if kind != "ReplicaSet" || name != "web-7d4f" || phase != "Running" || err != nil {
		t.Errorf("managed pod: got %q %q %q %v, want the controller ReplicaSet web-7d4f, Running", kind, name, phase, err)
	}

	kind, name, phase, err = a.PodController(context.Background(), "web", "standalone")
	if kind != "" || name != "" || phase != "Succeeded" || err != nil {
		t.Errorf("standalone pod: got %q %q %q %v, want no controller, Succeeded", kind, name, phase, err)
	}

	if _, _, _, err := a.PodController(context.Background(), "web", "broken"); err == nil {
		t.Error("undecodable pod: want an error")
	}
	if _, _, _, err := a.PodController(context.Background(), "web", "missing"); err == nil {
		t.Error("failed get: want an error")
	}
}

func TestDeleteAction(t *testing.T) {

	deploy := domain.NamespacedKinds[1]
	pods := schema.GroupResource{Resource: "pods"}

	var got []string
	result := error(nil)
	a := NewActions(&fakeK8s{
		delete: func(_ context.Context, group, version, resource, namespace, name string) error {
			got = append(got, group+"/"+version+"/"+resource+" "+namespace+"/"+name)
			return result
		},
		get: func(_ context.Context, _, _, _, _, name string) ([]byte, error) {
			return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "deployments"}, name)
		},
	})

	if gone, err := a.Delete(context.Background(), deploy, "web", "api"); err != nil || !gone {
		t.Fatalf("Delete() = %v, %v; want gone", gone, err)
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
		if _, err := a.Delete(context.Background(), tc.kind, tc.namespace, "web-0"); err == nil || err.Error() != tc.want {
			t.Errorf("Delete() with %v = %v, want %q", tc.err, err, tc.want)
		}
	}
}

func TestDeleteSaysWhetherItsGone(t *testing.T) {

	for name, tc := range map[string]struct {
		object string
		getErr error
		gone   bool
	}{
		"gone":                    {getErr: apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, "web-0")},
		"held by a finalizer":     {object: `{"metadata":{"name":"web-0","deletionTimestamp":"2026-12-08T10:00:00Z","finalizers":["qa.example/hold"]}}`},
		"replaced under the name": {object: `{"metadata":{"name":"web-0"}}`, gone: true},
		"can't be checked":        {getErr: errors.New("connection refused")},
		"unreadable":              {object: `{`},
	} {
		if tc.getErr != nil && apierrors.IsNotFound(tc.getErr) {
			tc.gone = true
		}
		a := NewActions(&fakeK8s{
			delete: func(context.Context, string, string, string, string, string) error { return nil },
			get: func(context.Context, string, string, string, string, string) ([]byte, error) {
				return []byte(tc.object), tc.getErr
			},
		})
		gone, err := a.Delete(context.Background(), domain.KindPod, "web", "web-0")
		if err != nil || gone != tc.gone {
			t.Errorf("%s: Delete() = %v, %v; want gone %v", name, gone, err, tc.gone)
		}
	}
}

func TestRolloutRestart(t *testing.T) {

	deploy := domain.NamespacedKinds[1]
	saved := now
	now = func() time.Time { return time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC) }
	t.Cleanup(func() { now = saved })

	object := `{"spec":{"replicas":2}}`
	var patches []string
	patchErr := error(nil)
	a := NewActions(&fakeK8s{
		get: func(context.Context, string, string, string, string, string) ([]byte, error) {
			return []byte(object), nil
		},
		patch: func(_ context.Context, group, version, resource, namespace, name, sub string, p []byte) error {
			patches = append(patches, resource+" "+namespace+"/"+name+" "+sub+" "+string(p))
			return patchErr
		},
	})

	// Like kubectl: stamping the pod template rolls the pods.
	if err := a.RolloutRestart(context.Background(), deploy, "web", "api"); err != nil {
		t.Fatalf("RolloutRestart() error = %v", err)
	}
	want := `deployments web/api  {"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":"2026-12-01T10:30:00Z"}}}}}`
	if len(patches) != 1 || patches[0] != want {
		t.Errorf("patches = %q\nwant [%q]", patches, want)
	}

	// A paused Deployment wouldn't roll.
	object = `{"spec":{"paused":true}}`
	err := a.RolloutRestart(context.Background(), deploy, "web", "api")
	if err == nil || err.Error() != "deployment/api is paused: resume its rollout first" {
		t.Errorf("paused: error = %v", err)
	}

	object = `nope`
	if err := a.RolloutRestart(context.Background(), deploy, "web", "api"); err == nil {
		t.Error("undecodable object: want an error")
	}

	// Permission errors in plain words, from the read or the patch.
	object, patchErr = `{}`, apierrors.NewForbidden(schema.GroupResource{Resource: "deployments"}, "api", errors.New("rbac"))
	err = a.RolloutRestart(context.Background(), deploy, "web", "api")
	if err == nil || err.Error() != "not allowed: you can't restart deployments in web" {
		t.Errorf("forbidden patch: error = %v", err)
	}

	a = NewActions(&fakeK8s{get: func(context.Context, string, string, string, string, string) ([]byte, error) {
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "deployments"}, "api")
	}})
	if err := a.RolloutRestart(context.Background(), deploy, "web", "api"); err == nil || err.Error() != "deployment/api is already gone" {
		t.Errorf("missing: error = %v", err)
	}
}

func TestReplicas(t *testing.T) {

	deploy := domain.NamespacedKinds[1]
	hpas := `{"items":[
		{"metadata":{"name":"other"},"spec":{"scaleTargetRef":{"kind":"Deployment","name":"web"}}},
		{"metadata":{"name":"sts-hpa"},"spec":{"scaleTargetRef":{"kind":"StatefulSet","name":"api"}}},
		{"metadata":{"name":"api-hpa"},"spec":{"scaleTargetRef":{"kind":"Deployment","name":"api"}}}]}`

	object, listErr := `{"spec":{"replicas":3}}`, error(nil)
	var getErr error
	a := NewActions(&fakeK8s{
		get: func(context.Context, string, string, string, string, string) ([]byte, error) {
			return []byte(object), getErr
		},
		list: func(_ context.Context, group, version, resource, namespace, _ string) ([]byte, error) {
			if group+"/"+version+"/"+resource+" "+namespace != "autoscaling/v2/horizontalpodautoscalers web" {
				t.Errorf("listed %s/%s/%s in %q", group, version, resource, namespace)
			}
			return []byte(hpas), listErr
		},
	})

	n, hpa, err := a.Replicas(context.Background(), deploy, "web", "api")
	if n != 3 || hpa != "api-hpa" || err != nil {
		t.Errorf("Replicas() = %d, %q, %v; want 3 and the HPA targeting this Deployment", n, hpa, err)
	}

	// Unset means the API default of 1; no matching HPA means none.
	object, hpas = `{"spec":{}}`, `{"items":[]}`
	if n, hpa, err := a.Replicas(context.Background(), deploy, "web", "api"); n != 1 || hpa != "" || err != nil {
		t.Errorf("Replicas() = %d, %q, %v; want 1 and no HPA", n, hpa, err)
	}

	// The HPA is only a warning: if it can't be checked, there's none.
	for _, broken := range []struct {
		body string
		err  error
	}{{"", errors.New("forbidden")}, {"nope", nil}} {
		hpas, listErr = broken.body, broken.err
		if n, hpa, err := a.Replicas(context.Background(), deploy, "web", "api"); n != 1 || hpa != "" || err != nil {
			t.Errorf("HPA lookup failing (%v): Replicas() = %d, %q, %v", broken, n, hpa, err)
		}
	}

	object = `nope`
	if _, _, err := a.Replicas(context.Background(), deploy, "web", "api"); err == nil {
		t.Error("undecodable object: want an error")
	}
	getErr = errors.New("connection refused")
	if _, _, err := a.Replicas(context.Background(), deploy, "web", "api"); err == nil {
		t.Error("failed read: want an error")
	}
}

func TestScale(t *testing.T) {

	sts := domain.NamespacedKinds[2]
	var patches []string
	patchErr := error(nil)
	a := NewActions(&fakeK8s{patch: func(_ context.Context, group, version, resource, namespace, name, sub string, p []byte) error {
		patches = append(patches, group+"/"+resource+" "+namespace+"/"+name+" "+sub+" "+string(p))
		return patchErr
	}})

	// Through the scale subresource, like kubectl scale.
	if err := a.Scale(context.Background(), sts, "web", "db", 0); err != nil {
		t.Fatalf("Scale() error = %v", err)
	}
	if want := `apps/statefulsets web/db scale {"spec":{"replicas":0}}`; len(patches) != 1 || patches[0] != want {
		t.Errorf("patches = %q, want [%q]", patches, want)
	}

	if err := a.Scale(context.Background(), sts, "web", "db", -1); err == nil {
		t.Error("negative replicas: want an error")
	}

	patchErr = apierrors.NewForbidden(schema.GroupResource{Resource: "statefulsets"}, "db", errors.New("rbac"))
	if err := a.Scale(context.Background(), sts, "web", "db", 2); err == nil || err.Error() != "not allowed: you can't scale statefulsets in web" {
		t.Errorf("forbidden: error = %v", err)
	}
}
