package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// openForwardDialog fetches the pod's or service's ports, then asks which to forward and to which local port.
func openForwardDialog(n *nav.Navigator, d Deps, namespace, name string, service bool) {

	label := "pod/" + name
	if service {
		label = "svc/" + name
	}
	open := showLoading(n, "Port-forward "+label)

	go func() {

		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()

		var (
			ports []domain.Port
			err   error
		)
		if service {
			ports, err = d.Forwards.ServicePorts(ctx, namespace, name)
		} else {
			ports, err = d.Forwards.PodPorts(ctx, namespace, name)
		}

		n.Queue(func() {
			if !open() {
				return // cancelled while loading
			}
			switch {
			case err != nil:
				n.CloseModal()
				n.Notify("[bad]⚠ " + tview.Escape(err.Error()) + "[-]")
			case service && len(ports) == 0:
				n.CloseModal()
				n.Notify("[bad]⚠ " + tview.Escape(label) + " has no TCP ports to forward[-]")
			default:
				showForwardForm(n, d, domain.ForwardRequest{Namespace: namespace, Service: service, Name: name}, label, ports)
			}
		})
	}()
}

// showForwardForm shows the port picker (or a remote-port field when a pod declares none), the local port field and, below them, why the ports can't be used.
func showForwardForm(n *nav.Navigator, d Deps, req domain.ForwardRequest, label string, ports []domain.Port) {

	form := tview.NewForm()
	problem := tview.NewTextView().SetDynamicColors(true)
	problem.SetBorderPadding(0, 0, 1, 1)

	remoteField := "Remote port"
	if len(ports) > 0 {
		options := make([]string, len(ports))
		for i, p := range ports {
			options[i] = portOption(p)
		}

		// Picking a port suggests a matching local port that is free.
		form.AddDropDown("Port", options, 0, func(_ string, i int) {
			if i < 0 {
				return
			}
			if item := form.GetFormItemByLabel("Local port"); item != nil {
				item.(*tview.InputField).SetText(strconv.Itoa(d.Forwards.FreeLocalPort(suggestLocalPort(int(ports[i].Port)))))
			}
		})
	} else {
		form.AddInputField(remoteField, "", numberFieldWidth, nil, nil)
	}

	local := ""
	if len(ports) > 0 {
		local = strconv.Itoa(d.Forwards.FreeLocalPort(suggestLocalPort(int(ports[0].Port))))
	}
	form.AddInputField("Local port", local, numberFieldWidth, nil, nil)

	// typed reads the typed ports; complete also reports empty fields, as on Forward.
	typed := func(complete bool) (remote, localPort int, err error) {
		if len(ports) > 0 {
			i, _ := form.GetFormItemByLabel("Port").(*tview.DropDown).GetCurrentOption()
			if i >= 0 {
				remote = int(ports[i].Port)
			}
		} else if remote, err = parsePort("remote port", form.GetFormItemByLabel(remoteField).(*tview.InputField).GetText(), complete); err != nil {
			return 0, 0, err
		}
		localPort, err = parsePort("local port", form.GetFormItemByLabel("Local port").(*tview.InputField).GetText(), complete)
		return remote, localPort, err
	}

	show := func(err error) {
		problem.SetText("")
		if err != nil {
			problem.SetText("[bad]⚠ " + tview.Escape(err.Error()) + "[-]")
		}
	}

	// refuse shows why the ports can't be used; from the Forward button it puts focus in the field at fault: the remote port if it's that, else the local one.
	refuse := func(err error) {
		show(err)
		if _, button := form.GetFocusedItemIndex(); button < 0 {
			return // Enter in a field: focus stays there
		}
		field := "Local port"
		if in, ok := form.GetFormItemByLabel(remoteField).(*tview.InputField); ok {
			if _, bad := parsePort("remote port", in.GetText(), true); bad != nil {
				field = remoteField
			}
		}
		focusField(n, form, form.GetFormItemIndex(field))
	}

	// forward starts the forward, or shows why it can't, keeping the dialog open.
	forward := func() {

		remote, localPort, err := typed(true)
		if err != nil {
			refuse(err)
			return
		}

		req.RemotePort, req.LocalPort = remote, localPort

		f, err := d.Forwards.Start(req)
		if err != nil {
			refuse(err)
			return
		}

		n.CloseModal()
		n.Notify(fmt.Sprintf("[warn]⇄ starting localhost:%d → %s[-]", f.LocalPort, tview.Escape(f.Target())))
	}

	// The reason shows as you type (an empty field only counts on Forward); Enter in a port field forwards, staying in the field if it can't.
	for _, field := range []string{remoteField, "Local port"} {
		if item, ok := form.GetFormItemByLabel(field).(*tview.InputField); ok {
			item.SetChangedFunc(func(string) {
				_, _, err := typed(false)
				show(err)
			})
			onEnter(item, func() bool { forward(); return true })
		}
	}

	// Enter on the closed port list forwards too; ↓ opens the list, and Enter in it picks a port.
	if dd, ok := form.GetFormItemByLabel("Port").(*tview.DropDown); ok {
		dd.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
			if event.Key() == tcell.KeyEnter && !dd.IsOpen() {
				forward()
				return nil
			}
			return event
		})
	}

	addButton(form, "Forward", forward)
	addButton(form, "Cancel", n.CloseModal)
	form.SetCancelFunc(n.CloseModal)

	box := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(form, 0, 1, true).
		AddItem(problem, 2, 0, false)
	box.
		SetBorder(true).
		SetTitle(" Port-forward " + tview.Escape(label) + " ")

	n.ShowModal(nav.Centered(box, 60, 11), form)
}

// portOption renders a port for the picker, e.g. "8080 · http (app)" or "80 · http → web".
func portOption(p domain.Port) string {

	parts := []string{strconv.Itoa(int(p.Port))}
	if p.Name != "" {
		parts = append(parts, p.Name)
	}

	text := strings.Join(parts, " · ")
	switch {
	case p.Target != "" && p.Target != strconv.Itoa(int(p.Port)):
		text += " → " + p.Target
	case p.Container != "":
		text += " (" + p.Container + ")"
	}

	return tview.Escape(text)
}

// suggestLocalPort proposes a local port: the same number, or +8000 below 1024 (binding those needs root), e.g. 80 → 8080.
func suggestLocalPort(remote int) int {
	if remote < 1024 {
		return remote + 8000
	}
	return remote
}

// parsePort reads a typed port number for field; an empty one is an error only when required.
func parsePort(field, text string, required bool) (int, error) {

	text = strings.TrimSpace(text)
	if text == "" {
		if required {
			return 0, fmt.Errorf("%s: type a port", field)
		}
		return 0, nil
	}

	p, err := strconv.ParseInt(text, 10, 64)
	switch {
	case err != nil && !errors.Is(err, strconv.ErrRange):
		return 0, fmt.Errorf("%s: not a whole number", field)
	case err != nil, p < 1, p > 65535:
		return 0, fmt.Errorf("%s: must be between 1 and 65535", field)
	}

	return int(p), nil
}
