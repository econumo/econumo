package onboarding

import (
	"context"

	"github.com/econumo/econumo/internal/shared/vo"
)

// Schedule exposes the background savings classification to the external tests;
// in production only SaveAccounts starts it, after its transaction commits.
func (s *Service) Schedule(ctx context.Context, userID, budgetID vo.Id, accountIDs []vo.Id) {
	s.scheduleClassify(ctx, userID, budgetID, accountIDs)
}

// LockCategoryIcons exposes the user's category icon assignment lock.
func (s *Service) LockCategoryIcons(userID vo.Id) func() {
	return s.lockCategoryIcons(userID)
}
