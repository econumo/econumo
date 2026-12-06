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
)

// ClassifyRows answers what the account owner's import rules do to the rows of
// a file about to be imported, then, where the options and both users' AI
// switches allow, what the AI picks for the categories and payees the rules
// left empty. It writes nothing: the wizard sends the answers back as id and
// name columns of the CSV import.
func (s *Service) ClassifyRows(ctx context.Context, caller vo.Id, req model.ClassifyRowsRequest) (*model.ClassifyRowsResult, error) {
	owner, canCreate, err := s.classifyOwner(ctx, caller, req.AccountID)
	if err != nil {
		return nil, err
	}
	rules, own, err := s.ownerRules(ctx, owner)
	if err != nil {
		return nil, err
	}
	rs := newEverySourceRuleSet(rules)
	rs.income = own.incomeCategories
	out := &model.ClassifyRowsResult{Rows: make([]model.ClassifyRowResult, 0, len(req.Rows)), AISkipped: model.ClassifyAISkippedOff, CanCreate: canCreate}
	for _, row := range req.Rows {
		out.Rows = append(out.Rows, classifyRow(rs, own.names, row))
	}
	if err := s.classifyWithAI(ctx, caller, owner, canCreate, req, out); err != nil {
		return nil, err
	}
	return out, nil
}

func classifyRow(rs ruleSet, names map[vo.Id]string, row model.ClassifyRowInput) model.ClassifyRowResult {
	res := model.ClassifyRowResult{Key: row.Key, Labels: []model.ClassifyRef{}}
	text := strings.TrimSpace(row.Text)
	ev := model.IngestEvent{Description: text, Payee: text, Type: model.TransactionTypeExpense}
	if row.Type == model.TransactionTypeIncome.Alias() {
		ev.Type = model.TransactionTypeIncome
	}
	if row.Payee != nil {
		if p := strings.TrimSpace(*row.Payee); p != "" {
			ev.Payee = p
		}
	}
	if id := rs.skip(ev); id != nil {
		res.Skip = true
		skipID := id.String()
		res.SkipRuleID = &skipID
		return res
	}
	cls := rs.classify(ev)
	entity := func(id *vo.Id) *model.ClassifyEntity {
		if id == nil {
			return nil
		}
		idText := id.String()
		return &model.ClassifyEntity{ID: &idText, Name: names[*id], By: model.ClassifyByRule}
	}
	res.Category, res.Payee = entity(cls.CategoryID), entity(cls.PayeeID)
	if cls.TagID != nil {
		res.Tag = &model.ClassifyRef{ID: cls.TagID.String(), Name: names[*cls.TagID]}
	}
	for _, l := range cls.LabelIDs {
		res.Labels = append(res.Labels, model.ClassifyRef{ID: l.String(), Name: names[l]})
	}
	return res
}

// classifyOwner is whose rules and lists the rows are classified against: the
// caller's, or the account owner's when the file lands in an account shared
// with the caller. canCreate: only the owner or an admin of the account may add
// to the owner's lists.
func (s *Service) classifyOwner(ctx context.Context, caller vo.Id, rawAccountID *string) (owner vo.Id, canCreate bool, err error) {
	if rawAccountID == nil {
		return caller, true, nil
	}
	accountID, err := vo.ParseId(strings.TrimSpace(*rawAccountID))
	if err != nil {
		return vo.Id{}, false, errs.NewNotFound("Account not found")
	}
	owner, writable, err := s.writeAccess(ctx, caller, accountID)
	if err != nil {
		return vo.Id{}, false, err
	}
	if !writable {
		return vo.Id{}, false, errs.NewNotFound("Account not found")
	}
	deleted, err := s.accounts.AccountDeleted(ctx, accountID)
	if err != nil {
		return vo.Id{}, false, err
	}
	if deleted {
		return vo.Id{}, false, &errs.ValidationError{Msg: "Account is deleted", MsgCode: errs.CodeTransactionAccountDeleted}
	}
	if owner.Equal(caller) {
		return owner, true, nil
	}
	canCreate, err = s.accounts.HasAdminGrant(ctx, accountID, caller)
	return owner, canCreate, err
}

var errClassifyOff = errors.New("ai switched off")

// fillStopped: the user is readonly, opted out of AI, or turned
// Auto-categorize off. Sending a file's rows to pick categories is what
// Auto-categorize does for bank connections; the rule-suggestion switch does
// not count here.
func fillStopped(f OwnerInfo) bool {
	return f.Readonly || f.AIOff || !f.SuggestFill
}

// classifyGroup is one merchant text of one type, asked about once for every
// row carrying it; key is its opaque prompt key and decision question id.
type classifyGroup struct {
	key          string
	text         string
	income       bool
	rows         []int
	needCategory bool
	needPayee    bool
	answer       classifyAnswer
	answered     bool
	category     *model.ClassifyEntity
	payee        *model.ClassifyEntity
}

// classifyAI is one request's AI part. Every outbound provider attempt goes
// through check first, for the caller and the owner alike: the owner's names
// go to the AI, and the caller is the one sending their file.
type classifyAI struct {
	s         *Service
	once      OnceCompleter
	caller    vo.Id
	owner     vo.Id
	opts      model.ClassifyOptions
	canCreate bool
	language  string
	unknown   int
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
	groups, capped := classifyGroups(req.Rows, out.Rows, req.Options)
	out.AICapped = capped
	reqctx.AddLogAttr(ctx, "ai_merchants", len(groups))
	if len(groups) == 0 {
		out.AISkipped = ""
		return nil
	}
	if err := s.countClassifyRun(ctx, caller, req.RunID); err != nil {
		if _, limited := errs.AsTooManyRequests(err); limited {
			out.AISkipped = model.ClassifyAISkippedLimited
			return nil
		}
		out.AISkipped = c.outcome(err)
		return nil
	}
	categories, err := s.entities.CategoriesByOwner(ctx, owner)
	if err != nil {
		return err
	}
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
	out.AISkipped = ""
	if stop != nil {
		out.AISkipped = c.outcome(stop)
	}
	for _, g := range groups {
		for _, i := range g.rows {
			r := &out.Rows[i]
			if req.Options.AICategories && r.Category == nil {
				r.Category = cloneEntity(g.category)
			}
			if req.Options.AIPayees && r.Payee == nil {
				r.Payee = cloneEntity(g.payee)
			}
		}
	}
	return nil
}

// classifyGroups groups the rows the rules left a wanted field empty on by
// (merchant text, type). The first classifyMaxMerchants distinct texts,
// counted case-insensitively across both types in row order, go to the AI;
// capped counts the rows of the texts beyond. A row whose merchant text is
// empty after sanitizing keeps its rules only.
func classifyGroups(rows []model.ClassifyRowInput, results []model.ClassifyRowResult, opts model.ClassifyOptions) ([]*classifyGroup, int) {
	byKey := map[string]*classifyGroup{}
	texts := map[string]bool{}
	var groups []*classifyGroup
	capped := 0
	for i, row := range rows {
		res := results[i]
		needCategory := opts.AICategories && !res.Skip && res.Category == nil
		needPayee := opts.AIPayees && !res.Skip && res.Payee == nil
		if !needCategory && !needPayee {
			continue
		}
		source := row.Text
		if row.Payee != nil && strings.TrimSpace(*row.Payee) != "" {
			source = *row.Payee
		}
		text := merchantText(source)
		if text == "" {
			continue
		}
		fold := strings.ToLower(text)
		if !texts[fold] {
			if len(texts) >= classifyMaxMerchants {
				capped++
				continue
			}
			texts[fold] = true
		}
		income := row.Type == model.TransactionTypeIncome.Alias()
		k := row.Type + "\x00" + fold
		g := byKey[k]
		if g == nil {
			g = &classifyGroup{key: "m" + strconv.Itoa(len(groups)+1), text: text, income: income}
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
// limit: its chunks share a run id, and only the first one the limiter allows
// is counted. A refused chunk is not remembered, so the next one asks again.
func (s *Service) countClassifyRun(ctx context.Context, caller vo.Id, runID string) error {
	if id, err := vo.ParseId(strings.TrimSpace(runID)); err == nil {
		runID = id.String()
	}
	key := caller.String() + "/" + runID
	now := s.clk.Now()
	r := &s.classifyRuns
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, at := range r.seen {
		if now.Sub(at) >= classifyRunTTL {
			delete(r.seen, k)
		}
	}
	if _, ok := r.seen[key]; ok {
		return nil
	}
	if err := s.countAttempt(ctx, RateScopeClassify, caller); err != nil {
		return err
	}
	if r.seen == nil {
		r.seen = map[string]time.Time{}
	}
	r.seen[key] = now
	return nil
}

// classifyRuns remembers, per caller, the run ids already counted, for
// classifyRunTTL.
type classifyRuns struct {
	mu   sync.Mutex
	seen map[string]time.Time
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
	slog.Warn("import classify failed", append([]any{"user_id", c.caller.String(), "owner_id", c.owner.String()}, ai.LogAttrs(err)...)...)
	return model.ClassifyAISkippedFailed
}

// complete is one chat call; the schema-less retry after a rejected schema is
// a provider attempt of its own, so the switches are checked again before it.
func (c *classifyAI) complete(ctx context.Context, system, user string) (string, error) {
	if err := c.check(ctx); err != nil {
		return "", err
	}
	reply, err := c.once.CompleteOnce(ctx, c.caller.String(), system, user, classifySchema)
	if !errors.Is(err, ai.ErrSchemaRejected) {
		return reply, err
	}
	if err := c.check(ctx); err != nil {
		return "", err
	}
	return c.once.CompleteOnce(ctx, c.caller.String(), system, user, nil)
}

// askCategories asks the chat model about every group, per type in batches of
// classifyBatch, one batch after another so a later batch is offered the new
// names earlier ones coined. It also brings the merchant names the payee step
// needs, so a payee-only request asks too (with no categories listed). The
// first error stops it; the answers received so far stay on their groups.
func (c *classifyAI) askCategories(ctx context.Context, groups []*classifyGroup, categories []model.ImportNamed) error {
	cats := newClassifyCategories(categories)
	allowNew := c.opts.AICategories && c.opts.NewCategories && c.canCreate
	for _, income := range []bool{false, true} {
		var typed []*classifyGroup
		for _, g := range groups {
			if g.income == income {
				typed = append(typed, g)
			}
		}
		var coined []string
		for batch := range slices.Chunk(typed, classifyBatch) {
			merchants := make([]classifyMerchant, 0, len(batch))
			asked := make(map[string]bool, len(batch))
			for _, g := range batch {
				merchants = append(merchants, classifyMerchant{Key: g.key, Text: g.text})
				asked[g.key] = true
			}
			var listed []model.ImportNamed
			var offered []string
			if slices.ContainsFunc(batch, func(g *classifyGroup) bool { return g.needCategory }) {
				listed, offered = categories, coined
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
				if g.needCategory {
					g.category = cats.resolve(a, income, &coined)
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
		if !g.needPayee || !g.answered {
			continue
		}
		if id, ok := exactPayee(g.answer.Merchants, g.text, active); ok {
			g.payee = aiEntity(id, nameOf[id])
		} else if list := payeeCandidates(g.answer.Merchants, g.text, active); len(list) > 0 {
			items = append(items, filePayeeItem{Key: g.key, Text: g.text, Merchants: g.answer.Merchants, Candidates: list})
			candidates[g.key], byKey[g.key] = list, g
		} else {
			g.payee = newPayee(g)
		}
	}
	if len(items) == 0 || !ask || c.s.decider == nil {
		return nil
	}
	req, keys := buildFilePayeeDecision(items, c.language)
	var (
		mu   sync.Mutex
		stop error
	)
	stateFor := func(ctx context.Context, _ []string) (any, bool) {
		mu.Lock()
		defer mu.Unlock()
		if stop == nil {
			stop = c.check(ctx)
		}
		return req.State, stop == nil
	}
	answers, err := ai.DecideAllParts(ctx, c.s.decider, c.caller.String(), req, classifyDecisionPart, stateFor)
	picks, noneOf, unknown := readPayeeAnswers(answers, candidates, keys)
	c.unknown += unknown
	for k, id := range picks {
		byKey[k].payee = aiEntity(id, nameOf[id])
	}
	for k := range noneOf {
		byKey[k].payee = newPayee(byKey[k])
	}
	if stop != nil {
		return stop
	}
	return err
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
