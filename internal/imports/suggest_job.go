package imports

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	suggestTimeout = 60 * time.Second
	// The scan that sorts a run's rows by owner reads each row; a large sync
	// needs far longer than one owner's AI budget, which starts only when that
	// owner's job does.
	suggestScanTimeout = 5 * time.Minute
	suggestUndoTimeout = 10 * time.Second
	// A row posted longer than this before it was imported is a backfill, not
	// a live import: the user has had the chance to classify it already.
	suggestMaxAge  = 7 * 24 * time.Hour
	suggestMaxSkew = 24 * time.Hour
	// The posted time is a wall clock in the owner's zone, which is not known
	// until the job runs: the first cut allows any zone's offset, and the
	// owner's own zone decides (liveImport).
	maxZoneOffset  = 14 * time.Hour
	suggestMaxRows = 50
)

// startSuggestJob asks the AI, in the background, for rules that would have
// classified the given freshly created rows. It returns at once; the import
// it follows has already committed and never depends on the job.
func (s *Service) startSuggestJob(links []model.ImportTransactionLink) {
	if s.completer == nil || s.facts == nil {
		return
	}
	var live []model.ImportTransactionLink
	for _, l := range links {
		if l.TransactionID != nil && l.ImportedAt.Sub(l.ExternalPostedAt) <= suggestMaxAge+maxZoneOffset {
			live = append(live, l)
		}
	}
	if len(live) == 0 {
		return
	}
	run := s.run
	if run == nil {
		run = func(f func()) { go f() }
	}
	run(func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Warn("import suggest failed", "err_type", fmt.Sprintf("%T", r))
			}
		}()
		if err := s.suggest(live); err != nil {
			// Never the error text, the prompt or the reply: they can carry names.
			slog.Warn("import suggest failed", ai.LogAttrs(err)...)
		}
	})
}

type suggestCandidate struct {
	link model.ImportTransactionLink
	tx   *model.Transaction
}

// suggest groups the rows by account owner (the owner's rules classify a
// shared account, so the owner gets the suggestions) and runs each owner
// on its own: one owner's failure does not stop the others. Each owner gets
// its own timeout, started once its lock is held, so waiting for another job
// of the same owner does not eat into it.
func (s *Service) suggest(links []model.ImportTransactionLink) error {
	ctx, cancel := context.WithTimeout(context.Background(), suggestScanTimeout)
	defer cancel()
	byOwner := map[vo.Id][]suggestCandidate{}
	var owners []vo.Id
	// A row that cannot be read is left out; the others still get their
	// suggestions.
	skip := func(l model.ImportTransactionLink, err error) {
		if _, ok := errs.AsNotFound(err); !ok {
			slog.Warn("import suggest row skipped", "link_id", l.ID.String(), "err_type", fmt.Sprintf("%T", err))
		}
	}
	for _, l := range links {
		t, err := s.lister.GetByID(ctx, *l.TransactionID)
		if err != nil {
			skip(l, err)
			continue
		}
		if t.Type == model.TransactionTypeTransfer || (t.CategoryID != nil && t.PayeeID != nil) {
			continue
		}
		owner, err := s.accounts.AccountOwner(ctx, t.AccountID)
		if err != nil {
			skip(l, err)
			continue
		}
		if _, seen := byOwner[owner]; !seen {
			owners = append(owners, owner)
		}
		byOwner[owner] = append(byOwner[owner], suggestCandidate{link: l, tx: t})
	}
	for _, owner := range owners {
		s.suggestForOwnerSafe(owner, byOwner[owner])
	}
	return nil
}

// liveImport: a row posted at most suggestMaxAge before it was imported, and
// at most suggestMaxSkew after it (clock or zone skew; a row dated further in
// the future is not a live import), both read as wall clocks in the owner's
// zone (UTC when unknown or invalid).
func liveImport(l model.ImportTransactionLink, timezone string) bool {
	loc, err := time.LoadLocation(timezone)
	if timezone == "" || err != nil {
		loc = time.UTC
	}
	age := wallClock(l.ImportedAt.In(loc)).Sub(l.ExternalPostedAt)
	return age >= -suggestMaxSkew && age <= suggestMaxAge
}

// suggestForOwnerSafe keeps one owner's error or panic from reaching the
// others. Never the error text, the prompt or the reply: they can carry names.
func (s *Service) suggestForOwnerSafe(owner vo.Id, candidates []suggestCandidate) {
	defer func() {
		if r := recover(); r != nil {
			slog.Warn("import suggest failed", "user_id", owner.String(), "err_type", fmt.Sprintf("%T", r))
		}
	}()
	unlock := s.suggestLocks.lock(owner)
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), suggestTimeout)
	defer cancel()
	if err := s.suggestForOwner(ctx, owner, candidates); err != nil {
		slog.Warn("import suggest failed", append([]any{"user_id", owner.String()}, ai.LogAttrs(err)...)...)
	}
}

func (s *Service) suggestForOwner(ctx context.Context, owner vo.Id, candidates []suggestCandidate) error {
	facts, err := s.facts.OwnerFacts(ctx, owner)
	if err != nil {
		return err
	}
	if stopped(facts) {
		return nil
	}
	language, timezone := facts.Language, facts.Timezone
	if language == "" {
		language = "en"
	}
	fresh := candidates[:0:0]
	for _, c := range candidates {
		if liveImport(c.link, timezone) {
			fresh = append(fresh, c)
		}
	}
	if candidates = fresh; len(candidates) == 0 {
		return nil
	}
	vocab, err := s.suggestVocabulary(ctx, owner)
	if err != nil {
		return err
	}
	rows, err := s.suggestRows(ctx, owner, candidates)
	if err != nil {
		return err
	}
	var open []model.ImportSuggestion
	if facts.SuggestRules {
		if open, err = s.repo.ListOpenSuggestionsByUser(ctx, owner); err != nil {
			return err
		}
		open = vocab.liveOpen(open)
	}
	covered := map[vo.Id][]vo.Id{}
	var rest []suggestRow
	for _, r := range rows {
		if id, ok := openFor(r, open, vocab.income, facts.SuggestFill); ok {
			covered[id] = append(covered[id], r.Link.ID)
			continue
		}
		rest = append(rest, r)
	}
	// The rule suggestions of this run are undone when the owner turns out to
	// have opted out once it committed, the joins made before the AI call
	// included. Assignments stay: by then they are ordinary data, like a
	// rule's write.
	var inserted []vo.Id
	joined := map[vo.Id][]vo.Id{}
	preJoined := map[vo.Id][]vo.Id{}
	ownCategory := map[vo.Id]vo.Id{}
	// ownOpen: the open suggestion the reuse wrote a field of into a row it
	// then sent to the AI (the other field could not be written); placed: the
	// rows the AI step put into a suggestion.
	ownOpen := map[vo.Id]vo.Id{}
	placed := map[vo.Id]bool{}
	defer func() {
		all := make(map[vo.Id][]vo.Id, len(preJoined)+len(joined))
		for id, links := range preJoined {
			all[id] = append(all[id], links...)
		}
		for id, links := range joined {
			all[id] = append(all[id], links...)
		}
		s.undoIfOptedOut(ctx, owner, inserted, all)
	}()
	// Runs before the undo above. A row the reuse half wrote that the AI step
	// did not place (the call failed, was skipped or left the row out) still
	// carries what the reuse wrote from that suggestion: it joins it, while
	// it agrees.
	defer func() {
		pending := map[vo.Id][]vo.Id{}
		for l, id := range ownOpen {
			if !placed[l] {
				pending[id] = append(pending[id], l)
			}
		}
		for id, links := range s.rejoinOpen(ctx, owner, pending, rows) {
			joined[id] = append(joined[id], links...)
		}
	}()
	if len(covered) > 0 {
		var joinedNow map[vo.Id][]vo.Id
		var back map[vo.Id]bool
		off := false
		err := s.tx.WithTx(ctx, func(ctx context.Context) error {
			joinedNow, back, off = nil, map[vo.Id]bool{}, false
			clear(ownCategory)
			clear(ownOpen)
			sendBack := func(links []vo.Id) {
				for _, l := range links {
					back[l] = true
				}
			}
			facts, err := s.facts.OwnerFacts(ctx, owner)
			if err != nil {
				return err
			}
			if off = stopped(facts); off {
				return nil
			}
			if !facts.SuggestRules {
				// rules turned off meanwhile: no reuse, the rows go to the AI
				for _, links := range covered {
					sendBack(links)
				}
				return nil
			}
			// As after the AI call: the vocabulary and the suggestions are read
			// again, so a category or payee archived since the first read
			// neither covers a row nor is written.
			vocab, err := s.suggestVocabulary(ctx, owner)
			if err != nil {
				return err
			}
			fresh, err := s.repo.ListOpenSuggestionsByUser(ctx, owner)
			if err != nil {
				return err
			}
			freshOpen := vocab.liveOpen(fresh)
			byID := make(map[vo.Id]model.ImportSuggestion, len(freshOpen))
			for _, o := range freshOpen {
				byID[o.ID] = o
			}
			byLink := make(map[vo.Id]suggestRow, len(rows))
			for _, r := range rows {
				byLink[r.Link.ID] = r
			}
			live, err := s.existingJoins(ctx, covered)
			if err != nil {
				return err
			}
			joins := map[vo.Id][]vo.Id{}
			for id, links := range live {
				o, open := byID[id]
				for _, l := range links {
					if open && byLink[l].Missing.coveredBy(o, facts.SuggestFill) {
						joins[id] = append(joins[id], l)
					} else {
						back[l] = true
					}
				}
			}
			gone, err := s.lockSuggestions(ctx, owner, slices.Collect(maps.Keys(joins)))
			if err != nil {
				return err
			}
			for _, id := range gone {
				sendBack(joins[id])
				delete(joins, id)
			}
			// As after the AI call: a row carrying a value the suggestion
			// disagrees with (a rule's, or the user's while the job waited)
			// would be hidden by the list and released, so it goes to the AI
			// instead of joining. Where the reuse writes, the rows are locked
			// first, so what is checked here is what the reuse sees.
			var joinLinks []vo.Id
			var joinRows []suggestRow
			for _, links := range joins {
				for _, l := range links {
					joinLinks = append(joinLinks, l)
					joinRows = append(joinRows, byLink[l])
				}
			}
			if facts.SuggestFill {
				if err := s.lockLinkedRows(ctx, joinLinks); err != nil {
					return err
				}
			}
			agrees, err := s.carriedAgreement(ctx, joinRows, vocab, fresh)
			if err != nil {
				return err
			}
			for id, links := range joins {
				var kept []vo.Id
				for _, l := range links {
					if agrees(l, byID[id]) {
						kept = append(kept, l)
					} else {
						back[l] = true
					}
				}
				if len(kept) == 0 {
					delete(joins, id)
				} else {
					joins[id] = kept
				}
			}
			if facts.SuggestFill {
				// an uncategorised row the reuse could not fill in full
				// (edited, moved, failed, a value archived meanwhile) is left
				// to the AI, not joined; a categorised one is never assigned
				// and joins as it is
				_, written, categories, err := s.assign(ctx, owner, openAssignments(joins, freshOpen, rows))
				if err != nil {
					return err
				}
				for id, links := range joins {
					var kept []vo.Id
					for _, l := range links {
						if m := byLink[l].Missing; !m.Category || written[l].covers(m) {
							kept = append(kept, l)
						} else {
							back[l] = true
							if c, ok := categories[l]; ok {
								ownCategory[l] = c
							}
							if w := written[l]; w.Category || w.Payee {
								ownOpen[l] = id
							}
						}
					}
					if len(kept) == 0 {
						delete(joins, id)
					} else {
						joins[id] = kept
					}
				}
			}
			gone, err = s.addSuggestionLinks(ctx, joins)
			if err != nil {
				return err
			}
			// a suggestion deleted meanwhile covers nothing
			for _, id := range gone {
				sendBack(joins[id])
				delete(joins, id)
			}
			joinedNow = joins
			return nil
		})
		if err != nil {
			// rolled back: the reuse wrote nothing
			clear(ownOpen)
		}
		if err != nil || off {
			return err
		}
		for id, links := range joinedNow {
			preJoined[id] = links
		}
		for _, r := range rows {
			if back[r.Link.ID] {
				rest = append(rest, r)
			}
		}
	}
	if rest = fillable(rest, vocab, facts.SuggestRules, facts.SuggestFill); len(rest) == 0 {
		return nil
	}
	sort.SliceStable(rest, func(i, j int) bool { return rest[i].Link.ExternalPostedAt.After(rest[j].Link.ExternalPostedAt) })
	if len(rest) > suggestMaxRows {
		rest = rest[:suggestMaxRows]
	}
	// The candidates took a while to gather: an opt-out meanwhile still wins.
	if facts, err := s.facts.OwnerFacts(ctx, owner); err != nil || stopped(facts) {
		return err
	}
	if err := s.countAttempt(ctx, RateScopeSuggest, owner); err != nil {
		if _, limited := errs.AsTooManyRequests(err); limited {
			slog.Info("import suggest skipped", "user_id", owner.String(), "reason", "rate_limited")
			return nil
		}
		return err
	}
	parsed, err := s.askSuggestions(ctx, owner, rest, vocab, language, timezone)
	if err != nil || parsed == nil {
		return err
	}
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		inserted, joined = nil, map[vo.Id][]vo.Id{}
		clear(placed)
		// The call took seconds: a user who opted out meanwhile gets nothing
		// stored, a kind of suggestion turned off meanwhile is not written, and
		// one who settled suggestions gets them re-read, as do categories and
		// payees archived meanwhile.
		facts, err := s.facts.OwnerFacts(ctx, owner)
		if err != nil || stopped(facts) {
			return err
		}
		vocab, err := s.suggestVocabulary(ctx, owner)
		if err != nil {
			return err
		}
		valid, err := s.stillLinked(ctx, validateReply(rest, parsed, vocab))
		if err != nil || len(valid) == 0 {
			return err
		}
		if facts.SuggestFill {
			if facts.SuggestRules {
				// which ones the rows join is known only once they are written
				open, err := s.repo.ListOpenSuggestionsByUser(ctx, owner)
				if err != nil {
					return err
				}
				ids := make([]vo.Id, 0, len(open))
				for _, o := range open {
					ids = append(ids, o.ID)
				}
				// one gone by now is not in the re-read below
				if _, err := s.lockSuggestions(ctx, owner, ids); err != nil {
					return err
				}
			}
			list := make([]assignment, 0, len(valid))
			for _, v := range valid {
				if !v.Row.Missing.Category {
					continue
				}
				a := assignment{row: v.Row, categoryID: v.CategoryID, payeeID: v.PayeeID, payeeName: v.PayeeName}
				if c, ok := ownCategory[v.Row.Link.ID]; ok {
					a.ownCategory = &c
				}
				list = append(list, a)
			}
			// the rule suggestion carries the payee its rows were given
			created, _, _, err := s.assign(ctx, owner, list)
			if err != nil {
				return err
			}
			for i := range valid {
				if id, ok := created[similarityText(valid[i].PayeeName)]; valid[i].PayeeName != "" && ok {
					valid[i].PayeeID, valid[i].PayeeName = &id, ""
				}
			}
			if len(created) > 0 {
				// an open suggestion naming a payee created just now reads as
				// that payee, so the rows given it join the suggestion
				if vocab, err = s.suggestVocabulary(ctx, owner); err != nil {
					return err
				}
			}
		}
		if !facts.SuggestRules {
			return nil
		}
		open, err := s.repo.ListOpenSuggestionsByUser(ctx, owner)
		if err != nil {
			return err
		}
		validRows := make([]suggestRow, len(valid))
		for i, v := range valid {
			validRows[i] = v.Row
		}
		now, err := s.carriedNow(ctx, validRows)
		if err != nil {
			return err
		}
		agrees := agreementWith(now, vocab, open)
		// grouped by what each row carries now (assigned by this run or the
		// reuse, or set by hand meanwhile), the AI's answer only where it
		// still lacks a value: a suggestion that disagrees with a row would be
		// hidden by the list
		carried := valid[:0:0]
		for _, v := range valid {
			if v, ok := asCarried(v, now, vocab); ok {
				carried = append(carried, v)
			}
		}
		groups, groupMissing := groupRowsMissing(carried, agrees)
		unjoined, parts := mergeIntoOpen(groups, groupMissing, vocab.liveOpen(open), vocab.income, agrees)
		joins := make(map[vo.Id][]vo.Id, len(parts))
		for id, ps := range parts {
			for _, p := range ps {
				joins[id] = append(joins[id], p.links...)
			}
		}
		gone, err := s.addSuggestionLinks(ctx, joins)
		if err != nil {
			return err
		}
		// A suggestion deleted between the re-read and the join: its rows open
		// suggestions under their own group's classification.
		for _, id := range gone {
			for _, p := range parts[id] {
				unjoined[p.group] = append(unjoined[p.group], p.links...)
			}
		}
		goneSet := map[vo.Id]bool{}
		for _, id := range gone {
			goneSet[id] = true
		}
		for id, links := range joins {
			if !goneSet[id] {
				joined[id] = links
				for _, l := range links {
					placed[l] = true
				}
			}
		}
		at := s.clk.Now().UTC()
		for i, links := range unjoined {
			if len(links) == 0 {
				continue
			}
			g := groups[i]
			g.LinkIDs = links
			g.UserID, g.CreatedAt, g.UpdatedAt = owner, at, at
			if err := s.repo.InsertSuggestion(ctx, &g); err != nil {
				return err
			}
			inserted = append(inserted, g.ID)
			for _, l := range links {
				placed[l] = true
			}
		}
		return nil
	})
	if err != nil {
		// rolled back: nothing of it to undo
		inserted, joined = nil, map[vo.Id][]vo.Id{}
		clear(placed)
	}
	return err
}

// asCarried restates a row's answer as the classification it carries now:
// a field the row has a value for counts only when this run's assignment
// wrote it (assigned_by 'ai'), and then with that value; an empty field takes
// the AI's answer. ok is false when nothing is left for a suggestion to set.
func asCarried(v validSuggestion, now map[vo.Id]carriedRow, vocab suggestVocabulary) (validSuggestion, bool) {
	c, read := now[v.Row.Link.ID]
	if !read {
		return v, true
	}
	active := func(id *vo.Id) *vo.Id {
		if id == nil || !vocab.active[*id] {
			return nil
		}
		return id
	}
	m := missingFields{
		Category: c.category == nil || (c.ai && v.Row.Missing.Category),
		Payee:    c.payee == nil || (c.ai && v.Row.Missing.Payee),
	}
	switch {
	case !m.Category:
		v.CategoryID = nil
	case c.category != nil:
		v.CategoryID = active(c.category)
	}
	switch {
	case !m.Payee:
		v.PayeeID, v.PayeeName = nil, ""
	case c.payee != nil:
		v.PayeeID, v.PayeeName = active(c.payee), ""
	}
	v.Row.Missing = m
	sets := model.ImportSuggestion{CategoryID: v.CategoryID, PayeeID: v.PayeeID}
	if v.PayeeName != "" {
		sets.PayeeName = &v.PayeeName
	}
	return v, m.filledBy(sets)
}

// rejoinOpen joins rows to the open suggestions given (by id), each while it
// is open and agrees with what the row carries; it returns the joins made.
// Best effort, on a short deadline of its own: the job's may be spent.
func (s *Service) rejoinOpen(ctx context.Context, owner vo.Id, pending map[vo.Id][]vo.Id, rows []suggestRow) map[vo.Id][]vo.Id {
	if len(pending) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), suggestUndoTimeout)
	defer cancel()
	byLink := make(map[vo.Id]suggestRow, len(rows))
	for _, r := range rows {
		byLink[r.Link.ID] = r
	}
	var out map[vo.Id][]vo.Id
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		out = nil
		facts, err := s.facts.OwnerFacts(ctx, owner)
		if err != nil || stopped(facts) || !facts.SuggestRules {
			return err
		}
		vocab, err := s.suggestVocabulary(ctx, owner)
		if err != nil {
			return err
		}
		fresh, err := s.repo.ListOpenSuggestionsByUser(ctx, owner)
		if err != nil {
			return err
		}
		byID := map[vo.Id]model.ImportSuggestion{}
		for _, o := range vocab.liveOpen(fresh) {
			byID[o.ID] = o
		}
		joins := map[vo.Id][]vo.Id{}
		for id, links := range pending {
			if _, open := byID[id]; open {
				joins[id] = links
			}
		}
		gone, err := s.lockSuggestions(ctx, owner, slices.Collect(maps.Keys(joins)))
		if err != nil {
			return err
		}
		for _, id := range gone {
			delete(joins, id)
		}
		var joinRows []suggestRow
		for _, links := range joins {
			for _, l := range links {
				joinRows = append(joinRows, byLink[l])
			}
		}
		agrees, err := s.carriedAgreement(ctx, joinRows, vocab, fresh)
		if err != nil {
			return err
		}
		for id, links := range joins {
			var kept []vo.Id
			for _, l := range links {
				if byLink[l].Missing.filledBy(byID[id]) && agrees(l, byID[id]) {
					kept = append(kept, l)
				}
			}
			if len(kept) == 0 {
				delete(joins, id)
			} else {
				joins[id] = kept
			}
		}
		gone, err = s.addSuggestionLinks(ctx, joins)
		if err != nil {
			return err
		}
		for _, id := range gone {
			delete(joins, id)
		}
		out = joins
		return nil
	})
	if err != nil {
		slog.Warn("import suggest rejoin failed", "user_id", owner.String(), "err_type", fmt.Sprintf("%T", err))
		return nil
	}
	return out
}

// fillable keeps the rows the switched-on kinds could use. A rule suggestion
// can set a missing payee (an existing one, or a new one for a well-known
// merchant) or a missing category when there is an active category of the
// row's type; an assignment takes only a row with no category, the payee
// alone included. The others would cost an AI call and a cap slot for nothing.
func fillable(rows []suggestRow, vocab suggestVocabulary, rules, assign bool) []suggestRow {
	hasType := map[bool]bool{}
	for _, c := range vocab.Categories {
		hasType[c.Income] = true
	}
	out := rows[:0:0]
	for _, r := range rows {
		category := r.Missing.Category && hasType[r.Type.IsIncome()]
		if (rules && (r.Missing.Payee || category)) || (assign && r.Missing.Category && (category || r.Missing.Payee)) {
			out = append(out, r)
		}
	}
	return out
}

// askSuggestions runs step 1 on the chat model once per transaction type in
// rows (that type's categories only), then, with a decision model, for the
// rows whose merchant name resembles some of the owner's payees, step 2 to
// pick among those. Every call after the first re-checks the opt-out; nil, nil
// means the owner opted out meanwhile.
func (s *Service) askSuggestions(ctx context.Context, owner vo.Id, rows []suggestRow, vocab suggestVocabulary, language, timezone string) (map[string]suggestReplyRow, error) {
	calls := 0
	ask := func(system, user string, schema *ai.Schema) (string, bool, error) {
		if calls > 0 {
			if facts, err := s.facts.OwnerFacts(ctx, owner); err != nil || stopped(facts) {
				return "", false, err
			}
		}
		calls++
		reply, err := s.completer.Complete(ctx, owner.String(), system, user, schema)
		return reply, true, err
	}
	replies := map[string]suggestReplyRow{}
	for _, income := range []bool{false, true} {
		if !slices.ContainsFunc(rows, func(r suggestRow) bool { return r.Type.IsIncome() == income }) {
			continue
		}
		system, user, keys := buildSuggestPrompt(rows, income, vocab, language, timezone)
		reply, ok, err := ask(system, user, suggestSchema)
		if !ok {
			return nil, err
		}
		var parsed map[string]suggestReplyRow
		if err == nil {
			parsed, err = parseSuggestReply(reply)
		}
		if err != nil {
			// the other type's answers still stand
			slog.Warn("import suggest failed", append([]any{"user_id", owner.String()}, ai.LogAttrs(err)...)...)
			continue
		}
		unknown := resolveCategories(parsed, keys)
		for k, r := range parsed {
			// only keys of the rows this request carried
			if i, err := strconv.Atoi(k); err == nil && i >= 0 && i < len(rows) && rows[i].Type.IsIncome() == income {
				replies[k] = r
			} else {
				unknown++
			}
		}
		ai.LogUnknownKeys(owner.String(), "suggest", unknown)
	}
	candidates := map[string][]model.ImportNamed{}
	for k, r := range replies {
		row := rows[mustAtoi(k)]
		if !row.Missing.Payee || len(r.Merchants) == 0 {
			continue
		}
		if _, _, ok := matchTextIn(row.Link, r.MatchText); !ok {
			continue
		}
		if id, ok := exactPayee(r.Merchants, r.MatchText, vocab.Payees); ok {
			r.PayeeID = id
			replies[k] = r
			continue
		}
		if list := payeeCandidates(r.Merchants, r.MatchText, vocab.Payees); len(list) > 0 {
			candidates[k] = list
		}
	}
	if len(candidates) == 0 {
		return replies, nil
	}
	// The owner may well have this merchant's payee already: a row with
	// candidates gets no new payee until step 2 answers "none" for it.
	for k := range candidates {
		r := replies[k]
		r.NoNewPayee = true
		replies[k] = r
	}
	if s.decider == nil {
		return replies, nil
	}
	req, keys := buildPayeeDecision(rows, replies, candidates, language, timezone)
	// The opt-out is re-read before each part; one seen there drops the whole
	// job's replies, as ask does.
	var (
		mu        sync.Mutex
		optedOut  bool
		optOutErr error
	)
	stateFor := func(ctx context.Context, _ []string) (any, bool) {
		facts, err := s.facts.OwnerFacts(ctx, owner)
		if err != nil || stopped(facts) {
			mu.Lock()
			optedOut = true
			if optOutErr == nil {
				optOutErr = err
			}
			mu.Unlock()
			return nil, false
		}
		return req.State, true
	}
	answers, err := ai.DecideAllParts(ctx, s.decider, owner.String(), req, ai.MaxDecisionQuestions, stateFor)
	if optedOut {
		return nil, optOutErr
	}
	if err != nil {
		// step 1's categories, and the payees answered, still stand
		slog.Warn("import suggest payees failed", append([]any{"user_id", owner.String()}, ai.LogAttrs(err)...)...)
	}
	picks, noneOf, unknown := readPayeeAnswers(answers, candidates, keys)
	ai.LogUnknownKeys(owner.String(), "payees", unknown)
	for k, id := range picks {
		if r, ok := replies[k]; ok {
			r.PayeeID = id
			replies[k] = r
		}
	}
	for k := range noneOf {
		if r, ok := replies[k]; ok {
			r.NoNewPayee = false
			replies[k] = r
		}
	}
	return replies, nil
}

// carriedAgreement reads the rows' transactions again, after this run's
// assignments, and answers whether an open suggestion agrees with the
// category and payee a row carries now, as the suggestion list judges it
// (rowListed): a row joined to one it disagrees with would be hidden there
// and released, leaving its merchant with no suggested rule. open is the
// suggestions as read, before liveOpen resolved their new-payee
// names: a name agrees with any payee of that name.
func (s *Service) carriedAgreement(ctx context.Context, rows []suggestRow, vocab suggestVocabulary, open []model.ImportSuggestion) (func(vo.Id, model.ImportSuggestion) bool, error) {
	now, err := s.carriedNow(ctx, rows)
	if err != nil {
		return nil, err
	}
	return agreementWith(now, vocab, open), nil
}

// carriedRow is what a row's transaction carries now, and whether its link
// says the AI classified it.
type carriedRow struct {
	category, payee *vo.Id
	ai              bool
}

func (s *Service) carriedNow(ctx context.Context, rows []suggestRow) (map[vo.Id]carriedRow, error) {
	now := make(map[vo.Id]carriedRow, len(rows))
	for _, r := range rows {
		if r.Link.TransactionID == nil {
			continue
		}
		live, err := s.lister.GetByID(ctx, *r.Link.TransactionID)
		if isNotFoundErr(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		l, err := s.repo.GetLink(ctx, r.Link.ID)
		if isNotFoundErr(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		now[r.Link.ID] = carriedRow{category: live.CategoryID, payee: live.PayeeID, ai: l.AssignedBy == model.ImportAssignedByAI}
	}
	return now, nil
}

func agreementWith(now map[vo.Id]carriedRow, vocab suggestVocabulary, open []model.ImportSuggestion) func(vo.Id, model.ImportSuggestion) bool {
	payees := make(map[vo.Id]suggestionPayee, len(open))
	for _, o := range open {
		if o.PayeeID != nil && !vocab.active[*o.PayeeID] {
			o.PayeeID = nil
		}
		payees[o.ID] = vocab.names.payeeOf(&o)
	}
	return func(link vo.Id, o model.ImportSuggestion) bool {
		c, ok := now[link]
		if !ok {
			return true
		}
		payee, read := payees[o.ID]
		if !read {
			payee = vocab.names.payeeOf(&o)
		}
		return carriedAgrees(o.CategoryID, c.category) && (c.payee == nil || payee.agrees(c.payee))
	}
}

func mustAtoi(s string) int {
	i, _ := strconv.Atoi(s)
	return i
}

// undoIfOptedOut covers an opt-out (and its suggestion cleanup) that committed
// while the write was in flight, unseen by the write's own read: the rule
// suggestions this job stored are removed again, best effort. A switch turned
// off only hides its kind of suggestion, so it undoes nothing.
func (s *Service) undoIfOptedOut(ctx context.Context, owner vo.Id, inserted []vo.Id, joined map[vo.Id][]vo.Id) {
	if len(inserted) == 0 && len(joined) == 0 {
		return
	}
	// The owner's 60 s may be all but spent by the AI call: the undo gets a
	// short deadline of its own.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), suggestUndoTimeout)
	defer cancel()
	if facts, err := s.facts.OwnerFacts(ctx, owner); err != nil || !facts.AIOff {
		return
	}
	// One pass in id order, as ClearSuggestions deletes: the AI-off cleanup
	// may run at the same time.
	stored := make(map[vo.Id]bool, len(inserted))
	ids := make([]vo.Id, 0, len(inserted)+len(joined))
	for _, id := range inserted {
		stored[id] = true
		ids = append(ids, id)
	}
	for id := range joined {
		if !stored[id] {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		for _, id := range ids {
			if stored[id] {
				if err := s.repo.DeleteSuggestion(ctx, id); err != nil {
					return err
				}
				continue
			}
			if _, err := s.repo.ReleaseSuggestionLinks(ctx, id, joined[id]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.Warn("import suggest undo failed", "user_id", owner.String(), "err_type", fmt.Sprintf("%T", err))
	}
}

// stopped: the owner opted out of AI, turned both kinds of suggestion off, or
// is readonly (the job writes transactions and payees).
func stopped(facts OwnerInfo) bool {
	return facts.Readonly || facts.AIOff || (!facts.SuggestRules && !facts.SuggestFill)
}

// suggestVocabulary is the owner's non-archived categories and payees, payees
// by name so candidates of equal score come in a stable order, plus every
// payee's name, archived ones included, for new-payee names.
func (s *Service) suggestVocabulary(ctx context.Context, owner vo.Id) (suggestVocabulary, error) {
	categories, err := s.entities.CategoriesByOwner(ctx, owner)
	if err != nil {
		return suggestVocabulary{}, err
	}
	payees, err := s.entities.PayeesByOwner(ctx, owner)
	if err != nil {
		return suggestVocabulary{}, err
	}
	sort.SliceStable(payees, func(i, j int) bool { return strings.ToLower(payees[i].Name) < strings.ToLower(payees[j].Name) })
	v := newSuggestVocabulary(activeNamed(categories), activeNamed(payees))
	v.names = newPayeeNames(payees)
	return v, nil
}

func activeNamed(list []model.ImportNamed) []model.ImportNamed {
	out := make([]model.ImportNamed, 0, len(list))
	for _, n := range list {
		if !n.Archived {
			out = append(out, n)
		}
	}
	return out
}

func (s *Service) suggestRows(ctx context.Context, owner vo.Id, candidates []suggestCandidate) ([]suggestRow, error) {
	accounts, err := s.accounts.AccountListForUser(ctx, owner)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(accounts))
	for _, a := range accounts {
		names[a.Id] = a.Name
	}
	codes := map[vo.Id]string{}
	rows := make([]suggestRow, 0, len(candidates))
	for _, c := range candidates {
		// the AI only ever sees the payee text: a row without one is not sent
		if aiPayee(c.link) == "" {
			continue
		}
		code, ok := codes[c.tx.AccountID]
		if !ok {
			code, err = s.accounts.AccountCurrencyCode(ctx, c.tx.AccountID)
			if err != nil {
				return nil, err
			}
			codes[c.tx.AccountID] = code
		}
		r := suggestRow{Link: c.link, Type: c.tx.Type, Currency: code, Account: names[c.tx.AccountID.String()]}
		r.Missing.Category, r.Missing.Payee = c.tx.CategoryID == nil, c.tx.PayeeID == nil
		rows = append(rows, r)
	}
	return rows, nil
}

// addSuggestionLinks writes the joins in id order, a stable order for
// concurrent writers, and returns the suggestions that were no longer open.
// stillLinked drops the rows whose ledger link vanished since the scan (a
// concurrent reimport or disconnect), so one missing link never fails the
// foreign key and rolls back every other suggestion of the batch.
func (s *Service) stillLinked(ctx context.Context, valid []validSuggestion) ([]validSuggestion, error) {
	ids := make([]vo.Id, 0, len(valid))
	for _, v := range valid {
		ids = append(ids, v.Row.Link.ID)
	}
	live, err := s.repo.ExistingLinkIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	keep := map[vo.Id]bool{}
	for _, id := range live {
		keep[id] = true
	}
	out := valid[:0:0]
	for _, v := range valid {
		if keep[v.Row.Link.ID] {
			out = append(out, v)
		}
	}
	return out, nil
}

// existingJoins is stillLinked for the joins made before the AI call; a
// suggestion left with no link to add is dropped.
func (s *Service) existingJoins(ctx context.Context, joins map[vo.Id][]vo.Id) (map[vo.Id][]vo.Id, error) {
	var ids []vo.Id
	for _, links := range joins {
		ids = append(ids, links...)
	}
	live, err := s.repo.ExistingLinkIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	keep := map[vo.Id]bool{}
	for _, id := range live {
		keep[id] = true
	}
	out := make(map[vo.Id][]vo.Id, len(joins))
	for id, links := range joins {
		for _, l := range links {
			if keep[l] {
				out[id] = append(out[id], l)
			}
		}
	}
	return out, nil
}

// lockSuggestions takes the row lock of each suggestion a run may join, in id
// order, before the run's first transaction write: accept-suggestion locks its
// suggestion and then writes the transactions, so a join made after the job's
// own writes could deadlock with it (PostgreSQL). It returns the ones gone or
// settled by now.
func (s *Service) lockSuggestions(ctx context.Context, owner vo.Id, ids []vo.Id) ([]vo.Id, error) {
	ids = slices.Clone(ids)
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	var gone []vo.Id
	for _, id := range ids {
		sg, err := s.repo.LockSuggestion(ctx, id)
		if isNotFoundErr(err) || (err == nil && (sg.UserID != owner || sg.Status != model.ImportSuggestionStatusOpen)) {
			gone = append(gone, id)
			continue
		}
		if err != nil {
			return nil, err
		}
	}
	return gone, nil
}

func (s *Service) addSuggestionLinks(ctx context.Context, joins map[vo.Id][]vo.Id) ([]vo.Id, error) {
	ids := make([]vo.Id, 0, len(joins))
	for id := range joins {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	now := s.clk.Now().UTC()
	var gone []vo.Id
	for _, id := range ids {
		ok, err := s.repo.AddSuggestionLinks(ctx, id, joins[id], now)
		if err != nil {
			return nil, err
		}
		if !ok {
			gone = append(gone, id)
		}
	}
	return gone, nil
}

type ownerLocks struct {
	mu sync.Mutex
	m  map[vo.Id]*ownerLock
}

type ownerLock struct {
	mu   sync.Mutex
	refs int
}

// lock holds the owner's lock until the returned func runs; an entry lives
// only while someone holds or waits for it.
func (l *ownerLocks) lock(owner vo.Id) func() {
	l.mu.Lock()
	if l.m == nil {
		l.m = map[vo.Id]*ownerLock{}
	}
	e := l.m[owner]
	if e == nil {
		e = &ownerLock{}
		l.m[owner] = e
	}
	e.refs++
	l.mu.Unlock()
	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		l.mu.Lock()
		if e.refs--; e.refs == 0 {
			delete(l.m, owner)
		}
		l.mu.Unlock()
	}
}
