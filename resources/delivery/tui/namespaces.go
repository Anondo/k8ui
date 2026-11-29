package tui

import (
	"context"

	"github.com/Anondo/k8ui/domain"
	"github.com/rivo/tview"
)

// namespaceHeaders are the namespaces table columns.
var namespaceHeaders = []string{"NAME"}

// Namespace ...
type Namespace struct {
	namespaceUsecase         domain.ResourceUsecase
	namepsaceDescriptionChan chan string
	table                    *tview.Table
}

// NewNamespace ...
func NewNamespace(nu domain.ResourceUsecase, ndc chan string) *Namespace {
	return &Namespace{
		namespaceUsecase:         nu,
		namepsaceDescriptionChan: ndc,
	}
}

// List builds the namespaces table in a loading state; call Load to fill it.
func (n *Namespace) List() *tview.Table {

	n.table = newTable(" Namespaces (select with ↑/↓) ", namespaceHeaders)

	n.table.SetSelectedFunc(func(row, column int) {

		nsName := selectedName(n.table, row)
		if nsName == "" {
			return
		}

		go n.describe(nsName)
	})

	return n.table
}

// Load fetches namespaces and fills the table via queue, or shows the error in place.
func (n *Namespace) Load(queue func(func())) {

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	nss, err := n.namespaceUsecase.List(ctx)

	queue(func() {
		if err != nil {
			setMessage(n.table, namespaceHeaders, errorText("failed to load namespaces", err))
			return
		}

		rows := make([][]string, 0, len(nss))
		for _, ns := range nss {
			rows = append(rows, []string{ns.Name})
		}

		setRows(n.table, namespaceHeaders, rows)
	})
}

// describe sends the namespace description (or an error) to the description channel.
func (n *Namespace) describe(nsName string) {

	n.namepsaceDescriptionChan <- "fetching description..."

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	description, err := n.namespaceUsecase.Describe(ctx, nsName)
	if err != nil {
		n.namepsaceDescriptionChan <- errorText("failed to get namespace description", err)
		return
	}

	n.namepsaceDescriptionChan <- tview.Escape(*description)
}
