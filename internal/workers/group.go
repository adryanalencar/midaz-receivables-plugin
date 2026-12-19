package workers

import (
	"context"

	"github.com/LerianStudio/midaz-plugin-receivables/internal/bootstrap"
)

// Group runs several background workers as one bootstrap.BackgroundWorker.
type Group struct {
	workers []bootstrap.BackgroundWorker
}

// NewGroup builds a group from the given workers. Pass only workers that were created:
// a nil pointer stored in an interface is not nil and would panic on Start.
func NewGroup(ws ...bootstrap.BackgroundWorker) *Group {
	return &Group{workers: ws}
}

// Len reports how many workers the group runs.
func (g *Group) Len() int { return len(g.workers) }

func (g *Group) Start(ctx context.Context) {
	for _, w := range g.workers {
		w.Start(ctx)
	}
}

func (g *Group) Stop() {
	for _, w := range g.workers {
		w.Stop()
	}
}
