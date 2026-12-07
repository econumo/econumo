package imports_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
	"github.com/econumo/econumo/prompts"
)

type completerCall struct {
	userID, system, user string
	schema               string
	deadline             time.Time
}

type fakeCompleter struct {
	calls []completerCall
	reply string
	// replies, when set, answers the n-th call with replies[n] (reply past its end)
	replies []string
	err     error
	panic   bool
	onCall  func()
}

func (c *fakeCompleter) Complete(ctx context.Context, userID, system, user string, schema *ai.Schema) (string, error) {
	deadline, _ := ctx.Deadline()
	call := completerCall{userID: userID, system: system, user: user, deadline: deadline}
	if schema != nil {
		call.schema = schema.Name
	}
	c.calls = append(c.calls, call)
	if c.onCall != nil {
		c.onCall()
	}
	if c.panic {
		panic("boom")
	}
	if n := len(c.calls) - 1; n < len(c.replies) {
		return keyedReply(c.replies[n], user), c.err
	}
	return keyedReply(c.reply, user), c.err
}

// Decide answers step 2 from the same scripted replies: each row's "payeeId"
// becomes a choice of the option the request gave that payee's name (an id it
// did not offer is passed on as the choice, which the server ignores), and a
// row's "choice" is passed on as it is ("none"), at the row's "confidence",
// 0.9 when absent. The call is recorded with the request as its user text and
// a question's instructions as its system text.
func (c *fakeCompleter) Decide(ctx context.Context, userID string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	raw, _ := json.Marshal(struct {
		State     any                    `json:"state"`
		Questions map[string]ai.Question `json:"questions"`
	}{req.State, req.Questions})
	deadline, _ := ctx.Deadline()
	call := completerCall{userID: userID, user: string(raw), schema: "decision", deadline: deadline}
	for _, q := range req.Questions {
		call.system = q.Instructions
	}
	c.calls = append(c.calls, call)
	if c.onCall != nil {
		c.onCall()
	}
	if c.panic {
		panic("boom")
	}
	reply := c.reply
	if n := len(c.calls) - 1; n < len(c.replies) {
		reply = c.replies[n]
	}
	if c.err != nil {
		return nil, c.err
	}
	return decideByReply(reply, req)
}

func decideByReply(reply string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	var parsed struct {
		Rows []struct {
			Key, PayeeID, Choice string
			Confidence           *float64
		}
	}
	if err := json.Unmarshal([]byte(reply), &parsed); err != nil {
		return nil, errors.New("unusable decision reply")
	}
	out := map[string]ai.Answer{}
	for _, r := range parsed.Rows {
		q, asked := req.Questions[r.Key]
		if (r.PayeeID == "" && r.Choice == "") || !asked {
			continue
		}
		confidence := 0.9
		if r.Confidence != nil {
			confidence = *r.Confidence
		}
		if r.Choice != "" {
			out[r.Key] = ai.Answer{Type: ai.QuestionChoice, Choice: r.Choice, Confidence: confidence}
			continue
		}
		choice := r.PayeeID
		if name, ok := entityNames.Load(r.PayeeID); ok {
			for k, desc := range q.Criteria {
				if desc == name.(string) {
					choice = k
				}
			}
		}
		out[r.Key] = ai.Answer{Type: ai.QuestionChoice, Choice: choice, Confidence: confidence}
	}
	return out, nil
}

// entityNames maps the ids of the entities the fakes handed the service to
// their names, so a test can write a reply with ids (keyedReply).
var entityNames sync.Map

func rememberNames(list []model.ImportNamed) []model.ImportNamed {
	for _, n := range list {
		entityNames.Store(n.ID, n.Name)
	}
	return list
}

var idRef = regexp.MustCompile(`"(categoryId|payeeId)":"([^"]*)"`)

// keyedReply lets a test reply name entities by id, as a model would mean
// them: each "categoryId"/"payeeId" becomes the "categoryKey"/"payeeKey" the
// prompt gave the entity of that name. An id the prompt did not offer is
// passed on as the key, which the server then ignores as never issued.
func keyedReply(reply, prompt string) string {
	type named struct{ Key, Name string }
	var p struct {
		Categories []named
		Rows       []struct{ Candidates []named }
	}
	_ = json.Unmarshal([]byte(prompt), &p)
	keys := map[string]string{}
	for _, c := range p.Categories {
		keys[c.Name] = c.Key
	}
	for _, r := range p.Rows {
		for _, c := range r.Candidates {
			keys[c.Name] = c.Key
		}
	}
	return idRef.ReplaceAllStringFunc(reply, func(m string) string {
		sub := idRef.FindStringSubmatch(m)
		field, val := "categoryKey", sub[2]
		if sub[1] == "payeeId" {
			field = "payeeKey"
		}
		if name, ok := entityNames.Load(val); ok {
			if k, ok := keys[name.(string)]; ok {
				val = k
			}
		}
		return `"` + field + `":"` + val + `"`
	})
}

// rulesOff and fillOff are negated so a zero ownerFact keeps both switches on.
type ownerFact struct {
	language, timezone string
	readonly, aiOff    bool
	rulesOff, fillOff  bool
}

type fakeFacts map[string]ownerFact

func (f fakeFacts) OwnerFacts(_ context.Context, userID vo.Id) (imports.OwnerInfo, error) {
	o := f[userID.String()]
	return imports.OwnerInfo{
		Language: o.language, Timezone: o.timezone, Readonly: o.readonly, AIOff: o.aiOff,
		SuggestRules: !o.rulesOff, SuggestFill: !o.fillOff,
	}, nil
}

// denyScope refuses one rate-limit scope and lets every other through.
type denyScope string

func (d denyScope) Allow(_ context.Context, scope, _ string) error {
	if scope == string(d) {
		return errs.NewTooManyRequests("Too many attempts. Try again later.")
	}
	return nil
}
func (d denyScope) Reserve(string, string) error { return nil }

// wireSuggest also makes c the decider when it is one.
func (h *harness) wireSuggest(c imports.Completer, facts imports.OwnerFacts) {
	h.facts = facts
	h.svc.SetSuggester(c, facts)
	if d, ok := c.(imports.Decider); ok {
		h.svc.SetDecider(d)
	}
	h.svc.SetJobRunner(func(run func()) { run() })
	if h.payees == nil {
		h.payees = &fakePayees{h: h}
	}
	h.svc.SetPayeeCreator(h.payees)
}

func suggestSetup(t *testing.T) (*harness, *fakeCompleter, fakeFacts) {
	t.Helper()
	h := setup(t)
	c := &fakeCompleter{reply: `{"rows":[]}`}
	facts := fakeFacts{userA: {language: "en", timezone: "America/Los_Angeles"}, userB: {language: "de", timezone: "Europe/Berlin"}}
	h.wireSuggest(c, facts)
	return h, c, facts
}

func (h *harness) category(t *testing.T, owner, name string) string {
	t.Helper()
	id := h.f.Category(fixture.Category{UserID: owner, Name: name})
	h.entities.add(h.entities.categories, vo.MustParseId(owner), id, name)
	return id
}

func (h *harness) payee(t *testing.T, owner, name string) string {
	t.Helper()
	id := h.f.Payee(fixture.Payee{UserID: owner, Name: name})
	h.entities.add(h.entities.payees, vo.MustParseId(owner), id, name)
	return id
}

func openSuggestions(t *testing.T, h *harness, owner string) []model.ImportSuggestion {
	t.Helper()
	list, err := h.repo.ListOpenSuggestionsByUser(context.Background(), vo.MustParseId(owner))
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func pushWithPayee(payee, eventID string) string {
	body := strings.Replace(tap, `"payee":"Blue Bottle"`, `"payee":"`+payee+`"`, 1)
	return strings.Replace(body, `"eventId":"evt-1"`, `"eventId":"`+eventID+`"`, 1)
}

func TestSuggestCreatesSuggestionForLivePush(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	res := ingest(t, h, tap)
	if res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 1 || c.calls[0].userID != userA {
		t.Fatalf("calls = %+v", c.calls)
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || got[0].CategoryID == nil || got[0].CategoryID.String() != cat || !strings.EqualFold(got[0].MatchText, "blue bottle") {
		t.Fatalf("suggestions = %+v", got)
	}
	if len(got[0].LinkIDs) != 1 || got[0].LinkIDs[0] != links[0].ID {
		t.Fatalf("links = %+v, want %s", got[0].LinkIDs, links[0].ID)
	}
	if got[0].CreatedAt.IsZero() || got[0].UserID.String() != userA {
		t.Fatalf("suggestion = %+v", got[0])
	}
}

func TestSuggestSkipsBackfill(t *testing.T) {
	h, p := bankHarness(t)
	c := &fakeCompleter{reply: `{"rows":[]}`}
	h.wireSuggest(c, fakeFacts{userA: {language: "en"}})
	h.category(t, userA, "Shops")
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	p.txs = []model.ExternalTransaction{
		extTx("ACT-1", "old", "-5.00", now.AddDate(0, 0, -30).Unix(), "Old Shop"),
		extTx("ACT-1", "new", "-6.00", now.AddDate(0, 0, -2).Unix(), "New Shop"),
	}
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d", len(c.calls))
	}
	if u := c.calls[0].user; !strings.Contains(u, "New Shop") || strings.Contains(u, "Old Shop") {
		t.Fatalf("prompt = %s", u)
	}
}

func TestSuggestNotForReplayOrRetry(t *testing.T) {
	h, c, facts := suggestSetup(t)
	uA := vo.MustParseId(userA)
	ctx := context.Background()

	// LinkAccount's replay of a queued tap
	ingest(t, h, tap)
	if _, err := h.svc.LinkAccount(ctx, uA, model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "Apple Card", AccountId: acct1}); err != nil {
		t.Fatal(err)
	}

	// ImportQueuedEvent on a tap from an unmapped card
	ingest(t, h, strings.Replace(pushWithPayee("Cafe", "evt-2"), `"account":"Apple Card"`, `"account":"Other Card"`, 1))
	q, err := h.svc.GetQueue(ctx, uA)
	if err != nil || len(q.Queued) != 1 {
		t.Fatalf("queue = %+v, %v", q, err)
	}
	if _, err := h.svc.ImportQueuedEvent(ctx, uA, model.ImportQueuedEventRequest{LinkId: q.Queued[0].LinkId, Transaction: model.CreateTransactionRequest{
		Id: vo.NewId().String(), Type: "expense", Amount: vo.NewFlexString("4.75"), AccountId: acct1, Date: "2026-08-20 10:42:03",
	}}); err != nil {
		t.Fatal(err)
	}

	// RetryEvent of an event that failed only for want of a parser
	h.svc = imports.NewService(h.repo, h.accounts, h.conv, h.txns, h.txns, h.entities, nil, h.db.TX, clock{now}, imports.DefaultMatcherConfig())
	h.wireSuggest(c, facts)
	failed := ingest(t, h, pushWithPayee("Bakery", "evt-3"))
	if failed.Status != model.ImportIngestStatusFailed {
		t.Fatalf("status = %s", failed.Status)
	}
	registerParsers(h.svc)
	res, err := h.svc.RetryEvent(ctx, uA, model.RetryImportEventRequest{EventId: failed.EventId})
	if err != nil || res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("retry = %+v, %v", res, err)
	}

	if len(h.txns.created) != 3 {
		t.Fatalf("created = %d, want 3", len(h.txns.created))
	}
	if len(c.calls) != 0 {
		t.Fatalf("completer must not be called: %+v", c.calls)
	}
}

func TestSuggestSkipsRowsRulesClassified(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	other := h.category(t, userA, "Food")
	py := h.payee(t, userA, "Blue Bottle Coffee")
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "blue bottle", CategoryID: cat, PayeeID: py})
	ingest(t, h, tap)
	if len(c.calls) != 0 {
		t.Fatalf("a fully classified row must not reach the AI: %+v", c.calls)
	}

	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "philz", CategoryID: cat})
	philz := h.payee(t, userA, "Philz Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Philz","merchants":["Philz"],"categoryId":"` + other + `","payeeId":"` + philz + `"}]}`
	ingest(t, h, pushWithPayee("Philz", "evt-2"))
	if len(c.calls) != 2 {
		t.Fatalf("calls = %d", len(c.calls))
	}
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || got[0].CategoryID != nil || got[0].PayeeID == nil || got[0].PayeeID.String() != philz {
		t.Fatalf("only the payee may be suggested: %+v", got)
	}
}

func TestSuggestSharedAccountGoesToOwner(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.accounts.shared = true
	if _, err := h.svc.LinkAccount(context.Background(), vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "Apple Card", AccountId: acctB}); err != nil {
		t.Fatal(err)
	}
	h.category(t, userA, "Coffee")
	kaffee := h.category(t, userB, "Kaffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + kaffee + `"}]}`
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 1 || c.calls[0].userID != userB {
		t.Fatalf("calls = %+v", c.calls)
	}
	u := c.calls[0].user
	if !strings.Contains(u, "Kaffee") || strings.Contains(u, `"Coffee"`) || !strings.Contains(u, `"language":"de"`) || !strings.Contains(u, `"account":"Other"`) {
		t.Fatalf("prompt = %s", u)
	}
	if got := openSuggestions(t, h, userB); len(got) != 1 || got[0].UserID.String() != userB {
		t.Fatalf("owner suggestions = %+v", got)
	}
	if got := openSuggestions(t, h, userA); len(got) != 0 {
		t.Fatalf("importer suggestions = %+v", got)
	}
}

func TestSuggestReusesOpenSuggestionWithoutAI(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	catID, pyID := vo.MustParseId(cat), vo.MustParseId(h.payee(t, userA, "Blue Bottle Coffee"))
	// it fills both fields the row lacks, as assignment (on) needs
	open := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
		CategoryID: &catID, PayeeID: &pyID, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
	}
	if err := h.repo.InsertSuggestion(context.Background(), open); err != nil {
		t.Fatal(err)
	}
	ingest(t, h, pushWithPayee("SQ *BLUE BOTTLE #12", "evt-9"))
	if len(c.calls) != 0 {
		t.Fatalf("an open suggestion covers the row: %+v", c.calls)
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || len(got[0].LinkIDs) != 1 || got[0].LinkIDs[0] != links[0].ID {
		t.Fatalf("suggestions = %+v", got)
	}
}

func TestSuggestSkipsReadonlyOwner(t *testing.T) {
	h, c, facts := suggestSetup(t)
	facts[userA] = ownerFact{language: "en", readonly: true}
	h.mapCard(t, "Apple Card")
	h.category(t, userA, "Coffee")
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 0 || len(openSuggestions(t, h, userA)) != 0 {
		t.Fatalf("readonly owner: calls = %+v", c.calls)
	}
}

func TestSuggestSkipsOwnerWhoOptedOut(t *testing.T) {
	h, c, facts := suggestSetup(t)
	facts[userA] = ownerFact{language: "en", aiOff: true}
	h.mapCard(t, "Apple Card")
	h.category(t, userA, "Coffee")
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 0 || len(openSuggestions(t, h, userA)) != 0 {
		t.Fatalf("opted-out owner: calls = %+v", c.calls)
	}
}

// The owner's choice decides, whoever tapped: a partner who left AI on still
// sends nothing about the owner's account.
func TestSuggestSharedAccountOwnerOptedOut(t *testing.T) {
	h, c, facts := suggestSetup(t)
	facts[userB] = ownerFact{language: "de", aiOff: true}
	h.accounts.shared = true
	if _, err := h.svc.LinkAccount(context.Background(), vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "Apple Card", AccountId: acctB}); err != nil {
		t.Fatal(err)
	}
	h.category(t, userB, "Kaffee")
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 0 || len(openSuggestions(t, h, userA)) != 0 || len(openSuggestions(t, h, userB)) != 0 {
		t.Fatalf("calls = %+v", c.calls)
	}
}

// optOutAfter answers "on" for the first n reads, then "opted out".
type optOutAfter struct {
	n, reads int
}

func (f *optOutAfter) OwnerFacts(context.Context, vo.Id) (imports.OwnerInfo, error) {
	f.reads++
	return imports.OwnerInfo{Language: "en", AIOff: f.reads > f.n, SuggestRules: true, SuggestFill: true}, nil
}

// The job's first look found AI on; the user opted out before the call.
func TestSuggestOptOutBeforeTheCallSendsNothing(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.wireSuggest(c, &optOutAfter{n: 1})
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 0 || len(openSuggestions(t, h, userA)) != 0 {
		t.Fatalf("calls = %+v", c.calls)
	}
}

// The user opted out while the provider was answering: nothing is stored.
func TestSuggestOptOutDuringTheCallStoresNothing(t *testing.T) {
	h, c, _ := suggestSetup(t)
	facts := &optOutAfter{n: 1 << 30}
	h.wireSuggest(c, facts)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	c.onCall = func() { facts.n = facts.reads }
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 1 || len(openSuggestions(t, h, userA)) != 0 {
		t.Fatalf("calls = %d, suggestions = %+v", len(c.calls), openSuggestions(t, h, userA))
	}
}

// The opt-out lands while the write commits (its in-transaction read still saw
// "on"): the post-commit check removes what the job stored.
func TestSuggestOptOutDuringTheWriteIsUndone(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.wireSuggest(c, &optOutAfter{n: 3})
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 1 || len(openSuggestions(t, h, userA)) != 0 {
		t.Fatalf("calls = %d, suggestions = %+v", len(c.calls), openSuggestions(t, h, userA))
	}
}

func TestSuggestRespectsCap(t *testing.T) {
	h, c, facts := suggestSetup(t)
	h.svc = imports.NewService(h.repo, h.accounts, h.conv, h.txns, h.txns, h.entities, denyScope(imports.RateScopeSuggest), h.db.TX, clock{now}, imports.DefaultMatcherConfig())
	registerParsers(h.svc)
	h.wireSuggest(c, facts)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 0 || len(openSuggestions(t, h, userA)) != 0 {
		t.Fatalf("over the cap: calls = %+v", c.calls)
	}
}

type brokenLimiter struct{}

func (brokenLimiter) Allow(_ context.Context, scope, _ string) error {
	if scope == imports.RateScopeSuggest {
		return errors.New("limiter down")
	}
	return nil
}
func (brokenLimiter) Reserve(string, string) error { return nil }

// A limiter that fails is not a rate limit: it is a WARN with the error type.
func TestSuggestLimiterFailureWarns(t *testing.T) {
	h, c, facts := suggestSetup(t)
	h.svc = imports.NewService(h.repo, h.accounts, h.conv, h.txns, h.txns, h.entities, brokenLimiter{}, h.db.TX, clock{now}, imports.DefaultMatcherConfig())
	registerParsers(h.svc)
	h.wireSuggest(c, facts)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	out := buf.String()
	if len(c.calls) != 0 || !strings.Contains(out, "level=WARN") || !strings.Contains(out, "import suggest failed") || !strings.Contains(out, "err_type=") || strings.Contains(out, "rate_limited") {
		t.Fatalf("calls = %d, log = %s", len(c.calls), out)
	}
}

func TestSuggestJobFailureLeavesImportIntact(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	h.category(t, userA, "Coffee")
	c.err = errors.New("provider down")
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	c.err, c.panic = nil, true
	if res := ingest(t, h, pushWithPayee("Philz", "evt-2")); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 2 {
		t.Fatalf("calls = %d", len(c.calls))
	}
	for _, req := range h.txns.created {
		if _, err := h.txns.GetByID(context.Background(), vo.MustParseId(req.Id)); err != nil {
			t.Fatalf("transaction %s: %v", req.Id, err)
		}
	}
	if len(h.txns.created) != 2 || len(openSuggestions(t, h, userA)) != 0 {
		t.Fatalf("created = %d", len(h.txns.created))
	}
}

func TestSuggestNoCompleterDoesNothing(t *testing.T) {
	h := setup(t)
	h.svc.SetJobRunner(func(run func()) { run() })
	h.mapCard(t, "Apple Card")
	h.category(t, userA, "Coffee")
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(openSuggestions(t, h, userA)) != 0 {
		t.Fatal("no AI, no suggestions")
	}
}

// panicFor panics for one owner and replies for every other.
type panicFor struct {
	fakeCompleter
	owner string
}

func (c *panicFor) Complete(ctx context.Context, userID, system, user string, schema *ai.Schema) (string, error) {
	if userID == c.owner {
		c.calls = append(c.calls, completerCall{userID: userID})
		panic("boom")
	}
	return c.fakeCompleter.Complete(ctx, userID, system, user, schema)
}

func TestSuggestPanicForOneOwnerStillServesOthers(t *testing.T) {
	h, p := bankHarness(t)
	h.accounts.shared = true
	kaffee := h.category(t, userB, "Kaffee")
	h.category(t, userA, "Coffee")
	c := &panicFor{owner: userA, fakeCompleter: fakeCompleter{reply: `{"rows":[{"key":"0","matchText":"Shop B","categoryId":"` + kaffee + `"}]}`}}
	h.wireSuggest(c, fakeFacts{userA: {language: "en"}, userB: {language: "de"}})
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-2", AccountID: acctB})
	p.accounts = append(p.accounts, model.ExternalAccount{ID: "ACT-2", Name: "Shared", Currency: "USD", Balance: "1", OrgName: "Big Bank"})
	p.txs = []model.ExternalTransaction{
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "Shop A"),
		extTx("ACT-2", "b", "-6.00", now.AddDate(0, 0, -1).Unix(), "Shop B"),
	}
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
	if len(c.calls) != 2 || c.calls[0].userID != userA || c.calls[1].userID != userB {
		t.Fatalf("calls = %+v", c.calls)
	}
	if got := openSuggestions(t, h, userB); len(got) != 1 {
		t.Fatalf("owner B suggestions = %+v", got)
	}
}

func TestSuggestOpenSuggestionOfOtherTypeDoesNotCover(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	py := h.payee(t, userA, "Blue Bottle Coffee")
	pyID := vo.MustParseId(py)
	income := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
		PayeeID: &pyID, Type: model.TransactionTypeIncome, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
	}
	if err := h.repo.InsertSuggestion(context.Background(), income); err != nil {
		t.Fatal(err)
	}
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"payeeId":"` + py + `"}]}`
	ingest(t, h, tap)
	if len(c.calls) != 2 {
		t.Fatalf("an income suggestion must not cover an expense row: calls = %d", len(c.calls))
	}
	got := openSuggestions(t, h, userA)
	if len(got) != 2 {
		t.Fatalf("suggestions = %+v", got)
	}
	for _, s := range got {
		if s.ID == income.ID && len(s.LinkIDs) != 0 {
			t.Fatalf("the income suggestion absorbed an expense row: %+v", s)
		}
		if s.ID != income.ID && (s.Type != model.TransactionTypeExpense || len(s.LinkIDs) != 1) {
			t.Fatalf("new suggestion = %+v", s)
		}
	}
}

// vanishingRepo deletes the suggestions a chosen ListOpenSuggestionsByUser
// call returns, right after reading them: a list read's cleanup landing
// between the job's read and its write. hideFirst makes the first read see
// nothing.
type vanishingRepo struct {
	imports.Repository
	deleteOn  int
	hideFirst bool
	calls     int
}

func (r *vanishingRepo) ListOpenSuggestionsByUser(ctx context.Context, userID vo.Id) ([]model.ImportSuggestion, error) {
	r.calls++
	if r.hideFirst && r.calls == 1 {
		return nil, nil
	}
	list, err := r.Repository.ListOpenSuggestionsByUser(ctx, userID)
	if err != nil || r.calls != r.deleteOn {
		return list, err
	}
	for _, s := range list {
		if err := r.Repository.DeleteSuggestion(ctx, s.ID); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func seedPayeeSuggestion(t *testing.T, h *harness, py string) vo.Id {
	t.Helper()
	pyID := vo.MustParseId(py)
	s := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
		PayeeID: &pyID, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
	}
	if err := h.repo.InsertSuggestion(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	return s.ID
}

func TestSuggestCoveringSuggestionDeletedSendsRowsToAI(t *testing.T) {
	h, c, facts := suggestSetup(t)
	// assignment off: the payee-only suggestion covers the row it partly fills
	facts[userA] = ownerFact{language: "en", fillOff: true}
	h.withRepo(&vanishingRepo{Repository: h.repo, deleteOn: 1})
	h.wireSuggest(c, facts)
	h.mapCard(t, "Apple Card")
	py := h.payee(t, userA, "Blue Bottle Coffee")
	old := seedPayeeSuggestion(t, h, py)
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"payeeId":"` + py + `"}]}`
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 2 {
		t.Fatalf("the row must go to the AI once its suggestion is gone: calls = %d", len(c.calls))
	}
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || got[0].ID == old || len(got[0].LinkIDs) != 1 {
		t.Fatalf("suggestions = %+v", got)
	}
}

func TestSuggestJoinTargetDeletedOpensFreshSuggestion(t *testing.T) {
	h, c, facts := suggestSetup(t)
	h.withRepo(&vanishingRepo{Repository: h.repo, deleteOn: 2, hideFirst: true})
	h.wireSuggest(c, facts)
	h.mapCard(t, "Apple Card")
	py := h.payee(t, userA, "Blue Bottle Coffee")
	old := seedPayeeSuggestion(t, h, py)
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"payeeId":"` + py + `"}]}`
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 2 {
		t.Fatalf("calls = %d", len(c.calls))
	}
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || got[0].ID == old || len(got[0].LinkIDs) != 1 || got[0].PayeeID == nil || got[0].PayeeID.String() != py {
		t.Fatalf("suggestions = %+v", got)
	}
}

// gatedCompleter answers only once both jobs have started, so without the
// per-owner lock both would ask the AI before either wrote.
type gatedCompleter struct {
	mu      sync.Mutex
	calls   int
	reply   string
	started chan struct{}
}

func (c *gatedCompleter) Complete(_ context.Context, _, _, user string, _ *ai.Schema) (string, error) {
	c.mu.Lock()
	c.calls++
	first := c.calls == 1
	c.mu.Unlock()
	if !first {
		return keyedReply(c.reply, user), nil
	}
	for i := 0; i < 2; i++ {
		select {
		case <-c.started:
		case <-time.After(2 * time.Second):
		}
	}
	time.Sleep(100 * time.Millisecond)
	return keyedReply(c.reply, user), nil
}

func (c *gatedCompleter) Decide(_ context.Context, _ string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()
	return decideByReply(c.reply, req)
}

func TestSuggestJobsForOneOwnerRunOneAtATime(t *testing.T) {
	h, _, facts := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	py := h.payee(t, userA, "Blue Bottle Coffee")
	cat := h.category(t, userA, "Coffee")
	// category and payee: the suggestion fills all the second row lacks
	c := &gatedCompleter{reply: `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"categoryId":"` + cat + `","payeeId":"` + py + `"}]}`, started: make(chan struct{}, 2)}
	h.svc.SetSuggester(c, facts)
	h.svc.SetDecider(c)
	var queued []func()
	h.svc.SetJobRunner(func(run func()) { queued = append(queued, run) })
	ingest(t, h, tap)
	ingest(t, h, pushWithPayee("Blue Bottle", "evt-2"))
	if len(queued) != 2 {
		t.Fatalf("jobs = %d", len(queued))
	}
	var wg sync.WaitGroup
	for _, run := range queued {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.started <- struct{}{}
			run()
		}()
	}
	wg.Wait()
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || len(got[0].LinkIDs) != 2 {
		t.Fatalf("suggestions = %+v", got)
	}
	if c.calls != 2 {
		t.Fatalf("calls = %d, want 2 (both steps once): the second job reuses the first one's suggestion", c.calls)
	}
}

func TestSuggestIgnoresOpenSuggestionWithArchivedCategory(t *testing.T) {
	for _, tc := range []struct {
		name      string
		hideFirst bool
	}{{"before the AI call", false}, {"after the AI call", true}} {
		t.Run(tc.name, func(t *testing.T) {
			h, c, facts := suggestSetup(t)
			// assignment off: the category-only suggestion would cover the row
			facts[userA] = ownerFact{language: "en", fillOff: true}
			if tc.hideFirst {
				h.withRepo(&vanishingRepo{Repository: h.repo, hideFirst: true})
				h.wireSuggest(c, facts)
			}
			h.mapCard(t, "Apple Card")
			coffee := h.category(t, userA, "Coffee")
			cafe := h.category(t, userA, "Cafe")
			coffeeID := vo.MustParseId(coffee)
			old := &model.ImportSuggestion{
				ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
				CategoryID: &coffeeID, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
			}
			if err := h.repo.InsertSuggestion(context.Background(), old); err != nil {
				t.Fatal(err)
			}
			uA := vo.MustParseId(userA)
			for i := range h.entities.categories[uA] {
				if h.entities.categories[uA][i].ID == coffee {
					h.entities.categories[uA][i].Archived = true
				}
			}
			c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cafe + `"}]}`
			ingest(t, h, tap)
			if len(c.calls) != 1 {
				t.Fatalf("calls = %d", len(c.calls))
			}
			for _, s := range openSuggestions(t, h, userA) {
				if s.ID == old.ID && len(s.LinkIDs) != 0 {
					t.Fatalf("the row joined a suggestion with an archived category: %+v", s)
				}
				if s.ID != old.ID && (s.CategoryID == nil || s.CategoryID.String() != cafe || len(s.LinkIDs) != 1) {
					t.Fatalf("new suggestion = %+v", s)
				}
			}
			if items := suggestionList(t, h, userA); len(items) != 1 || items[0].CategoryId != cafe {
				t.Fatalf("list = %+v", items)
			}
		})
	}
}

// The 7-day cut reads the import time as a wall clock in the owner's zone,
// as the posted time is.
func TestSuggestAgeUsesOwnersWallClock(t *testing.T) {
	for _, tc := range []struct {
		name, zone, occurredAt string
		want                   bool
	}{
		// now = 2026-08-20 12:00 UTC = 05:00 in Los Angeles; posted 6 d 23 h before
		{"inside the week in Los Angeles", "America/Los_Angeles", "2026-08-13T06:00:00-07:00", true},
		// now = 21:00 in Tokyo; posted 7 d 1 h before
		{"outside the week in Tokyo", "Asia/Tokyo", "2026-08-13T20:00:00+09:00", false},
		{"unknown zone reads as UTC", "Not/AZone", "2026-08-13T13:00:00Z", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, c, facts := suggestSetup(t)
			facts[userA] = ownerFact{language: "en", timezone: tc.zone}
			h.mapCard(t, "Apple Card")
			cat := h.category(t, userA, "Coffee")
			c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
			ingest(t, h, strings.Replace(tap, `"occurredAt":"2026-08-20T10:42:03-07:00"`, `"occurredAt":"`+tc.occurredAt+`"`, 1))
			if got := len(c.calls) == 1; got != tc.want {
				t.Fatalf("asked the AI = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSuggestTimeoutStartsOnceTheOwnerLockIsHeld(t *testing.T) {
	h, _, facts := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	var deadline time.Time
	c := completerFunc(func(ctx context.Context) (string, error) {
		deadline, _ = ctx.Deadline()
		return `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`, nil
	})
	h.svc.SetSuggester(c, facts)
	done := make(chan struct{})
	h.svc.SetJobRunner(func(run func()) { go func() { defer close(done); run() }() })
	unlock := h.svc.LockSuggestOwnerForTest(vo.MustParseId(userA))
	ingest(t, h, tap)
	time.Sleep(500 * time.Millisecond)
	released := time.Now()
	unlock()
	<-done
	if deadline.IsZero() || deadline.Before(released.Add(imports.SuggestTimeoutForTest-100*time.Millisecond)) {
		t.Fatalf("deadline %v: the timeout ran while the job waited for the lock (released %v)", deadline, released)
	}
}

type completerFunc func(ctx context.Context) (string, error)

func (f completerFunc) Complete(ctx context.Context, _, _, user string, _ *ai.Schema) (string, error) {
	reply, err := f(ctx)
	return keyedReply(reply, user), err
}

func (h *harness) incomeCategory(t *testing.T, owner, name string) string {
	t.Helper()
	id := h.f.Category(fixture.Category{UserID: owner, Name: name, Type: 1})
	o := vo.MustParseId(owner)
	h.entities.categories[o] = append(h.entities.categories[o], model.ImportNamed{ID: id, Name: name, OwnerID: owner, Income: true})
	return id
}

// countingLimiter allows everything and counts each call per scope.
type countingLimiter struct {
	mu             sync.Mutex
	allow, reserve map[string]int
}

func (l *countingLimiter) Allow(_ context.Context, scope, _ string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.allow[scope]++
	return nil
}

func (l *countingLimiter) Reserve(scope, _ string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reserve[scope]++
	return nil
}

func withCountingLimiter(t *testing.T, h *harness, c imports.Completer, facts imports.OwnerFacts) *countingLimiter {
	t.Helper()
	l := &countingLimiter{allow: map[string]int{}, reserve: map[string]int{}}
	h.svc = imports.NewService(h.repo, h.accounts, h.conv, h.txns, h.txns, h.entities, l, h.db.TX, clock{now}, imports.DefaultMatcherConfig())
	registerParsers(h.svc)
	h.wireSuggest(c, facts)
	return l
}

func TestSuggestMixedBatchAsksOncePerTypeWithThatTypesCategories(t *testing.T) {
	h, p := bankHarness(t)
	c := &fakeCompleter{reply: `{"rows":[]}`}
	l := withCountingLimiter(t, h, c, fakeFacts{userA: {language: "en"}})
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	h.category(t, userA, "Groceries")
	h.incomeCategory(t, userA, "Salary")
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	p.txs = []model.ExternalTransaction{
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "Corner Shop"),
		extTx("ACT-1", "b", "900.00", now.AddDate(0, 0, -2).Unix(), "Acme Payroll"),
	}
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
	if len(c.calls) != 2 {
		t.Fatalf("calls = %d, want one per type", len(c.calls))
	}
	exp, inc := c.calls[0].user, c.calls[1].user
	if !strings.Contains(exp, "Groceries") || strings.Contains(exp, "Salary") || !strings.Contains(exp, "Corner Shop") || strings.Contains(exp, "Acme Payroll") {
		t.Fatalf("expense prompt = %s", exp)
	}
	if !strings.Contains(inc, "Salary") || strings.Contains(inc, "Groceries") || !strings.Contains(inc, "Acme Payroll") || strings.Contains(inc, "Corner Shop") {
		t.Fatalf("income prompt = %s", inc)
	}
	if l.allow[imports.RateScopeSuggest] != 1 || l.reserve[imports.RateScopeSuggest] != 1 {
		t.Fatalf("limiter allow = %d, reserve = %d, want one job", l.allow[imports.RateScopeSuggest], l.reserve[imports.RateScopeSuggest])
	}
}

func TestSuggestTwoStepPayee(t *testing.T) {
	h, c, facts := suggestSetup(t)
	l := withCountingLimiter(t, h, c, facts)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Cafes")
	bb := h.payee(t, userA, "Blue Bottle Coffee")
	h.payee(t, userA, "Starbucks")
	c.replies = []string{
		`{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"categoryId":"` + cat + `"}]}`,
		`{"rows":[{"key":"0","payeeId":"` + bb + `"}]}`,
	}
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 2 {
		t.Fatalf("calls = %d", len(c.calls))
	}
	first, second := c.calls[0], c.calls[1]
	if strings.Contains(first.user, "Blue Bottle Coffee") || strings.Contains(first.user, "Starbucks") || strings.Contains(first.user, `"payees"`) || !strings.Contains(first.user, "Cafes") {
		t.Fatalf("step 1 prompt = %s", first.user)
	}
	if strings.Contains(second.user, bb) || !strings.Contains(second.user, `"p1":"Blue Bottle Coffee"`) || strings.Contains(second.user, "Starbucks") || strings.Contains(second.user, "Cafes") {
		t.Fatalf("step 2 request = %s", second.user)
	}
	if lead, _, _ := strings.Cut(prompts.Payee, "{{"); lead == "" || !strings.HasPrefix(second.system, lead) {
		t.Fatalf("step 2 instructions = %q, want prompts.Payee", second.system)
	}
	if first.schema != "import_suggestions" || second.schema != "decision" {
		t.Fatalf("schemas = %q, %q", first.schema, second.schema)
	}
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || got[0].PayeeID == nil || got[0].PayeeID.String() != bb || got[0].CategoryID == nil || got[0].CategoryID.String() != cat {
		t.Fatalf("suggestions = %+v", got)
	}
	if l.allow[imports.RateScopeSuggest] != 1 || l.reserve[imports.RateScopeSuggest] != 1 {
		t.Fatalf("limiter allow = %d, reserve = %d, want one job", l.allow[imports.RateScopeSuggest], l.reserve[imports.RateScopeSuggest])
	}
}

func TestSuggestNoStepTwoWithoutCandidates(t *testing.T) {
	for _, tc := range []struct{ name, reply string }{
		{"merchant_like_no_payee", `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"categoryId":"%s"}]}`},
		{"no_merchant", `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"%s"}]}`},
	} {
		reply := tc.reply
		t.Run(tc.name, func(t *testing.T) {
			h, c, _ := suggestSetup(t)
			h.mapCard(t, "Apple Card")
			cat := h.category(t, userA, "Cafes")
			h.payee(t, userA, "Starbucks")
			c.reply = strings.Replace(reply, "%s", cat, 1)
			ingest(t, h, tap)
			if len(c.calls) != 1 {
				t.Fatalf("calls = %d, want no step 2", len(c.calls))
			}
			if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].PayeeID != nil {
				t.Fatalf("suggestions = %+v", got)
			}
		})
	}
}

func TestSuggestStepTwoRejectsPayeeOutsideTheRowsCandidates(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Cafes")
	h.payee(t, userA, "Blue Bottle Coffee")
	sb := h.payee(t, userA, "Starbucks")
	c.replies = []string{
		`{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"categoryId":"` + cat + `"}]}`,
		`{"rows":[{"key":"0","payeeId":"` + sb + `"}]}`,
	}
	ingest(t, h, tap)
	if len(c.calls) != 2 {
		t.Fatalf("calls = %d", len(c.calls))
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].PayeeID != nil || got[0].CategoryID == nil {
		t.Fatalf("suggestions = %+v", got)
	}
}

// A failed payee step keeps what step 1 found.
func TestSuggestStepTwoFailureKeepsCategory(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Cafes")
	h.payee(t, userA, "Blue Bottle Coffee")
	c.replies = []string{`{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"categoryId":"` + cat + `"}]}`, `not json`}
	ingest(t, h, tap)
	if len(c.calls) != 2 {
		t.Fatalf("calls = %d", len(c.calls))
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].PayeeID != nil || got[0].CategoryID == nil || got[0].CategoryID.String() != cat {
		t.Fatalf("suggestions = %+v", got)
	}
}

// Reads: the job's first look, the check before the first call, then the one
// before step 2, which finds the owner opted out.
func TestSuggestOptOutBetweenStepsSkipsStepTwo(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.wireSuggest(c, &optOutAfter{n: 2})
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Cafes")
	h.payee(t, userA, "Blue Bottle Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"categoryId":"` + cat + `"}]}`
	ingest(t, h, tap)
	if len(c.calls) != 1 || len(openSuggestions(t, h, userA)) != 0 {
		t.Fatalf("calls = %d, suggestions = %+v", len(c.calls), openSuggestions(t, h, userA))
	}
}

func TestSuggestFindsPayeeBeyondFiveHundred(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	uA := vo.MustParseId(userA)
	for i := 0; i < 600; i++ {
		h.entities.add(h.entities.payees, uA, vo.NewId().String(), fmt.Sprintf("Aardvark %03d", i))
	}
	zoo := h.payee(t, userA, "Zoo Market")
	c.replies = []string{
		`{"rows":[{"key":"0","matchText":"Zoo","merchants":["Zoo Market Downtown"]}]}`,
		`{"rows":[{"key":"0","payeeId":"` + zoo + `"}]}`,
	}
	ingest(t, h, pushWithPayee("ZOO MARKET 12", "evt-zoo"))
	if len(c.calls) != 2 || !strings.Contains(c.calls[1].user, `"p1":"Zoo Market"`) || strings.Contains(c.calls[1].user, zoo) {
		t.Fatalf("calls = %+v", c.calls)
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].PayeeID == nil || got[0].PayeeID.String() != zoo {
		t.Fatalf("suggestions = %+v", got)
	}
}

// One type's failed request does not cost the other type its answers.
func TestSuggestOneTypesFailureKeepsTheOther(t *testing.T) {
	h, p := bankHarness(t)
	c := &fakeCompleter{reply: `{"rows":[]}`}
	h.wireSuggest(c, fakeFacts{userA: {language: "en"}})
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	h.category(t, userA, "Groceries")
	salary := h.incomeCategory(t, userA, "Salary")
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	p.txs = []model.ExternalTransaction{
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "Corner Shop"),
		extTx("ACT-1", "b", "900.00", now.AddDate(0, 0, -2).Unix(), "Acme Payroll"),
	}
	c.replies = []string{`not json`, `{"rows":[{"key":"1","matchText":"Acme Payroll","categoryId":"` + salary + `"}]}`}
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
	if len(c.calls) != 2 {
		t.Fatalf("calls = %d", len(c.calls))
	}
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || got[0].CategoryID == nil || got[0].CategoryID.String() != salary || len(got[0].LinkIDs) != 1 {
		t.Fatalf("suggestions = %+v", got)
	}
}

// A row the job cannot read is skipped; the batch's other rows still go out.
func TestSuggestUnreadableRowSkipsOnlyThatRow(t *testing.T) {
	h, p := bankHarness(t)
	c := &fakeCompleter{reply: `{"rows":[]}`}
	h.wireSuggest(c, fakeFacts{userA: {language: "en"}})
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	h.category(t, userA, "Groceries")
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	p.txs = []model.ExternalTransaction{
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "Corner Shop"),
		extTx("ACT-1", "b", "-7.00", now.AddDate(0, 0, -2).Unix(), "Broken Row"),
	}
	h.txns.getFailOn = "Broken Row"
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
	if len(c.calls) != 1 || !strings.Contains(c.calls[0].user, "Corner Shop") || strings.Contains(c.calls[0].user, "Broken Row") {
		t.Fatalf("calls = %+v", c.calls)
	}
}

// A category archived while the AI answered is not stored, and an open
// suggestion whose only field it was takes no new rows.
func TestSuggestCategoryArchivedDuringTheCallIsDropped(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	coffee := h.category(t, userA, "Coffee")
	coffeeID := vo.MustParseId(coffee)
	old := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "PHILZ",
		CategoryID: &coffeeID, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
	}
	if err := h.repo.InsertSuggestion(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	uA := vo.MustParseId(userA)
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + coffee + `"}]}`
	c.onCall = func() {
		for i := range h.entities.categories[uA] {
			if h.entities.categories[uA][i].ID == coffee {
				h.entities.categories[uA][i].Archived = true
			}
		}
	}
	ingest(t, h, tap)
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d", len(c.calls))
	}
	for _, s := range openSuggestions(t, h, userA) {
		if s.ID != old.ID || len(s.LinkIDs) != 0 {
			t.Fatalf("nothing may be stored with the archived category: %+v", s)
		}
	}
}

// The AI sees the bank's payee text, never the amount or the date; a row
// with no payee text is not sent at all.
func TestSuggestSendsNoAmountDateOrPayeelessRow(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	h.category(t, userA, "Coffee")
	if res := ingest(t, h, pushWithPayee("", "evt-blank")); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 0 {
		t.Fatalf("a row with no payee text was sent: %+v", c.calls)
	}
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d", len(c.calls))
	}
	for _, leak := range []string{"4.75", "2026-08-20", "amount", "date", "description", `"A"`} {
		if strings.Contains(c.calls[0].user, leak) {
			t.Fatalf("prompt carries %q: %s", leak, c.calls[0].user)
		}
	}
	if !strings.Contains(c.calls[0].user, "Blue Bottle") {
		t.Fatalf("prompt = %s", c.calls[0].user)
	}
}

// A row an open suggestion already covers joins it without an AI call; an
// opt-out seen inside that join's transaction joins nothing, and one that
// lands right after it is undone like the job's other writes.
func TestSuggestPreAIJoinRespectsOptOut(t *testing.T) {
	for name, n := range map[string]int{"inside the join": 1, "after the join": 2} {
		t.Run(name, func(t *testing.T) {
			h, c, _ := suggestSetup(t)
			cat := h.category(t, userA, "Coffee")
			s, _ := seedSuggestion(t, h, c, cat, h.payee(t, userA, "Blue Bottle Coffee"))
			h.wireSuggest(c, &optOutAfter{n: n})
			calls := len(c.calls)
			if res := ingest(t, h, pushWithPayee("Blue Bottle", "evt-join")); res.Status != model.ImportIngestStatusCreated {
				t.Fatalf("status = %s", res.Status)
			}
			if len(c.calls) != calls {
				t.Fatalf("calls = %d, want none", len(c.calls)-calls)
			}
			got, err := h.repo.GetSuggestion(context.Background(), s.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.LinkIDs) != 1 {
				t.Fatalf("links = %v, want the seeded one only", got.LinkIDs)
			}
		})
	}
}

// The scan that groups a run's rows by owner has a generous deadline of its
// own, so a large sync cannot use up an owner's AI time before that owner's
// job starts; each owner's job keeps its own 60 s.
func TestSuggestScanHasItsOwnDeadline(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	h.category(t, userA, "Coffee")
	h.txns.readDeadlines = nil
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(h.txns.readDeadlines) == 0 || len(c.calls) != 1 {
		t.Fatalf("reads = %d, calls = %d", len(h.txns.readDeadlines), len(c.calls))
	}
	scan := h.txns.readDeadlines[0]
	if left := time.Until(scan); left < 4*time.Minute {
		t.Fatalf("scan deadline in %s, want minutes", left)
	}
	if left := time.Until(c.calls[0].deadline); left <= 0 || left > imports.SuggestTimeoutForTest {
		t.Fatalf("owner job deadline in %s, want its own %s", left, imports.SuggestTimeoutForTest)
	}
	if !c.calls[0].deadline.Before(scan) {
		t.Fatal("the owner's job runs under the scan's deadline")
	}
}

// A SimpleFIN row with no payee carries its memo in the payee field: it is not
// sent to the AI.
func TestSuggestSkipsASimpleFINRowWhosePayeeIsTheMemo(t *testing.T) {
	h, p := bankHarness(t)
	c := &fakeCompleter{reply: `{"rows":[]}`}
	l := withCountingLimiter(t, h, c, fakeFacts{userA: {language: "en"}})
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	h.category(t, userA, "Groceries")
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	memo := extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "")
	memo.Description = "Transfer to Anna rent 4417"
	memo.Raw, _ = json.Marshal(map[string]any{"id": "a", "posted": memo.Posted, "amount": "-5.00", "description": memo.Description})
	p.txs = []model.ExternalTransaction{memo}
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
	if len(c.calls) != 0 || l.reserve[imports.RateScopeSuggest] != 0 {
		t.Fatalf("calls = %+v, reservations = %v", c.calls, l.reserve)
	}
}

// A row nothing could be suggested for (its payee set, no category of its
// type) costs no AI call and no cap slot. A missing payee always qualifies: a
// well-known merchant may get a new one.
func TestSuggestSkipsRowsNothingCanFill(t *testing.T) {
	h, _, _ := suggestSetup(t)
	c := &fakeCompleter{reply: `{"rows":[]}`}
	l := withCountingLimiter(t, h, c, fakeFacts{userA: {language: "en"}})
	h.mapCard(t, "Apple Card")
	h.incomeCategory(t, userA, "Salary")
	py := h.payee(t, userA, "Blue Bottle Coffee")
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "blue bottle", PayeeID: py})
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 0 || l.reserve[imports.RateScopeSuggest] != 0 {
		t.Fatalf("an expense with its payee and no expense category: calls = %d, reservations = %v", len(c.calls), l.reserve)
	}
	if res := ingest(t, h, pushWithPayee("Philz", "evt-2")); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 1 || l.reserve[imports.RateScopeSuggest] != 1 {
		t.Fatalf("with the payee missing: calls = %d, reservations = %v", len(c.calls), l.reserve)
	}
}

// optOutAfterDeadlines is optOutAfter that records each read's deadline.
type optOutAfterDeadlines struct {
	n, reads  int
	deadlines []time.Time
}

func (f *optOutAfterDeadlines) OwnerFacts(ctx context.Context, _ vo.Id) (imports.OwnerInfo, error) {
	f.reads++
	d, _ := ctx.Deadline()
	f.deadlines = append(f.deadlines, d)
	return imports.OwnerInfo{Language: "en", AIOff: f.reads > f.n, SuggestRules: true, SuggestFill: true}, nil
}

// The undo after the write runs under a short context of its own, not the
// owner's 60 s, which the AI call may have nearly used up.
func TestSuggestUndoRunsUnderItsOwnContext(t *testing.T) {
	h, c, _ := suggestSetup(t)
	facts := &optOutAfterDeadlines{n: 3}
	h.wireSuggest(c, facts)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(openSuggestions(t, h, userA)) != 0 || facts.reads != 4 {
		t.Fatalf("reads = %d, suggestions = %+v", facts.reads, openSuggestions(t, h, userA))
	}
	owner, undo := facts.deadlines[0], facts.deadlines[3]
	if left := time.Until(undo); left <= 0 || left > 11*time.Second {
		t.Fatalf("undo deadline in %s, want a fresh 10 s", left)
	}
	if !undo.Before(owner) {
		t.Fatalf("undo runs under the owner's deadline (%s vs %s)", undo, owner)
	}
}

func TestSuggestProviderStatusIsLogged(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	h.category(t, userA, "Coffee")
	c.err = &ai.HTTPError{StatusCode: 401, Dialect: "openai"}
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)
	ingest(t, h, tap)
	out := buf.String()
	if !strings.Contains(out, "status=401") || !strings.Contains(out, "err_type=*ai.HTTPError") {
		t.Fatalf("log = %s", out)
	}
}

func exactPayeeSetup(t *testing.T, payees ...string) (*harness, *fakeCompleter, map[string]string) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	ids := map[string]string{"cat": h.category(t, userA, "Cafes")}
	for _, n := range payees {
		ids[n+fmt.Sprint(len(ids))] = h.payee(t, userA, n)
	}
	return h, c, ids
}

func TestSuggestExactPayeeSkipsStepTwo(t *testing.T) {
	h, c, ids := exactPayeeSetup(t, "Blue Bottle")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"categoryId":"` + ids["cat"] + `"}]}`
	ingest(t, h, tap)
	got := openSuggestions(t, h, userA)
	if len(c.calls) != 1 || len(got) != 1 || got[0].PayeeID == nil || got[0].PayeeID.String() != ids["Blue Bottle1"] {
		t.Fatalf("calls = %d, suggestions = %+v", len(c.calls), got)
	}
}

func TestSuggestExactPayeeByFirstMerchantName(t *testing.T) {
	h, c, ids := exactPayeeSetup(t, "Синяя Бутылка")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Синяя Бутылка","Blue Bottle"],"categoryId":"` + ids["cat"] + `"}]}`
	ingest(t, h, tap)
	got := openSuggestions(t, h, userA)
	if len(c.calls) != 1 || len(got) != 1 || got[0].PayeeID == nil || got[0].PayeeID.String() != ids["Синяя Бутылка1"] {
		t.Fatalf("calls = %d, suggestions = %+v", len(c.calls), got)
	}
}

func TestSuggestPayeeEqualToLaterAliasGoesToStepTwo(t *testing.T) {
	h, c, ids := exactPayeeSetup(t, "Blue")
	c.replies = []string{
		`{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle","Blue"],"categoryId":"` + ids["cat"] + `"}]}`,
		`{"rows":[]}`,
	}
	ingest(t, h, tap)
	if len(c.calls) != 2 {
		t.Fatalf("calls = %d, want step 2", len(c.calls))
	}
	if !strings.Contains(c.calls[1].user, `"p1":"Blue"`) {
		t.Fatalf("step 2 prompt lacks the alias payee: %s", c.calls[1].user)
	}
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || got[0].PayeeID != nil {
		t.Fatalf("suggestions = %+v, want no payee taken without step 2", got)
	}
}

func TestSuggestTwoEqualPayeesGoToStepTwo(t *testing.T) {
	h, c, ids := exactPayeeSetup(t, "Blue Bottle", "blue bottle")
	c.replies = []string{
		`{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"categoryId":"` + ids["cat"] + `"}]}`,
		`{"rows":[{"key":"0","payeeId":"` + ids["Blue Bottle1"] + `"}]}`,
	}
	ingest(t, h, tap)
	if len(c.calls) != 2 {
		t.Fatalf("calls = %d, want step 2", len(c.calls))
	}
}

func TestSuggestContainmentOnlyGoesToStepTwo(t *testing.T) {
	h, c, ids := exactPayeeSetup(t, "Blue Bottle Coffee")
	c.replies = []string{
		`{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"categoryId":"` + ids["cat"] + `"}]}`,
		`{"rows":[]}`,
	}
	ingest(t, h, tap)
	if len(c.calls) != 2 {
		t.Fatalf("calls = %d, want step 2", len(c.calls))
	}
}

func TestSuggestBatchStepTwoCarriesOnlyTheLooseRows(t *testing.T) {
	h, p := bankHarness(t)
	c := &fakeCompleter{}
	withCountingLimiter(t, h, c, fakeFacts{userA: {language: "en"}})
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	cat := h.category(t, userA, "Groceries")
	exact := h.payee(t, userA, "Corner Shop")
	loose := h.payee(t, userA, "Bakery Joy Cafe")
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	p.txs = []model.ExternalTransaction{
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "Corner Shop"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -2).Unix(), "Bakery Joy"),
	}
	c.replies = []string{
		`{"rows":[{"key":"0","matchText":"Corner Shop","merchants":["Corner Shop"],"categoryId":"` + cat + `"},{"key":"1","matchText":"Bakery Joy","merchants":["Bakery Joy"],"categoryId":"` + cat + `"}]}`,
		`{"rows":[{"key":"1","payeeId":"` + loose + `"}]}`,
	}
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
	if len(c.calls) != 2 {
		t.Fatalf("calls = %d, want one step 1 and one step 2", len(c.calls))
	}
	if second := c.calls[1].user; !strings.Contains(second, `"p1":"Bakery Joy Cafe"`) || strings.Contains(second, loose) || strings.Contains(second, `"0":{`) || strings.Contains(second, "Corner Shop") {
		t.Fatalf("step 2 prompt = %s", second)
	}
	var payees []string
	for _, sg := range openSuggestions(t, h, userA) {
		if sg.PayeeID != nil {
			payees = append(payees, sg.PayeeID.String())
		}
	}
	slices.Sort(payees)
	want := []string{exact, loose}
	slices.Sort(want)
	if !slices.Equal(payees, want) {
		t.Fatalf("payees = %v, want %v", payees, want)
	}
}

// A reply naming keys the request never issued (a mis-copied key, a row the
// request did not carry) has them dropped and logs one WARN with their count.
func TestSuggestUnknownKeysAreDroppedAndCounted(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	h.category(t, userA, "Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryKey":"c9"},{"key":"7","matchText":"x","categoryKey":"c1"}]}`
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if got := openSuggestions(t, h, userA); len(got) != 0 {
		t.Fatalf("suggestions = %+v", got)
	}
	out := buf.String()
	if strings.Count(out, `msg="ai reply named unknown keys"`) != 1 || !strings.Contains(out, "part=suggest count=2") || strings.Contains(out, "c9") {
		t.Fatalf("logs = %s", out)
	}
}

// A ledger link that vanishes during the AI call (a concurrent reimport or
// disconnect) is dropped from its group; the batch's other suggestions are
// still stored instead of the whole write failing the foreign key.
func TestSuggestVanishedLinkKeepsTheOtherSuggestions(t *testing.T) {
	h, p := bankHarness(t)
	c := &fakeCompleter{}
	withCountingLimiter(t, h, c, fakeFacts{userA: {language: "en"}})
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	cat := h.category(t, userA, "Groceries")
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	p.txs = []model.ExternalTransaction{
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "Corner Shop"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -2).Unix(), "Bakery Joy"),
	}
	c.reply = `{"rows":[{"key":"0","matchText":"Corner Shop","categoryId":"` + cat + `"},{"key":"1","matchText":"Bakery Joy","categoryId":"` + cat + `"}]}`
	c.onCall = func() {
		h.db.Exec(t, h.db.Rebind(`DELETE FROM import_transaction_links WHERE external_transaction_id = ?`), "b")
	}
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || got[0].MatchText != "Corner Shop" || len(got[0].LinkIDs) != 1 {
		t.Fatalf("suggestions = %+v, want only Corner Shop", got)
	}
}

// assignRecords lists the links into the owner's accounts that the job
// assigned (assigned_by 'ai'), in link id order.
func assignRecords(t *testing.T, h *harness, owner string) []vo.Id {
	t.Helper()
	rows, err := h.db.Raw.QueryContext(context.Background(), h.db.Rebind(
		`SELECT l.id FROM import_transaction_links l JOIN transactions t ON t.id = l.transaction_id JOIN accounts a ON a.id = t.account_id
		WHERE a.user_id = ? AND l.assigned_by = 'ai' ORDER BY l.id`), owner)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []vo.Id
	for rows.Next() {
		var link string
		if err := rows.Scan(&link); err != nil {
			t.Fatal(err)
		}
		out = append(out, vo.MustParseId(link))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func assignedBy(t *testing.T, h *harness, linkID vo.Id) model.ImportAssignedBy {
	t.Helper()
	l, err := h.repo.GetLink(context.Background(), linkID)
	if err != nil {
		t.Fatal(err)
	}
	return l.AssignedBy
}

// markAssigned stands in for an earlier job's write.
func markAssigned(t *testing.T, h *harness, linkID vo.Id) {
	t.Helper()
	if _, err := h.db.Raw.ExecContext(context.Background(), h.db.Rebind(`UPDATE import_transaction_links SET assigned_by = 'ai' WHERE id = ?`), linkID.String()); err != nil {
		t.Fatal(err)
	}
}

// fakePayees creates payees as the payee feature would: a real row
// (transactions.payee_id is a foreign key) written through the job's own
// transaction (the fixture builder's connection would deadlock on the pool of
// one), also added to the owner's vocabulary.
type fakePayees struct {
	h       *harness
	created []string
	fail    error
	// raced, when set, makes the create lose a race: another writer has just
	// stored a payee of that exact name (archived when raced is "archived")
	// and the payee feature refuses the name.
	raced   string
	racedID string
}

func (f *fakePayees) CreatePayee(ctx context.Context, owner vo.Id, name string) (model.ImportNamed, error) {
	id := vo.NewId().String()
	if f.raced != "" {
		archived := f.raced == "archived"
		flag := "FALSE"
		if archived {
			flag = "TRUE"
		}
		if _, err := f.h.db.TX.Querier(ctx).ExecContext(ctx, f.h.db.Rebind(
			`INSERT INTO payees (id, user_id, name, sort_key, is_archived, created_at, updated_at) VALUES (?, ?, ?, ?, `+flag+`, ?, ?)`),
			id, owner.String(), name, "a0", now, now); err != nil {
			return model.ImportNamed{}, err
		}
		f.h.entities.payees[owner] = append(f.h.entities.payees[owner], model.ImportNamed{ID: id, Name: name, OwnerID: owner.String(), Archived: archived})
		f.racedID = id
		return model.ImportNamed{}, &errs.ValidationError{Msg: "Payee already exists.", MsgCode: errs.CodePayeeAlreadyExists}
	}
	if f.fail != nil {
		// a real failing statement, so PostgreSQL shows whether the failed row
		// leaves the job's transaction usable
		if _, err := f.h.db.TX.Querier(ctx).ExecContext(ctx, f.h.db.Rebind(
			`INSERT INTO payees (id, user_id, name, sort_key, is_archived, created_at, updated_at) VALUES (?, ?, ?, ?, FALSE, ?, ?)`),
			id, vo.NewId().String(), name, "a0", now, now); err != nil {
			return model.ImportNamed{}, err
		}
		return model.ImportNamed{}, f.fail
	}
	if _, err := f.h.db.TX.Querier(ctx).ExecContext(ctx, f.h.db.Rebind(
		`INSERT INTO payees (id, user_id, name, sort_key, is_archived, created_at, updated_at) VALUES (?, ?, ?, ?, FALSE, ?, ?)`),
		id, owner.String(), name, "a0", now, now); err != nil {
		return model.ImportNamed{}, err
	}
	f.h.entities.add(f.h.entities.payees, owner, id, name)
	f.h.entities.trackCreated(id, f.h.db)
	f.created = append(f.created, name)
	return model.ImportNamed{ID: id, Name: name, OwnerID: owner.String()}, nil
}

// txOf reads the live transaction behind a ledger link.
func txOf(t *testing.T, h *harness, linkID vo.Id) *model.Transaction {
	t.Helper()
	l, err := h.repo.GetLink(context.Background(), linkID)
	if err != nil || l.TransactionID == nil {
		t.Fatalf("link %s: %+v, %v", linkID, l, err)
	}
	tx, err := h.txns.GetByID(context.Background(), *l.TransactionID)
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

func bankLinkID(t *testing.T, h *harness, externalID string) vo.Id {
	t.Helper()
	links, err := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(bankSource))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range links {
		if l.ExternalTransactionID == externalID {
			return l.ID
		}
	}
	t.Fatalf("no link for %s", externalID)
	return vo.Id{}
}

func idIs(id *vo.Id, want string) bool {
	if want == "" {
		return id == nil
	}
	return id != nil && id.String() == want
}

func TestSuggestAssignsEachRowItsOwnValues(t *testing.T) {
	h, p := bankHarness(t)
	c := &fakeCompleter{}
	h.wireSuggest(c, fakeFacts{userA: {language: "en"}})
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	coffee := h.category(t, userA, "Coffee")
	restaurants := h.category(t, userA, "Restaurants")
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	p.txs = []model.ExternalTransaction{
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "Corner Shop"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -2).Unix(), "Corner Shop"),
		extTx("ACT-1", "c", "-7.00", now.AddDate(0, 0, -3).Unix(), "Corner Shop"),
	}
	c.reply = `{"rows":[{"key":"0","matchText":"Corner Shop","categoryId":"` + coffee + `"},{"key":"1","matchText":"Corner Shop","categoryId":"` + coffee + `"},{"key":"2","matchText":"Corner Shop","categoryId":"` + restaurants + `"}]}`
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
	// each row's rule suggestion agrees with what the row now carries, so the
	// list shows every row: the Restaurants one is not put under Coffee
	rules := openSuggestions(t, h, userA)
	byCategory := map[string][]vo.Id{}
	for _, r := range rules {
		if r.CategoryID != nil {
			byCategory[r.CategoryID.String()] = r.LinkIDs
		}
	}
	if len(rules) != 2 || len(byCategory[coffee]) != 2 || len(byCategory[restaurants]) != 1 || byCategory[restaurants][0] != bankLinkID(t, h, "c") {
		t.Fatalf("rule suggestions = %+v", rules)
	}
	if items := suggestionList(t, h, userA); len(items) != 2 {
		t.Fatalf("list = %+v, want both suggestions", items)
	}
	want := map[vo.Id]string{
		bankLinkID(t, h, "a"): coffee,
		bankLinkID(t, h, "b"): coffee,
		bankLinkID(t, h, "c"): restaurants,
	}
	got := assignRecords(t, h, userA)
	if len(got) != 3 {
		t.Fatalf("records = %+v", got)
	}
	for _, link := range got {
		cat, ok := want[link]
		if !ok {
			t.Fatalf("record = %s, want one of %v", link, want)
		}
		if tx := txOf(t, h, link); !idIs(tx.CategoryID, cat) || tx.PayeeID != nil {
			t.Fatalf("transaction = %+v, want category %s", tx, cat)
		}
	}
}

func TestSuggestRulesOffWritesNoRuleSuggestion(t *testing.T) {
	h, c, facts := suggestSetup(t)
	facts[userA] = ownerFact{language: "en", rulesOff: true}
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	catID := vo.MustParseId(cat)
	open := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
		CategoryID: &catID, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
	}
	if err := h.repo.InsertSuggestion(context.Background(), open); err != nil {
		t.Fatal(err)
	}
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	ingest(t, h, tap)
	if len(c.calls) != 1 {
		t.Fatalf("with rules off the open suggestion is not reused: calls = %d", len(c.calls))
	}
	rules := openSuggestions(t, h, userA)
	if len(rules) != 1 || rules[0].ID != open.ID || len(rules[0].LinkIDs) != 0 {
		t.Fatalf("rule suggestions = %+v, want only the untouched seeded one", rules)
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if got := assignRecords(t, h, userA); len(got) != 1 || got[0] != links[0].ID || !idIs(txOf(t, h, got[0]).CategoryID, cat) {
		t.Fatalf("assigned = %+v", got)
	}
}

func TestSuggestRulesOffWritesNoRuleSuggestionFromScratch(t *testing.T) {
	h, c, facts := suggestSetup(t)
	facts[userA] = ownerFact{language: "en", rulesOff: true}
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	ingest(t, h, tap)
	if n := len(openSuggestions(t, h, userA)); n != 0 {
		t.Fatalf("rule suggestions = %d, want none", n)
	}
	if got := assignRecords(t, h, userA); len(got) != 1 {
		t.Fatalf("transaction suggestions = %+v", got)
	}
}

func TestSuggestBothOffMakesNoCall(t *testing.T) {
	h, c, _ := suggestSetup(t)
	l := withCountingLimiter(t, h, c, fakeFacts{userA: {language: "en", rulesOff: true, fillOff: true}})
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 0 || l.allow[imports.RateScopeSuggest] != 0 || l.reserve[imports.RateScopeSuggest] != 0 {
		t.Fatalf("calls = %d, limiter allow = %d, reserve = %d", len(c.calls), l.allow[imports.RateScopeSuggest], l.reserve[imports.RateScopeSuggest])
	}
	if len(openSuggestions(t, h, userA)) != 0 || len(assignRecords(t, h, userA)) != 0 {
		t.Fatal("nothing may be stored with both switches off")
	}
}

// An opt-out found after the write committed removes the run's rule
// suggestion; what was assigned stays, as ordinary data.
func TestSuggestOptOutUndoKeepsAssignments(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.wireSuggest(c, &optOutAfter{n: 3})
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 1 || len(openSuggestions(t, h, userA)) != 0 {
		t.Fatalf("calls = %d, rules = %+v", len(c.calls), openSuggestions(t, h, userA))
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if got := assignRecords(t, h, userA); len(got) != 1 || !idIs(txOf(t, h, links[0].ID).CategoryID, cat) {
		t.Fatalf("records = %+v, want the assignment kept", got)
	}
}

func TestSuggestOptOutUndoKeepsReusedAssignments(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	catID, pyID := vo.MustParseId(cat), vo.MustParseId(h.payee(t, userA, "Blue Bottle Coffee"))
	open := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
		CategoryID: &catID, PayeeID: &pyID, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
	}
	if err := h.repo.InsertSuggestion(context.Background(), open); err != nil {
		t.Fatal(err)
	}
	// reads: the first look, the pre-join write, then the undo's check
	h.wireSuggest(c, &optOutAfter{n: 2})
	ingest(t, h, tap)
	if len(c.calls) != 0 || len(assignRecords(t, h, userA)) != 1 {
		t.Fatalf("calls = %d, records = %+v, want the assignment kept", len(c.calls), assignRecords(t, h, userA))
	}
	for _, s := range openSuggestions(t, h, userA) {
		if len(s.LinkIDs) != 0 {
			t.Fatalf("links = %v, want the join undone", s.LinkIDs)
		}
	}
}

// factsSeq answers the n-th read with seq[n] (the last one past its end).
type factsSeq struct {
	seq   []imports.OwnerInfo
	reads int
}

func (f *factsSeq) OwnerFacts(context.Context, vo.Id) (imports.OwnerInfo, error) {
	i := min(f.reads, len(f.seq)-1)
	f.reads++
	return f.seq[i], nil
}

func TestSuggestFillTurnedOffDuringTheCallStoresOnlyRules(t *testing.T) {
	h, c, facts := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	c.onCall = func() { facts[userA] = ownerFact{language: "en", fillOff: true} }
	ingest(t, h, tap)
	if len(c.calls) != 1 || len(openSuggestions(t, h, userA)) != 1 || len(assignRecords(t, h, userA)) != 0 {
		t.Fatalf("calls = %d, rules = %+v, transactions = %+v", len(c.calls), openSuggestions(t, h, userA), assignRecords(t, h, userA))
	}
}

// Rules turned off between the first look and the pre-AI join: the open
// suggestion is not reused, the row goes to the AI for its own suggestion.
func TestSuggestRulesTurnedOffBeforeTheJoinSendsRowsToAI(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	catID, pyID := vo.MustParseId(cat), vo.MustParseId(h.payee(t, userA, "Some Cafe"))
	// it fills all the row lacks, so the first pass covers the row
	open := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
		CategoryID: &catID, PayeeID: &pyID, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
	}
	if err := h.repo.InsertSuggestion(context.Background(), open); err != nil {
		t.Fatal(err)
	}
	h.wireSuggest(c, &factsSeq{seq: []imports.OwnerInfo{
		{Language: "en", SuggestRules: true, SuggestFill: true},
		{Language: "en", SuggestFill: true},
	}})
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	ingest(t, h, tap)
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d, want the row sent to the AI", len(c.calls))
	}
	rules := openSuggestions(t, h, userA)
	if len(rules) != 1 || rules[0].ID != open.ID || len(rules[0].LinkIDs) != 0 {
		t.Fatalf("rule suggestions = %+v, want only the untouched seeded one", rules)
	}
	if got := assignRecords(t, h, userA); len(got) != 1 || !idIs(txOf(t, h, got[0]).CategoryID, cat) {
		t.Fatalf("assigned = %+v", got)
	}
}

// Readonly reached while the job runs: neither write it would make (the
// pre-AI reuse nor the post-AI one) happens.
func TestSuggestReadonlyMeanwhileWritesNothing(t *testing.T) {
	t.Run("before the reuse", func(t *testing.T) {
		h, c, _ := suggestSetup(t)
		h.mapCard(t, "Apple Card")
		cat := h.category(t, userA, "Coffee")
		catID := vo.MustParseId(cat)
		open := &model.ImportSuggestion{
			ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
			CategoryID: &catID, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
		}
		if err := h.repo.InsertSuggestion(context.Background(), open); err != nil {
			t.Fatal(err)
		}
		h.wireSuggest(c, &factsSeq{seq: []imports.OwnerInfo{
			{Language: "en", SuggestRules: true, SuggestFill: true},
			{Language: "en", Readonly: true, SuggestRules: true, SuggestFill: true},
		}})
		ingest(t, h, tap)
		if len(c.calls) != 0 || len(assignRecords(t, h, userA)) != 0 {
			t.Fatalf("calls = %d, records = %+v", len(c.calls), assignRecords(t, h, userA))
		}
		if got := openSuggestions(t, h, userA); len(got) != 1 || len(got[0].LinkIDs) != 0 {
			t.Fatalf("rule suggestions = %+v, want no join", got)
		}
	})
	t.Run("during the call", func(t *testing.T) {
		h, c, facts := suggestSetup(t)
		h.mapCard(t, "Apple Card")
		cat := h.category(t, userA, "Coffee")
		c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"wellKnown":true,"categoryId":"` + cat + `"}]}`
		c.onCall = func() { facts[userA] = ownerFact{language: "en", readonly: true} }
		ingest(t, h, tap)
		if len(c.calls) != 1 || len(assignRecords(t, h, userA)) != 0 || len(openSuggestions(t, h, userA)) != 0 || len(h.payees.created) != 0 {
			t.Fatalf("calls = %d, records = %+v, rules = %+v, payees = %v", len(c.calls), assignRecords(t, h, userA), openSuggestions(t, h, userA), h.payees.created)
		}
	})
}

// hookFacts runs onRead before answering the n-th read (1-based).
type hookFacts struct {
	inner  imports.OwnerFacts
	reads  int
	onRead func(n int)
}

func (f *hookFacts) OwnerFacts(ctx context.Context, owner vo.Id) (imports.OwnerInfo, error) {
	f.reads++
	f.onRead(f.reads)
	return f.inner.OwnerFacts(ctx, owner)
}

// A category or payee archived after the job's first look is not written by
// the reuse step, and a new-payee name an archived payee now carries creates
// nothing.
func TestSuggestReuseRereadsTheVocabulary(t *testing.T) {
	t.Run("category archived", func(t *testing.T) {
		h, c, facts := suggestSetup(t)
		h.mapCard(t, "Apple Card")
		cat := h.category(t, userA, "Coffee")
		catID := vo.MustParseId(cat)
		open := &model.ImportSuggestion{
			ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
			CategoryID: &catID, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
		}
		if err := h.repo.InsertSuggestion(context.Background(), open); err != nil {
			t.Fatal(err)
		}
		uA := vo.MustParseId(userA)
		h.wireSuggest(c, &hookFacts{inner: facts, onRead: func(n int) {
			if n == 2 {
				for i := range h.entities.categories[uA] {
					if h.entities.categories[uA][i].ID == cat {
						h.entities.categories[uA][i].Archived = true
					}
				}
			}
		}})
		ingest(t, h, tap)
		links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
		if tx := txOf(t, h, links[0].ID); tx.CategoryID != nil || len(assignRecords(t, h, userA)) != 0 {
			t.Fatalf("transaction = %+v, records = %+v, want the archived category not written", tx, assignRecords(t, h, userA))
		}
		// the suggestion covers nothing now: the row goes to the AI, not into it
		if len(c.calls) != 1 {
			t.Fatalf("calls = %d, want the row sent to the AI", len(c.calls))
		}
		if got := openSuggestions(t, h, userA); len(got) != 1 || len(got[0].LinkIDs) != 0 {
			t.Fatalf("rule suggestions = %+v, want the row not joined", got)
		}
	})
	t.Run("payee name archived", func(t *testing.T) {
		h, c, facts := suggestSetup(t)
		h.mapCard(t, "Apple Card")
		name := "Blue Bottle"
		open := &model.ImportSuggestion{
			ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
			PayeeName: &name, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
		}
		if err := h.repo.InsertSuggestion(context.Background(), open); err != nil {
			t.Fatal(err)
		}
		h.wireSuggest(c, &hookFacts{inner: facts, onRead: func(n int) {
			// only the vocabulary: the fixture's connection would wait on the
			// job's transaction
			if n == 2 {
				uA := vo.MustParseId(userA)
				h.entities.payees[uA] = append(h.entities.payees[uA], model.ImportNamed{ID: vo.NewId().String(), Name: "BLUE BOTTLE", OwnerID: userA, Archived: true})
			}
		}})
		ingest(t, h, tap)
		links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
		if tx := txOf(t, h, links[0].ID); tx.PayeeID != nil || len(h.payees.created) != 0 {
			t.Fatalf("transaction = %+v, payees created = %v, want no payee", tx, h.payees.created)
		}
		if len(c.calls) != 1 {
			t.Fatalf("calls = %d, want the row sent to the AI", len(c.calls))
		}
	})
	t.Run("assignment failed", func(t *testing.T) {
		h, c, _ := suggestSetup(t)
		h.mapCard(t, "Apple Card")
		name := "Blue Bottle"
		open := &model.ImportSuggestion{
			ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
			PayeeName: &name, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
		}
		if err := h.repo.InsertSuggestion(context.Background(), open); err != nil {
			t.Fatal(err)
		}
		h.payees.fail = errors.New("refused")
		ingest(t, h, tap)
		if len(c.calls) != 1 {
			t.Fatalf("calls = %d, want the row the reuse could not fill sent to the AI", len(c.calls))
		}
		if got := openSuggestions(t, h, userA); len(got) != 1 || len(got[0].LinkIDs) != 0 {
			t.Fatalf("rule suggestions = %+v, want the row not joined", got)
		}
	})
}

// Assignment turned on between the first look and the join: the join reads
// the switch again, so a payee-only suggestion no longer takes the
// uncategorised row, which goes to the AI for its category.
func TestSuggestFillTurnedOnBeforeTheJoinSendsPartlyCoveredRowToAI(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	open := seedOpenSuggestion(t, h, "", h.payee(t, userA, "Some Cafe"))
	h.wireSuggest(c, &factsSeq{seq: []imports.OwnerInfo{
		{Language: "en", SuggestRules: true},
		{Language: "en", SuggestRules: true, SuggestFill: true},
	}})
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	ingest(t, h, tap)
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d, want the row sent to the AI", len(c.calls))
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if tx := txOf(t, h, links[0].ID); !idIs(tx.CategoryID, cat) {
		t.Fatalf("transaction = %+v, want the AI's category", tx)
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].ID != open.ID || len(got[0].LinkIDs) != 1 {
		t.Fatalf("rule suggestions = %+v", got)
	}
}

// Step 2 needs a decision model: without one it is not attempted, step 1's
// answers still apply and no payee is picked.
func TestPayeeStep_NeedsBothPorts(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)
	h, c, _ := suggestSetup(t)
	h.svc.SetDecider(nil)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Cafes")
	h.payee(t, userA, "Blue Bottle Coffee")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"categoryId":"` + cat + `"}]}`
	ingest(t, h, tap)
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d, want step 1 only", len(c.calls))
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].PayeeID != nil || got[0].CategoryID == nil || got[0].CategoryID.String() != cat {
		t.Fatalf("suggestions = %+v", got)
	}
	if strings.Contains(buf.String(), "WARN") {
		t.Fatalf("step 2 was attempted: %s", buf.String())
	}
}

// ctxHookFacts runs onRead with the job's context, so a write made there
// lands inside the job's own DB transaction when it has one open.
type ctxHookFacts struct {
	inner  imports.OwnerFacts
	reads  int
	onRead func(ctx context.Context, n int)
}

func (f *ctxHookFacts) OwnerFacts(ctx context.Context, owner vo.Id) (imports.OwnerInfo, error) {
	f.reads++
	f.onRead(ctx, f.reads)
	return f.inner.OwnerFacts(ctx, owner)
}

func (h *harness) setOnlyTx(t *testing.T, ctx context.Context, column, value string) {
	t.Helper()
	q := h.db.TX.Querier(ctx)
	if _, err := q.ExecContext(ctx, h.db.Rebind(`UPDATE transactions SET `+column+` = ? WHERE id IN (SELECT transaction_id FROM import_transaction_links)`), value); err != nil {
		t.Fatal(err)
	}
}

// A row an open suggestion covered when the job looked, given another payee
// by hand while the job waited for the join, carries a value that disagrees
// with the suggestion: it goes to the AI instead of joining (the list would
// hide it and accepting would release it).
func TestSuggestPreAIJoinSkipsARowEditedToDisagree(t *testing.T) {
	t.Run("assignment on, nothing classified", func(t *testing.T) {
		h, c, facts := suggestSetup(t)
		h.mapCard(t, "Apple Card")
		coffee := h.category(t, userA, "Coffee")
		cafes := h.category(t, userA, "Cafes")
		mine := h.payee(t, userA, "Corner Shop")
		open := seedOpenSuggestion(t, h, coffee, h.payee(t, userA, "Blue Bottle Coffee"))
		h.wireSuggest(c, &ctxHookFacts{inner: facts, onRead: func(ctx context.Context, n int) {
			if n == 2 {
				h.setOnlyTx(t, ctx, "payee_id", mine)
			}
		}})
		c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cafes + `"}]}`
		ingest(t, h, tap)
		links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
		// the reuse wrote nothing: the category is the AI's
		if tx := txOf(t, h, links[0].ID); !idIs(tx.CategoryID, cafes) || !idIs(tx.PayeeID, mine) {
			t.Fatalf("transaction = %+v, want the AI's category and the hand-set payee", tx)
		}
		for _, g := range openSuggestions(t, h, userA) {
			if g.ID == open.ID && slices.Contains(g.LinkIDs, links[0].ID) {
				t.Fatalf("the disagreeing row joined the open suggestion: %+v", g)
			}
		}
	})
	for _, tc := range []struct {
		name    string
		fillOff bool
	}{{"assignment off", true}, {"assignment on", false}} {
		t.Run(tc.name, func(t *testing.T) {
			h, c, facts := suggestSetup(t)
			facts[userA] = ownerFact{language: "en", fillOff: tc.fillOff}
			h.mapCard(t, "Apple Card")
			coffee := h.category(t, userA, "Coffee")
			suggested := h.payee(t, userA, "Blue Bottle Coffee")
			mine := h.payee(t, userA, "Corner Shop")
			open := seedOpenSuggestion(t, h, coffee, suggested)
			// categorised at import: only the payee is missing when the job looks
			h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "blue bottle", CategoryID: coffee})
			h.wireSuggest(c, &ctxHookFacts{inner: facts, onRead: func(ctx context.Context, n int) {
				if n == 2 {
					h.setOnlyTx(t, ctx, "payee_id", mine)
				}
			}})
			c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + coffee + `"}]}`
			ingest(t, h, tap)
			links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
			if tx := txOf(t, h, links[0].ID); !idIs(tx.PayeeID, mine) {
				t.Fatalf("transaction = %+v, want the hand-set payee kept", tx)
			}
			for _, g := range openSuggestions(t, h, userA) {
				if g.ID == open.ID && slices.Contains(g.LinkIDs, links[0].ID) {
					t.Fatalf("the disagreeing row joined the open suggestion: %+v", g)
				}
			}
			if len(c.calls) != 1 {
				t.Fatalf("calls = %d, want the row sent to the AI", len(c.calls))
			}
		})
	}
}

// A row a rule categorised (Tea) that lacks only its payee is not put under
// the majority's Coffee+payee suggestion, which disagrees with its category
// (the list would hide it): it gets a payee-only suggestion of its own.
func TestSuggestCategorisedRowDoesNotJoinADisagreeingGroup(t *testing.T) {
	h, p := bankHarness(t)
	c := &fakeCompleter{}
	h.wireSuggest(c, fakeFacts{userA: {language: "en"}})
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	coffee := h.category(t, userA, "Coffee")
	tea := h.category(t, userA, "Tea")
	shop := h.payee(t, userA, "Corner Shop")
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "corner shop tea", CategoryID: tea})
	p.txs = []model.ExternalTransaction{
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "Corner Shop"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -2).Unix(), "Corner Shop"),
		extTx("ACT-1", "c", "-7.00", now.AddDate(0, 0, -3).Unix(), "Corner Shop Tea"),
	}
	row := func(key string) string {
		return `{"key":"` + key + `","matchText":"Corner Shop","merchants":["Corner Shop"],"categoryId":"` + coffee + `","payeeId":"` + shop + `"}`
	}
	c.reply = `{"rows":[` + row("0") + `,` + row("1") + `,` + row("2") + `]}`
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
	if tx := txOf(t, h, bankLinkID(t, h, "c")); !idIs(tx.CategoryID, tea) {
		t.Fatalf("tea row = %+v, want the rule's category kept", tx)
	}
	var withTea *model.ImportSuggestion
	rules := openSuggestions(t, h, userA)
	for i := range rules {
		if slices.Contains(rules[i].LinkIDs, bankLinkID(t, h, "c")) {
			withTea = &rules[i]
		}
	}
	if withTea == nil || (withTea.CategoryID != nil && !idIs(withTea.CategoryID, tea)) || !idIs(withTea.PayeeID, shop) || len(withTea.LinkIDs) != 1 {
		t.Fatalf("rule suggestions = %+v, want the tea row in a suggestion of its own", rules)
	}
	if items := suggestionList(t, h, userA); len(items) != 2 {
		t.Fatalf("list = %+v, want both suggestions", items)
	}
}

// Two rows the user categorised Tea while the AI call ran (the AI said
// Coffee), and one the AI gave Restaurants: no row is dropped for disagreeing
// with the majority's answer. The Restaurants row gets its suggestion; the
// Tea rows carry everything the AI had for them, so none lists them.
func TestSuggestGroupsByWhatRowsCarry(t *testing.T) {
	h, p := bankHarness(t)
	c := &fakeCompleter{}
	h.wireSuggest(c, fakeFacts{userA: {language: "en"}})
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	coffee := h.category(t, userA, "Coffee")
	restaurants := h.category(t, userA, "Restaurants")
	tea := h.category(t, userA, "Tea")
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	p.txs = []model.ExternalTransaction{
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "Corner Shop"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -2).Unix(), "Corner Shop"),
		extTx("ACT-1", "c", "-7.00", now.AddDate(0, 0, -3).Unix(), "Corner Shop"),
	}
	c.reply = `{"rows":[{"key":"0","matchText":"Corner Shop","categoryId":"` + coffee + `"},{"key":"1","matchText":"Corner Shop","categoryId":"` + coffee + `"},{"key":"2","matchText":"Corner Shop","categoryId":"` + restaurants + `"}]}`
	c.onCall = func() {
		for _, ext := range []string{"a", "b"} {
			id := txOf(t, h, bankLinkID(t, h, ext)).ID
			h.setTx(t, &id, "category_id", tea)
		}
	}
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
	rules := openSuggestions(t, h, userA)
	if len(rules) != 1 || !idIs(rules[0].CategoryID, restaurants) || len(rules[0].LinkIDs) != 1 || rules[0].LinkIDs[0] != bankLinkID(t, h, "c") {
		t.Fatalf("rule suggestions = %+v, want one Restaurants suggestion for the third row", rules)
	}
	for _, ext := range []string{"a", "b"} {
		if tx := txOf(t, h, bankLinkID(t, h, ext)); !idIs(tx.CategoryID, tea) {
			t.Fatalf("row %s = %+v, want the hand-set Tea kept", ext, tx)
		}
	}
}

type suggestionWriteRecorder struct {
	imports.Repository
	touched []vo.Id
}

func (r *suggestionWriteRecorder) DeleteSuggestion(ctx context.Context, id vo.Id) error {
	r.touched = append(r.touched, id)
	return r.Repository.DeleteSuggestion(ctx, id)
}

func (r *suggestionWriteRecorder) ReleaseSuggestionLinks(ctx context.Context, id vo.Id, links []vo.Id) (bool, error) {
	r.touched = append(r.touched, id)
	return r.Repository.ReleaseSuggestionLinks(ctx, id, links)
}

// The undo after an opt-out deletes the suggestions it stored and releases
// the ones it joined in one pass in id order, as the AI-off cleanup deletes
// them, so the two cannot deadlock.
func TestSuggestOptOutUndoTouchesSuggestionsInIDOrder(t *testing.T) {
	h, p := bankHarness(t)
	rec := &suggestionWriteRecorder{Repository: h.repo}
	h.withRepo(rec)
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	c := &fakeCompleter{}
	// reads: the first look, the check before the call, the write, then the
	// undo's check
	h.wireSuggest(c, &optOutAfter{n: 3})
	coffee := h.category(t, userA, "Coffee")
	open := seedOpenSuggestion(t, h, coffee, "")
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	p.txs = []model.ExternalTransaction{
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "Blue Bottle"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -2).Unix(), "Corner Shop"),
	}
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + coffee + `"},{"key":"1","matchText":"Corner Shop","categoryId":"` + coffee + `"}]}`
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
	// the released suggestion is left with no rows, so it goes too
	if got := openSuggestions(t, h, userA); len(got) != 0 {
		t.Fatalf("rule suggestions = %+v, want the join and the new one undone", got)
	}
	if len(rec.touched) != 2 || !slices.Contains(rec.touched, open.ID) || !slices.IsSortedFunc(rec.touched, func(a, b vo.Id) int { return strings.Compare(a.String(), b.String()) }) {
		t.Fatalf("undo touched %v, want both in id order", rec.touched)
	}
}
