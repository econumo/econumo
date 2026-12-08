package notification

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// appSweepBatch is ListExpiredApp's limit.
const appSweepBatch = 100

// SweepExpiredAppNotifications deletes expired app notifications of every
// state, one transaction per batch. A pass that deleted nothing ends the
// sweep, so rows extended since they were listed never keep it looping.
func (s *Service) SweepExpiredAppNotifications(ctx context.Context, now time.Time, lease LeaseHold) error {
	for {
		listed, err := s.repo.ListExpiredApp(ctx, now)
		if err != nil || len(listed) == 0 {
			return err
		}
		deleted, err := s.sweepExpiredApp(ctx, listed, now, lease)
		if err != nil {
			return err
		}
		if len(listed) < appSweepBatch || deleted == 0 {
			return nil
		}
	}
}

// sweepExpiredApp judges each listed row again under its user's row lock:
// a send that extended the row, or replaced it, commits under the same lock.
// The user rows are locked before the lease row is fenced, so a request
// holding a user row for long stalls only this sweep, not the rest of the
// leased worker. No fenced transaction locks a user row, so this cannot
// deadlock; a stale worker locks the users briefly, then fails the fence.
func (s *Service) sweepExpiredApp(ctx context.Context, listed []ExpiredApp, now time.Time, lease LeaseHold) (int, error) {
	byUser := map[vo.Id][]vo.Id{}
	var users []vo.Id
	for _, c := range listed {
		if _, ok := byUser[c.UserID]; !ok {
			users = append(users, c.UserID)
		}
		byUser[c.UserID] = append(byUser[c.UserID], c.ID)
	}
	slices.SortFunc(users, func(a, b vo.Id) int { return strings.Compare(a.String(), b.String()) })

	deleted := 0
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		deleted = 0
		for _, userID := range users {
			if err := s.users.LockRow(ctx, userID); err != nil {
				return err
			}
		}
		if err := lease.Fence(ctx); err != nil {
			return err
		}
		for _, userID := range users {
			for _, id := range byUser[userID] {
				n, err := s.repo.Get(ctx, id)
				var nf *errs.NotFoundError
				if errors.As(err, &nf) {
					continue
				}
				if err != nil {
					return err
				}
				if n.Kind != model.NotificationKindApp || n.App == nil || n.App.ExpiresAt.After(now) {
					continue
				}
				if err := s.repo.DeleteApp(ctx, id); err != nil {
					return err
				}
				deleted++
			}
		}
		return nil
	})
	return deleted, err
}
