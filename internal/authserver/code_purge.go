package authserver

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/econumo/econumo/internal/shared/port"
)

const (
	CodePurgeEvery            = time.Hour
	codePurgeBatch            = 1000
	codePurgeStatementTimeout = 30 * time.Second
)

// ExpiredCodes deletes expired authorization codes in bounded batches.
type ExpiredCodes interface {
	PurgeExpiredCodes(ctx context.Context, before time.Time, limit int) (int64, error)
}

// CodePurger deletes expired authorization codes on a schedule: the token
// endpoint's housekeeping runs only while clients refresh, so an idle server
// would otherwise keep every code it ever issued. Several instances on one
// database may purge at once; a lost race only deletes fewer rows.
type CodePurger struct {
	codes     ExpiredCodes
	clk       port.Clock
	newTicker func(time.Duration) (<-chan time.Time, func())
}

func NewCodePurger(codes ExpiredCodes, clk port.Clock) *CodePurger {
	return &CodePurger{codes: codes, clk: clk, newTicker: func(d time.Duration) (<-chan time.Time, func()) {
		t := time.NewTicker(d)
		return t.C, t.Stop
	}}
}

// Start runs a pass now and then every CodePurgeEvery until ctx ends; the
// returned channel closes once the worker has stopped.
func (p *CodePurger) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.purge(ctx)
		tick, stop := p.newTicker(CodePurgeEvery)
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
func (p *CodePurger) purge(ctx context.Context) {
	now := p.clk.Now().UTC()
	for ctx.Err() == nil {
		n, err := func() (int64, error) {
			ctx, cancel := context.WithTimeout(ctx, codePurgeStatementTimeout)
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
