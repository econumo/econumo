// Profile use cases: update the display name, currency, and report period.
package user

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

// UpdateName changes the display name and returns the refreshed current user.
func (s *Service) UpdateName(ctx context.Context, userID vo.Id, req model.UpdateNameRequest) (*model.UpdateNameResult, error) {
	u, err := s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		u.UpdateName(req.Name, now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	cur, err := s.toCurrentUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return &model.UpdateNameResult{User: cur}, nil
}

// UpdateCurrency sets the profile currency from req.CurrencyID when given (it must be usable by
// the user), else from the code (tier-2 VO), resolved global-first; it returns the refreshed current user.
func (s *Service) UpdateCurrency(ctx context.Context, userID vo.Id, req model.UpdateCurrencyRequest) (*model.UpdateCurrencyResult, error) {
	currencyID, err := s.profileCurrencyID(ctx, userID, req)
	if err != nil {
		return nil, err
	}
	u, err := s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		u.UpdateCurrency(currencyID, now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	cur, err := s.toCurrentUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return &model.UpdateCurrencyResult{User: cur}, nil
}

func (s *Service) profileCurrencyID(ctx context.Context, userID vo.Id, req model.UpdateCurrencyRequest) (string, error) {
	if raw := strings.TrimSpace(req.CurrencyID); raw != "" {
		parsed, perr := vo.ParseId(raw)
		if perr != nil {
			return "", currencyNotAvailable()
		}
		id := parsed.String()
		if err := s.currency.EnsureUsable(ctx, userID.String(), id); err != nil {
			var nf *errs.NotFoundError
			if errors.As(err, &nf) {
				return "", currencyNotAvailable()
			}
			return "", err
		}
		return id, nil
	}
	code, err := newCurrencyCode(req.Currency)
	if err != nil {
		return "", err
	}
	currencyID, err := s.currency.GetIDByCode(ctx, userID.String(), code)
	if err != nil {
		return "", errs.NewNotFound(fmt.Sprintf("Currency %s not found", code))
	}
	return currencyID, nil
}

func currencyNotAvailable() error {
	return errs.NewValidation("Validation failed",
		errs.FieldError{Key: "currencyId", Message: "Currency is not available", Code: errs.CodeCurrencyNotAvailable})
}

// UpdateReportPeriod validates the period (tier-2 VO), sets the option, and
// returns the refreshed current user.
func (s *Service) UpdateReportPeriod(ctx context.Context, userID vo.Id, req model.UpdateReportPeriodRequest) (*model.UpdateReportPeriodResult, error) {
	period, err := newReportPeriod(req.Value)
	if err != nil {
		return nil, err
	}
	u, err := s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		u.UpdateReportPeriod(period, now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	cur, err := s.toCurrentUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return &model.UpdateReportPeriodResult{User: cur}, nil
}

// UpdateAnalytics writes the caller's product-analytics preference and returns
// the refreshed current user.
func (s *Service) UpdateAnalytics(ctx context.Context, userID vo.Id, req model.UpdateAnalyticsRequest) (*model.UpdateAnalyticsResult, error) {
	u, err := s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		u.SetAnalytics(*req.Enabled, s.repo.NextIdentity(), now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	cur, err := s.toCurrentUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return &model.UpdateAnalyticsResult{User: cur}, nil
}

// UpdateAI writes the caller's AI preference and returns the refreshed current
// user. Turning it off also drops their open import suggestions, best effort:
// the suggestion list hides them anyway while the option is off.
func (s *Service) UpdateAI(ctx context.Context, userID vo.Id, req model.UpdateAIRequest) (*model.UpdateAIResult, error) {
	u, err := s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		u.SetAI(*req.Enabled, s.repo.NextIdentity(), now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !*req.Enabled && s.aiSuggestions != nil {
		if err := s.aiSuggestions.ClearSuggestions(ctx, userID); err != nil {
			slog.WarnContext(ctx, "ai suggestion cleanup failed", "user_id", userID.String(), "err_type", fmt.Sprintf("%T", err))
		}
	}
	cur, err := s.toCurrentUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return &model.UpdateAIResult{User: cur}, nil
}

// UpdateNumberFormat stores the caller's number-format recipe. With OnlyIfUnset
// a stored valid recipe is left alone and Save is skipped entirely (the upsert
// would rewrite the row's timestamps); a stored invalid one is replaced.
func (s *Service) UpdateNumberFormat(ctx context.Context, userID vo.Id, req model.UpdateNumberFormatRequest) (*model.UpdateNumberFormatResult, error) {
	recipe, ok := req.ParsedRecipe()
	if !ok || req.OnlyIfUnset == nil {
		return nil, req.Validate()
	}
	var loaded *model.User
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.repo.LockRow(ctx, userID); err != nil {
			return err
		}
		u, err := s.repo.GetByID(ctx, userID)
		if err != nil {
			return err
		}
		loaded = u
		if *req.OnlyIfUnset {
			if _, stored := u.NumberFormat(); stored {
				return nil
			}
		}
		u.SetNumberFormat(recipe, s.repo.NextIdentity(), s.clock.Now())
		return s.repo.Save(ctx, u)
	})
	if err != nil {
		return nil, err
	}
	cur, err := s.toCurrentUser(ctx, loaded)
	if err != nil {
		return nil, err
	}
	return &model.UpdateNumberFormatResult{User: cur}, nil
}

// UpdateInactivityPeriod stores the caller's own inactivity period. Only today's
// choices are accepted, so nothing is accepted while the server deletes nobody.
func (s *Service) UpdateInactivityPeriod(ctx context.Context, userID vo.Id, req model.UpdateInactivityPeriodRequest) (*model.UpdateInactivityPeriodResult, error) {
	months := req.MonthsValue()
	if !slices.Contains(model.InactivityChoices(s.deletionCfg.InactiveMonths), months) {
		return nil, model.InvalidInactivityMonths()
	}
	u, err := s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		u.SetInactivityMonths(months, s.repo.NextIdentity(), now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	cur, err := s.toCurrentUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return &model.UpdateInactivityPeriodResult{User: cur}, nil
}

// UpdateAISuggestions writes the caller's per-feature AI switches (import
// rules, import fill, icons, import files) and returns the refreshed current user. Turning one off
// deletes nothing: the suggestions are only hidden.
func (s *Service) UpdateAISuggestions(ctx context.Context, userID vo.Id, req model.UpdateAISuggestionsRequest) (*model.UpdateAISuggestionsResult, error) {
	u, err := s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		u.SetAISuggestions(*req.SuggestRules, *req.SuggestFill, *req.SuggestIcons, *req.ImportFiles, s.repo.NextIdentity, now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	cur, err := s.toCurrentUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return &model.UpdateAISuggestionsResult{User: cur}, nil
}

// UpdateOnboarding stores the step states of the caller's onboarding and
// returns the refreshed current user. Once onboarding is completed the write is
// a no-op: completion is terminal, so a late write from another tab cannot
// reopen it.
func (s *Service) UpdateOnboarding(ctx context.Context, userID vo.Id, req model.UpdateOnboardingRequest) (*model.UpdateOnboardingResult, error) {
	u, err := s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		u.SetOnboardingProgress(*req.Value, now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	cur, err := s.toCurrentUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return &model.UpdateOnboardingResult{User: cur}, nil
}

// UpdateLastSeenVersion records the release whose "what's new" notice the
// caller has opened or dismissed, and returns the refreshed current user.
func (s *Service) UpdateLastSeenVersion(ctx context.Context, userID vo.Id, req model.UpdateLastSeenVersionRequest) (*model.UpdateLastSeenVersionResult, error) {
	u, err := s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		u.SetLastSeenVersion(req.Version, s.repo.NextIdentity(), now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	cur, err := s.toCurrentUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return &model.UpdateLastSeenVersionResult{User: cur}, nil
}

// UpdateLanguage persists the caller's UI language. Write-only: nothing reads
// it yet; it exists so future background emails can render in the user's
// language. Deliberately not via mutate/Save (a dedicated UPDATE keeps the
// column out of the whole-row upsert).
func (s *Service) UpdateLanguage(ctx context.Context, userID vo.Id, req model.UpdateLanguageRequest) (*model.UpdateLanguageResult, error) {
	lang, err := newLanguage(req.Language)
	if err != nil {
		return nil, err
	}
	if err := s.repo.UpdateLanguage(ctx, userID, lang); err != nil {
		return nil, err
	}
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	cur, err := s.toCurrentUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return &model.UpdateLanguageResult{User: cur}, nil
}

// UpdateBudget sets the user's default budget option to the given budget id and
// returns the refreshed current user. The caller must have access to the
// budget (checked under the user row lock); a budget they cannot access, or a
// missing one, maps to the "Plan not found" validation error (HTTP 400). The id
// format is validated tier-1 (NotBlank + Uuid).
func (s *Service) UpdateBudget(ctx context.Context, userID vo.Id, req model.UpdateActiveBudgetRequest) (*model.UpdateActiveBudgetResult, error) {
	var u *model.User
	// The access check runs under the row lock, on the transaction's context: a
	// revoke clears the pointer under the same lock, so a check made before it
	// could otherwise save a budget the user just lost. Not inside mutate: its
	// callback has no context, and a check on the outer one would wait for the
	// connection this transaction holds (SQLite has only one).
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if err := s.repo.LockRow(ctx, userID); err != nil {
			return err
		}
		hasAccess, err := s.budgets.HasAccess(ctx, userID, req.Value)
		if err != nil {
			return err
		}
		if !hasAccess {
			// NewNotFound renders "Plan not found" verbatim at HTTP 400; the errors
			// {} vs [] shape is a pre-existing cross-cutting envelope divergence, not
			// specific to this endpoint. A budget the caller can't access is
			// indistinguishable from a missing one — a foreign id can't be stashed.
			return errs.NewNotFound("Plan not found")
		}
		loaded, err := s.repo.GetByID(ctx, userID)
		if err != nil {
			return err
		}
		loaded.UpdateBudget(req.Value, s.clock.Now())
		if err := s.repo.Save(ctx, loaded); err != nil {
			return err
		}
		u = loaded
		return nil
	})
	if err != nil {
		return nil, err
	}
	cur, err := s.toCurrentUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return &model.UpdateActiveBudgetResult{User: cur}, nil
}

// UpdateAvatar validates the icon format and color choice (tier-2), stores the
// joined "<icon>:<color>" value, and returns the refreshed current user.
func (s *Service) UpdateAvatar(ctx context.Context, userID vo.Id, req model.UpdateAvatarRequest) (*model.UpdateAvatarResult, error) {
	icon := strings.TrimSpace(req.Icon)
	color := strings.TrimSpace(req.Color)
	var fields []errs.FieldError
	if !IsValidAvatarIcon(icon) {
		fields = append(fields, errs.FieldError{Key: "icon", Message: "This value is not valid.", Code: errs.CodeInvalidFormat})
	}
	if !IsValidAvatarColor(color) {
		fields = append(fields, errs.FieldError{Key: "color", Message: "The value you selected is not a valid choice.", Code: errs.CodeInvalidChoice})
	}
	if len(fields) > 0 {
		return nil, errs.NewValidation("Validation failed", fields...)
	}
	u, err := s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		u.UpdateAvatar(JoinAvatar(icon, color), now)
		return nil
	})
	if err != nil {
		return nil, err
	}
	cur, err := s.toCurrentUser(ctx, u)
	if err != nil {
		return nil, err
	}
	return &model.UpdateAvatarResult{User: cur}, nil
}
