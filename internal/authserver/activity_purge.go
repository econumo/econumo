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
	codePurgeBatch                = 1000
)

// CodePurger deletes expired authorization codes in bounded batches.
type CodePurger interface {
	PurgeExpiredCodes(ctx context.Context, before time.Time, limit int) (int64, error)
}

// ActivityPurger deletes app activity older than model.AppActivityRetention,
// whether or not the OAuth server is enabled: rows written while it was
// enabled still age out. Several instances on one database may purge at once;
// a lost race only deletes fewer rows.
type ActivityPurger struct {
	repo      ActivityRepository
	codes     CodePurger
	clk       port.Clock
	newTicker func(time.Duration) (<-chan time.Time, func())
}

func NewActivityPurger(repo ActivityRepository, clk port.Clock) *ActivityPurger {
	return &ActivityPurger{repo: repo, clk: clk, newTicker: func(d time.Duration) (<-chan time.Time, func()) {
		t := time.NewTicker(d)
		return t.C, t.Stop
	}}
}

// WithExpiredCodes makes each pass also delete expired authorization codes:
// the token endpoint's housekeeping runs only while clients refresh, so an
// idle server would otherwise keep every code it ever issued.
func (p *ActivityPurger) WithExpiredCodes(codes CodePurger) *ActivityPurger {
	p.codes = codes
	return p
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
	p.purgeActivity(ctx)
	p.purgeCodes(ctx)
}

func (p *ActivityPurger) purgeActivity(ctx context.Context) {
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

func (p *ActivityPurger) purgeCodes(ctx context.Context) {
	if p.codes == nil {
		return
	}
	now := p.clk.Now().UTC()
	for ctx.Err() == nil {
		n, err := func() (int64, error) {
			ctx, cancel := context.WithTimeout(ctx, activityPurgeStatementTimeout)
			defer cancel()
			return p.codes.PurgeExpiredCodes(ctx, now, codePurgeBatch)
		}()
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("oauth code purge failed", "err_type", fmt.Sprintf("%T", err))
			}
			return
		}
		if n < codePurgeBatch {
			return
		}
	}
}
