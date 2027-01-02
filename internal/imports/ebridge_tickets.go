package imports

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
)

const (
	endConnectionsEvery = time.Minute
	unfinishedAge       = 24 * time.Hour
	// removedBridgeGrace: a server may use a removed bridge until it reads the
	// table again, and the answer may hold one more ticket.
	removedBridgeGrace = 5 * time.Minute
)

// ErrTicketRefused: the bridge cannot open the ticket, for example because its
// secret changed.
var ErrTicketRefused = errors.New("the bridge cannot read the ticket")

var ticketPauses = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 6 * time.Hour, 24 * time.Hour}

func ticketPause(attempts int64) time.Duration {
	return ticketPauses[min(max(attempts, 0), int64(len(ticketPauses)-1))]
}

// StartEndingBridgeConnections runs a pass now and then every minute until ctx
// ends; the returned channel closes once it has stopped.
func (s *Service) StartEndingBridgeConnections(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(endConnectionsEvery)
		defer tick.Stop()
		for {
			if err := s.EndBridgeConnections(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "import bridge connections could not be ended", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return done
}

// EndBridgeConnections ends the connections nobody will use again and tells
// their bridges.
func (s *Service) EndBridgeConnections(ctx context.Context) error {
	if s.ebridges == nil {
		return nil
	}
	return errors.Join(
		s.endRemovedBridges(ctx),
		s.endUnfinishedSignIns(ctx),
		s.sendTickets(ctx),
		s.repo.ForgetRemovedEBridges(ctx, s.clk.Now().UTC().Add(-removedBridgeGrace)),
	)
}

func (s *Service) endRemovedBridges(ctx context.Context) error {
	refs, err := s.repo.ListRemovedEBridgeConnections(ctx)
	if err != nil {
		return err
	}
	for _, r := range refs {
		err := s.tx.WithTx(ctx, func(ctx context.Context) error { return s.endConnection(ctx, r.UserID, r.ID) })
		if _, gone := errs.AsNotFound(err); err != nil && !gone {
			return err
		}
	}
	return nil
}

// endUnfinishedSignIns ends what an abandoned sign-in left. A source that never
// had an account goes too: no list shows it.
func (s *Service) endUnfinishedSignIns(ctx context.Context) error {
	before := s.clk.Now().UTC().Add(-unfinishedAge)
	refs, err := s.repo.ListUnfinishedEBridgeSources(ctx, before)
	if err != nil {
		return err
	}
	for _, r := range refs {
		err := s.tx.WithTx(ctx, func(ctx context.Context) error {
			if _, err := s.lockSourceForPending(ctx, &model.ImportSource{ID: r.ID, UserID: r.UserID}); err != nil {
				return err
			}
			src, err := s.repo.GetSource(ctx, r.ID)
			if err != nil || src.LoginID != "" || !src.UpdatedAt.Before(before) {
				return err
			}
			if src.Connected {
				return s.endConnection(ctx, r.UserID, r.ID)
			}
			return s.repo.DeleteSource(ctx, r.ID)
		})
		if _, gone := errs.AsNotFound(err); err != nil && !gone {
			return err
		}
	}
	return nil
}

func (s *Service) sendTickets(ctx context.Context) error {
	due, err := s.repo.ListDueBridgeTickets(ctx, s.clk.Now().UTC())
	if err != nil {
		return err
	}
	// One try per pass at a bridge that is down, not one timeout per ticket.
	failed := map[string]bool{}
	for _, t := range due {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		bridgeID, _, _ := model.EBridgeProviderIDs(t.Provider)
		if failed[bridgeID] {
			continue
		}
		claimed, err := s.repo.ClaimBridgeTicket(ctx, t, s.clk.Now().UTC().Add(ticketPause(t.Attempts)))
		if err != nil {
			return err
		}
		if !claimed {
			continue
		}
		err = s.ebridges.Disconnect(ctx, t.Provider, t.ConnectionID, t.Ticket)
		if err == nil {
			// A shutdown must not make a confirmed ticket be sent again.
			if err := s.repo.DeleteBridgeTicket(context.WithoutCancel(ctx), t); err != nil {
				return err
			}
			continue
		}
		slog.WarnContext(ctx, "import bridge did not end a connection", "bridge", bridgeID, "attempts", t.Attempts+1, "error", err)
		if !errors.Is(err, ErrTicketRefused) {
			failed[bridgeID] = true
			continue
		}
		if err := s.repo.PostponeBridgeTicket(ctx, t, s.clk.Now().UTC().Add(ticketPauses[len(ticketPauses)-1])); err != nil {
			return err
		}
	}
	return nil
}
