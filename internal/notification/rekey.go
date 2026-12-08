package notification

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

// RecurringPosted carries a warning's identity over when its occurrence is
// posted, so the posted transaction never sends a second message. It runs in
// the post's own DB transaction.
func (s *Service) RecurringPosted(ctx context.Context, templateID vo.Id, dueAt time.Time, txID vo.Id) error {
	return s.repo.RekeyLowBalance(ctx, templateID, dueAt.Format(time.DateOnly), txID, s.clock.Now())
}
