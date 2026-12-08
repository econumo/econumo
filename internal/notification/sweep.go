package notification

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

const deviceInactiveTTL = 90 * 24 * time.Hour

// SweepDevices dates the inactivity of every push device, whatever its
// user's warning settings and whether push is offered, and deletes devices
// inactive for more than 90 days. A row whose data does not decode becomes a
// device that needs repair, so it is listed, removable and ages out too.
func (s *Service) SweepDevices(ctx context.Context, now time.Time, lease LeaseHold) error {
	rows, err := s.destinations.ListDestinationsByProvider(ctx, model.ProviderWebPush)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := s.sweepDevice(ctx, row, now, lease)
		if errors.Is(err, ErrLeaseLost) {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err != nil {
			slog.Warn("notification device sweep row failed", "destination_id", row.ID.String(), "err_type", workerErrType(err))
		}
	}
	return nil
}

func (s *Service) sweepDevice(ctx context.Context, row StoredDestination, now time.Time, lease LeaseHold) error {
	if row.Corrupt {
		_, err := s.destinations.UpdateDestinationData(ctx, row.ID, func(_ model.DestinationData, corrupt bool) (model.DestinationData, *string, bool) {
			return model.DestinationData{Failures: pushRepairFailures, InactiveSince: &now}, nil, corrupt
		})
		return err
	}
	inactive, err := s.deviceInactive(ctx, row.Destination)
	if err != nil {
		return err
	}
	since := row.Data.InactiveSince
	switch {
	case inactive && since == nil:
		return s.markDevice(ctx, row, &now)
	case !inactive && since != nil:
		return s.markDevice(ctx, row, nil)
	case inactive && now.Sub(*since) > deviceInactiveTTL:
		return s.deleteAgedDevice(ctx, row.ID, now, lease)
	}
	return nil
}

func (s *Service) deviceInactive(ctx context.Context, d model.Destination) (bool, error) {
	state, err := s.deviceState(ctx, d.UserID, d)
	return state != model.PushDeviceActive, err
}

// markDevice writes only over the data the sweep judged, so an enrolment or a
// send outcome that landed since wins.
func (s *Service) markDevice(ctx context.Context, row StoredDestination, since *time.Time) error {
	_, err := s.destinations.UpdateDestinationData(ctx, row.ID, func(cur model.DestinationData, corrupt bool) (model.DestinationData, *string, bool) {
		if corrupt || !sameDeviceData(cur, row.Data) {
			return cur, nil, false
		}
		cur.InactiveSince = since
		return cur, nil, true
	})
	return err
}

// deleteAgedDevice judges the row again inside the fenced transaction and
// deletes it only while it still holds the data judged: a repair or
// re-enrolment that commits in between always clears inactiveSince, so the
// delete then matches nothing.
func (s *Service) deleteAgedDevice(ctx context.Context, id vo.Id, now time.Time, lease LeaseHold) error {
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := lease.Fence(ctx); err != nil {
			return err
		}
		cur, err := s.destinations.StoredDestination(ctx, id)
		if err != nil || cur == nil || cur.Corrupt || cur.Provider != model.ProviderWebPush {
			return err
		}
		if since := cur.Data.InactiveSince; since == nil || now.Sub(*since) <= deviceInactiveTTL {
			return nil
		}
		inactive, err := s.deviceInactive(ctx, cur.Destination)
		if err != nil || !inactive {
			return err
		}
		_, err = s.destinations.DeleteDestinationIfData(ctx, id, cur.RawData)
		return err
	})
}

func sameDeviceData(a, b model.DestinationData) bool {
	if (a.InactiveSince == nil) != (b.InactiveSince == nil) {
		return false
	}
	if a.InactiveSince != nil && !a.InactiveSince.Equal(*b.InactiveSince) {
		return false
	}
	a.InactiveSince, b.InactiveSince = nil, nil
	return a == b
}
