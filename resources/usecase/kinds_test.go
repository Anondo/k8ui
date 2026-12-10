package usecase

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
)

func TestAPIResources(t *testing.T) {

	partial := errors.New("couldn't list metrics.k8s.io/v1beta1")
	svc := &fakeK8s{apiResources: func(context.Context) ([]service.APIResourceData, error) {
		return []service.APIResourceData{
			{Group: "example.com", Version: "v1", Resource: "widgets", Kind: "Widget", Namespaced: true, ShortNames: []string{"wd"}, Verbs: []string{"list", "delete"}},
			{Group: "", Version: "v1", Resource: "persistentvolumeclaims", Kind: "PersistentVolumeClaim", Namespaced: true, Verbs: []string{"list", "delete"}},
			{Group: "networking.k8s.io", Version: "v1", Resource: "networkpolicies", Kind: "NetworkPolicy", Namespaced: true, Verbs: []string{"list", "delete"}},
			{Group: "", Version: "v1", Resource: "nodes", Kind: "Node", Verbs: []string{"list", "delete"}},
			{Group: "example.com", Version: "v1", Resource: "readers", Kind: "Reader", Namespaced: true, Verbs: []string{"list"}},
		}, partial
	}}

	uc := NewResources(svc)
	if got := uc.LastAPIResources(); got != nil {
		t.Errorf("LastAPIResources() before any = %v", got)
	}

	got, err := uc.APIResources(context.Background())
	if err != partial {
		t.Errorf("APIResources() error = %v, want the partial failure passed on", err)
	}

	var titles []string
	for _, r := range got {
		titles = append(titles, r.Kind.Title)
	}
	if want := []string{"NetworkPolicies", "Nodes", "PVCs", "Readers", "Widgets"}; !slices.Equal(titles, want) {
		t.Errorf("titles = %q, want %q", titles, want)
	}

	// Kinds k8ui already knows come back as those, so screens recognise them.
	if got[1].Kind != domain.KindNode || got[2].Kind != domain.NamespacedKinds[len(domain.NamespacedKinds)-1] {
		t.Errorf("known kinds = %+v, %+v", got[1].Kind, got[2].Kind)
	}
	if !got[3].Kind.NoDelete || got[4].Kind.NoDelete {
		t.Errorf("NoDelete: readers %v, widgets %v", got[3].Kind.NoDelete, got[4].Kind.NoDelete)
	}
	if w := got[4]; !w.Namespaced || w.ShortNames[0] != "wd" || w.Kind.Group != "example.com" {
		t.Errorf("widgets = %+v", w)
	}
	if last := uc.LastAPIResources(); len(last) != 5 {
		t.Errorf("LastAPIResources() = %v", last)
	}

	// A failure with nothing listed keeps the last list.
	svc.apiResources = func(context.Context) ([]service.APIResourceData, error) { return nil, errors.New("down") }
	if got, err := uc.APIResources(context.Background()); got != nil || err == nil {
		t.Errorf("APIResources() = %v, %v, want the error", got, err)
	}
	if last := uc.LastAPIResources(); len(last) != 5 {
		t.Errorf("LastAPIResources() after a failure = %v, want the last list", last)
	}
}

func TestPlural(t *testing.T) {
	tests := []struct{ kind, resource, want string }{
		{"Endpoints", "endpoints", "Endpoints"},
		{"Ingress", "ingresses", "Ingresses"},
		{"Certificate", "certificates", "Certificates"},
		{"NetworkPolicy", "networkpolicies", "NetworkPolicies"},
		{"Foo", "barz", "barz"},
	}
	for _, tc := range tests {
		if got := plural(tc.kind, tc.resource); got != tc.want {
			t.Errorf("plural(%s, %s) = %s, want %s", tc.kind, tc.resource, got, tc.want)
		}
	}
}
