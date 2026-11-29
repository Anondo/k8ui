package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/rivo/tview"
)

// openForwardDialog fetches the pod's or service's ports, then asks which to forward and to which local port.
func openForwardDialog(n *nav.Navigator, d Deps, namespace, name string, service bool) {

	label := "pod/" + name
	if service {
		label = "svc/" + name
	}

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
			switch {
			case err != nil:
				n.Notify("[red]⚠ " + tview.Escape(err.Error()) + "[-]")
			case service && len(ports) == 0:
				n.Notify("[red]⚠ " + tview.Escape(label) + " has no TCP ports to forward[-]")
			default:
				showForwardForm(n, d, domain.ForwardRequest{Namespace: namespace, Service: service, Name: name}, label, ports)
			}
		})
	}()
}

// showForwardForm shows the port picker (or a remote-port field when a pod declares none) and the local port field.
func showForwardForm(n *nav.Navigator, d Deps, req domain.ForwardRequest, label string, ports []domain.Port) {

	form := tview.NewForm()

	remoteField := "Remote port"
	if len(ports) > 0 {
		options := make([]string, len(ports))
		for i, p := range ports {
			options[i] = portOption(p)
		}

		// Picking a port suggests a matching local port.
		form.AddDropDown("Port", options, 0, func(_ string, i int) {
			if i < 0 {
				return
			}
			if item := form.GetFormItemByLabel("Local port"); item != nil {
				item.(*tview.InputField).SetText(strconv.Itoa(suggestLocalPort(int(ports[i].Port))))
			}
		})
	} else {
		form.AddInputField(remoteField, "", 8, tview.InputFieldInteger, nil)
	}

	local := ""
	if len(ports) > 0 {
		local = strconv.Itoa(suggestLocalPort(int(ports[0].Port)))
	}
	form.AddInputField("Local port", local, 8, tview.InputFieldInteger, nil)

	form.AddButton("Forward", func() {

		remote := 0
		if len(ports) > 0 {
			i, _ := form.GetFormItemByLabel("Port").(*tview.DropDown).GetCurrentOption()
			if i >= 0 {
				remote = int(ports[i].Port)
			}
		} else {
			remote, _ = strconv.Atoi(form.GetFormItemByLabel(remoteField).(*tview.InputField).GetText())
		}

		localPort, _ := strconv.Atoi(form.GetFormItemByLabel("Local port").(*tview.InputField).GetText())

		if !validPort(remote) || !validPort(localPort) {
			n.Notify("[red]⚠ ports must be between 1 and 65535[-]")
			return
		}

		req.RemotePort, req.LocalPort = remote, localPort

		f, err := d.Forwards.Start(req)
		if err != nil {
			n.Notify("[red]⚠ " + tview.Escape(err.Error()) + "[-]")
			return
		}

		n.CloseModal()
		n.Notify(fmt.Sprintf("[yellow]⇄ starting localhost:%d → %s[-]", f.LocalPort, tview.Escape(f.Target())))
	})

	form.AddButton("Cancel", n.CloseModal)
	form.SetCancelFunc(n.CloseModal)

	form.
		SetBorder(true).
		SetTitle(" Port-forward " + tview.Escape(label) + " ")

	n.ShowModal(nav.Centered(form, 60, 9), form)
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

// validPort reports whether p is a usable TCP port number.
func validPort(p int) bool {
	return p >= 1 && p <= 65535
}
