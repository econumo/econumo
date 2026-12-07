package notification

import (
	"context"

	"github.com/econumo/econumo/internal/shared/vo"
)

// RevokeAllForUser drops every destination and verification of the user and
// skips the destinations' unsent deliveries. It runs in the caller's
// transaction (a password reclaim or a deactivation) and needs no bot token.
func (s *Service) RevokeAllForUser(ctx context.Context, userID vo.Id) error {
	return s.destinations.RevokeUser(ctx, userID)
}
