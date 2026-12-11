package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
)

var (
	widgets = domain.APIResource{Kind: domain.Kind{Title: "Widgets", Group: "example.com", Version: "v1", Resource: "widgets", Kind: "Widget"}, Namespaced: true, ShortNames: []string{"wd"}}
	gadgets = domain.APIResource{Kind: domain.Kind{Title: "Gadgets", Group: "example.com", Version: "v1", Resource: "gadgets", Kind: "Gadget"}}
	pdbs    = domain.APIResource{Kind: domain.Kind{Title: "PodDisruptionBudgets", Group: "policy", Version: "v1", Resource: "poddisruptionbudgets", Kind: "PodDisruptionBudget"}, Namespaced: true, ShortNames: []string{"pdb"}}
	podsRes = domain.APIResource{Kind: domain.KindPod, Namespaced: true, ShortNames: []string{"po"}}
	deploys = domain.APIResource{Kind: domain.NamespacedKinds[1], Namespaced: true, ShortNames: []string{"deploy"}}
	readers = domain.APIResource{Kind: domain.Kind{Title: "Readers", Group: "example.com", Version: "v1", Resource: "readers", Kind: "Reader", NoDelete: true}, Namespaced: true}
)

// testTypes is what the fake cluster offers, in title order.
var testTypes = []domain.APIResource{deploys, gadgets, pdbs, podsRes, readers, widgets}

// widgetTable lists two widgets in two namespaces.
func widgetTable() *domain.Table {
	return &domain.Table{Headers: []string{"NAMESPACE", "NAME", "COLOUR"}, Rows: []domain.Row{
		{Namespace: "web", Name: "w1", Cells: []string{"web", "w1", "blue"}},
		{Namespace: "shop", Name: "w2", Cells: []string{"shop", "w2", "red"}},
	}}
}

// kindHarness shows the overview with the fake cluster offering testTypes.
func kindHarness(t *testing.T, act domain.ActionsUsecase) (*harness, *fakeResources) {
	t.Helper()
	deps, res, _, _, _ := testDeps()
	if act != nil {
		deps.Actions = act
	}
	deps.Context, deps.Namespace = "prod-cluster", "shop"
	res.setTypes(testTypes, nil)
	res.set("widgets", widgetTable(), nil)
	h := newHarness(t, deps)
	h.push(MainScreen)
	return h, res
}

// openPicker opens the type picker, as : does.
func (h *harness) openPicker() {
	h.t.Helper()
	h.ui(func() { OpenKindPicker(h.nav, h.deps) })
	h.waitFor("Open a resource type")
}

func TestKindPickerOpensATypeInAllNamespaces(t *testing.T) {

	h, res := kindHarness(t, nil)
	h.openPicker()
	h.waitFor("Widgets", "example.com", "Gadgets", "cluster-wide", "Namespaced types open in all namespaces")

	// Typing narrows the list; Enter opens the highlighted type.
	h.typing("wid")
	h.waitGone("Gadgets")
	h.key(tcell.KeyEnter)

	h.waitTop("Widgets")
	h.waitFor("Widgets · example.com · all namespaces (2)", "w1", "w2", "blue", "Described Widget web/w1")
	if q, _ := res.lastQuery("widgets"); q.Namespace != "" {
		t.Errorf("listed widgets in %q, want all namespaces", q.Namespace)
	}
}

func TestKindPickerUsesTheViewedNamespace(t *testing.T) {

	h, res := kindHarness(t, nil)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.openPicker()
	h.waitFor("Namespaced types open in web")
	h.typing("wd")
	h.key(tcell.KeyEnter)
	h.waitFor("Widgets · example.com · web (2)")
	if q, _ := res.lastQuery("widgets"); q.Namespace != "web" {
		t.Errorf("listed widgets in %q, want web", q.Namespace)
	}

	// A cluster-wide type is listed whole, and replaces the type list shown: Esc goes back to the namespace.
	h.openPicker()
	h.typing("gadget")
	h.key(tcell.KeyEnter)
	h.waitTop("Gadgets")
	h.waitFor(" Gadgets · example.com ")
	if q, _ := res.lastQuery("gadgets"); q.Namespace != "" {
		t.Errorf("listed gadgets in %q, want no namespace", q.Namespace)
	}
	h.key(tcell.KeyEsc)
	h.waitTop("web")
}

func TestKindScreenFallsBackWhenAllNamespacesAreDenied(t *testing.T) {

	h, res := kindHarness(t, nil)
	res.deny("widgets", "")
	h.push(func(n *navT, d Deps) *screenT { return KindScreen(n, d, widgets, "") })

	h.waitFor("you can't list Widgets in all namespaces: showing shop", "Widgets · example.com · shop (2)")
	if q, _ := res.lastQuery("widgets"); q.Namespace != "shop" {
		t.Errorf("listed widgets in %q, want shop", q.Namespace)
	}
}

func TestKindScreenSaysWhenItsTypeIsGone(t *testing.T) {

	h, res := kindHarness(t, nil)
	h.push(func(n *navT, d Deps) *screenT { return KindScreen(n, d, widgets, "") })
	h.waitFor("w1", "w2")

	// The CRD is deleted: the title and the list say the type is gone, not that k8ui is reconnecting.
	res.push("widgets", domain.ListUpdate{State: domain.WatchTypeGone, Err: errors.New("the server could not find the requested resource")})
	s := h.waitFor("type gone", "The cluster no longer has Widgets: the type, or the CRD that defined it, was removed.")
	if strings.Contains(s, "reconnecting") || strings.Contains(s, "w1") || !strings.Contains(s, "No Resource Selected") {
		t.Errorf("a gone type should show neither reconnecting nor its old rows:\n%s", s)
	}

	// Created again: live with its rows.
	res.push("widgets", domain.ListUpdate{State: domain.WatchLive, Table: widgetTable()})
	h.waitFor("w1", "●")
	h.waitGone("type gone")
}

func TestKindPickerSaysWhatFailed(t *testing.T) {

	t.Run("nothing listed", func(t *testing.T) {
		h, res := kindHarness(t, nil)
		res.setTypes(nil, errors.New("connection refused"))
		h.openPicker()
		h.waitFor("⚠ connection refused")
		h.waitGone("loading…")
	})

	t.Run("some groups failed", func(t *testing.T) {
		h, res := kindHarness(t, nil)
		res.setTypes(testTypes, errors.New("couldn't list metrics.k8s.io/v1beta1"))
		h.openPicker()
		h.waitFor("⚠ couldn't list metrics.k8s.io/v1beta1", "Widgets")
	})

	t.Run("last list kept", func(t *testing.T) {
		h, res := kindHarness(t, nil)
		h.openPicker()
		h.waitFor("Widgets")
		h.key(tcell.KeyEsc)
		h.waitGone("Open a resource type")

		res.setTypes(nil, errors.New("connection refused"))
		h.openPicker()
		h.waitFor("Widgets", "⚠ showing the last list: connection refused")
	})

	t.Run("no match", func(t *testing.T) {
		h, _ := kindHarness(t, nil)
		h.openPicker()
		h.waitFor("Widgets")
		h.typing("zzz")
		h.waitFor("no type matches", "(0 of 6)")

		// Esc clears what was typed, then closes the picker.
		h.key(tcell.KeyEsc)
		h.waitFor("Widgets")
		h.key(tcell.KeyEsc)
		h.waitGone("Open a resource type")
	})
}

func TestKindPickerArrowsWhileTyping(t *testing.T) {

	h, _ := kindHarness(t, nil)
	h.openPicker()
	h.waitFor("Widgets")
	h.typing("example")
	h.waitGone("Deployments")
	h.key(tcell.KeyDown) // Gadgets, Readers, Widgets: Readers
	h.key(tcell.KeyEnter)
	h.waitTop("Readers")
}

func TestNamespaceScreenOpensThePickerFromItsLastRow(t *testing.T) {

	h, _ := kindHarness(t, nil)
	h.push(func(n *navT, d Deps) *screenT { return NamespaceScreen(n, d, "web") })
	h.waitFor(": more types…")
	h.key(tcell.KeyEnd)
	h.key(tcell.KeyEnter)
	h.waitFor("Open a resource type", "Namespaced types open in web")
}

func TestBuiltInKindsKeepTheirKeys(t *testing.T) {

	h, res := kindHarness(t, nil)
	res.set("pods", podTable("web-0"), nil)
	h.push(func(n *navT, d Deps) *screenT { return KindScreen(n, d, podsRes, "web") })
	h.waitFor("web-0", "l / s     Logs / Shell", "f         Port-forward", "Tab / :   Next panel / Types")

	h.rune('y')
	h.waitTop("yaml web-0")
}

func TestKindScreenDeletesACustomObject(t *testing.T) {

	act := &fakeActions{}
	h, _ := kindHarness(t, act)
	h.push(func(n *navT, d Deps) *screenT { return KindScreen(n, d, widgets, "") })
	h.waitFor("w1", "y / a / E YAML / Actions / Events")

	h.rune('d')
	h.waitFor("Delete widget/w1?", "Type w1 to confirm:")
	h.typing("w1")
	h.key(tcell.KeyEnter)
	h.waitFor("✓ deleted widget/w1")
	if got := act.deletes(); len(got) != 1 || got[0] != "Widget web/w1" {
		t.Errorf("deleted %v, want [Widget web/w1]", got)
	}
}

func TestKindScreenWithoutDeleteHasNoDelete(t *testing.T) {

	act := &fakeActions{}
	h, res := kindHarness(t, act)
	res.set("readers", &domain.Table{Headers: []string{"NAME"}, Rows: []domain.Row{{Namespace: "web", Name: "r1", Cells: []string{"r1"}}}}, nil)
	h.push(func(n *navT, d Deps) *screenT { return KindScreen(n, d, readers, "web") })
	h.waitFor("r1")
	h.rune('a')
	h.waitFor("Actions: reader/r1", "Edit YAML")
	if strings.Contains(h.text(), "Delete…") {
		t.Error("the Actions menu offers Delete for a type the server can't delete")
	}
}

func TestDeletableKinds(t *testing.T) {

	for _, res := range []domain.APIResource{widgets, gadgets, pdbs} {
		if !deletable(res.Kind) {
			t.Errorf("%s can't be deleted", res.Kind.Title)
		}
	}
	if deletable(readers.Kind) {
		t.Error("a type without the delete verb is deletable")
	}

	crd := domain.Kind{Group: "apiextensions.k8s.io", Kind: "CustomResourceDefinition"}
	for _, kind := range []string{"CustomResourceDefinition", "PersistentVolume", "StorageClass", "Role", "ClusterRole", "RoleBinding", "ClusterRoleBinding"} {
		crd.Kind = kind
		if len(deleteDetails(crd)) == 0 {
			t.Errorf("deleting a %s says nothing about what goes with it", kind)
		}
	}
}

func TestRankTypes(t *testing.T) {

	titles := func(rs []domain.APIResource) string {
		var out []string
		for _, r := range rs {
			out = append(out, r.Kind.Title)
		}
		return strings.Join(out, ",")
	}

	tests := map[string]string{
		"":        "Deployments,Gadgets,PodDisruptionBudgets,Pods,Readers,Widgets",
		"po":      "Pods,PodDisruptionBudgets", // a short name beats a longer prefix match
		"deploy":  "Deployments",
		"PDB":     "PodDisruptionBudgets",
		"example": "Gadgets,Readers,Widgets", // by group
		"ets":     "Gadgets,PodDisruptionBudgets,Widgets",
		"nothing": "",
	}
	for text, want := range tests {
		if got := titles(rankTypes(testTypes, text)); got != want {
			t.Errorf("rankTypes(%q) = %s, want %s", text, got, want)
		}
	}
}

func TestPickerText(t *testing.T) {

	if got := cutMiddle("couldn't list metrics.k8s.io/v1beta1", 15); got != "couldn'…v1beta1" {
		t.Errorf("cutMiddle = %q", got)
	}
	if got := cutMiddle("short", 15); got != "short" {
		t.Errorf("cutMiddle(short) = %q", got)
	}
	if got := fit("ab", 4); got != "ab  " {
		t.Errorf("fit(ab) = %q", got)
	}
	if got := fit("abcdef", 4); got != "abc…" {
		t.Errorf("fit(abcdef) = %q", got)
	}
	if got := errText(nil); got == "" {
		t.Error("errText(nil) is empty")
	}
	if got := typeLine(podsRes); !strings.Contains(got, "core") {
		t.Errorf("typeLine(pods) = %q, want the core group named", got)
	}
}
