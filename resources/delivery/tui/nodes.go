package tui

import (
	"context"
	"fmt"

	"github.com/Anondo/k8ui/domain"
	"github.com/rivo/tview"
)

// nodeHeaders are the nodes table columns.
var nodeHeaders = []string{"NAME", "READY", "ROLES", "AGE"}

// Node ...
type Node struct {
	nodeUsecase  domain.ResourceUsecase
	nodeDescChan chan string
	table        *tview.Table
}

// NewNode ...
func NewNode(nu domain.ResourceUsecase, ndsc chan string) *Node {
	return &Node{
		nodeUsecase:  nu,
		nodeDescChan: ndsc,
	}
}

// List builds the nodes table in a loading state; call Load to fill it.
func (n *Node) List() *tview.Table {

	n.table = newTable(" Nodes (select with ↑/↓) ", nodeHeaders)

	n.table.SetSelectedFunc(func(row, column int) {

		nodeName := selectedName(n.table, row)
		if nodeName == "" {
			return
		}

		go n.describe(nodeName)
	})

	return n.table
}

// Load fetches nodes and fills the table via queue, or shows the error in place.
func (n *Node) Load(queue func(func())) {

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	nodes, err := n.nodeUsecase.List(ctx)

	queue(func() {
		if err != nil {
			setMessage(n.table, nodeHeaders, errorText("failed to load nodes", err))
			return
		}

		rows := make([][]string, 0, len(nodes))
		for _, node := range nodes {
			rows = append(rows, []string{node.Name, fmt.Sprintf("%v", node.IsReady), node.Roles, node.Age})
		}

		setRows(n.table, nodeHeaders, rows)
	})
}

// describe sends the node description (or an error) to the description channel.
func (n *Node) describe(nodeName string) {

	n.nodeDescChan <- "fetching description..."

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	description, err := n.nodeUsecase.Describe(ctx, nodeName)
	if err != nil {
		n.nodeDescChan <- errorText("failed to get node description", err)
		return
	}

	n.nodeDescChan <- tview.Escape(*description)
}
