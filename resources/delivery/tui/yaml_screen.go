package tui

import (
	"context"
	"regexp"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/clipboard"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

var (
	// yamlKeyLine splits "  - key: value" into indent+dashes, key, separator and value.
	yamlKeyLine = regexp.MustCompile(`^(\s*(?:-\s+)*)("[^"]*"|'[^']*'|[^\s:#'"-][^:#]*?|-[^\s:#][^:#]*?):(\s+|$)(.*)$`)
	// yamlListLine splits "  - value" into indent and value.
	yamlListLine = regexp.MustCompile(`^(\s*)-\s+(.*)$`)
	// yamlScalar matches values shown as literals: numbers, booleans and null.
	yamlScalar = regexp.MustCompile(`^(-?\d+(\.\d+)?|true|false|null|~)$`)
)

// YAMLScreen shows an object's YAML (as kubectl get -o yaml); Secret values stay masked until x.
func YAMLScreen(n *nav.Navigator, d Deps, kind domain.Kind, namespace, name string) *nav.Screen {

	ctx, cancel := context.WithCancel(context.Background())

	sensitive := kind == domain.KindSecret

	// UI goroutine only.
	revealed, wrap := false, true
	raw := ""
	stale, reason := "", "" // deleted marker or failure reason while the shown text is from an earlier load

	view := tview.NewTextView().
		SetDynamicColors(true).
		SetScrollable(true).
		SetWrap(true)
	view.SetBorder(true)
	view.SetText("[yellow]loading...[-]")
	frame := newTitleFrame(view.Box)
	frame.AddItem(view, 0, 1, true)

	ref := strings.ToLower(kind.Kind) + "/" + name

	renderTitle := func() {
		title := " YAML: " + tview.Escape(ref)
		switch {
		case sensitive && revealed:
			title += " · [yellow]secret values revealed[-]"
		case sensitive:
			title += " · [gray]values masked (x to reveal)[-]"
		}
		if !wrap {
			title += " · no wrap"
		}
		if stale != "" {
			title += " " + stale
		}
		frame.setTitle(title+" ", reason)
	}
	renderTitle()

	var g guard
	var rc *reconnector // retries a failed reload; set below

	// load fetches the YAML; keepScroll preserves the reading position (reloads, reveal toggles).
	load := func(manual, keepScroll bool) {

		if !g.start(trackIf(n, manual)) {
			return
		}

		redact := sensitive && !revealed

		go func() {

			reqCtx, reqCancel := context.WithTimeout(ctx, requestTimeout)
			text, err := d.Resources.YAML(reqCtx, kind, namespace, name, redact)
			reqCancel()

			n.Queue(func() {
				g.finish(loadErr(ctx, err))

				row, col := view.GetScrollOffset()

				if err != nil {
					if ctx.Err() != nil {
						return
					}
					if apierrors.IsNotFound(err) {
						rc.done()
					} else {
						rc.failed()
					}
					if raw == "" {
						view.SetText(errorText("failed to load YAML", err))
						return
					}
					notifyGone(n, ref, stale, err, manual)
					stale, reason = staleMarker(err)
					renderTitle()
					return
				}

				rc.done()
				raw, stale, reason = text, "", ""
				view.SetText(highlightYAML(text))
				renderTitle()

				if keepScroll {
					view.ScrollTo(row, col)
				} else {
					view.ScrollToBeginning()
				}
			})
		}()
	}

	view.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {

		if event.Key() != tcell.KeyRune {
			return event
		}

		switch event.Rune() {
		case 'c':
			if raw == "" {
				return nil
			}
			text := raw // what's shown: masked Secret values stay masked
			go func() {
				err := clipboard.Copy([]byte(text))
				n.Queue(func() {
					if err != nil {
						n.Notify("[red]⚠ copy failed: " + tview.Escape(err.Error()) + "[-]")
						return
					}
					n.Notify("[green]✓ copied YAML of " + tview.Escape(ref) + "[-]")
				})
			}()
			return nil
		case 'w':
			wrap = !wrap
			view.SetWrap(wrap)
			renderTitle()
			return nil
		case 'x':
			if sensitive {
				revealed = !revealed
				load(false, true)
			}
			return nil
		case 'e':
			// Edit in $EDITOR; after a save, show the new version where you were reading.
			if d.Actions != nil {
				editObject(n, d, kind, namespace, name, func() { load(false, true) })
			}
			return nil
		}

		return event
	})

	rc = newReconnector(n, ctx, func() { load(false, raw != "") })
	load(false, false)

	rc.screen = &nav.Screen{
		Name:      "yaml " + name,
		Namespace: namespace,
		View:      frame,
		Focus:     []tview.Primitive{view},
		Keys:      yamlKeys(d.Actions != nil),
		Help:      yamlHelp(d.Actions != nil),
		Refresh: func(manual bool) {
			// Like descriptions, YAML only reloads on r so the text doesn't move while reading.
			if manual {
				load(true, true)
			}
		},
		OnClose: func() {
			cancel()
			raw = ""
		},
	}
	return rc.screen
}

// highlightYAML colours keys, list markers, literals and comments, escaping everything else for tview.
func highlightYAML(text string) string {

	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")

	var b strings.Builder
	for _, line := range lines {

		switch trimmed := strings.TrimSpace(line); {
		case strings.HasPrefix(trimmed, "#"):
			b.WriteString("[gray]" + tview.Escape(line) + "[-]")
		default:
			if m := yamlKeyLine.FindStringSubmatch(line); m != nil {
				b.WriteString(markDashes(m[1]) + "[aqua]" + tview.Escape(m[2]) + "[-]:" + m[3] + yamlValue(m[4]))
			} else if m := yamlListLine.FindStringSubmatch(line); m != nil {
				b.WriteString(m[1] + "[gray]-[-] " + yamlValue(m[2]))
			} else {
				b.WriteString(tview.Escape(line))
			}
		}

		b.WriteString("\n")
	}

	return b.String()
}

// markDashes greys the list dashes in a key line's indent.
func markDashes(indent string) string {
	return strings.ReplaceAll(indent, "-", "[gray]-[-]")
}

// yamlValue colours a scalar value: literals yellow, block markers grey, strings as-is.
func yamlValue(v string) string {

	switch {
	case v == "":
		return ""
	case yamlScalar.MatchString(v):
		return "[yellow]" + tview.Escape(v) + "[-]"
	case v == "|" || v == ">" || v == "|-" || v == ">-" || v == "|+" || v == ">+":
		return "[gray]" + v + "[-]"
	default:
		return tview.Escape(v)
	}
}

// notifyGone says in the title that ref was deleted, when err first shows it or a manual reload finds it again (marker is the stale marker shown until now).
func notifyGone(n *nav.Navigator, ref, marker string, err error, manual bool) {
	if apierrors.IsNotFound(err) && (marker != deletedMarker || manual) {
		n.Notify("[red]⚠ " + tview.Escape(ref) + " was deleted[-]")
	}
}
