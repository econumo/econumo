package audit

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/port"
)

const (
	PurgeEvery            = time.Hour
	purgeBatch            = 1000
	purgeStatementTimeout = 30 * time.Second
)

// Purger deletes audit events older than model.AuditEventRetention. Several
// instances on one database may purge at once; a lost race only deletes fewer
// rows.
type Purger struct {
	repo      Repository
	clk       port.Clock
	newTicker func(time.Duration) (<-chan time.Time, func())
}

func NewPurger(repo Repository, clk port.Clock) *Purger {
	return &Purger{repo: repo, clk: clk, newTicker: func(d time.Duration) (<-chan time.Time, func()) {
		t := time.NewTicker(d)
		return t.C, t.Stop
	}}
}

// Start runs a pass now and then every PurgeEvery until ctx ends; the
// returned channel closes once the worker has stopped.
func (p *Purger) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.purge(ctx)
		tick, stop := p.newTicker(PurgeEvery)
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick:
				p.purge(ctx)
			}
		}
	}()
	return done
}

// purge deletes in short statements of its own, never one long transaction:
// on SQLite's single connection, requests waiting for it are handed the
// connection between batches.
func (p *Purger) purge(ctx context.Context) {
	before := p.clk.Now().UTC().Add(-model.AuditEventRetention)
	for ctx.Err() == nil {
		n, err := p.purgeBatch(ctx, before)
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("audit event purge failed", "err_type", fmt.Sprintf("%T", err))
			}
			return
		}
		if n < purgeBatch {
			return
		}
	}
}

func (p *Purger) purgeBatch(ctx context.Context, before time.Time) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, purgeStatementTimeout)
	defer cancel()
	return p.repo.PurgeEvents(ctx, before, purgeBatch)
}
