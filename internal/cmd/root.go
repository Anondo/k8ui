package cmd

import (
	"fmt"
	"os"
	"time"

	ctui "github.com/Anondo/k8ui/cluster/delivery/tui"
	cusecase "github.com/Anondo/k8ui/cluster/usecase"
	"github.com/Anondo/k8ui/internal/service"
	"github.com/Anondo/k8ui/internal/ui/nav"
	rtui "github.com/Anondo/k8ui/resources/delivery/tui"
	rusecase "github.com/Anondo/k8ui/resources/usecase"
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

// refreshInterval is how often the visible screen auto-refreshes (0 disables).
var refreshInterval time.Duration

func init() {
	f := rootCMD.PersistentFlags()
	f.DurationVar(&refreshInterval, "refresh", 5*time.Second, "auto-refresh interval, e.g. 2s or 1m (0 disables)")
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
	resourceUsecase := rusecase.NewResources(k8sService)
	nodeUsecase := rusecase.NewNodes(k8sService)
	logsUsecase := rusecase.NewLogs(k8sService)
	dataUsecase := rusecase.NewData(k8sService)

	clusterDelivery := ctui.NewCluster(clusterUsecase)

	clusterInfoBox, err := clusterDelivery.ClusterInfo()
	if err != nil {
		return err
	}

	app := tview.NewApplication()
	navigator := nav.New(app, clusterInfoBox, refreshInterval)

	// Cluster Info shows the namespace being viewed (kubeconfig's when none).
	navigator.OnNamespaceChange(clusterDelivery.SetNamespace)

	// SetRoot first: it resets focus, and Push sets the first screen's focus.
	app.SetRoot(navigator.Root(), true).EnableMouse(true)

	// Load cluster data in the background so the UI shows up immediately.
	go clusterDelivery.LoadVersion(navigator.Queue)

	navigator.Push(rtui.MainScreen(navigator, rtui.Deps{
		Resources: resourceUsecase,
		Nodes:     nodeUsecase,
		Logs:      logsUsecase,
		Data:      dataUsecase,
	}))

	if err := app.Run(); err != nil {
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
