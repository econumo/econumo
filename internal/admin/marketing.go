package admin

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/reqctx"
)

const (
	onboardingCompleted  = "completed"
	onboardingInProgress = "in_progress"
)

func (s *Service) MarketingUsers(ctx context.Context, afterUserID string, limit int) ([]model.AdminMarketingUser, error) {
	rows, err := s.marketing.ListMarketingUsers(ctx, afterUserID, limit)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	out := make([]model.AdminMarketingUser, 0, len(rows))
	for _, r := range rows {
		out = append(out, model.AdminMarketingUser{
			UserId:        r.ID,
			Email:         r.Email,
			Name:          r.Name,
			Language:      r.Language,
			IsActive:      flag(r.IsActive),
			EmailVerified: flag(r.EmailVerified),
			AccessLevel:   string(model.EffectiveAccessLevel(r.AccessLevel, r.AccessUntil, now)),
			AccessUntil:   formatUntil(r.AccessUntil),
			CreatedAt:     r.CreatedAt.UTC().Format(datetime.Layout),
			LastActiveAt:  formatUntil(r.LastActiveAt),
			Onboarding:    onboardingState(r.Onboarding),
		})
	}
	reqctx.AddLogAttr(ctx, "marketing_users", len(out))
	return out, nil
}

// onboardingState collapses the stored step list into the three states the sync
// segments on; the step list itself is internal and changes with the stepper.
func onboardingState(v string) string {
	switch v {
	case "":
		return ""
	case model.OnboardingCompleted:
		return onboardingCompleted
	default:
		return onboardingInProgress
	}
}

func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}
