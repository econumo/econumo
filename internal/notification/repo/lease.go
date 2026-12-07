package repo

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/notification"
)

type Lease struct {
	tx *backend.TxManager
	q  querier
}

var _ notification.Lease = (*Lease)(nil)

func NewLease(driver string, tx *backend.TxManager) *Lease {
	return &Lease{tx: tx, q: querierFor(driver)}
}

func (l *Lease) Acquire(ctx context.Context, owner string, now time.Time) (int64, bool, error) {
	gen, err := l.q.AcquireNotificationLease(ctx, l.tx.Querier(ctx), sqlitegen.AcquireNotificationLeaseParams{
		Owner:       owner,
		ExpiresAt:   now.Add(notification.LeaseDuration),
		ExpiresAt_2: now,
		Owner_2:     owner,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return gen, true, nil
}

func (l *Lease) Renew(ctx context.Context, owner string, generation int64, now time.Time) (bool, error) {
	affected, err := l.q.RenewNotificationLease(ctx, l.tx.Querier(ctx), sqlitegen.RenewNotificationLeaseParams{
		ExpiresAt:   now.Add(notification.LeaseDuration),
		Owner:       owner,
		Generation:  generation,
		ExpiresAt_2: now,
	})
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

// Release expires the lease the holder still owns so the next process can take
// it at once; a stale owner or generation changes nothing. The generation is
// left alone, so the next Acquire still fences this holder out.
func (l *Lease) Release(ctx context.Context, owner string, generation int64) error {
	_, err := l.q.ReleaseNotificationLease(ctx, l.tx.Querier(ctx), sqlitegen.ReleaseNotificationLeaseParams{
		ExpiresAt:  time.Unix(0, 0).UTC(),
		Owner:      owner,
		Generation: generation,
	})
	return err
}

func (l *Lease) Fence(ctx context.Context, owner string, generation int64, now time.Time) error {
	affected, err := l.q.FenceNotificationLease(ctx, l.tx.Querier(ctx), sqlitegen.FenceNotificationLeaseParams{
		Owner:      owner,
		Generation: generation,
		ExpiresAt:  now,
	})
	if err != nil {
		return err
	}
	if affected == 0 {
		return notification.ErrLeaseLost
	}
	return nil
}
