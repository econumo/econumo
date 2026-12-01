package onboarding

import (
	"context"
	"strconv"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// The icons of new items share the typing suggestion's allowance: a dialog
// that saved before its preview arrived asks once more, here.
var jobCreatedIcons = jobSpec{
	timeout:  reviewTimeout,
	scope:    RateScopeSuggestIcon,
	skipped:  "new item icons skipped",
	panicked: "new item icons panicked",
	failed:   "new item icons failed",
	icons:    true,
}

// AssignCreatedIcons gives items created on the placeholder icon (kind
// category, account or envelope; budgetID names an envelope's budget) an AI
// icon in the background. It is called once their create committed, from any
// client; ownerID owns them (a budget's owner for envelopes) and is the user
// whose gate, allowance and taken icons apply. One call is one request and one
// unit of the allowance. An item whose icon changed meanwhile is not asked
// about, and every write is conditional on the placeholder, so an icon the
// user picked is never repainted.
func (s *Service) AssignCreatedIcons(ctx context.Context, ownerID vo.Id, kind string, budgetID vo.Id, ids []vo.Id) {
	if len(ids) == 0 || !s.reserveJob(ctx, ownerID, jobCreatedIcons) {
		return
	}
	only := idSet(ids[:min(len(ids), maxIconReviewItems)])
	s.runJob(ownerID, withPart(jobCreatedIcons, kind), s.ownerPromptContext(ctx, ownerID), func(jobCtx context.Context, facts promptFacts) error {
		switch kind {
		case model.SuggestIconCategory:
			return s.reviewCategoryIcons(jobCtx, ownerID, facts, only)
		case model.SuggestIconAccount:
			return s.reviewAccountIcons(jobCtx, ownerID, facts, only)
		case model.SuggestIconEnvelope:
			return s.reviewEnvelopeIcons(jobCtx, ownerID, budgetID, facts, only)
		}
		return nil
	})
}

// ownerPromptContext is the owner's stored language and timezone: the request
// that created the items may be another user's (a partner adding an envelope
// to the owner's budget, an import into the owner's shared account). An
// unreadable fact is left empty; an unknown language is English.
func (s *Service) ownerPromptContext(ctx context.Context, ownerID vo.Id) promptFacts {
	f := promptFacts{Language: "en"}
	if s.users == nil {
		return f
	}
	if lang, err := s.users.StoredLanguage(ctx, ownerID); err == nil && lang != "" {
		f.Language = lang
	}
	f.Timezone, _ = s.users.StoredTimezone(ctx, ownerID)
	return f
}

// reviewEnvelopeIcons asks for an icon per live envelope of the budget in only
// still on the placeholder; envelopes avoid the icons of the budget's other
// live envelopes (they may share one with a category).
func (s *Service) reviewEnvelopeIcons(ctx context.Context, userID, budgetID vo.Id, facts promptFacts, only map[string]bool) error {
	envelopes, err := s.steps.Budgets.EnvelopeIcons(ctx, userID, budgetID)
	if err != nil {
		return err
	}
	var items []iconItem
	var asked, from []string
	for _, e := range envelopes {
		if only[strings.ToLower(e.ID.String())] && !e.IsArchived && e.Icon == model.PlaceholderIcon {
			items = append(items, iconItem{Key: "e" + strconv.Itoa(len(items)+1), Name: e.Name})
			asked, from = append(asked, e.ID.String()), append(from, e.Icon)
		}
	}
	pool := &iconPool{
		lock: func() func() { return s.lockEnvelopeIcons(budgetID) },
		taken: func(ctx context.Context) (map[string]bool, error) {
			now, err := s.steps.Budgets.EnvelopeIcons(ctx, userID, budgetID)
			if err != nil {
				return nil, err
			}
			taken := make(map[string]bool, len(now))
			for _, e := range now {
				if !e.IsArchived {
					taken[e.Icon] = true
				}
			}
			return taken, nil
		},
	}
	return s.reviewIcons(ctx, userID, facts, items, model.SuggestIconEnvelope, pool, asked, from, func(id vo.Id, from, to string) error {
		_, err := s.steps.Budgets.ReplaceEnvelopeIcon(ctx, userID, budgetID, id, from, to)
		return err
	})
}
