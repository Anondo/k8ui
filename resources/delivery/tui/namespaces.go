package tui

import (
	"context"
	"fmt"

	"github.com/Anondo/k8ui/domain"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Namespace ...
type Namespace struct {
	namespaceUsecase         domain.ResourceUsecase
	namepsaceDescriptionChan chan string
}

// NewNamespace ...
func NewNamespace(nu domain.ResourceUsecase, ndc chan string) *Namespace {
	return &Namespace{
		namespaceUsecase:         nu,
		namepsaceDescriptionChan: ndc,
	}
}

// List ...
func (n *Namespace) List(ctx context.Context) (*tview.Table, error) {

	nss, err := n.namespaceUsecase.List(ctx)
	if err != nil {
		return nil, err
	}

	nssTable := tview.NewTable().
		SetBorders(false).
		SetSelectable(true, false)

	// Header row
	headerStyle := tcell.StyleDefault.Bold(true)
	setCell := func(row, col int, text string, style tcell.Style) {
		nssTable.SetCell(row, col,
			tview.NewTableCell(text).
				SetStyle(style).
				SetExpansion(1).
				SetAlign(tview.AlignLeft).
				SetSelectable(row != 0),
		)
	}
	setCell(0, 0, "NAME", headerStyle)

	for i, ns := range nss {
		row := i + 1

		setCell(row, 0, ns.Name, tcell.StyleDefault)

	}

	nssTable.
		SetBorder(true).
		SetTitle(" Namespaces (select with ↑/↓) ")

	nssTable.SetSelectedFunc(func(row, column int) {

		if row == 0 {
			return
		}

		cell := nssTable.GetCell(row, 0)
		if cell == nil {
			return
		}

		nsName := cell.Text

		go func(nsName string) {
			n.namepsaceDescriptionChan <- "fetching description..."
			description, err := n.namespaceUsecase.Describe(ctx, nsName)
			if err != nil {
				fmt.Println("ERROR: failed to get namespace description: ", err.Error())
				return
			}

			n.namepsaceDescriptionChan <- *description

		}(nsName)

	})

	return nssTable, nil
}
