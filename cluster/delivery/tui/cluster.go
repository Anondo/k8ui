package tui

import (
	"context"
	"fmt"
	"time"

	"github.com/Anondo/k8ui/domain"
	"github.com/rivo/tview"
)

// requestTimeout caps each API call made from the TUI.
const requestTimeout = 10 * time.Second

// Cluster ...
type Cluster struct {
	clusterUsecase domain.ClusterUsecase
	box            *tview.TextView
	info           *domain.ClusterInfo
	version        string // pre-formatted version line
	namespace      string // namespace being viewed; "" shows the kubeconfig one

	// Version fetch state (UI goroutine only).
	loading bool // a fetch is running
	failed  bool // the last fetch failed, so automatic refreshes retry it
}

// NewCluster ...
func NewCluster(cu domain.ClusterUsecase) *Cluster {
	return &Cluster{
		clusterUsecase: cu,
	}
}

// ClusterInfo builds the info box from kubeconfig; the version is filled by LoadVersion.
func (c *Cluster) ClusterInfo() (*tview.TextView, error) {

	clusterInfo, err := c.clusterUsecase.Info()
	if err != nil {
		return nil, err
	}

	c.info = clusterInfo
	c.version = "[yellow]loading...[-]"
	c.loading = true // the caller starts LoadVersion

	c.box = tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true)
	c.box.
		SetBorder(true).
		SetTitle(" Cluster Info ")

	c.render()

	return c.box, nil
}

// LoadVersion fetches the server version (blocking; run it in a goroutine) and redraws the box via queue.
// done, if not nil, gets the result on the UI goroutine.
func (c *Cluster) LoadVersion(queue func(func()), done func(error)) {

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	ver, err := c.clusterUsecase.Version(ctx)

	text := tview.Escape(ver)
	if err != nil {
		text = "[red]unreachable: " + tview.Escape(err.Error()) + "[-]"
	}

	queue(func() {
		c.loading = false
		c.failed = err != nil
		c.version = text
		c.render()
		if done != nil {
			done(err)
		}
	})
}

// Refresh re-fetches the version: always on a manual refresh, and on automatic ones only while the last
// fetch failed (the version rarely changes, but an unreachable server may come back). It never starts a
// second fetch while one is running. track, if not nil, is called to record a fetch it starts (UI goroutine only).
func (c *Cluster) Refresh(manual bool, queue func(func()), track func() func(error)) {

	if c.loading || (!manual && !c.failed) {
		return
	}

	c.loading = true

	var done func(error)
	if track != nil {
		done = track()
	}

	go c.LoadVersion(queue, done)
}

// SetNamespace shows namespace as the one being viewed; "" restores the kubeconfig namespace (UI goroutine only).
func (c *Cluster) SetNamespace(namespace string) {
	c.namespace = namespace
	c.render()
}

// render writes the cluster details into the box.
func (c *Cluster) render() {

	text := fmt.Sprintf(
		"Context   : %s\nCluster   : %s\nAPI URL   : %s\nUser      : %s\nVersion   : %s\n",
		tview.Escape(c.info.CurrentContext),
		tview.Escape(c.info.ClusterName),
		tview.Escape(c.info.APIServerURL),
		tview.Escape(c.info.User),
		c.version,
	)

	namespace := c.info.SelectedNamespace
	if c.namespace != "" {
		namespace = c.namespace
	}

	if namespace != "" {
		text += fmt.Sprintf("Namespace : %s\n", tview.Escape(namespace))
	}

	c.box.SetText(text)
}
