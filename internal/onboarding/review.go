package onboarding

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// StepImport is the import step's name in the onboarding option.
const StepImport = "import"

// FinishImport finalises one CSV import of an onboarding still in progress,
// in one transaction. Every id in accountIds that is the caller's own live
// account outside a hidden folder joins their default budget when they may
// write it; the rest are ignored. The first call (the import step not yet
// done) also creates the budget when the user has none (over every such
// account, when there is one) and marks the import step done. The categories
// and accounts steps stay open: they become reviews of what the import
// created. After the commit, when an AI decision model is configured, a
// background request flags the savings accounts in the budget this call
// created. The icons of what the import created were already asked for by the
// import itself (ReviewImportedIcons), so this call asks for none. A completed
// or absent onboarding writes nothing.
func (s *Service) FinishImport(ctx context.Context, userID vo.Id, req model.OnboardingFinishImportRequest) (*model.OnboardingFinishImportResult, error) {
	out := &model.OnboardingFinishImportResult{}
	var review bool
	var savingsBudget *vo.Id
	err := s.steps.Tx.WithTx(ctx, func(ctx context.Context) error {
		review, savingsBudget = false, nil
		out.BudgetId = ""
		user, first, err := s.begin(ctx, userID, StepImport)
		if err != nil {
			return err
		}
		out.User = *user
		budgetID, writable, found, err := s.steps.Budgets.DefaultBudget(ctx, userID, preferredBudget(user))
		if err != nil {
			return err
		}
		if found {
			out.BudgetId = budgetID.String()
		}
		if !onboardingActive(user) {
			return nil
		}
		visible, err := s.ownVisibleAccountIDs(ctx, userID)
		if err != nil {
			return err
		}
		switch {
		case !found && first && len(visible) > 0:
			if out.BudgetId, err = s.createBudget(ctx, userID, visible); err != nil {
				return err
			}
			id := vo.MustParseId(out.BudgetId)
			savingsBudget = &id
		case found && writable:
			for _, id := range importedAccounts(req.AccountIds, visible) {
				// An account deleted since the read no longer qualifies: it is
				// ignored like any other id, never a failed finalisation.
				if _, err := s.steps.Budgets.AddAccount(ctx, userID, model.AddAccountRequest{BudgetId: out.BudgetId, AccountId: id}); err != nil && !refusal(err) {
					return err
				}
			}
		}
		if !first {
			return nil
		}
		done, err := s.finish(ctx, userID, StepImport)
		if err != nil {
			return err
		}
		out.User = *done
		review = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if review {
		s.startReview(ctx, userID, savingsBudget)
	}
	return out, nil
}

// importedAccounts is the requested ids that are among visible, each once,
// in request order.
func importedAccounts(requested, visible []string) []string {
	allowed := make(map[string]bool, len(visible))
	for _, id := range visible {
		allowed[strings.ToLower(id)] = true
	}
	var out []string
	for _, id := range requested {
		id = strings.ToLower(strings.TrimSpace(id))
		if allowed[id] {
			out = append(out, id)
			delete(allowed, id)
		}
	}
	return out
}

// The import review is independent requests, so a slow or failing one never
// holds back the others.
var (
	reviewCategories = withPart(jobIcons, "categories")
	reviewAccounts   = withPart(jobIcons, "accounts")
	reviewSavings    = withPart(jobReview, "savings")
)

func withPart(spec jobSpec, part string) jobSpec {
	spec.part = part
	return spec
}

// startReview starts finish-import's savings request, when this call created
// the budget.
func (s *Service) startReview(ctx context.Context, userID vo.Id, savingsBudget *vo.Id) {
	if savingsBudget == nil {
		return
	}
	if !s.reserveJob(ctx, userID, jobReview) {
		return
	}
	facts := s.promptContext(ctx, userID)
	budgetID := *savingsBudget
	s.runJob(userID, reviewSavings, facts, func(jobCtx context.Context, facts promptFacts) error {
		return s.reviewSavings(jobCtx, userID, budgetID, facts)
	})
}

// pendingIcons collects what a user's CSV import chunks created until the
// import goes quiet; gen tells the timer of the latest chunk from older ones.
type pendingIcons struct {
	categories, accounts []vo.Id
	seen                 map[string]bool
	facts                promptFacts
	gen                  int
	stop                 func() bool
	retried              bool
}

// ReviewImportedIcons notes the categories and accounts a CSV import request
// created; it is called for every successful request, empty lists included. A
// large file arrives in several requests, so the review starts once no further
// request from the user has come for iconReviewQuiet (one that created nothing
// keeps a pending review waiting and starts none): two
// independent background requests (categories, accounts) over everything the
// chunks created, counted once against the icon cap. Only the caller's own
// items still on a default icon are asked about. The state is in memory: a
// restart in the quiet period drops that review.
func (s *Service) ReviewImportedIcons(ctx context.Context, userID vo.Id, categoryIDs, accountIDs []vo.Id) {
	if s.decider == nil {
		return
	}
	created := len(categoryIDs) > 0 || len(accountIDs) > 0
	var facts promptFacts
	if created {
		facts = s.promptContext(ctx, userID)
	}
	key := userID.String()
	s.iconsMu.Lock()
	defer s.iconsMu.Unlock()
	p := s.pendingIcons[key]
	if p == nil && !created {
		// nothing pending: a chunk that created nothing starts no review
		return
	}
	if p == nil {
		p = &pendingIcons{seen: map[string]bool{}}
		s.pendingIcons[key] = p
	}
	added := false
	for _, id := range categoryIDs {
		if k := "c" + strings.ToLower(id.String()); !p.seen[k] {
			p.seen[k] = true
			p.categories = append(p.categories, id)
			added = true
		}
	}
	for _, id := range accountIDs {
		if k := "a" + strings.ToLower(id.String()); !p.seen[k] {
			p.seen[k] = true
			p.accounts = append(p.accounts, id)
			added = true
		}
	}
	// New ids make it a new review, with its own retry.
	if added {
		p.retried = false
	}
	if created {
		p.facts = facts
	}
	if s.iconInflight[key] == 0 {
		s.rearmIconReview(userID, p)
	}
}

// rearmIconReview restarts the quiet period of a pending review; the caller
// holds iconsMu.
func (s *Service) rearmIconReview(userID vo.Id, p *pendingIcons) {
	p.gen++
	if p.stop != nil {
		p.stop()
	}
	gen := p.gen
	p.stop = s.schedule(iconReviewQuiet, func() { s.startIconReview(userID, gen) })
}

// ImportStarted holds a pending review while a CSV import request is in
// flight (a slow chunk must not let the quiet period of the previous one run
// out mid-import). The returned release must be called when the request ends,
// success or failure; it restarts the quiet period when ids are pending.
func (s *Service) ImportStarted(userID vo.Id) (release func()) {
	if s.decider == nil {
		return func() {}
	}
	key := userID.String()
	s.iconsMu.Lock()
	s.iconInflight[key]++
	if p := s.pendingIcons[key]; p != nil {
		p.gen++
		if p.stop != nil {
			p.stop()
		}
	}
	s.iconsMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.iconsMu.Lock()
			defer s.iconsMu.Unlock()
			if s.iconInflight[key]--; s.iconInflight[key] <= 0 {
				delete(s.iconInflight, key)
				if p := s.pendingIcons[key]; p != nil {
					s.rearmIconReview(userID, p)
				}
			}
		})
	}
}

// startIconReview runs the review a quiet period ended, unless a later chunk
// has rescheduled it.
func (s *Service) startIconReview(userID vo.Id, gen int) {
	key := userID.String()
	s.iconsMu.Lock()
	p := s.pendingIcons[key]
	if p == nil || p.gen != gen {
		s.iconsMu.Unlock()
		return
	}
	delete(s.pendingIcons, key)
	s.iconsMu.Unlock()

	ok, err := s.reserve(context.Background(), userID, jobIcons)
	if err != nil {
		s.retryIconReview(userID, p, err)
		return
	}
	if !ok {
		return
	}
	capIconReview(p)
	if len(p.categories) > 0 {
		only := idSet(p.categories)
		s.runJob(userID, reviewCategories, p.facts, func(jobCtx context.Context, facts promptFacts) error {
			return s.reviewCategoryIcons(jobCtx, userID, facts, only)
		})
	}
	if len(p.accounts) > 0 {
		only := idSet(p.accounts)
		s.runJob(userID, reviewAccounts, p.facts, func(jobCtx context.Context, facts promptFacts) error {
			return s.reviewAccountIcons(jobCtx, userID, facts, only)
		})
	}
}

// retryIconReview puts a review back after it could not find out whether it
// may run (an opt-out read or the limiter failed), once: a second failure
// drops it. A chunk that arrived meanwhile has its own pending review, which
// takes these ids too.
func (s *Service) retryIconReview(userID vo.Id, p *pendingIcons, err error) {
	if p.retried {
		slog.Warn(jobIcons.skipped, "user_id", userID.String(), "err_type", fmt.Sprintf("%T", err))
		return
	}
	slog.Warn("import icon review postponed", "user_id", userID.String(), "err_type", fmt.Sprintf("%T", err))
	key := userID.String()
	s.iconsMu.Lock()
	defer s.iconsMu.Unlock()
	if cur := s.pendingIcons[key]; cur != nil {
		for _, id := range p.categories {
			if k := "c" + strings.ToLower(id.String()); !cur.seen[k] {
				cur.seen[k] = true
				cur.categories = append(cur.categories, id)
			}
		}
		for _, id := range p.accounts {
			if k := "a" + strings.ToLower(id.String()); !cur.seen[k] {
				cur.seen[k] = true
				cur.accounts = append(cur.accounts, id)
			}
		}
		return
	}
	p.retried = true
	p.gen++
	gen := p.gen
	s.pendingIcons[key] = p
	p.stop = s.schedule(iconReviewQuiet, func() { s.startIconReview(userID, gen) })
}

// maxIconReviewItems caps what one review asks about: the whole review counts
// once against RateScopeIcons, and every item is a question over the whole
// catalogue.
const maxIconReviewItems = 100

// capIconReview keeps the first maxIconReviewItems of a review's ids,
// categories first; the rest keep their icon.
func capIconReview(p *pendingIcons) {
	p.categories = p.categories[:min(len(p.categories), maxIconReviewItems)]
	p.accounts = p.accounts[:min(len(p.accounts), maxIconReviewItems-len(p.categories))]
}

func idSet(ids []vo.Id) map[string]bool {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[strings.ToLower(id.String())] = true
	}
	return out
}

// repaintable is the icon an item has when nobody chose one: the placeholder,
// which new and imported items start on. Only such items get an AI icon; any
// other icon, an old default such as star or wallet included, stays.
var (
	repaintableCategory = map[string]bool{model.PlaceholderIcon: true}
	repaintableAccount  = map[string]bool{model.PlaceholderIcon: true}
)

// reviewCategoryIcons asks for an icon per active own category in only still
// on a default icon and applies each one picked, only while the category still
// has the icon it had when the job read it (a change the user made since
// wins). The answers that arrived apply even when part of the request failed.
func (s *Service) reviewCategoryIcons(ctx context.Context, userID vo.Id, facts promptFacts, only map[string]bool) error {
	categories, err := s.steps.Categories.OwnCategories(ctx, userID)
	if err != nil {
		return err
	}
	var items []iconItem
	var asked, from []string
	for _, c := range categories {
		if only[strings.ToLower(c.Id)] && c.IsArchived == 0 && repaintableCategory[c.Icon] {
			items = append(items, iconItem{Key: "c" + strconv.Itoa(len(items)+1), Name: c.Name, Type: c.Type})
			asked, from = append(asked, c.Id), append(from, c.Icon)
		}
	}
	pool := &iconPool{
		lock:  func() func() { return s.lockCategoryIcons(userID) },
		taken: func(ctx context.Context) (map[string]bool, error) { return s.takenCategoryIcons(ctx, userID) },
	}
	return s.reviewIcons(ctx, userID, facts, items, model.SuggestIconCategory, pool, asked, from, func(id vo.Id, from, to string) error {
		_, err := s.steps.Categories.ReplaceIcon(ctx, userID, id, from, to)
		return err
	})
}

// reviewAccountIcons does the same for live own accounts in only still on the
// import's icon.
func (s *Service) reviewAccountIcons(ctx context.Context, userID vo.Id, facts promptFacts, only map[string]bool) error {
	accounts, err := s.steps.Accounts.OwnLiveAccounts(ctx, userID)
	if err != nil {
		return err
	}
	var items []iconItem
	var asked, from []string
	for _, a := range accounts {
		if only[strings.ToLower(a.ID)] && repaintableAccount[a.Icon] {
			items = append(items, iconItem{Key: "a" + strconv.Itoa(len(items)+1), Name: a.Name, Currency: a.CurrencyCode})
			asked, from = append(asked, a.ID), append(from, a.Icon)
		}
	}
	return s.reviewIcons(ctx, userID, facts, items, model.SuggestIconAccount, nil, asked, from, func(id vo.Id, from, to string) error {
		_, err := s.steps.Accounts.ReplaceIcon(ctx, userID, id, from, to)
		return err
	})
}

// iconPool is a kind whose items get distinct icons (a user's categories, a
// budget's envelopes): lock holds its assignment from reading the icons in
// use to the last write, taken reads them.
type iconPool struct {
	lock  func() func()
	taken func(ctx context.Context) (map[string]bool, error)
}

// reviewIcons asks about items (asked and from hold each item's id and icon,
// by index) and replaces each icon picked; the first write error, else the
// request's error, is returned after trying them all. Items of a pool get
// distinct icons nothing else in it shows; without one (accounts) each item
// gets its own top pick, so two accounts may share one (the model rates every
// card credit_card and nothing else, so a distinct rule left cards blank).
// Each part of the request carries only its own items, and the icon gate is
// re-read before each part: an opt-out mid-review sends no further part.
func (s *Service) reviewIcons(ctx context.Context, userID vo.Id, facts promptFacts, items []iconItem, kind string, pool *iconPool, asked, from []string, replace func(id vo.Id, from, to string) error) error {
	if len(items) == 0 {
		return nil
	}
	answers, askErr := s.askIcons(ctx, userID, facts, items, kind)
	picked := make(map[string]string, len(items))
	if pool != nil {
		// The AI call stays outside the lock: a review waiting on another's
		// answers would spend its own timeout.
		defer pool.lock()()
		// Read after the answers, so an icon the user picked meanwhile counts.
		// Without the taken icons the review would hand out the duplicates it
		// exists to avoid, so it writes nothing.
		taken, err := pool.taken(ctx)
		if err != nil {
			return err
		}
		order := make([]string, len(items))
		for i, it := range items {
			order[i] = it.Key
		}
		picked = assignIcons(order, answers, taken, iconThreshold)
	} else {
		for _, it := range items {
			if icon := pickedIcon(answers[it.Key]); icon != "" {
				picked[it.Key] = icon
			}
		}
	}
	var firstErr error
	for i, it := range items {
		icon, ok := picked[it.Key]
		if !ok || icon == from[i] {
			continue
		}
		id, err := vo.ParseId(asked[i])
		if err == nil {
			err = replace(id, from[i], icon)
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return firstErr
	}
	return askErr
}

// takenCategoryIcons are the icons the user's categories show. The reviewed
// ones show the placeholder, which is never an AI choice.
func (s *Service) takenCategoryIcons(ctx context.Context, userID vo.Id) (map[string]bool, error) {
	if s.iconUsage == nil {
		return nil, nil
	}
	used, err := s.iconUsage.UsedIcons(ctx, userID)
	if err != nil {
		return nil, err
	}
	taken := make(map[string]bool, len(used))
	for _, icon := range used {
		taken[icon] = true
	}
	return taken, nil
}

// askIcons sends one icon question per item, in parts of
// iconQuestionsPerRequest, and returns the answers keyed by item key.
func (s *Service) askIcons(ctx context.Context, userID vo.Id, facts promptFacts, items []iconItem, kind string) (map[string]ai.Answer, error) {
	byKey := make(map[string]iconItem, len(items))
	for _, it := range items {
		byKey[it.Key] = it
	}
	stateFor := func(ctx context.Context, keys []string) (any, bool) {
		if !s.mayAskIcons(ctx, userID) {
			return nil, false
		}
		part := make([]iconItem, 0, len(keys))
		for _, k := range keys {
			part = append(part, byKey[k])
		}
		return iconState{Timezone: facts.Timezone, Language: facts.Language, Items: part}, true
	}
	return ai.DecideAllParts(ctx, s.decider, userID.String(), buildIconDecision(facts, items, kind), iconQuestionsPerRequest, stateFor)
}

// reviewSavings asks which live own accounts are savings, with the
// save-accounts job's prompt, and flags them in the budget the import created.
func (s *Service) reviewSavings(ctx context.Context, userID, budgetID vo.Id, facts promptFacts) error {
	accounts, err := s.steps.Accounts.OwnLiveAccounts(ctx, userID)
	if err != nil {
		return err
	}
	ids := make([]vo.Id, 0, len(accounts))
	for _, a := range accounts {
		ids = append(ids, vo.MustParseId(a.ID))
	}
	return s.classify(ctx, userID, budgetID, ids, facts)
}
