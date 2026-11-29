package cmd

import (
	"fmt"
	"os"

	ctui "github.com/Anondo/k8ui/cluster/delivery/tui"
	cusecase "github.com/Anondo/k8ui/cluster/usecase"
	"github.com/Anondo/k8ui/internal/service"
	rtui "github.com/Anondo/k8ui/resources/delivery/tui"
	rusecase "github.com/Anondo/k8ui/resources/usecase"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/spf13/cobra"
)

var rootCMD = &cobra.Command{
	Use:           "k8ui",
	Short:         "Dashboard for you k8s cluster",
	SilenceUsage:  true, // don't dump usage on runtime errors
	SilenceErrors: true, // Execute prints the error once
	RunE:          k8ui,
}

// k8sOpts holds the kubeconfig flag values.
var k8sOpts service.Options

func init() {
	f := rootCMD.PersistentFlags()
	f.StringVar(&k8sOpts.Kubeconfig, "kubeconfig", "", "path to the kubeconfig file (default: $KUBECONFIG or ~/.kube/config)")
	f.StringVar(&k8sOpts.Context, "context", "", "kubeconfig context to use (default: current-context)")
	f.StringVarP(&k8sOpts.Namespace, "namespace", "n", "", "namespace to use (default: the context's namespace)")
}

func k8ui(cmd *cobra.Command, args []string) error {

	k8sService, err := service.NewK8s(k8sOpts)
	if err != nil {
		return err
	}

	clusterUsecase := cusecase.NewCluster(k8sService)
	nodeUsecase := rusecase.NewNode(k8sService)
	nssUsecase := rusecase.NewNamespace(k8sService)

	nodeDescriptionChan := make(chan string)
	namespaceDescriptionChan := make(chan string)

	clusterDelivery := ctui.NewCluster(clusterUsecase)
	rsrcNodeDelivery := rtui.NewNode(nodeUsecase, nodeDescriptionChan)
	rsrcNamespaceDelivery := rtui.NewNamespace(nssUsecase, namespaceDescriptionChan)

	clusterInfoBox, err := clusterDelivery.ClusterInfo()
	if err != nil {
		return err
	}

	nodesTable := rsrcNodeDelivery.List()
	nssTable := rsrcNamespaceDelivery.List()

	app := tview.NewApplication()

	// queue applies UI updates from background goroutines on the app's event loop.
	queue := func(f func()) { app.QueueUpdateDraw(f) }

	// Load cluster data in the background so the UI shows up immediately.
	go clusterDelivery.LoadVersion(queue)
	go rsrcNodeDelivery.Load(queue)
	go rsrcNamespaceDelivery.Load(queue)

	nonInteractableRow := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(clusterInfoBox, 0, 3, false).  // 3/4 width
		AddItem(instructionBox(), 0, 1, false) // 1/4 width

	nodesNSRow := tview.NewFlex().SetDirection(tview.FlexColumn).
		AddItem(nodesTable, 0, 3, true).
		AddItem(nssTable, 0, 1, false)

	descBox := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true).
		SetScrollable(true).
		SetText("No Resource Selected")

	descBox.
		SetBorder(true).
		SetTitle(" Description ")

	go showDescriptions(nodeDescriptionChan, descBox, queue)
	go showDescriptions(namespaceDescriptionChan, descBox, queue)

	root := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nonInteractableRow, 10, 1, false). // ~fixed height row for top
		AddItem(nodesNSRow, 0, 3, true).
		AddItem(descBox, 0, 2, false)

	root.
		SetBorder(true).
		SetTitle(" K8UI ")

	// focusOrder is the Tab cycle; the description box is included so it can be scrolled.
	focusOrder := []tview.Primitive{nodesTable, nssTable, descBox}

	// Global key handling (Tab/Shift+Tab to switch panels, q to quit)
	root.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyTab:
			app.SetFocus(nextFocus(focusOrder, app.GetFocus(), 1))
			return nil
		case tcell.KeyBacktab:
			app.SetFocus(nextFocus(focusOrder, app.GetFocus(), -1))
			return nil
		}

		switch event.Rune() {
		case 'q', 'Q':
			app.Stop()
			return nil
		}
		return event
	})

	if err := app.SetRoot(root, true).EnableMouse(true).Run(); err != nil {
		return fmt.Errorf("failed to run app: %v", err)
	}

	return nil
}

// Execute ...
func Execute() {
	if err := rootCMD.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err.Error())
		os.Exit(1)
	}
}

// showDescriptions renders each description from ch into box, scrolled to the top.
func showDescriptions(ch <-chan string, box *tview.TextView, queue func(func())) {
	for description := range ch {
		queue(func() {
			box.SetText(description)
			box.ScrollToBeginning()
		})
	}
}

// nextFocus returns the primitive step positions from current in order, wrapping around.
func nextFocus(order []tview.Primitive, current tview.Primitive, step int) tview.Primitive {
	idx := 0
	for i, p := range order {
		if p == current {
			idx = i
			break
		}
	}
	return order[(idx+step+len(order))%len(order)]
}

func instructionBox() *tview.TextView {
	keysText := "" +
		"[yellow]Global[-]\n" +
		"  Tab/⇧Tab  Switch panel\n" +
		"  q         Quit\n" +
		"[yellow]Tables[-]\n" +
		"  ↑/↓       Move\n" +
		"  Enter     Describe\n" +
		"[yellow]Description[-]\n" +
		"  ↑/↓ PgUp/PgDn Scroll\n"

	keysBox := tview.NewTextView().
		SetText(keysText).
		SetDynamicColors(true)

	keysBox.
		SetBorder(true).
		SetTitle(" Keys ")

	return keysBox
}
