package imports

import (
	"context"
	"sort"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// NormalizeText trims and collapses whitespace runs to one space. Case
// folding is applied separately (matchRule), so a case-sensitive rule still
// sees normalized spacing. web/src/lib/importMatch.ts mirrors this exactly:
// the count the rule prompt shows must equal what the server later matches.
func NormalizeText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// ruleText picks the event text a match_field reads. external_payee is the
// bank's merchant text (the transaction description, except on an Apple Pay
// tap a rule gave a payee); description is the provider's memo, which only SimpleFIN supplies — Apple Wallet events fall
// back to the payee so a description rule still has something to match.
func ruleText(field string, ev model.IngestEvent) string {
	if field == model.ImportRuleMatchFieldDescription && ev.Description != "" {
		return ev.Description
	}
	return ev.Payee
}

func matchRule(r model.ImportRule, ev model.IngestEvent) bool {
	text, value := NormalizeText(ruleText(r.MatchField, ev)), NormalizeText(r.MatchValue)
	if !r.IsCaseSensitive {
		text, value = strings.ToLower(text), strings.ToLower(value)
	}
	if value == "" {
		return false
	}
	switch r.MatchType {
	case model.ImportRuleMatchTypeExact:
		return text == value
	case model.ImportRuleMatchTypePrefix:
		return strings.HasPrefix(text, value)
	case model.ImportRuleMatchTypeContains:
		return strings.Contains(text, value)
	}
	return false
}

// ruleSet is one user's rules, filtered to a source, ordered by priority.
// income marks the owner's income categories (see categoryFits).
type ruleSet struct {
	rules  []model.ImportRule
	income map[vo.Id]bool
}

// categoryFits keeps a category off a transaction of the other kind: an
// income category classifies income only and an expense category expenses
// only, so a refund matching "AMAZON -> Shopping" is not filed as shopping.
// The rule's payee, tag and labels still apply; only its category is held
// back, which leaves the field to a lower rule whose category does fit.
func categoryFits(cat vo.Id, income map[vo.Id]bool, typ model.TransactionType) bool {
	return income[cat] == typ.IsIncome()
}

// touches reports whether a classify rule would set anything on a
// transaction of this kind (a rule whose only target is a category of the
// other kind sets nothing there). A transfer carries no category, payee or
// tag, so no rule touches one: an import adopted a hand-entered transfer.
func touches(r *model.ImportRule, income map[vo.Id]bool, typ model.TransactionType) bool {
	if typ.IsTransfer() {
		return false
	}
	return (r.TargetCategoryID != nil && categoryFits(*r.TargetCategoryID, income, typ)) ||
		r.TargetPayeeID != nil || r.TargetTagID != nil || len(r.LabelIDs) > 0
}

func newRuleSet(rules []model.ImportRule, sourceID vo.Id) ruleSet {
	kept := make([]model.ImportRule, 0, len(rules))
	for _, r := range rules {
		if r.SourceID == nil || *r.SourceID == sourceID {
			kept = append(kept, r)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool {
		a, b := kept[i], kept[j]
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.ID.String() < b.ID.String()
	})
	return ruleSet{rules: kept}
}

// skip returns the first matching skip rule. Skip beats classify whatever
// the priorities: skipping makes classification moot (spec, Part 2).
func (rs ruleSet) skip(ev model.IngestEvent) *vo.Id {
	for _, r := range rs.rules {
		if r.Action == model.ImportRuleActionSkip && matchRule(r, ev) {
			id := r.ID
			return &id
		}
	}
	return nil
}

// classify folds every matching classify rule in priority order: the first
// rule to set a field wins it, labels are unioned (a set), and applied_rule_id
// is the first rule that contributed anything.
func (rs ruleSet) classify(ev model.IngestEvent) model.ImportClassification {
	var out model.ImportClassification
	seen := map[vo.Id]bool{}
	for i := range rs.rules {
		r := &rs.rules[i]
		if r.Action != model.ImportRuleActionClassify || !matchRule(*r, ev) {
			continue
		}
		contributed := false
		if out.CategoryID == nil && r.TargetCategoryID != nil && categoryFits(*r.TargetCategoryID, rs.income, ev.Type) {
			out.CategoryID, contributed = r.TargetCategoryID, true
		}
		if out.PayeeID == nil && r.TargetPayeeID != nil {
			out.PayeeID, contributed = r.TargetPayeeID, true
		}
		if out.TagID == nil && r.TargetTagID != nil {
			out.TagID, contributed = r.TargetTagID, true
		}
		for _, l := range r.LabelIDs {
			if seen[l] || len(out.LabelIDs) >= model.MaxImportRuleLabels {
				continue
			}
			seen[l] = true
			out.LabelIDs = append(out.LabelIDs, l)
			contributed = true
		}
		if contributed && out.RuleID == nil {
			id := r.ID
			out.RuleID = &id
		}
	}
	return out
}

// ruleBook answers whose rules an event meets: those of the user who owns
// the account it lands in. On the source user's own accounts that is the
// source user; on an account shared with them it is the account's owner,
// because the transaction takes the owner's categories, payees, tags and
// labels, and only the owner's rules name those. The owner decides what is
// skipped there too. Each owner's rules are read once per request.
type ruleBook struct {
	src     *model.ImportSource
	byOwner map[vo.Id]ruleSet
}

// loadRules primes the book with the source user's own rules, the ones
// nearly every event meets, so a read failure fails the request up front
// (before a sync has a run row to leave behind) rather than mid-way.
func (s *Service) loadRules(ctx context.Context, src *model.ImportSource) (*ruleBook, error) {
	b := &ruleBook{src: src, byOwner: map[vo.Id]ruleSet{}}
	if _, err := s.rulesFor(ctx, b, src.UserID); err != nil {
		return nil, err
	}
	return b, nil
}

// rulesFor reads an owner's rules, keeping the ones that apply to this
// source (an owner's source-scoped rule never meets another user's source).
// Targets and labels are filtered against the owner's current vocabulary so
// an id deleted after the rule was saved never reaches CreateTransaction
// (which would reject the whole import for one stale category).
func (s *Service) rulesFor(ctx context.Context, b *ruleBook, owner vo.Id) (ruleSet, error) {
	if rs, ok := b.byOwner[owner]; ok {
		return rs, nil
	}
	rules, err := s.repo.ListRulesByUser(ctx, owner)
	if err != nil {
		return ruleSet{}, err
	}
	var income map[vo.Id]bool
	if len(rules) > 0 {
		own, err := s.ownedEntities(ctx, owner)
		if err != nil {
			return ruleSet{}, err
		}
		for i := range rules {
			filterRuleTargets(&rules[i], own)
		}
		income = own.incomeCategories
	}
	rs := newRuleSet(rules, b.src.ID)
	rs.income = income
	b.byOwner[owner] = rs
	return rs, nil
}

// filterRuleTargets drops every target id the owner no longer has, so a
// stale category never reaches the transaction feature (which would reject
// the whole write for one deleted id).
func filterRuleTargets(r *model.ImportRule, own ownedIDs) {
	if r.TargetCategoryID != nil && !own.categories[*r.TargetCategoryID] {
		r.TargetCategoryID = nil
	}
	if r.TargetPayeeID != nil && !own.payees[*r.TargetPayeeID] {
		r.TargetPayeeID = nil
	}
	if r.TargetTagID != nil && !own.tags[*r.TargetTagID] {
		r.TargetTagID = nil
	}
	kept := r.LabelIDs[:0]
	for _, l := range r.LabelIDs {
		if own.labels[l] {
			kept = append(kept, l)
		}
	}
	r.LabelIDs = kept
}

// ownedIDs is the owner's vocabulary as id sets.
type ownedIDs struct {
	categories, payees, tags, labels map[vo.Id]bool
	incomeCategories                 map[vo.Id]bool
}

func (s *Service) ownedEntities(ctx context.Context, userID vo.Id) (ownedIDs, error) {
	var out ownedIDs
	var err error
	cats, err := s.entities.CategoriesByOwner(ctx, userID)
	if out.categories, err = idSet(cats, err); err != nil {
		return out, err
	}
	out.incomeCategories = map[vo.Id]bool{}
	for _, c := range cats {
		if c.Income {
			out.incomeCategories[vo.MustParseId(c.ID)] = true
		}
	}
	if out.payees, err = idSet(s.entities.PayeesByOwner(ctx, userID)); err != nil {
		return out, err
	}
	if out.tags, err = idSet(s.entities.TagsByOwner(ctx, userID)); err != nil {
		return out, err
	}
	if out.labels, err = idSet(s.entities.LabelsByOwner(ctx, userID)); err != nil {
		return out, err
	}
	return out, nil
}

func idSet(items []model.ImportNamed, err error) (map[vo.Id]bool, error) {
	if err != nil {
		return nil, err
	}
	out := make(map[vo.Id]bool, len(items))
	for _, it := range items {
		id, err := vo.ParseId(it.ID)
		if err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, nil
}
