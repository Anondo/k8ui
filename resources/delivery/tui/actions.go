package tui

import (
	"context"
	"fmt"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/Anondo/k8ui/internal/ui/theme"
	"github.com/rivo/tview"
)

// action is one entry of the a menu; key also runs it directly.
type action struct {
	key   rune
	label string
	run   func(r domain.Row)
}

// actionKeys are the keys actions can have, bound on every table with actions.
var actionKeys = []rune{'R', 'S', 'C', 'D', 'e', 'd'}

// rowActions lists what can be done to rows of kind; none with --read-only. done runs after an action
// succeeds (e.g. to refresh the list).
func rowActions(n *nav.Navigator, d Deps, kind domain.Kind, done func()) []action {

	if d.Actions == nil {
		return nil
	}

	var acts []action
	if restartable(kind) {
		acts = append(acts, action{'R', "Rollout restart", func(r domain.Row) { confirmRestart(n, d, kind, r, done) }})
	}
	if scalable(kind) {
		acts = append(acts, action{'S', "Scale…", func(r domain.Row) { openScale(n, d, kind, r, done) }})
	}
	if kind == domain.KindNode {
		acts = append(acts,
			action{'C', "Cordon / Uncordon…", func(r domain.Row) { confirmCordon(n, d, r, done) }},
			action{'D', "Drain…", func(r domain.Row) { confirmDrain(n, d, r, done) }})
	}
	// Every kind can be edited.
	acts = append(acts, action{'e', "Edit YAML…", func(r domain.Row) { editObject(n, d, kind, r.Namespace, r.Name, done) }})
	if deletable(kind) {
		acts = append(acts, action{'d', "Delete…", func(r domain.Row) { confirmDelete(n, d, kind, r, done) }})
	}

	return acts
}

// deletable reports whether rows of kind can be deleted: any kind the server allows, but never nodes or namespaces.
func deletable(kind domain.Kind) bool {
	return kind != domain.KindNode && kind != domain.KindNamespace && !kind.NoDelete
}

// restartable reports whether rows of kind can be rollout-restarted.
func restartable(kind domain.Kind) bool {
	return kind.Group == "apps" && (kind.Kind == "Deployment" || kind.Kind == "StatefulSet" || kind.Kind == "DaemonSet")
}

// scalable reports whether rows of kind can be scaled.
func scalable(kind domain.Kind) bool {
	return kind.Group == "apps" && (kind.Kind == "Deployment" || kind.Kind == "StatefulSet")
}

// bindActions adds the a menu and each action's own key to t. kind returns the kind of t's rows (it can
// change, as on the namespace screen); done runs after an action succeeds.
func bindActions(n *nav.Navigator, d Deps, t *ResourceTable, kind func() domain.Kind, done func()) {

	if d.Actions == nil {
		return
	}

	t.OnKey('a', func(r domain.Row) {
		showActionMenu(n, kind(), r, rowActions(n, d, kind(), done))
	})

	for _, key := range actionKeys {
		t.OnKey(key, func(r domain.Row) {
			for _, a := range rowActions(n, d, kind(), done) {
				if a.key == key {
					a.run(r)
					return
				}
			}
		})
	}
}

// showActionMenu lists the actions for the selected row; each runs on its key, Enter or a click.
func showActionMenu(n *nav.Navigator, kind domain.Kind, r domain.Row, acts []action) {

	target := objectRef(kind, r.Name)

	if len(acts) == 0 {
		n.Notify("[warn]no actions for " + tview.Escape(target) + "[-]")
		return
	}

	list := tview.NewList().
		ShowSecondaryText(false).
		SetHighlightFullLine(true).
		SetSelectedBackgroundColor(theme.Current().SelectionBg).
		SetSelectedTextColor(theme.Current().SelectionFg)

	width := len([]rune(target)) + 14
	for _, a := range acts {
		list.AddItem(a.label, "", a.key, func() {
			n.CloseModal()
			a.run(r)
		})
		width = max(width, len([]rune(a.label))+10)
	}

	// A name wider than the screen: Centered shrinks the menu, and the title loses its end rather than tview cutting its start.
	if room := n.DialogWidth(); room > 0 {
		width = min(width, room)
	}
	list.
		SetBorder(true).
		SetTitle(" " + cutTagged("Actions: "+tview.Escape(target), width-4) + " ")

	n.ShowModal(nav.Centered(list, width, len(acts)+2), list)
}

// objectRef names an object like kubectl does, e.g. "pod/web-0".
func objectRef(kind domain.Kind, name string) string {
	return strings.ToLower(kind.Kind) + "/" + name
}

// confirmDelete asks before deleting r. Pods a controller will replace need a y; anything else needs its
// name typed.
func confirmDelete(n *nav.Navigator, d Deps, kind domain.Kind, r domain.Row, done func()) {

	target := objectRef(kind, r.Name)

	ask := func(details []string, heavy bool) {
		c := confirmation{
			title:     "Delete " + target,
			namespace: r.Namespace,
			details:   details,
			verb:      "Delete",
			run: func() {
				runActionSaying(n, func(ctx context.Context) (string, error) {
					gone, err := d.Actions.Delete(ctx, kind, r.Namespace, r.Name)
					if !gone {
						return "delete requested: " + target + " is still terminating", err
					}
					return "deleted " + target, err
				}, done)
			},
		}
		if heavy {
			c.typed = r.Name
		}
		showConfirm(n, d, c)
	}

	if kind != domain.KindPod {
		ask(deleteDetails(kind), true)
		return
	}

	// Whether the pod comes back depends on what owns it.
	open := showLoading(n, "Delete "+target)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()

		ownerKind, owner, phase, err := d.Actions.PodController(ctx, r.Namespace, r.Name)

		n.Queue(func() {
			if open() {
				ask(podDeleteDetails(ownerKind, owner, phase, err))
			}
		})
	}()
}

// podDeleteDetails says whether a deleted pod comes back, and so whether deleting it is heavy.
func podDeleteDetails(ownerKind, owner, phase string, err error) ([]string, bool) {

	by := tview.Escape(ownerKind + " " + owner)
	finished := phase == "Succeeded" || phase == "Failed"

	switch {
	case err != nil:
		return []string{"[warn]Couldn't check whether a controller will replace this pod.[-]"}, true
	case ownerKind == "" && finished:
		return []string{"[warn]No controller owns this pod and it has finished (" + phase + "): its logs are lost.[-]"}, true
	case ownerKind == "":
		return []string{"[warn]No controller owns this pod: it won't come back.[-]"}, true
	case finished:
		return []string{"[warn]Owned by " + by + ", but it has finished (" + phase + "): nothing replaces it, and its logs are lost.[-]"}, true
	case ownerKind == "ReplicaSet" || ownerKind == "StatefulSet" || ownerKind == "DaemonSet":
		return []string{"Managed by " + by + ": a new pod will replace it."}, false
	case ownerKind == "Job":
		return []string{"Owned by " + by + ": it starts a new pod if it hasn't finished."}, false
	case ownerKind == "Node":
		return []string{"A static pod of node " + tview.Escape(owner) + ": the kubelet recreates it."}, false
	default:
		return []string{"Managed by " + by + ", which should replace it."}, false
	}
}

// deleteDetails says what else goes when an object of kind is deleted.
func deleteDetails(kind domain.Kind) []string {

	switch kind.Kind {
	case "Deployment":
		return []string{"Its ReplicaSets and pods are deleted too."}
	case "StatefulSet":
		return []string{"Its pods are deleted too; their PVCs are kept."}
	case "DaemonSet":
		return []string{"Its pods are deleted from every node."}
	case "Job":
		return []string{"Its pods are deleted too."}
	case "CronJob":
		return []string{"Its jobs and their pods are deleted too."}
	case "Service":
		return []string{"Traffic to it stops being routed to its pods."}
	case "Ingress":
		return []string{"Outside traffic it routes stops reaching the cluster."}
	case "ConfigMap", "Secret":
		return []string{"Pods that use it may fail to start or restart."}
	case "PersistentVolumeClaim":
		return []string{"If the volume's reclaim policy is Delete, its data is lost."}
	case "PersistentVolume":
		return []string{"If its reclaim policy is Delete, its data is lost."}
	case "StorageClass":
		return []string{"New PVCs that ask for it can't get a volume."}
	case "CustomResourceDefinition":
		return []string{"[warn]Every object of this type is deleted too, in every namespace.[-]"}
	case "Role", "ClusterRole":
		return []string{"Whoever it grants access to loses that access."}
	case "RoleBinding", "ClusterRoleBinding":
		return []string{"Its users, groups and service accounts lose the access it grants."}
	}

	return nil
}

// runAction makes a change in the background, then reports it in the title and calls done if it worked.
func runAction(n *nav.Navigator, success string, change func(ctx context.Context) error, done func()) {
	runActionSaying(n, func(ctx context.Context) (string, error) { return success, change(ctx) }, done)
}

// runActionSaying is runAction for a change that says how it went, e.g. deleted or still terminating.
func runActionSaying(n *nav.Navigator, change func(ctx context.Context) (string, error), done func()) {

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()

		success, err := change(ctx)

		n.Queue(func() {
			if err != nil {
				n.Notify(fmt.Sprintf("[bad]✗ %s[-]", tview.Escape(err.Error())))
				return
			}
			n.Notify("[good]✓ " + tview.Escape(success) + "[-]")
			if done != nil {
				done()
			}
		})
	}()
}
