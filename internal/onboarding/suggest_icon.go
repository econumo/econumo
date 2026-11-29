package onboarding

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

// RateScopeSuggestIcon caps the icon suggestions per user: the forms ask while
// the user types, and each answer not already cached is a paid AI round trip.
const RateScopeSuggestIcon = "onboarding-icon"

// The form waits on the answer, so it gets far less time than the background
// jobs; a late answer is no answer.
const (
	suggestIconTimeout   = 8 * time.Second
	suggestIconCacheSize = 2048
)

// SuggestIcon asks the AI for the catalogue icon that fits a name the user is
// typing. Every way it can come to nothing (no AI configured, over the per-user
// limit, a failed, late or unusable reply) answers "" rather than an error, so
// typing never shows one. Answers are cached per user; the name is never logged.
func (s *Service) SuggestIcon(ctx context.Context, userID vo.Id, req model.OnboardingSuggestIconRequest) (*model.OnboardingSuggestIconResult, error) {
	out := &model.OnboardingSuggestIconResult{}
	reqctx.AddLogAttr(ctx, "kind", req.Kind)
	if s.decider == nil {
		reqctx.AddLogAttr(ctx, "outcome", "no_ai")
		return out, nil
	}
	if !s.mayAsk(ctx, userID) {
		reqctx.AddLogAttr(ctx, "outcome", "opted_out")
		return out, nil
	}
	facts := s.promptContext(ctx, userID)
	name := strings.TrimSpace(req.Name)
	item := iconItem{Key: "c1", Name: name, Type: req.Type}
	switch req.Kind {
	case model.SuggestIconAccount:
		item = iconItem{Key: "a1", Name: name, Currency: strings.ToUpper(req.Currency)}
	case model.SuggestIconEnvelope:
		item = iconItem{Key: "e1", Name: name}
	}
	taken, err := s.suggestionTaken(ctx, userID, req)
	if err != nil {
		reqctx.AddLogAttr(ctx, "outcome", "failed")
		slog.WarnContext(ctx, "onboarding icon suggestion failed", "user_id", userID.String(), "kind", req.Kind, "err_type", "icon_usage")
		return out, nil
	}
	if len(taken) >= len(iconSet) {
		reqctx.AddLogAttr(ctx, "outcome", "none")
		return out, nil
	}
	key := strings.Join([]string{userID.String(), facts.Language, req.Kind, item.Type, item.Currency, strings.ToLower(item.Name), takenHash(taken)}, "\x00")
	if icon, ok := s.iconCache.get(key); ok {
		reqctx.AddLogAttr(ctx, "outcome", "cached")
		out.Icon = icon
		return out, nil
	}
	if s.limiter != nil {
		if s.limiter.Allow(ctx, RateScopeSuggestIcon, userID.String()) != nil || s.limiter.Reserve(RateScopeSuggestIcon, userID.String()) != nil {
			reqctx.AddLogAttr(ctx, "outcome", "rate_limited")
			return out, nil
		}
	}
	// The form drops a request as soon as the name changes; the call it paid for
	// still finishes, so its answer is cached for the next time that name is asked.
	icon, err := s.askIcon(context.WithoutCancel(ctx), userID, facts, item, req.Kind, taken)
	if err != nil {
		reqctx.AddLogAttr(ctx, "outcome", "failed")
		if !errors.Is(err, context.Canceled) {
			// Never log the request, the answer or the error text: they can carry the name.
			slog.WarnContext(ctx, "onboarding icon suggestion failed", append([]any{"user_id", userID.String(), "kind", req.Kind}, ai.LogAttrs(err)...)...)
		}
		return out, nil
	}
	s.iconCache.put(key, icon)
	if icon == "" {
		reqctx.AddLogAttr(ctx, "outcome", "none")
	} else {
		reqctx.AddLogAttr(ctx, "outcome", "suggested")
	}
	out.Icon = icon
	return out, nil
}

// errIconUnanswered is a reply without a well-formed answer (a refusal,
// another type, none at all): unlike an answer below the threshold, it says
// nothing about the name, so it is not cached.
type errIconUnanswered struct{}

func (errIconUnanswered) Error() string { return "icon question not answered" }

// askIcon asks the one question about item over the icons not taken; "" is
// an answer that picks no free catalogue icon. An account keeps the model's
// own top pick (accounts may share icons); a category or envelope gets the
// free icon the answer rates highest.
func (s *Service) askIcon(ctx context.Context, userID vo.Id, facts promptFacts, item iconItem, kind string, taken map[string]bool) (string, error) {
	callCtx, cancel := context.WithTimeout(ctx, suggestIconTimeout)
	defer cancel()
	answers, err := ai.DecideAll(callCtx, s.decider, userID.String(), buildIconDecision(facts, []iconItem{item}, kind, taken), 1)
	if err != nil {
		return "", err
	}
	a, ok := answers[item.Key]
	if !ok || a.Type != ai.QuestionChoice {
		return "", errIconUnanswered{}
	}
	if kind == model.SuggestIconAccount {
		return pickedIcon(a), nil
	}
	return assignIcons([]string{item.Key}, answers, taken, iconThreshold)[item.Key], nil
}

// suggestionTaken is the set of AI icons a suggestion must not offer: for a
// category the client's exclude list plus the icons the user's categories
// show; for an envelope the exclude list only (envelopes may share icons with
// categories, and the request names no budget); for an account none.
func (s *Service) suggestionTaken(ctx context.Context, userID vo.Id, req model.OnboardingSuggestIconRequest) (map[string]bool, error) {
	if req.Kind == model.SuggestIconAccount {
		return nil, nil
	}
	taken := map[string]bool{}
	for _, icon := range req.Exclude {
		if icon = strings.TrimSpace(icon); iconSet[icon] {
			taken[icon] = true
		}
	}
	if req.Kind == model.SuggestIconCategory && s.iconUsage != nil {
		used, err := s.iconUsage.UsedIcons(ctx, userID)
		if err != nil {
			return nil, err
		}
		for _, icon := range used {
			if iconSet[icon] {
				taken[icon] = true
			}
		}
	}
	return taken, nil
}

// takenHash names a taken set independently of its order, for the cache key.
func takenHash(taken map[string]bool) string {
	if len(taken) == 0 {
		return ""
	}
	names := slices.Sorted(maps.Keys(taken))
	sum := sha256.Sum256([]byte(strings.Join(names, ",")))
	return hex.EncodeToString(sum[:16])
}

// iconCache is a small LRU of answered suggestions, so a user retyping a name
// (or the SPA asking again after a reload) costs no second round trip.
type iconCache struct {
	mu    sync.Mutex
	max   int
	order *list.List
	items map[string]*list.Element
}

type iconCacheEntry struct{ key, icon string }

func newIconCache(max int) *iconCache {
	return &iconCache{max: max, order: list.New(), items: map[string]*list.Element{}}
}

func (c *iconCache) get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return "", false
	}
	c.order.MoveToFront(el)
	return el.Value.(*iconCacheEntry).icon, true
}

func (c *iconCache) put(key, icon string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		el.Value.(*iconCacheEntry).icon = icon
		c.order.MoveToFront(el)
		return
	}
	c.items[key] = c.order.PushFront(&iconCacheEntry{key: key, icon: icon})
	if c.order.Len() > c.max {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		delete(c.items, oldest.Value.(*iconCacheEntry).key)
	}
}

// ApplySuggestedIcon gives the caller's category a catalogue icon the client
// was suggested after creating it, through the category feature's conditional
// icon write: only while the category still shows ExpectedIcon, so an icon the
// user changed meanwhile wins, and never touching the name.
func (s *Service) ApplySuggestedIcon(ctx context.Context, userID vo.Id, req model.OnboardingApplySuggestedIconRequest) (*model.OnboardingApplySuggestedIconResult, error) {
	icon := strings.TrimSpace(req.Icon)
	if !iconSet[icon] {
		return nil, invalidChoice("icon")
	}
	id := vo.MustParseId(strings.TrimSpace(req.CategoryId))
	own, err := s.steps.Categories.OwnCategories(ctx, userID)
	if err != nil {
		return nil, err
	}
	found := false
	for _, c := range own {
		if strings.EqualFold(c.Id, id.String()) {
			found = true
			break
		}
	}
	if !found {
		return nil, errs.NewNotFound("Category not found")
	}
	applied, err := s.steps.Categories.ReplaceIcon(ctx, userID, id, strings.TrimSpace(req.ExpectedIcon), icon)
	if err != nil {
		return nil, err
	}
	reqctx.AddLogAttr(ctx, "category_id", id.String())
	return &model.OnboardingApplySuggestedIconResult{Applied: applied}, nil
}
