package tui

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"k8s.io/apimachinery/pkg/util/duration"
)

// eventScope says whose events to show: a namespace's ("" for all), or one object's.
type eventScope struct {
	namespace string
	kind      domain.Kind // zero for every event in the namespace
	name      string
}

// object reports whether the scope is one object's events.
func (s eventScope) object() bool { return s.name != "" }

// ref names the object, e.g. pod/web-0.
func (s eventScope) ref() string { return objectRef(s.kind, s.name) }

// query lists the scope's events; a workload's are listed for the whole namespace and picked out by name.
func (s eventScope) query(warnings bool) domain.Query {
	var fields []string
	if s.object() && !s.kind.IsWorkload() {
		fields = append(fields, "involvedObject.kind="+s.kind.Kind, "involvedObject.name="+s.name)
	}
	if warnings {
		fields = append(fields, "type=Warning")
	}
	return domain.Query{Namespace: s.namespace, FieldSelector: strings.Join(fields, ",")}
}

// safeChars is the alphabet of generated name parts (pod-template hashes, random suffixes): no vowels, so no words.
const safeChars = "[bcdfghjklmnpqrstvwxz2456789]"

// workloadNames matches the names of what a workload makes: a Deployment's ReplicaSets and their pods,
// a StatefulSet's numbered pods, the pods of the rest.
func workloadNames(kind domain.Kind, name string) *regexp.Regexp {
	n := regexp.QuoteMeta(name)
	switch kind.Kind {
	case "Deployment":
		return regexp.MustCompile(`^` + n + `-` + safeChars + `{1,10}(-` + safeChars + `{5})?$`)
	case "StatefulSet":
		return regexp.MustCompile(`^` + n + `-\d+$`)
	default:
		return regexp.MustCompile(`^` + n + `-` + safeChars + `{5}$`)
	}
}

// about reports whether e is about the scope's object, or (for a workload) its ReplicaSets and pods.
func (s eventScope) about(e *domain.Event, made *regexp.Regexp) bool {
	o := e.Object
	switch {
	case o.Kind == s.kind.Kind && o.Name == s.name:
		return true
	case made == nil:
		return false
	case o.Kind == "Pod", o.Kind == "ReplicaSet" && s.kind.Kind == "Deployment":
		return made.MatchString(o.Name)
	}
	return false
}

// eventDetailHeight fits an event's message and facts on three lines, borders included, so they show even at 24 rows.
const eventDetailHeight = 5

// EventsScreen lists events, newest first, warnings in red; Enter opens the object an event is about.
func EventsScreen(n *nav.Navigator, d Deps, scope eventScope) *nav.Screen {

	ctx, cancel := context.WithCancel(n.Context())

	warnings := false // W: warnings only
	shown, warned := 0, 0

	var made *regexp.Regexp
	if scope.object() && scope.kind.IsWorkload() {
		made = workloadNames(scope.kind, scope.name)
	}

	title := func() string {
		t := " Events · "
		switch {
		case scope.object():
			t = " Events of " + tview.Escape(scope.ref()) + " · "
			if made != nil {
				t = " Events of " + tview.Escape(scope.ref()) + " and its pods · "
			}
		case scope.namespace == "":
			t += "all namespaces · "
		default:
			t += tview.Escape(scope.namespace) + " · "
		}
		switch {
		case warnings:
			t += "[bad]warnings only[-] "
		case warned == 1:
			t += "[bad]1 warning[-] "
		case warned > 0:
			t += fmt.Sprintf("[bad]%d warnings[-] ", warned)
		default:
			t += "no warnings "
		}
		return t + fmt.Sprintf("(%d) ", shown)
	}

	items := NewResourceTable(title(), n.SetFocus)
	items.OnNotice(n.Notify)

	// A workload's events are picked out of the namespace's; the title counts what's listed.
	items.SetDecorator(func(t *domain.Table) *domain.Table {
		out := t
		if made != nil {
			out = &domain.Table{Headers: t.Headers}
			for _, r := range t.Rows {
				if r.Event != nil && scope.about(r.Event, made) {
					out.Rows = append(out.Rows, r)
				}
			}
		}
		shown, warned = len(out.Rows), 0
		for _, r := range out.Rows {
			if r.Event != nil && r.Event.Type == "Warning" {
				warned++
			}
		}
		items.SetTitle(title())
		return out
	})

	detail := tview.NewTextView().SetDynamicColors(true).SetWrap(true).SetWordWrap(true)
	detail.SetBorder(true).SetTitle(" Event ")
	showDetail := func(r domain.Row) {
		e := r.Event
		if e == nil {
			detail.SetTitle(" Event ")
			detail.SetText("[muted]no details[-]")
			return
		}
		detail.SetTitle(" Event: " + tview.Escape(eventRef(e.Object)) + " ")
		detail.SetText(eventText(e, time.Now())).ScrollToBeginning()
	}
	items.OnChange(showDetail)
	items.OnNone(func() {
		detail.SetTitle(" Event ")
		detail.SetText("[muted]No event selected[-]")
	})
	items.OnEnter(func(r domain.Row) {
		if r.Event != nil {
			openEventObject(n, d, r.Event.Object)
		}
	})

	live := newLiveScreen(n, ctx, d)
	live.ages(items)

	sorted := false
	w := live.watch(d.Resources, domain.KindEvent, scope.query(false), showIn(items, domain.KindEvent, func(t *domain.Table) {
		// Newest first, by LAST SEEN, once the columns are known.
		if !sorted {
			sorted = true
			for i, h := range t.Headers {
				if h == "LAST SEEN" {
					items.SetSort(tableSort{col: i})
				}
			}
		}
		if r, ok := items.Selected(); ok {
			showDetail(r) // its count and times may have changed
		}
	}))

	toggleWarnings := func() {
		warnings = !warnings
		items.SetTitle(title())
		items.SetMessage("[warn]loading...[-]")
		live.retarget(w, scope.query(warnings))
	}
	items.View().SetInputCapture(wrapCapture(items.View().GetInputCapture(), func(event *tcell.EventKey) bool {
		if event.Key() == tcell.KeyRune && event.Rune() == 'W' {
			toggleWarnings()
			return true
		}
		return false
	}))

	view := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(items.Layout(), 0, 1, true).
		AddItem(detail, eventDetailHeight, 0, false)

	name := "events"
	if scope.object() {
		name = "events " + scope.ref()
	}
	return live.attach(&nav.Screen{
		Name:      name,
		Namespace: scope.namespace,
		Tag:       kindScreenTag, // picking another type with : replaces it
		View:      view,
		Focus:     []tview.Primitive{items.View(), detail},
		Keys:      eventsKeys,
		Help:      eventsHelp,
		Refresh: func(manual bool) {
			if manual {
				live.refresh()
			}
			if r, ok := items.Selected(); ok {
				showDetail(r) // its "ago"s keep up with LAST SEEN
			}
		},
		OnEsc:   func() bool { return clearFocusedFilter(items) },
		OnClose: cancel,
	})
}

// wrapCapture runs handle before next; a key handle uses goes no further.
func wrapCapture(next func(*tcell.EventKey) *tcell.EventKey, handle func(*tcell.EventKey) bool) func(*tcell.EventKey) *tcell.EventKey {
	return func(event *tcell.EventKey) *tcell.EventKey {
		if handle(event) {
			return nil
		}
		if next != nil {
			return next(event)
		}
		return event
	}
}

// eventRef names an event's object like kubectl, e.g. pod/web-0.
func eventRef(o domain.EventObject) string {
	return strings.ToLower(o.Kind) + "/" + o.Name
}

// eventText is the detail of an event: its whole message, then when, how often and who reported it.
func eventText(e *domain.Event, now time.Time) string {

	ago := func(t time.Time) string {
		if t.IsZero() {
			return "unknown"
		}
		return duration.HumanDuration(max(0, now.Sub(t))) + " ago"
	}

	reason := "[muted]" + tview.Escape(e.Reason) + "[-]"
	if e.Type == "Warning" {
		reason = "[bad]" + tview.Escape(e.Reason) + "[-]"
	}

	facts := []string{"first seen " + ago(e.First), "last " + ago(e.Last)}
	if e.Count == 1 {
		facts = append(facts, "once")
	} else {
		facts = append(facts, fmt.Sprintf("%d times", e.Count))
	}
	if e.Source != "" {
		facts = append(facts, "from "+tview.Escape(e.Source))
	}
	if e.Object.FieldPath != "" {
		facts = append(facts, "in "+tview.Escape(e.Object.FieldPath))
	}

	return reason + ": " + tview.Escape(strings.TrimSpace(e.Message)) + "\n[muted]" + strings.Join(facts, " · ") + "[-]"
}

// openEventObject opens the object an event is about: its node or namespace screen, else its type's list with it selected.
func openEventObject(n *nav.Navigator, d Deps, o domain.EventObject) {

	group, _, found := strings.Cut(o.APIVersion, "/")
	if !found {
		group = "" // core, e.g. "v1"
	}

	switch {
	case group == "" && o.Kind == "Node":
		openIfThere(n, d, o, domain.KindNode, "", func() *nav.Screen { return NodeScreen(n, d, o.Name) })
		return
	case group == "" && o.Kind == "Namespace":
		openIfThere(n, d, o, domain.KindNamespace, "", func() *nav.Screen { return NamespaceScreen(n, d, o.Name) })
		return
	}

	open := func(types []domain.APIResource) bool {
		for _, t := range types {
			if t.Kind.Kind == o.Kind && t.Kind.Group == group {
				ns := ""
				if t.Namespaced {
					ns = o.Namespace
				}
				openIfThere(n, d, o, t.Kind, ns, func() *nav.Screen { return KindScreenAt(n, d, t, ns, o.Name) })
				return true
			}
		}
		return false
	}

	var known []domain.APIResource
	for _, k := range domain.NamespacedKinds {
		known = append(known, domain.APIResource{Kind: k, Namespaced: true})
	}
	if open(known) || open(d.Resources.LastAPIResources()) {
		return
	}

	// A type not seen yet: ask the server which types it has.
	go func() {
		ctx, cancel := context.WithTimeout(n.Context(), requestTimeout)
		types, err := d.Resources.APIResources(ctx)
		cancel()
		n.Queue(func() {
			if !open(types) {
				msg := "[warn]⚠ can't open " + tview.Escape(eventRef(o)) + ": its type isn't served[-]"
				if err != nil && len(types) == 0 {
					msg = "[warn]⚠ can't open " + tview.Escape(eventRef(o)) + ": " + tview.Escape(headline(err)) + "[-]"
				}
				n.Notify(msg)
			}
		})
	}()
}

// openIfThere pushes screen if the event's object still exists, else says it's gone; the screen is left alone if the user moved on meanwhile. A check that fails for another reason opens it anyway.
func openIfThere(n *nav.Navigator, d Deps, o domain.EventObject, kind domain.Kind, namespace string, screen func() *nav.Screen) {

	from := n.Top()
	go func() {
		ctx, cancel := context.WithTimeout(n.Context(), requestTimeout)
		found, err := d.Resources.List(ctx, kind, domain.Query{Namespace: namespace, FieldSelector: "metadata.name=" + o.Name})
		cancel()
		n.Queue(func() {
			switch {
			case n.Top() != from:
			case err == nil && len(found.Rows) == 0:
				n.Notify("[warn]⚠ " + tview.Escape(eventRef(o)) + " no longer exists[-]")
			default:
				n.Push(screen())
			}
		})
	}()
}
