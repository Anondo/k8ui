package tui

import (
	"context"
	"fmt"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Node ...
type Node struct {
	nodeUsecase  domain.ResourceUsecase
	nodeDescChan chan string
}

// NewNode ...
func NewNode(nu domain.ResourceUsecase, ndsc chan string) *Node {
	return &Node{
		nodeUsecase:  nu,
		nodeDescChan: ndsc,
	}
}

// List ...
func (n *Node) List(ctx context.Context) (*tview.Table, error) {

	nodes, err := n.nodeUsecase.List(ctx)
	if err != nil {
		return nil, err
	}

	nodesTable := tview.NewTable().
		SetBorders(false).
		SetSelectable(true, false)

	// Header row
	headerStyle := tcell.StyleDefault.Bold(true)
	setCell := func(row, col int, text string, style tcell.Style) {
		nodesTable.SetCell(row, col,
			tview.NewTableCell(text).
				SetStyle(style).
				SetExpansion(1).
				SetAlign(tview.AlignLeft).
				SetSelectable(row != 0),
		)
	}
	setCell(0, 0, "NAME", headerStyle)
	setCell(0, 1, "READY", headerStyle)
	setCell(0, 2, "ROLES", headerStyle)
	setCell(0, 3, "AGE", headerStyle)

	for i, node := range nodes {
		row := i + 1

		setCell(row, 0, node.Name, tcell.StyleDefault)
		setCell(row, 1, fmt.Sprintf("%v", node.IsReady), tcell.StyleDefault)
		setCell(row, 2, node.Roles, tcell.StyleDefault)
		setCell(row, 3, node.Age, tcell.StyleDefault)
	}

	nodesTable.
		SetBorder(true).
		SetTitle(" Nodes (select with ↑/↓) ")

	nodesTable.SetSelectedFunc(func(row, column int) {

		if row == 0 {
			return
		}

		cell := nodesTable.GetCell(row, 0)
		if cell == nil {
			return
		}

		nodeName := cell.Text

		go func(nodeName string) {
			n.nodeDescChan <- "fetching description..."
			description, err := n.nodeUsecase.Describe(ctx, nodeName)
			if err != nil {
				fmt.Println("ERROR: failed to get node description: ", err.Error())
				return
			}

			n.nodeDescChan <- *description

		}(nodeName)

	})

	return nodesTable, nil
}
