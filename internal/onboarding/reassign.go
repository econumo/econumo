package onboarding

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

var errIconsUnanswered = errors.New("onboarding: icon request left categories unanswered")

// ReassignCategoryIcons asks for a fresh distinct icon for every own category
// (archived included), whatever icon it has now, and replaces each icon the
// model picked; dryRun lists the changes without writing. A category the
// model did not pick keeps its old icon unless another category now shows it,
// then it falls back to the placeholder. Each write is conditional on the icon
// read before the AI call, so a change the user made meanwhile wins. Nothing
// is written when the AI call fails; the first write error is returned after
// trying the rest. A final re-read sends any icon still shown twice (a
// concurrent writer, a failed write) to the placeholder on all but the first.
func (s *Service) ReassignCategoryIcons(ctx context.Context, userID vo.Id, dryRun bool) (*model.IconReassignResult, error) {
	if skipped, err := s.iconGateOff(ctx, userID); err != nil || skipped {
		return skippedIconResult(skipped), err
	}
	cats, err := s.steps.Categories.OwnCategories(ctx, userID)
	if err != nil {
		return nil, err
	}
	if len(cats) == 0 {
		return &model.IconReassignResult{}, nil
	}
	items := make([]iconItem, len(cats))
	order := make([]string, len(cats))
	asked := make(map[string]model.CategoryResult, len(cats))
	for i, c := range cats {
		order[i] = "c" + strconv.Itoa(i+1)
		items[i] = iconItem{Key: order[i], Name: c.Name, Type: c.Type}
		asked[strings.ToLower(c.Id)] = c
	}
	answers, err := s.askIcons(ctx, userID, s.ownerPromptContext(ctx, userID), items, model.SuggestIconCategory)
	if err != nil {
		return nil, err
	}
	if skipped, err := s.iconGateOff(ctx, userID); err != nil || skipped {
		return skippedIconResult(skipped), err
	}
	for _, key := range order {
		if _, ok := answers[key]; !ok {
			return nil, errIconsUnanswered
		}
	}

	defer s.lockCategoryIcons(userID)()
	now, err := s.steps.Categories.OwnCategories(ctx, userID)
	if err != nil {
		return nil, err
	}
	current := make(map[string]string, len(now))
	taken := map[string]bool{}
	for _, c := range now {
		id := strings.ToLower(c.Id)
		current[id] = c.Icon
		// A category made or edited since the read keeps its icon, and the
		// others must not repeat it.
		if was, ok := asked[id]; !ok || was.Icon != c.Icon {
			taken[c.Icon] = true
		}
	}

	res := &model.IconReassignResult{}
	keptIDs := map[string]bool{}
	// protected: categories the run must not repaint afterwards because it did
	// not decide their final icon; final: the icon the run left on the others.
	protected := map[string]bool{}
	final := map[string]string{}
	live := make([]bool, len(cats))
	var liveOrder []string
	for i, c := range cats {
		if icon, ok := current[strings.ToLower(c.Id)]; ok && icon == c.Icon {
			live[i] = true
			liveOrder = append(liveOrder, order[i])
		} else {
			res.Kept++
			keptIDs[strings.ToLower(c.Id)] = true
			protected[strings.ToLower(c.Id)] = true
		}
	}
	picked := assignIcons(liveOrder, answers, taken, iconThreshold)
	used := make(map[string]bool, len(picked)+len(taken))
	for _, icon := range picked {
		used[icon] = true
	}
	for icon := range taken {
		used[icon] = true
	}

	var firstErr error
	for i, c := range cats {
		if !live[i] {
			continue
		}
		target, ok := picked[order[i]]
		if !ok {
			if c.Icon == model.PlaceholderIcon || !used[c.Icon] {
				target = c.Icon
				used[c.Icon] = true
			} else {
				target = model.PlaceholderIcon
			}
		}
		key := strings.ToLower(c.Id)
		if target == c.Icon {
			res.Kept++
			keptIDs[key] = true
			final[key] = c.Icon
			continue
		}
		change := model.IconReassignChange{ID: c.Id, From: c.Icon, To: target}
		if dryRun {
			res.Changes = append(res.Changes, change)
			continue
		}
		id, err := vo.ParseId(c.Id)
		applied := false
		if err == nil {
			applied, err = s.steps.Categories.ReplaceIcon(ctx, userID, id, c.Icon, target)
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			res.Kept++
			keptIDs[key] = true
			final[key] = c.Icon
			continue
		}
		if applied {
			res.Changes = append(res.Changes, change)
			final[key] = target
		} else {
			res.Kept++
			keptIDs[key] = true
			protected[key] = true
		}
	}
	if !dryRun {
		if err := s.sweepIconDuplicates(ctx, userID, res, keptIDs, protected, final, asked); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return res, firstErr
}

// iconGateOff reports whether the icon gate refuses the run. An unreadable
// gate is an error, not a skip, so the operator sees the user as failed.
func (s *Service) iconGateOff(ctx context.Context, userID vo.Id) (bool, error) {
	if s.decider == nil {
		return true, nil
	}
	return s.inactive(ctx, userID, true)
}

func skippedIconResult(skipped bool) *model.IconReassignResult {
	if !skipped {
		return nil
	}
	return &model.IconReassignResult{Skipped: true}
}

// sweepIconDuplicates re-reads the categories after the writes: the icon lock
// is per process, so a concurrent `serve` (or a write that failed here) can
// leave two categories on one icon. It only repaints categories the run
// decided: one that appeared or was edited since (or whose write missed) is
// the user's and keeps its icon. In a group with a protected member every
// other member goes to the placeholder, otherwise the first in display order
// stays. res.Changes ends with one entry per category, from the icon the run
// started with to the final one, and Kept counts each category at most once.
func (s *Service) sweepIconDuplicates(ctx context.Context, userID vo.Id, res *model.IconReassignResult, keptIDs, protected map[string]bool, final map[string]string, asked map[string]model.CategoryResult) error {
	rows, err := s.steps.Categories.OwnCategories(ctx, userID)
	if err != nil {
		return err
	}
	isProtected := func(c model.CategoryResult) bool {
		key := strings.ToLower(c.Id)
		_, known := asked[key]
		return !known || protected[key] || final[key] != c.Icon
	}
	// An icon the run wrote that the user has since changed is no longer the
	// run's change.
	for _, c := range rows {
		key := strings.ToLower(c.Id)
		idx := slices.IndexFunc(res.Changes, func(ch model.IconReassignChange) bool { return strings.ToLower(ch.ID) == key })
		if idx >= 0 && final[key] != c.Icon {
			res.Changes = slices.Delete(res.Changes, idx, idx+1)
			res.Kept++
			keptIDs[key] = true
		}
	}
	groups := map[string][]model.CategoryResult{}
	for _, c := range rows {
		if c.Icon != model.PlaceholderIcon {
			groups[c.Icon] = append(groups[c.Icon], c)
		}
	}
	var firstErr error
	for _, c := range rows {
		group := groups[c.Icon]
		if c.Icon == model.PlaceholderIcon || len(group) < 2 || isProtected(c) {
			continue
		}
		if !slices.ContainsFunc(group, isProtected) && group[0].Id == c.Id {
			continue
		}
		id, err := vo.ParseId(c.Id)
		applied := false
		if err == nil {
			applied, err = s.steps.Categories.ReplaceIcon(ctx, userID, id, c.Icon, model.PlaceholderIcon)
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if !applied {
			continue
		}
		key := strings.ToLower(c.Id)
		idx := slices.IndexFunc(res.Changes, func(ch model.IconReassignChange) bool { return strings.ToLower(ch.ID) == key })
		switch {
		case idx < 0:
			if keptIDs[key] {
				res.Kept--
				delete(keptIDs, key)
			}
			res.Changes = append(res.Changes, model.IconReassignChange{ID: c.Id, From: c.Icon, To: model.PlaceholderIcon})
		case res.Changes[idx].From == model.PlaceholderIcon:
			res.Changes = slices.Delete(res.Changes, idx, idx+1)
			res.Kept++
			keptIDs[key] = true
		default:
			res.Changes[idx].To = model.PlaceholderIcon
		}
	}
	return firstErr
}
