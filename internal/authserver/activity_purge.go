package authserver

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/port"
)

const (
	ActivityPurgeEvery            = time.Hour
	activityPurgeBatch            = 1000
	activityPurgeStatementTimeout = 30 * time.Second
)

// ActivityPurger deletes app activity older than model.AppActivityRetention,
// whether or not the OAuth server is enabled: rows written while it was
// enabled still age out. Several instances on one database may purge at once;
// a lost race only deletes fewer rows.
type ActivityPurger struct {
	repo      ActivityRepository
	clk       port.Clock
	newTicker func(time.Duration) (<-chan time.Time, func())
}

func NewActivityPurger(repo ActivityRepository, clk port.Clock) *ActivityPurger {
	return &ActivityPurger{repo: repo, clk: clk, newTicker: func(d time.Duration) (<-chan time.Time, func()) {
		t := time.NewTicker(d)
		return t.C, t.Stop
	}}
}

// Start runs a pass now and then every ActivityPurgeEvery until ctx ends; the
// returned channel closes once the worker has stopped.
func (p *ActivityPurger) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.purge(ctx)
		tick, stop := p.newTicker(ActivityPurgeEvery)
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
func (p *ActivityPurger) purge(ctx context.Context) {
	before := p.clk.Now().UTC().Add(-model.AppActivityRetention)
	for ctx.Err() == nil {
		n, err := p.purgeBatch(ctx, before)
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("app activity purge failed", "err_type", fmt.Sprintf("%T", err))
			}
			return
		}
		if n < activityPurgeBatch {
			return
		}
	}
}

func (p *ActivityPurger) purgeBatch(ctx context.Context, before time.Time) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, activityPurgeStatementTimeout)
	defer cancel()
	return p.repo.PurgeActivity(ctx, before, activityPurgeBatch)
}
