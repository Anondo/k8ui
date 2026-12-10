package tui

import (
	"context"
	"fmt"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/cmdlog"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// kindScreenTag marks the screens KindScreen makes, so picking another type replaces the one shown.
const kindScreenTag = "kind"

// KindScreen lists one resource type picked with :, in namespace ("" for all namespaces, or a cluster-wide type).
func KindScreen(n *nav.Navigator, d Deps, res domain.APIResource, namespace string) *nav.Screen {
	return KindScreenAt(n, d, res, namespace, "")
}

// KindScreenAt is KindScreen with the object named selected selected ("" for the first row).
func KindScreenAt(n *nav.Navigator, d Deps, res domain.APIResource, namespace, selected string) *nav.Screen {

	kind := res.Kind
	ctx, cancel := context.WithCancel(n.Context())

	name := kind.Title
	if cmdlog.Resource(kind.Group, kind.Resource) != kind.Resource {
		name += " · " + kind.Group // a CRD's group tells it apart from a same-named type
	}
	title := func() string {
		switch {
		case !res.Namespaced:
			return " " + tview.Escape(name) + " "
		case namespace == "":
			return " " + tview.Escape(name) + " · all namespaces "
		default:
			return " " + tview.Escape(name) + " · " + tview.Escape(namespace) + " "
		}
	}

	desc := NewDescribePane(d.Resources, n)
	items := NewResourceTable(title(), n.SetFocus)
	items.OnNotice(n.Notify)
	if selected != "" {
		items.Prefer(namespace, selected)
	}
	items.OnChange(func(r domain.Row) { desc.Show(kind, r.Namespace, r.Name) })
	items.OnNone(func() { desc.SetMessage("No Resource Selected") })
	bindItemKeys(n, d, items, func() domain.Kind { return kind }, namespace)
	bindActions(n, d, items, func() domain.Kind { return kind }, nil)

	live := newLiveScreen(n, ctx, d)
	live.ages(items)

	// Pods get live CPU and MEM columns.
	metrics := addPodMetrics(n, ctx, d, items, func() domain.Query { return domain.Query{Namespace: namespace} },
		func() bool { return kind == domain.KindPod })
	metrics.poll()

	var w *watcher
	w = live.watch(d.Resources, kind, domain.Query{Namespace: namespace}, func(u domain.ListUpdate) {

		// Not allowed across all namespaces: show the one from -n or the context instead.
		if u.State == domain.WatchNoAccess && res.Namespaced && namespace == "" && d.Namespace != "" {
			namespace = d.Namespace
			items.SetTitle(title())
			n.Notify("[warn]⚠ you can't list " + tview.Escape(kind.Title) + " in all namespaces: showing " + tview.Escape(namespace) + "[-]")
			live.retarget(w, domain.Query{Namespace: namespace})
			return
		}

		showIn(items, kind, func(data *domain.Table) {
			items.SetTitle(fmt.Sprintf("%s(%d) ", title(), len(data.Rows)))
		})(u)
	})

	view := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(items.Layout(), 0, 3, true).
		AddItem(desc.View(), 0, 2, false)

	return live.attach(&nav.Screen{
		Name:      kind.Title,
		Namespace: namespace,
		Tag:       kindScreenTag,
		View:      view,
		Focus:     []tview.Primitive{items.View(), desc.View()},
		Keys:      kindKeys(d.Actions != nil, kind),
		Help:      kindHelp(d.Actions != nil, kind),
		Refresh: func(manual bool) {
			metrics.poll()
			if manual {
				live.refresh()
				desc.Refresh()
			} else {
				desc.RetryFailed()
			}
		},
		OnEsc: func() bool { return clearFocusedFilter(items) },
		OnClose: func() {
			cancel()
			desc.Stop()
		},
	})
}

// kindSpecialKeys are the Keys box lines for what kind's objects can do beyond YAML and actions.
func kindSpecialKeys(kind domain.Kind) string {
	switch {
	case kind == domain.KindPod:
		return "  l / s     Logs / Shell\n" +
			"  f         Port-forward\n"
	case kind.IsWorkload():
		return "  Enter / l Pods / Logs\n"
	case kind == domain.KindService:
		return "  f         Port-forward\n"
	case kind == domain.KindSecret, kind == domain.KindConfigMap:
		return "  x         Values\n"
	}
	return ""
}

// kindKeys is the Keys box of a list opened with :; actions adds the a menu.
func kindKeys(actions bool, kind domain.Kind) string {

	yaml := "  y / E     YAML / Events\n"
	if actions {
		yaml = "  y / a / E YAML / Actions / Events\n"
	}

	return "" +
		"  ↑/↓       Select & describe\n" +
		kindSpecialKeys(kind) +
		yaml +
		"  /         Filter\n" +
		"  o / O     Sort / Reverse\n" +
		"  Tab / :   Next panel / Types\n" +
		"  Esc / r   Back / Refresh\n" +
		"  [accent]?         All keys[-]\n"
}

// kindHelp is the ? help of a list opened with :; actions adds the action keys kind has.
func kindHelp(actions bool, kind domain.Kind) string {

	special := ""
	switch {
	case kind == domain.KindPod:
		special = "  l              Logs\n" +
			"  s              Shell\n" +
			"  f              Port-forward\n" +
			podUsageHelp
	case kind.IsWorkload():
		special = "  Enter          Its pods\n" +
			"  l              Logs of all its pods together\n"
	case kind == domain.KindService:
		special = "  f              Port-forward\n"
	case kind == domain.KindSecret:
		special = "  x              Values (masked)\n"
	case kind == domain.KindConfigMap:
		special = "  x              Values\n"
	}

	acts := ""
	if actions {
		acts = actionsMenuHelp
		if restartable(kind) {
			acts += "  R              Rollout restart\n"
		}
		if scalable(kind) {
			acts += "  S              Scale\n"
		}
		if deletable(kind) {
			acts += deleteHelp
		}
	}

	return "" +
		"[accent]" + tview.Escape(kind.Title) + "[-]\n" +
		"  ↑/↓ j/k        Select (the description follows)\n" +
		special +
		"  y              YAML of the selected item\n" +
		eventsHelpLine +
		acts +
		filterHelp +
		sortHelp +
		"  :              Open another resource type in its place\n" +
		"\n" +
		"[accent]Description[-]\n" +
		"  ↑/↓ PgUp/PgDn  Scroll\n"
}
