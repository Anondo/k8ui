package tui

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/filter"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
	"golang.org/x/term"
)

// openShell opens an interactive shell in the pod, asking which container when there are several.
func openShell(n *nav.Navigator, d Deps, namespace, pod string) {

	go func() {

		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		cs, err := d.Logs.Containers(ctx, namespace, pod)
		cancel()

		n.Queue(func() {

			if err != nil {
				n.Notify("[bad]⚠ " + tview.Escape(err.Error()) + "[-]")
				return
			}

			// Init containers have finished (or are being retried), so they can't be exec'd into.
			var running []domain.Container
			def := 0
			for _, c := range cs {
				if c.Init {
					continue
				}
				if c.Default {
					def = len(running)
				}
				running = append(running, c)
			}

			switch len(running) {
			case 0:
				n.Notify("[bad]⚠ " + tview.Escape(pod) + " has no containers to shell into[-]")
			case 1:
				runShell(n, d, namespace, pod, running[0].Name)
			default:
				pickContainer(n, pod, running, def, func(name string) { runShell(n, d, namespace, pod, name) })
			}
		})
	}()
}

// pickContainer shows a container list in a dialog, filtered with /, and calls onPick with the chosen name (UI goroutine only).
func pickContainer(n *nav.Navigator, pod string, cs []domain.Container, def int, onPick func(string)) {

	list := tview.NewList().ShowSecondaryText(false)
	list.SetBorder(true)
	host := tview.NewFlex().SetDirection(tview.FlexRow).AddItem(list, 0, 1, true)

	width := 44 // room for the title with a filter's count and text
	for _, c := range cs {
		if w := len(c.Name) + len(c.State) + 8; w > width {
			width = w
		}
	}

	// fill lists the containers the / filter matches, the default one selected if it's listed.
	var f *filter.List
	fill := func() {
		list.Clear()
		shown, current := 0, -1
		for i, c := range cs {
			if !f.Matches(c.Name, c.State) {
				continue
			}
			if i == def {
				current = shown
			}
			name := c.Name
			list.AddItem(tview.Escape(name)+"  "+stateText(c.State), "", 0, func() {
				n.CloseModal()
				onPick(name)
			})
			shown++
		}
		if current >= 0 {
			list.SetCurrentItem(current)
		}
		list.SetTitle(cutTagged(f.Title(" Shell: pick a container ", shown, len(cs)), width-2))
	}
	f = filter.NewList(host, list, n.SetFocus, fill)
	list.SetInputCapture(f.Keys(nil))
	fill()

	n.ShowModal(nav.Centered(host, width, len(cs)+3), list) // +1 row for the filter box

	// Esc leaves the filter box, then clears the filter, then closes the picker.
	n.OnModalEsc(func() {
		switch {
		case f.Editing():
			f.Clear()
			n.SetFocus(list)
		case f.Clear():
		default:
			n.CloseModal()
		}
	})
}

// runShell hands the terminal to a shell in the container, then restores k8ui and reports how it ended (UI goroutine only).
func runShell(n *nav.Navigator, d Deps, namespace, pod, container string) {

	var (
		code int
		err  error
	)

	suspended := n.Suspend(func() {
		code, err = startShellSession(d, namespace, pod, container)
	})

	target := tview.Escape(pod + "/" + container)

	switch {
	case !suspended:
		n.Notify("[bad]⚠ could not hand over the terminal for a shell[-]")
	case err != nil && noShell(err):
		n.Notify("[bad]⚠ no shell in " + target + ": the image has no /bin/sh (e.g. distroless)[-]")
	case err != nil:
		n.Notify("[bad]⚠ shell in " + target + " failed: " + tview.Escape(shorten(err.Error(), 90)) + "[-]")
	case code == 126 || code == 127:
		n.Notify(fmt.Sprintf("[bad]⚠ no usable shell in %s (exit %d): the image may not include /bin/sh[-]", target, code))
	case code != 0:
		n.Notify(fmt.Sprintf("[muted]shell in %s exited with code %d[-]", target, code))
	default:
		n.Notify("[muted]shell in " + target + " closed[-]")
	}
}

// noShell reports whether an exec error means the container has no /bin/sh.
func noShell(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "no such file or directory") ||
		strings.Contains(msg, "executable file not found") ||
		strings.Contains(msg, "not found in $PATH")
}

// shorten cuts s to at most max runes, marking the cut with an ellipsis.
func shorten(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

// startShellSession runs a shell session; tests replace it so no real terminal is taken over.
var startShellSession = shellSession

// shellSession runs one interactive session on the raw terminal while k8ui is suspended.
func shellSession(d Deps, namespace, pod, container string) (int, error) {

	fd := terminalFD()

	_, _ = fmt.Fprintf(os.Stdout, "\r\n\x1b[1mk8ui\x1b[0m: shell in %s/%s (container %s). Type exit to return to k8ui.\r\n\r\n", namespace, pod, container)

	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return 0, fmt.Errorf("failed to set up the terminal: %v", err)
	}
	defer func() { _ = term.Restore(fd, oldState) }()

	stdin := newShellStdin(fd)
	defer func() { _ = stdin.Close() }()

	sizes := make(chan domain.TerminalSize, 1)
	stopSizes := watchTerminalSize(fd, sizes)
	defer stopSizes()

	return d.Shell.Exec(context.Background(), namespace, pod, container, os.Getenv("TERM"), stdin, os.Stdout, sizes)
}
