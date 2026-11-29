package server

import (
	"context"
	"fmt"

	"github.com/econumo/econumo/internal/model"
	apponboarding "github.com/econumo/econumo/internal/onboarding"
	"github.com/econumo/econumo/internal/shared/vo"
)

type onboardingIconCategories interface {
	ListByOwner(ctx context.Context, userID vo.Id) ([]*model.Category, error)
}

// OnboardingIconUsage adapts the category and account repositories to
// onboarding.IconUsage.
type OnboardingIconUsage struct {
	categories onboardingIconCategories
	accounts   onboardingAccountList
}

var _ apponboarding.IconUsage = (*OnboardingIconUsage)(nil)

func NewOnboardingIconUsage(categories onboardingIconCategories, accounts onboardingAccountList) *OnboardingIconUsage {
	return &OnboardingIconUsage{categories: categories, accounts: accounts}
}

func (u *OnboardingIconUsage) UsedIcons(ctx context.Context, userID vo.Id, kind string) ([]string, error) {
	var out []string
	switch kind {
	case model.SuggestIconCategory:
		list, err := u.categories.ListByOwner(ctx, userID)
		if err != nil {
			return nil, err
		}
		for _, c := range list {
			if !c.IsArchived {
				out = append(out, c.Icon)
			}
		}
	case model.SuggestIconAccount:
		list, err := u.accounts.ListAvailable(ctx, userID)
		if err != nil {
			return nil, err
		}
		for _, a := range list {
			if a.UserID.Equal(userID) && !a.IsDeleted {
				out = append(out, a.Icon)
			}
		}
	default:
		return nil, fmt.Errorf("onboarding icon usage: unknown kind %q", kind)
	}
	return out, nil
}
