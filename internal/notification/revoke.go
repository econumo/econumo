package notification

import (
	"context"

	"github.com/econumo/econumo/internal/shared/vo"
)

// RevokeAllForUser drops the user's Telegram link, link code and pending
// pairing and skips the link's unsent deliveries. It runs in the caller's
// transaction (a password reclaim or a deactivation) and needs no bot token.
func (s *Service) RevokeAllForUser(ctx context.Context, userID vo.Id) error {
	link, err := s.telegram.Link(ctx, userID)
	if err != nil {
		return err
	}
	if link != nil {
		if err := s.repo.SkipPendingForLink(ctx, link.ID); err != nil {
			return err
		}
	}
	return s.telegram.DeleteAllForUser(ctx, userID)
}
