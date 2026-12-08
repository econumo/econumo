package imports

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	classifyMaxMerchants = 300
	classifyBatch        = 100
	classifyDecisionPart = 100
	classifyAITimeout    = 75 * time.Second
	classifyRunTTL       = 10 * time.Minute
	// one rate-limit count covers a run's first chunks up to these budgets;
	// a run reused beyond them counts again
	classifyRunChunks    = 4
	classifyRunMerchants = 2000
	// a request with at most classifyRunSmall merchants is a fixed row asked
	// again, not a chunk: up to classifyRunSmallAsks of them ride on the count
	classifyRunSmall     = 10
	classifyRunSmallAsks = 50
	// one count pays for at most this many provider calls; past them the
	// request stops as limited and the run's next request counts again
	classifyRunChats = 12
	classifyRunParts = 12
)

var errClassifyOff = errors.New("ai switched off")

// fillStopped: the user is readonly, opted out of AI, or turned
// Auto-categorize off. Sending a file's rows to pick categories is what
// Auto-categorize does for bank connections; the rule-suggestion switch does
// not count here.
func fillStopped(f OwnerInfo) bool {
	return f.Readonly || f.AIOff || !f.SuggestFill
}

// classifyGroup is one merchant text of one type, asked about once for every
// row carrying it; key is its opaque prompt key and decision question id, memoKey
// its (type, folded text) across a run's chunks. categorySettled: the answer was
// given with the categories listed (or with none there to list), so it carries
// the category pick; payeeSettled: the payee step reached its answer, none
// included.
type classifyGroup struct {
	key             string
	memoKey         string
	text            string
	income          bool
	rows            []int
	needCategory    bool
	needPayee       bool
	answer          classifyAnswer
	answered        bool
	categorySettled bool
	payeeSettled    bool
	// sent: the group went to the provider in this request
	sent     bool
	category *model.ClassifyEntity
	payee    *model.ClassifyEntity
}

// classifyAI is one request's AI part. Every outbound provider attempt goes
// through check first, for the caller and the owner alike: the owner's names
// go to the AI, and the caller is the one sending their file.
type classifyAI struct {
	s         *Service
	once      OnceCompleter
	caller    vo.Id
	runID     string
	owner     vo.Id
	opts      model.ClassifyOptions
	canCreate bool
	language  string
	unknown   int
	cats      *classifyCategories
	// coined: the new category names the run coined so far, per type
	coined map[bool][]string
	// sent counts the provider attempts made (a decision part counts when
	// its request is built)
	sent int
	// pending, fresh: what the request asks, for its count; counted: the
	// count is taken
	pending int
	fresh   bool
	counted bool
}

func (s *Service) classifyWithAI(ctx context.Context, caller, owner vo.Id, canCreate bool, req model.ClassifyRowsRequest, out *model.ClassifyRowsResult) error {
	once, ok := s.completer.(OnceCompleter)
	if !ok || s.facts == nil || (!req.Options.AICategories && !req.Options.AIPayees) {
		return nil
	}
	c := &classifyAI{s: s, once: once, caller: caller, owner: owner, opts: req.Options, canCreate: canCreate}
	if err := c.check(ctx); err != nil {
		out.AISkipped = c.outcome(err)
		return nil
	}
	c.runID = req.RunID
	memo := s.classifyMemo(caller, req.RunID, owner, req.Options, canCreate)
	groups, capped := classifyGroups(req.Rows, out.Rows, req.Options, memo.settles)
	reqctx.AddLogAttr(ctx, "ai_merchants", len(groups))
	if len(groups) == 0 {
		out.AISkipped = ""
		return nil
	}
	categories, err := s.entities.CategoriesByOwner(ctx, owner)
	if err != nil {
		return err
	}
	c.cats = newClassifyCategories(categories)
	c.coined = memo.coined
	for income, names := range c.coined {
		for _, name := range names {
			c.cats.coined[income][categoryNameKey(name)] = name
		}
	}
	pending, fresh := c.reuse(groups, memo)
	defer s.rememberClassify(caller, req.RunID, memo, groups, c.coined)
	if pending == 0 {
		out.AISkipped = ""
		out.AICapped = capped
		applyGroups(groups, req.Options, out)
		return nil
	}
	// counted against the rate limit at the first provider call, so a request
	// that ends up asking nothing (nothing to pick) costs nothing
	c.pending, c.fresh = pending, fresh
	var payees []model.ImportNamed
	if req.Options.AIPayees {
		if payees, err = s.entities.PayeesByOwner(ctx, owner); err != nil {
			return err
		}
	}
	actx, cancel := context.WithTimeout(ctx, classifyAITimeout)
	defer cancel()
	stop := c.askCategories(actx, groups, categories)
	if req.Options.AIPayees {
		if err := c.askPayees(actx, groups, payees, stop == nil); stop == nil {
			stop = err
		}
	}
	ai.LogUnknownKeys(caller.String(), "classify", c.unknown)
	if c.sent > 0 {
		out.AICapped = capped
	}
	out.AISkipped = ""
	if stop != nil {
		out.AISkipped = c.outcome(stop)
	}
	applyGroups(groups, req.Options, out)
	return nil
}

// reuse puts on the groups what the run's earlier chunks settled for the same
// (type, merchant text) and returns how many groups still need the AI, and
// whether none of those was ever sent before in the run (fresh). An answer
// given without the categories listed cannot serve a category need.
func (c *classifyAI) reuse(groups []*classifyGroup, memo *classifyMemo) (pending int, fresh bool) {
	fresh = true
	for _, g := range groups {
		if a, ok := memo.answers[g.memoKey]; ok && (!g.needCategory || a.categorySettled) {
			g.answer, g.answered, g.categorySettled = a.answer, true, a.categorySettled
			if g.needCategory {
				coined := c.coined[g.income]
				g.category = c.cats.resolve(a.answer, g.income, &coined)
				c.coined[g.income] = coined
			}
			if a.payeeSettled {
				g.payee, g.payeeSettled = cloneEntity(a.payee), true
			}
		}
		if !g.answered || (g.needPayee && !g.payeeSettled) {
			pending++
			if memo.asked[g.memoKey] {
				fresh = false
			}
		}
	}
	return pending, fresh
}

func applyGroups(groups []*classifyGroup, opts model.ClassifyOptions, out *model.ClassifyRowsResult) {
	for _, g := range groups {
		for _, i := range g.rows {
			r := &out.Rows[i]
			if opts.AICategories && r.Category == nil {
				r.Category = cloneEntity(g.category)
			}
			if opts.AIPayees && r.Payee == nil {
				r.Payee = cloneEntity(g.payee)
			}
		}
	}
}

// classifyGroups groups the rows the rules left a wanted field empty on by
// (merchant text, type). The first classifyMaxMerchants distinct texts,
// counted case-insensitively across both types in row order, go to the AI;
// capped counts the rows of the texts beyond. A row the run's earlier answers
// fully settle (settled) takes no place under the cap: its answer is reused,
// nothing is asked. A row whose merchant text is empty after sanitizing keeps
// its rules only.
func classifyGroups(rows []model.ClassifyRowInput, results []model.ClassifyRowResult, opts model.ClassifyOptions, settled func(memoKey string, needCategory, needPayee bool) bool) ([]*classifyGroup, int) {
	byKey := map[string]*classifyGroup{}
	texts := map[string]bool{}
	var groups []*classifyGroup
	capped := 0
	for i, row := range rows {
		res := results[i]
		needCategory := opts.AICategories && res.Category == nil
		needPayee := opts.AIPayees && res.Payee == nil
		if !needCategory && !needPayee {
			continue
		}
		source := row.Text
		// the payee column is the merchant text only when the payees are
		// matched; otherwise it is plain payee names and rules alone read it
		if opts.AIPayees && row.Payee != nil && strings.TrimSpace(*row.Payee) != "" {
			source = *row.Payee
		}
		text := merchantText(source)
		if text == "" {
			continue
		}
		fold := strings.ToLower(text)
		k := row.Type + "\x00" + fold
		if !texts[fold] && !settled(k, needCategory, needPayee) {
			if len(texts) >= classifyMaxMerchants {
				capped++
				continue
			}
			texts[fold] = true
		}
		income := row.Type == model.TransactionTypeIncome.Alias()
		g := byKey[k]
		if g == nil {
			g = &classifyGroup{key: "m" + strconv.Itoa(len(groups)+1), memoKey: k, text: text, income: income}
			byKey[k] = g
			groups = append(groups, g)
		}
		g.rows = append(g.rows, i)
		g.needCategory = g.needCategory || needCategory
		g.needPayee = g.needPayee || needPayee
	}
	return groups, capped
}

// countClassifyRun counts a wizard classification once against the rate
// limit: its chunks share a run id, and the chunks after the first one the
// limiter allows ride on its count while the run stays within
// classifyRunChunks chunks (classifyRunSmallAsks small re-asks) and
// classifyRunMerchants merchants; past any, the run counts again, so reusing a run id cannot skip the limit. A refused
// chunk changes nothing, so the next one asks again.
func (s *Service) countClassifyRun(ctx context.Context, caller vo.Id, runID string, merchants int, fresh bool) error {
	key := classifyRunKey(caller, runID)
	now := s.clk.Now()
	r := &s.classifyRuns
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, run := range r.seen {
		if now.Sub(run.at) >= classifyRunTTL {
			delete(r.seen, k)
		}
	}
	// only a few merchants the run never sent before: a fixed row, never a way to ask answered ones again
	small := fresh && merchants <= classifyRunSmall
	if run, ok := r.seen[key]; ok && run.merchants+merchants <= classifyRunMerchants && run.chats < classifyRunChats && run.parts < classifyRunParts &&
		((small && run.small+1 <= classifyRunSmallAsks) || (!small && run.chunks+1 <= classifyRunChunks)) {
		if small {
			run.small++
		} else {
			run.chunks++
		}
		run.merchants += merchants
		// a run in use is not evicted under a request that rides on it
		run.at = now
		r.seen[key] = run
		return nil
	}
	if err := s.countAttempt(ctx, RateScopeClassify, caller); err != nil {
		return err
	}
	if r.seen == nil {
		r.seen = map[string]classifyRun{}
	}
	// a recount keeps what the run's chunks settled
	run := classifyRun{at: now, merchants: merchants, memo: r.seen[key].memo}
	if small {
		run.small = 1
	} else {
		run.chunks = 1
	}
	r.seen[key] = run
	return nil
}

func classifyRunKey(caller vo.Id, runID string) string {
	if id, err := vo.ParseId(strings.TrimSpace(runID)); err == nil {
		runID = id.String()
	}
	return caller.String() + "/" + runID
}

// classifyRuns remembers, per caller and run id, the chunks and merchants
// the run's last count covers, for classifyRunTTL from that count, and what
// its chunks settled so far.
type classifyRuns struct {
	mu   sync.Mutex
	seen map[string]classifyRun
}

type classifyRun struct {
	at                       time.Time
	chunks, small, merchants int
	// chats, parts: the provider calls made on this count
	chats, parts int
	memo         *classifyMemo
}

// classifyMemo is what a run's chunks settled, so a later chunk neither asks
// again about a merchant an earlier one answered nor coins a twin of a name
// an earlier one coined. It holds only for the owner, options and create
// right it was made under: ids and new names of another context never leak.
type classifyMemo struct {
	owner     vo.Id
	opts      model.ClassifyOptions
	canCreate bool
	coined    map[bool][]string
	answers   map[string]classifyMemoAnswer
	// asked: the (type, text) keys the run sent to the provider, answered or not
	asked map[string]bool
}

// settles: the run's answer for memoKey serves every need the row has.
func (m *classifyMemo) settles(memoKey string, needCategory, needPayee bool) bool {
	a, ok := m.answers[memoKey]
	return ok && (!needCategory || a.categorySettled) && (!needPayee || a.payeeSettled)
}

type classifyMemoAnswer struct {
	answer          classifyAnswer
	categorySettled bool
	payeeSettled    bool
	payee           *model.ClassifyEntity
}

// classifyMemo is a copy of the run's memo, or an empty one when the run
// has none for this context; provider calls run without the lock held.
func (s *Service) classifyMemo(caller vo.Id, runID string, owner vo.Id, opts model.ClassifyOptions, canCreate bool) *classifyMemo {
	out := &classifyMemo{owner: owner, opts: opts, canCreate: canCreate, coined: map[bool][]string{}, answers: map[string]classifyMemoAnswer{}, asked: map[string]bool{}}
	r := &s.classifyRuns
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.seen[classifyRunKey(caller, runID)]
	if !ok || run.memo == nil || s.clk.Now().Sub(run.at) >= classifyRunTTL {
		return out
	}
	m := run.memo
	if !m.owner.Equal(owner) || m.opts != opts || m.canCreate != canCreate {
		return out
	}
	for income, names := range m.coined {
		out.coined[income] = slices.Clone(names)
	}
	for k, a := range m.answers {
		a.payee = cloneEntity(a.payee)
		out.answers[k] = a
	}
	for k := range m.asked {
		out.asked[k] = true
	}
	return out
}

// rememberClassify stores what this chunk settled on the run's count entry.
// A run the limiter never counted gets no entry here: an entry is what lets
// the next chunk ride on a count.
func (s *Service) rememberClassify(caller vo.Id, runID string, memo *classifyMemo, groups []*classifyGroup, coined map[bool][]string) {
	memo.coined = coined
	for _, g := range groups {
		if g.sent {
			memo.asked[g.memoKey] = true
		}
		if !g.answered {
			continue
		}
		memo.answers[g.memoKey] = classifyMemoAnswer{answer: g.answer, categorySettled: g.categorySettled, payeeSettled: g.payeeSettled, payee: cloneEntity(g.payee)}
	}
	key := classifyRunKey(caller, runID)
	r := &s.classifyRuns
	r.mu.Lock()
	defer r.mu.Unlock()
	if run, ok := r.seen[key]; ok {
		run.memo = memo
		r.seen[key] = run
	}
}

// check re-reads both users' switches; the owner's language is the prompt's,
// as new names land in the owner's lists.
func (c *classifyAI) check(ctx context.Context) error {
	users := []vo.Id{c.caller}
	if !c.owner.Equal(c.caller) {
		users = append(users, c.owner)
	}
	for _, id := range users {
		facts, err := c.s.facts.OwnerFacts(ctx, id)
		if err != nil {
			return err
		}
		if fillStopped(facts) {
			return errClassifyOff
		}
		if id.Equal(c.owner) {
			c.language = facts.Language
		}
	}
	return nil
}

// outcome is the aiSkipped value for what stopped the AI part; anything but a
// switch turned off is logged, with the error's type only.
func (c *classifyAI) outcome(err error) string {
	if errors.Is(err, errClassifyOff) {
		return model.ClassifyAISkippedOff
	}
	if _, limited := errs.AsTooManyRequests(err); limited {
		return model.ClassifyAISkippedLimited
	}
	slog.Warn("import classify failed", append([]any{"user_id", c.caller.String(), "owner_id", c.owner.String()}, ai.LogAttrs(err)...)...)
	return model.ClassifyAISkippedFailed
}

// spend takes one provider call (a chat call, or a decision part) from the
// run's count. The request's first call takes the count itself; a count whose
// call budget is spent is replaced by a new one, so a long file never stops
// short of the rate limit, and a refused count stops the request as limited.
func (c *classifyAI) spend(ctx context.Context, decision bool) error {
	if !c.counted {
		if err := c.s.countClassifyRun(ctx, c.caller, c.runID, c.pending, c.fresh); err != nil {
			return err
		}
		c.counted = true
	}
	r := &c.s.classifyRuns
	r.mu.Lock()
	defer r.mu.Unlock()
	key := classifyRunKey(c.caller, c.runID)
	if r.seen == nil {
		r.seen = map[string]classifyRun{}
	}
	run, ok := r.seen[key]
	// a count gone (evicted by another request) or with its calls spent is
	// replaced by a new one: the request goes on, limited only by the limiter
	if !ok || (decision && run.parts >= classifyRunParts) || (!decision && run.chats >= classifyRunChats) {
		if err := c.s.countAttempt(ctx, RateScopeClassify, c.caller); err != nil {
			return err
		}
		run = classifyRun{chunks: 1, memo: run.memo}
	}
	run.at = c.s.clk.Now()
	if decision {
		run.parts++
	} else {
		run.chats++
	}
	r.seen[key] = run
	return nil
}

// complete is one chat call; the schema-less retry after a rejected schema is
// a provider attempt of its own, so the switches are checked again before it.
func (c *classifyAI) complete(ctx context.Context, system, user string) (string, error) {
	if err := c.check(ctx); err != nil {
		return "", err
	}
	if err := c.spend(ctx, false); err != nil {
		return "", err
	}
	c.sent++
	reply, err := c.once.CompleteOnce(ctx, c.caller.String(), system, user, classifySchema)
	if !errors.Is(err, ai.ErrSchemaRejected) {
		return reply, err
	}
	if err := c.check(ctx); err != nil {
		return "", err
	}
	if err := c.spend(ctx, false); err != nil {
		return "", err
	}
	c.sent++
	return c.once.CompleteOnce(ctx, c.caller.String(), system, user, nil)
}

// askCategories asks the chat model about every group the run has no answer
// for yet, per type in batches of classifyBatch, one batch after another so a
// later batch (and a later chunk of the run) is offered the new names earlier
// ones coined. It also brings the merchant names the payee step needs, so a
// payee-only request asks too (with no categories listed). With no active
// category of a type and no new ones allowed there is nothing to pick: such a
// batch is asked only for the payees' merchant names. The first error stops
// it; the answers received so far stay on their groups.
func (c *classifyAI) askCategories(ctx context.Context, groups []*classifyGroup, categories []model.ImportNamed) error {
	allowNew := c.opts.AICategories && c.opts.NewCategories && c.canCreate
	for _, income := range []bool{false, true} {
		var typed []*classifyGroup
		for _, g := range groups {
			if g.income == income && !g.answered {
				typed = append(typed, g)
			}
		}
		pickable := allowNew || len(c.coined[income]) > 0 || slices.ContainsFunc(categories, func(cat model.ImportNamed) bool { return cat.Income == income && !cat.Archived })
		for batch := range slices.Chunk(typed, classifyBatch) {
			wantCategory := pickable && slices.ContainsFunc(batch, func(g *classifyGroup) bool { return g.needCategory })
			if !wantCategory && !slices.ContainsFunc(batch, func(g *classifyGroup) bool { return g.needPayee }) {
				continue
			}
			merchants := make([]classifyMerchant, 0, len(batch))
			asked := make(map[string]bool, len(batch))
			for _, g := range batch {
				merchants = append(merchants, classifyMerchant{Key: g.key, Text: g.text})
				asked[g.key] = true
			}
			var listed []model.ImportNamed
			var offered []string
			if wantCategory {
				listed, offered = categories, c.coined[income]
			}
			for _, g := range batch {
				g.sent = true
			}
			system, user, keys := buildClassifyPrompt(merchants, income, listed, offered, allowNew, c.language)
			reply, err := c.complete(ctx, system, user)
			if err != nil {
				return err
			}
			answers, unknown, err := parseClassifyReply(reply, keys, offered, allowNew)
			if err != nil {
				return err
			}
			c.unknown += unknown
			for k := range answers {
				if !asked[k] {
					c.unknown++
				}
			}
			for _, g := range batch {
				a, ok := answers[g.key]
				if !ok {
					continue
				}
				g.answer, g.answered = a, true
				g.categorySettled = wantCategory || !pickable
				if g.needCategory && wantCategory {
					coined := c.coined[income]
					g.category = c.cats.resolve(a, income, &coined)
					c.coined[income] = coined
				}
			}
		}
	}
	return nil
}

// classifyCategories is the owner's category list as the AI step resolves its
// answers: an existing key must name an active category of the row's type; a
// new name that equals an existing one of that type, archived included, is
// that category (as the CSV import's name path finds it); other new names are
// reused per (name, type) in the spelling first seen.
type classifyCategories struct {
	byID   map[vo.Id]model.ImportNamed
	income map[vo.Id]bool
	byName map[bool]map[string]model.ImportNamed
	coined map[bool]map[string]string
}

func categoryNameKey(name string) string { return strings.ToLower(NormalizeText(name)) }

func newClassifyCategories(list []model.ImportNamed) *classifyCategories {
	c := &classifyCategories{
		byID: map[vo.Id]model.ImportNamed{}, income: map[vo.Id]bool{},
		byName: map[bool]map[string]model.ImportNamed{false: {}, true: {}},
		coined: map[bool]map[string]string{false: {}, true: {}},
	}
	for _, cat := range list {
		id, err := vo.ParseId(cat.ID)
		if err != nil {
			continue
		}
		c.byID[id], c.income[id] = cat, cat.Income
		key := categoryNameKey(cat.Name)
		if _, seen := c.byName[cat.Income][key]; !seen {
			c.byName[cat.Income][key] = cat
		}
	}
	return c
}

func (c *classifyCategories) resolve(a classifyAnswer, income bool, coined *[]string) *model.ClassifyEntity {
	typ := model.TransactionTypeExpense
	if income {
		typ = model.TransactionTypeIncome
	}
	if a.CategoryID != "" {
		id, err := vo.ParseId(a.CategoryID)
		if err != nil {
			return nil
		}
		cat, ok := c.byID[id]
		if !ok || cat.Archived || !categoryFits(id, c.income, typ) {
			return nil
		}
		return aiEntity(cat.ID, cat.Name)
	}
	if a.NewCategory == "" {
		return nil
	}
	key := categoryNameKey(a.NewCategory)
	if cat, ok := c.byName[income][key]; ok {
		return aiEntity(cat.ID, cat.Name)
	}
	name, ok := c.coined[income][key]
	if !ok {
		name = a.NewCategory
		c.coined[income][key] = name
		*coined = append(*coined, name)
	}
	return &model.ClassifyEntity{Name: name, By: model.ClassifyByAI, IsNew: true}
}

// askPayees picks each answered group's payee as Auto-categorize does: the one
// payee named exactly as the merchant; else, among similar payees, the one
// the decision model picks; a new payee for a well-known merchant only with
// the create option and when no payee is similar or the model answered a
// confident "none". ask false (the chat step stopped) still does the local
// matching but sends nothing.
func (c *classifyAI) askPayees(ctx context.Context, groups []*classifyGroup, payees []model.ImportNamed, ask bool) error {
	sorted := slices.Clone(payees)
	sort.SliceStable(sorted, func(i, j int) bool { return strings.ToLower(sorted[i].Name) < strings.ToLower(sorted[j].Name) })
	active := activeNamed(sorted)
	names := newPayeeNames(payees)
	nameOf := make(map[string]string, len(payees))
	for _, p := range payees {
		nameOf[p.ID] = p.Name
	}
	newAllowed := c.opts.NewPayees && c.canCreate
	created := map[string]string{}
	newPayee := func(g *classifyGroup) *model.ClassifyEntity {
		if !newAllowed || !g.answer.WellKnown || len(g.answer.Merchants) == 0 {
			return nil
		}
		name := g.answer.Merchants[0]
		if n := len([]rune(name)); n < minPayeeName || n > maxPayeeName {
			return nil
		}
		id, isNew := names.resolve(name)
		if id != nil {
			return aiEntity(id.String(), nameOf[id.String()])
		}
		if !isNew {
			return nil
		}
		key := similarityText(name)
		if first, ok := created[key]; ok {
			name = first
		} else {
			created[key] = name
		}
		return &model.ClassifyEntity{Name: name, By: model.ClassifyByAI, IsNew: true}
	}
	var items []filePayeeItem
	candidates := map[string][]model.ImportNamed{}
	byKey := map[string]*classifyGroup{}
	for _, g := range groups {
		if !g.needPayee || !g.answered || g.payeeSettled {
			continue
		}
		if id, ok := exactPayee(g.answer.Merchants, g.text, active); ok {
			g.payee, g.payeeSettled = aiEntity(id, nameOf[id]), true
		} else if list := payeeCandidates(g.answer.Merchants, g.text, active); len(list) > 0 {
			items = append(items, filePayeeItem{Key: g.key, Text: g.text, Merchants: g.answer.Merchants, Candidates: list})
			candidates[g.key], byKey[g.key] = list, g
		} else {
			g.payee, g.payeeSettled = newPayee(g), true
		}
	}
	if len(items) == 0 || !ask || c.s.decider == nil {
		return nil
	}
	for _, g := range byKey {
		g.sent = true
	}
	req, keys := buildFilePayeeDecision(items, c.language)
	latch := &decisionLatch{}
	stateFor := latch.stateFor(req.State, func(ctx context.Context) error {
		if err := c.check(ctx); err != nil {
			return err
		}
		if err := c.spend(ctx, true); err != nil {
			return err
		}
		c.sent++
		return nil
	})
	answers, err := ai.DecideAllParts(ctx, latchedDecider{c.s.decider, latch}, c.caller.String(), req, classifyDecisionPart, stateFor)
	picks, noneOf, unknown := readPayeeAnswers(answers, candidates, keys)
	c.unknown += unknown
	for k, id := range picks {
		byKey[k].payee, byKey[k].payeeSettled = aiEntity(id, nameOf[id]), true
	}
	for k := range noneOf {
		byKey[k].payee, byKey[k].payeeSettled = newPayee(byKey[k]), true
	}
	if stop := latch.err(); stop != nil {
		return stop
	}
	return err
}

// decisionLatch stops a request's decision parts once one failed or the
// switches were found off: the parts after it are never sent.
type decisionLatch struct {
	mu   sync.Mutex
	stop error
}

func (l *decisionLatch) set(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stop == nil {
		l.stop = err
	}
}

func (l *decisionLatch) err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stop
}

// stateFor is DecideAllParts' state function: a part is built only while
// nothing stopped the request and check passes.
func (l *decisionLatch) stateFor(state any, check func(context.Context) error) func(context.Context, []string) (any, bool) {
	return func(ctx context.Context, _ []string) (any, bool) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.stop == nil {
			l.stop = check(ctx)
		}
		return state, l.stop == nil
	}
}

type latchedDecider struct {
	d     Decider
	latch *decisionLatch
}

func (d latchedDecider) Decide(ctx context.Context, userID string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	answers, err := d.d.Decide(ctx, userID, req)
	if err != nil {
		d.latch.set(err)
	}
	return answers, err
}

func aiEntity(id, name string) *model.ClassifyEntity {
	return &model.ClassifyEntity{ID: &id, Name: name, By: model.ClassifyByAI}
}

func cloneEntity(e *model.ClassifyEntity) *model.ClassifyEntity {
	if e == nil {
		return nil
	}
	out := *e
	if e.ID != nil {
		id := *e.ID
		out.ID = &id
	}
	return &out
}
