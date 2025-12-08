package tui

import (
	"context"
	"fmt"

	"github.com/Anondo/k8ui/domain"
	"github.com/rivo/tview"
)

// Cluster ...
type Cluster struct {
	clusterUsecase domain.ClusterUsecase
}

// NewCluster ...
func NewCluster(cu domain.ClusterUsecase) *Cluster {
	return &Cluster{
		clusterUsecase: cu,
	}
}

// ClusterInfo ...
func (c *Cluster) ClusterInfo(ctx context.Context) (*tview.TextView, error) {

	clusterInfo, err := c.clusterUsecase.Info(ctx)
	if err != nil {
		return nil, err
	}

	clusterInfoText := fmt.Sprintf(
		"Context   : %s\nCluster   : %s\nAPI URL   : %s\nUser      : %s\nVersion   : %s\n",
		clusterInfo.CurrentContext,
		clusterInfo.ClusterName,
		clusterInfo.APIServerURL,
		clusterInfo.User,
		clusterInfo.K8sVersion,
	)

	if clusterInfo.SelectedNamespace != "" {
		clusterInfoText += fmt.Sprintf("Namespace: %s\n", clusterInfo.SelectedNamespace)
	}

	clusterInfoBox := tview.NewTextView().
		SetText(clusterInfoText).
		SetDynamicColors(true).
		SetWrap(true)
	clusterInfoBox.
		SetBorder(true).
		SetTitle(" Cluster Info ")

	return clusterInfoBox, nil
}
