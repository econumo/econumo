package server

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	apponboarding "github.com/econumo/econumo/internal/onboarding"
	"github.com/econumo/econumo/internal/shared/vo"
)

type onboardingIconCategories interface {
	ListByOwner(ctx context.Context, userID vo.Id) ([]*model.Category, error)
}

// OnboardingIconUsage adapts the category repository to
// onboarding.IconUsage.
type OnboardingIconUsage struct {
	categories onboardingIconCategories
}

var _ apponboarding.IconUsage = (*OnboardingIconUsage)(nil)

func NewOnboardingIconUsage(categories onboardingIconCategories) *OnboardingIconUsage {
	return &OnboardingIconUsage{categories: categories}
}

func (u *OnboardingIconUsage) UsedIcons(ctx context.Context, userID vo.Id) ([]string, error) {
	list, err := u.categories.ListByOwner(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, c := range list {
		if !c.IsArchived {
			out = append(out, c.Icon)
		}
	}
	return out, nil
}
