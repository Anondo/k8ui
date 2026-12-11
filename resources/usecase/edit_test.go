package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Anondo/k8ui/domain"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestEditYAML(t *testing.T) {

	secret := `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"db","namespace":"web","resourceVersion":"42",
		"managedFields":[{"manager":"kubectl"}]},"data":{"password":"c2VjcmV0"}}`
	getErr := error(nil)
	a := NewActions(&fakeK8s{get: func(context.Context, string, string, string, string, string) ([]byte, error) {
		return []byte(secret), getErr
	}})

	got, err := a.EditYAML(context.Background(), domain.KindSecret, "web", "db")
	if err != nil {
		t.Fatalf("EditYAML() error = %v", err)
	}

	// Like kubectl edit: values as stored, the resourceVersion kept (it guards the save), managedFields gone.
	for _, want := range []string{"password: c2VjcmV0", `resourceVersion: "42"`} {
		if !strings.Contains(got, want) {
			t.Errorf("EditYAML() lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "managedFields") || strings.Contains(got, "••") {
		t.Errorf("EditYAML() has managedFields or masked values:\n%s", got)
	}

	getErr = apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "db", errors.New("rbac"))
	if _, err := a.EditYAML(context.Background(), domain.KindSecret, "web", "db"); err == nil || err.Error() != "not allowed: you can't read secrets in web" {
		t.Errorf("forbidden: error = %v", err)
	}
}

const editedDeploy = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
  namespace: web
  resourceVersion: "7"
spec:
  replicas: 3
`

func TestApplyYAML(t *testing.T) {

	deploy := domain.NamespacedKinds[1]

	var sent []byte
	var path string
	var dry bool
	result := error(nil)
	a := NewActions(&fakeK8s{replace: func(_ context.Context, group, version, resource, namespace, name string, object []byte, dryRun bool) error {
		sent, dry = object, dryRun
		path = group + "/" + version + "/" + resource + " " + namespace + "/" + name
		return result
	}})

	if err := a.ApplyYAML(context.Background(), deploy, "web", "api", editedDeploy, true); err != nil {
		t.Fatalf("ApplyYAML() error = %v", err)
	}

	// The edit goes as JSON, with its resourceVersion, to the object's own path.
	var obj struct {
		Metadata struct {
			ResourceVersion string `json:"resourceVersion"`
		} `json:"metadata"`
		Spec struct {
			Replicas int `json:"replicas"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(sent, &obj); err != nil || obj.Spec.Replicas != 3 || obj.Metadata.ResourceVersion != "7" {
		t.Errorf("sent %s (%v), want the edit as JSON", sent, err)
	}
	if path != "apps/v1/deployments web/api" || !dry {
		t.Errorf("replaced %s (dry run %v), want apps/v1/deployments web/api as a dry run", path, dry)
	}

	// Server refusals, in plain words.
	gr := schema.GroupResource{Group: "apps", Resource: "deployments"}
	invalid := apierrors.NewInvalid(schema.GroupKind{Group: "apps", Kind: "Deployment"}, "api", nil)
	invalid.ErrStatus.Message = `Deployment.apps "api" is invalid: spec.replicas: Invalid value: -1`
	for _, tc := range []struct {
		err  error
		want string
	}{
		{apierrors.NewConflict(gr, "api", errors.New("the object has been modified")), "deployment/api changed since you opened it"},
		{apierrors.NewForbidden(gr, "api", errors.New("rbac")), "not allowed: you can't edit deployments in web"},
		{apierrors.NewNotFound(gr, "api"), "deployment/api is already gone"},
		{invalid, `Deployment.apps "api" is invalid: spec.replicas: Invalid value: -1`},
		{errors.New("connection refused"), "connection refused"},
	} {
		result = tc.err
		err := a.ApplyYAML(context.Background(), deploy, "web", "api", editedDeploy, false)
		if err == nil || err.Error() != tc.want {
			t.Errorf("server says %v: error = %v, want %q", tc.err, err, tc.want)
		}
	}

	// No permission or a deleted object: no edit of the YAML can fix it.
	for _, refusal := range []error{apierrors.NewForbidden(gr, "api", errors.New("rbac")), apierrors.NewNotFound(gr, "api")} {
		result = refusal
		if err := a.ApplyYAML(context.Background(), deploy, "web", "api", editedDeploy, true); !errors.Is(err, domain.ErrCantEdit) {
			t.Errorf("server says %v: error %v should match domain.ErrCantEdit", refusal, err)
		}
	}
	result = invalid
	if err := a.ApplyYAML(context.Background(), deploy, "web", "api", editedDeploy, true); errors.Is(err, domain.ErrCantEdit) {
		t.Errorf("an invalid edit can be fixed, but %v matches domain.ErrCantEdit", err)
	}

	result = apierrors.NewConflict(gr, "api", errors.New("modified"))
	if err := a.ApplyYAML(context.Background(), deploy, "web", "api", editedDeploy, false); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("a conflict should wrap domain.ErrConflict, got %v", err)
	}
}

func TestApplyYAMLMustStayTheSameObject(t *testing.T) {

	deploy := domain.NamespacedKinds[1]
	a := NewActions(&fakeK8s{replace: func(context.Context, string, string, string, string, string, []byte, bool) error {
		t.Error("an invalid edit reached the server")
		return nil
	}})

	for _, tc := range []struct {
		old, new, want string
	}{
		{"replicas: 3", "replicas: [", "the YAML doesn't parse"},
		{editedDeploy, "- a\n- b\n", "the file must hold one object"},
		{"apiVersion: apps/v1", "apiVersion: apps/v1beta1", "apiVersion must stay apps/v1"},
		{"kind: Deployment", "kind: StatefulSet", "kind must stay Deployment"},
		{"name: api", "name: api2", "metadata.name must stay api"},
		{"namespace: web", "namespace: shop", "metadata.namespace must stay web"},
	} {
		edited := strings.Replace(editedDeploy, tc.old, tc.new, 1)
		err := a.ApplyYAML(context.Background(), deploy, "web", "api", edited, true)
		if err == nil || !strings.HasPrefix(err.Error(), tc.want) {
			t.Errorf("%q → %q: error = %v, want %q", tc.old, tc.new, err, tc.want)
		}
	}

	// A cluster-scoped object can't gain a namespace.
	node := "apiVersion: v1\nkind: Node\nmetadata:\n  name: node-1\n  namespace: web\n"
	if err := a.ApplyYAML(context.Background(), domain.KindNode, "", "node-1", node, true); err == nil || err.Error() != "a Node has no namespace" {
		t.Errorf("node with a namespace: error = %v", err)
	}
}

func TestAPIMessage(t *testing.T) {

	plain := errors.New("plain")
	if apiMessage(plain) != plain {
		t.Error("a plain error should pass through")
	}

	// A status without a message keeps the error as it was.
	empty := &apierrors.StatusError{ErrStatus: metav1.Status{}}
	if apiMessage(empty) != error(empty) {
		t.Error("a status without a message should pass through")
	}
}
