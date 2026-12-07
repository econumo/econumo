package notification

import (
	"context"
	"time"
)

// MaintainOnce writes the outcomes whose first write failed and turns every
// provider's expired claims into unknown. It runs whether or not any sender
// is configured, so a claim left by a provider no longer offered still ends.
func (s *Service) MaintainOnce(ctx context.Context, now time.Time, lease LeaseHold) error {

	if err := s.retryOutcomes(ctx, lease); err != nil {
		return err
	}
	return s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := lease.Fence(ctx); err != nil {
			return err
		}
		return s.repo.ExpireClaims(ctx, now)
	})
}
