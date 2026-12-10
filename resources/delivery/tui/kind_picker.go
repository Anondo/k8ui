package tui

import (
	"context"
	"slices"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/filter"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/Anondo/k8ui/internal/ui/theme"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Picker layout: title and group columns, then the scope; pickerWidth includes the border.
const (
	pickerTitleWidth = 26
	pickerGroupWidth = 24
	pickerWidth      = 2 + 1 + pickerTitleWidth + 1 + pickerGroupWidth + 1 + 12 + 2
	pickerHeight     = 22
)

// OpenKindPicker lists every resource type the cluster offers (the : key); the chosen one opens in a list, namespaced types in the namespace being viewed, else in all namespaces.
func OpenKindPicker(n *nav.Navigator, d Deps) {

	namespace := n.Namespace()

	list := tview.NewList().
		ShowSecondaryText(false).
		SetHighlightFullLine(true).
		SetSelectedBackgroundColor(theme.Current().SelectionBg).
		SetSelectedTextColor(theme.Current().SelectionFg)

	host := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(list, 0, 1, true)

	footer := tview.NewTextView().SetDynamicColors(true)
	box := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(host, 0, 1, true).
		AddItem(footer, 2, 0, false)
	box.SetBorder(true) // one frame round the list, the filter box and the footer

	scope := "all namespaces"
	if namespace != "" {
		scope = namespace
	}
	note := "" // a warning about the last fetch, shown in the footer
	showFooter := func() {
		text := "[muted]Namespaced types open in " + tview.Escape(scope) + "[-]"
		if note != "" {
			text = note + "\n" + text
		}
		footer.SetText(text)
	}

	var types []domain.APIResource
	var shown []domain.APIResource
	loading := true

	pick := func(res domain.APIResource) {
		n.CloseModal()
		if n.TopTag() == kindScreenTag {
			n.Pop() // one type list at a time: the new one replaces it
		}
		ns := ""
		if res.Namespaced {
			ns = namespace
		}
		if res.Kind.Kind == "Event" && (res.Kind.Group == "" || res.Kind.Group == "events.k8s.io") {
			n.Push(EventsScreen(n, d, eventScope{namespace: ns}))
			return
		}
		n.Push(KindScreen(n, d, res, ns))
	}

	// fill lists the types the filter matches, best matches first.
	var f *filter.List
	fill := func() {
		list.Clear()
		shown = rankTypes(types, f.Text())
		for _, res := range shown {
			list.AddItem(typeLine(res), "", 0, nil)
		}
		switch {
		case loading && len(types) == 0:
			list.AddItem("[warn]loading…[-]", "", 0, nil)
		case len(types) > 0 && len(shown) == 0:
			list.AddItem("[muted]no type matches[-]", "", 0, nil)
		}
		box.SetTitle(f.Title(" Open a resource type ", len(shown), len(types)))
	}
	f = filter.NewList(host, list, n.SetFocus, fill)
	list.SetInputCapture(f.Keys(nil))

	list.SetSelectedFunc(func(i int, _, _ string, _ rune) {
		if i < len(shown) {
			pick(shown[i])
		}
	})

	// While typing, the arrows move in the list and Enter opens the highlighted type.
	f.Input().SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyUp, tcell.KeyDown, tcell.KeyPgUp, tcell.KeyPgDn:
			list.InputHandler()(event, n.SetFocus)
			return nil
		case tcell.KeyEnter:
			if i := list.GetCurrentItem(); i < len(shown) {
				pick(shown[i])
			}
			return nil
		}
		return event
	})

	// The last list shows at once; a fresh one replaces it, so new CRDs appear.
	types = d.Resources.LastAPIResources()
	fill()
	showFooter()

	go func() {
		ctx, cancel := context.WithTimeout(n.Context(), requestTimeout)
		defer cancel()
		fresh, err := d.Resources.APIResources(ctx)

		n.Queue(func() {
			loading = false
			switch {
			case len(fresh) > 0:
				types = fresh
				if err != nil {
					note = "[warn]⚠ " + tview.Escape(cutMiddle(err.Error(), pickerWidth-6)) + "[-]"
				}
			case len(types) > 0:
				note = "[warn]⚠ showing the last list: " + tview.Escape(cutMiddle(errText(err), pickerWidth-30)) + "[-]"
			default:
				note = "[bad]⚠ " + tview.Escape(cutMiddle(errText(err), pickerWidth-6)) + "[-]"
			}
			current := list.GetCurrentItem()
			fill()
			list.SetCurrentItem(current)
			showFooter()
		})
	}()

	n.ShowModal(nav.Centered(box, pickerWidth, pickerHeight), list)
	f.Open()

	// Esc clears what was typed, then closes the picker.
	n.OnModalEsc(func() {
		if !f.Clear() {
			n.CloseModal()
		}
	})
}

// errText is err's message, or a placeholder when there is none.
func errText(err error) string {
	if err == nil {
		return "the cluster listed no resource types"
	}
	return err.Error()
}

// cutMiddle shortens s to width runes, keeping its start and end.
func cutMiddle(s string, width int) string {
	r := []rune(s)
	if len(r) <= width || width < 3 {
		return s
	}
	head := (width - 1) / 2
	return string(r[:head]) + "…" + string(r[len(r)-(width-1-head):])
}

// typeLine is one picker row: title, API group and whether it's cluster-wide.
func typeLine(res domain.APIResource) string {
	group := res.Kind.Group
	if group == "" {
		group = "core"
	}
	scope := ""
	if !res.Namespaced {
		scope = "[muted]cluster-wide[-]"
	}
	return tview.Escape(fit(res.Kind.Title, pickerTitleWidth)) + " [muted]" + tview.Escape(fit(group, pickerGroupWidth)) + "[-] " + scope
}

// fit cuts s to width runes, ending in … when cut, and pads it to width.
func fit(s string, width int) string {
	r := []rune(s)
	if len(r) > width {
		return string(r[:width-1]) + "…"
	}
	return s + strings.Repeat(" ", width-len(r))
}

// rankTypes returns the types matching text, exact names first, then prefixes, then other matches; the title order is kept within each.
func rankTypes(types []domain.APIResource, text string) []domain.APIResource {

	want := strings.ToLower(strings.TrimSpace(text))
	if want == "" {
		return types
	}

	ranked := make([][]domain.APIResource, 3)
	for _, res := range types {
		names := append([]string{res.Kind.Title, res.Kind.Resource, res.Kind.Kind}, res.ShortNames...)
		for i := range names {
			names[i] = strings.ToLower(names[i])
		}
		switch {
		case slices.Contains(names, want):
			ranked[0] = append(ranked[0], res)
		case slices.ContainsFunc(names, func(s string) bool { return strings.HasPrefix(s, want) }):
			ranked[1] = append(ranked[1], res)
		case slices.ContainsFunc(append(names, strings.ToLower(res.Kind.Group)), func(s string) bool { return strings.Contains(s, want) }):
			ranked[2] = append(ranked[2], res)
		}
	}

	return slices.Concat(ranked...)
}
