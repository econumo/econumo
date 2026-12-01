package imports_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func (h *harness) archivedPayee(t *testing.T, owner, name string) string {
	t.Helper()
	id := h.f.Payee(fixture.Payee{UserID: owner, Name: name, Archived: true})
	o := vo.MustParseId(owner)
	h.entities.payees[o] = append(h.entities.payees[o], model.ImportNamed{ID: id, Name: name, OwnerID: owner, Archived: true})
	return id
}

// assignSetup is a SimpleFIN source mapped to userA's account, with the AI
// job wired and both switches on.
func assignSetup(t *testing.T) (*harness, *fakeProvider, *fakeCompleter, fakeFacts) {
	t.Helper()
	h, p := bankHarness(t)
	c := &fakeCompleter{}
	facts := fakeFacts{userA: {language: "en"}}
	h.wireSuggest(c, facts)
	h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})
	return h, p, c, facts
}

func syncRows(t *testing.T, h *harness, p *fakeProvider, txs ...model.ExternalTransaction) {
	t.Helper()
	p.txs = txs
	if _, err := h.svc.Sync(context.Background(), vo.MustParseId(userA), syncReq()); err != nil {
		t.Fatal(err)
	}
}

func payeeOwners(t *testing.T, h *harness, name string) []string {
	t.Helper()
	rows, err := h.db.Raw.QueryContext(context.Background(), h.db.Rebind(`SELECT user_id FROM payees WHERE name = ? ORDER BY user_id`), name)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	return out
}

// A row a rule categorised is never assigned, even with its payee empty; it
// still feeds the rule suggestion.
func TestAssignSkipsRowARuleCategorised(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	ruled := h.category(t, userA, "Coffee")
	other := h.category(t, userA, "Restaurants")
	py := h.payee(t, userA, "Blue Bottle")
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "blue bottle", CategoryID: ruled})
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"categoryId":"` + other + `"}]}`
	ingest(t, h, tap)
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if len(links) != 1 {
		t.Fatalf("links = %+v", links)
	}
	tx := txOf(t, h, links[0].ID)
	if !idIs(tx.CategoryID, ruled) || tx.PayeeID != nil {
		t.Fatalf("transaction = %+v, want the rule's category and no payee", tx)
	}
	l, _ := h.repo.GetLink(context.Background(), links[0].ID)
	if !idIs(l.AppliedCategoryID, ruled) || l.AppliedPayeeID != nil || l.AppliedRuleID == nil || l.AssignedBy != model.ImportAssignedByRule {
		t.Fatalf("applied = category %v payee %v rule %v by %q", l.AppliedCategoryID, l.AppliedPayeeID, l.AppliedRuleID, l.AssignedBy)
	}
	if got := assignRecords(t, h, userA); len(got) != 0 {
		t.Fatalf("records = %+v, want none", got)
	}
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || got[0].CategoryID != nil || !idIs(got[0].PayeeID, py) || len(got[0].LinkIDs) != 1 {
		t.Fatalf("rule suggestions = %+v, want the payee only", got)
	}
}

// An uncategorised row gets the AI's category and keeps the payee a rule set.
func TestAssignWritesEmptyFieldsOnly(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	ruled := h.payee(t, userA, "Blue Bottle")
	h.payee(t, userA, "Blue Bottle Coffee")
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "blue bottle", PayeeID: ruled})
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle Coffee"],"categoryId":"` + cat + `"}]}`
	ingest(t, h, tap)
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if len(links) != 1 {
		t.Fatalf("links = %+v", links)
	}
	tx := txOf(t, h, links[0].ID)
	if !idIs(tx.CategoryID, cat) || !idIs(tx.PayeeID, ruled) {
		t.Fatalf("transaction = %+v, want the AI's category and the rule's payee", tx)
	}
	l, _ := h.repo.GetLink(context.Background(), links[0].ID)
	if !idIs(l.AppliedCategoryID, cat) || !idIs(l.AppliedPayeeID, ruled) || l.AppliedRuleID == nil || l.AssignedBy != model.ImportAssignedByAI {
		t.Fatalf("applied = category %v payee %v rule %v by %q", l.AppliedCategoryID, l.AppliedPayeeID, l.AppliedRuleID, l.AssignedBy)
	}
	if got := assignRecords(t, h, userA); len(got) != 1 || got[0] != links[0].ID {
		t.Fatalf("records = %+v, want the row", got)
	}
}

// With no category of the row's kind the AI can still name the payee of an
// uncategorised row, and that payee is written.
func TestAssignPayeeOnlyForUncategorisedRow(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	py := h.payee(t, userA, "Blue Bottle")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"]}]}`
	ingest(t, h, tap)
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if tx := txOf(t, h, links[0].ID); tx.CategoryID != nil || !idIs(tx.PayeeID, py) {
		t.Fatalf("transaction = %+v, want the AI's payee", tx)
	}
	if got := assignRecords(t, h, userA); len(got) != 1 || got[0] != links[0].ID {
		t.Fatalf("records = %+v", got)
	}
}

// A categorised row an open suggestion covers is joined to it without an AI
// call and gets nothing assigned.
func TestAssignReuseJoinsCategorisedRowWithoutWriting(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	ruled := h.category(t, userA, "Coffee")
	py := h.payee(t, userA, "Blue Bottle Coffee")
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "blue bottle", CategoryID: ruled})
	pyID := vo.MustParseId(py)
	open := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
		PayeeID: &pyID, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
	}
	if err := h.repo.InsertSuggestion(context.Background(), open); err != nil {
		t.Fatal(err)
	}
	ingest(t, h, tap)
	if len(c.calls) != 0 {
		t.Fatalf("an open suggestion covers the row: %+v", c.calls)
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if tx := txOf(t, h, links[0].ID); !idIs(tx.CategoryID, ruled) || tx.PayeeID != nil {
		t.Fatalf("transaction = %+v, want the rule's category and no payee", tx)
	}
	if got := assignRecords(t, h, userA); len(got) != 0 {
		t.Fatalf("records = %+v, want none", got)
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || len(got[0].LinkIDs) != 1 || got[0].LinkIDs[0] != links[0].ID {
		t.Fatalf("suggestions = %+v, want the row joined", got)
	}
}

// With rule suggestions off, a categorised row has nothing left to gain: no
// AI call is made for it.
func TestAssignOnlyMakesNoCallForCategorisedRow(t *testing.T) {
	h, _, _ := suggestSetup(t)
	c := &fakeCompleter{reply: `{"rows":[]}`}
	l := withCountingLimiter(t, h, c, fakeFacts{userA: {language: "en", rulesOff: true}})
	h.mapCard(t, "Apple Card")
	ruled := h.category(t, userA, "Coffee")
	h.payee(t, userA, "Blue Bottle")
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "blue bottle", CategoryID: ruled})
	if res := ingest(t, h, tap); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	if len(c.calls) != 0 || l.reserve[imports.RateScopeSuggest] != 0 {
		t.Fatalf("calls = %d, reservations = %v", len(c.calls), l.reserve)
	}
}

// The AI's values count like a rule's write: apply-rule replaces them without
// "include edited".
func TestAssignMovesAppliedSnapshot(t *testing.T) {
	h, c, _ := suggestSetup(t)
	cat := h.category(t, userA, "Coffee")
	other := h.category(t, userA, "Food")
	_, links := seedAssigned(t, h, c, cat, "")
	if tx := txOf(t, h, links[0].ID); !idIs(tx.CategoryID, cat) {
		t.Fatalf("assigned = %+v", tx)
	}
	l, _ := h.repo.GetLink(context.Background(), links[0].ID)
	if !idIs(l.AppliedCategoryID, cat) || l.AppliedPayeeID != nil || l.AppliedRuleID != nil {
		t.Fatalf("applied = category %v payee %v rule %v", l.AppliedCategoryID, l.AppliedPayeeID, l.AppliedRuleID)
	}
	uA := vo.MustParseId(userA)
	preview, err := h.svc.PreviewRule(context.Background(), uA, model.PreviewImportRuleRequest{ImportRuleSpec: model.ImportRuleSpec{
		Action: model.ImportRuleActionClassify, MatchField: model.ImportRuleMatchFieldExternalPayee, MatchType: model.ImportRuleMatchTypeContains,
		MatchValue: "blue bottle", CategoryId: &other,
	}, Scope: model.ImportRuleScopeAll})
	if err != nil || preview.Changes != 1 || preview.AlreadyEdited != 0 {
		t.Fatalf("preview = %+v, %v", preview, err)
	}
	rule := h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "blue bottle", CategoryID: other})
	applied, err := h.svc.ApplyRule(context.Background(), uA, model.ApplyImportRuleRequest{RuleId: rule, Scope: model.ImportRuleScopeAll})
	if err != nil || applied.Updated != 1 || applied.Skipped != 0 {
		t.Fatalf("apply = %+v, %v", applied, err)
	}
	if tx := txOf(t, h, links[0].ID); !idIs(tx.CategoryID, other) {
		t.Fatalf("apply kept the assigned category: %+v", tx)
	}
}

func TestAssignCreatesPayeeOnlyWhenWellKnown(t *testing.T) {
	h, p, c, _ := assignSetup(t)
	groceries := h.category(t, userA, "Groceries")
	coffee := h.category(t, userA, "Coffee")
	c.reply = `{"rows":[` +
		`{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"},` +
		`{"key":"1","matchText":"LUNAS CORNER","merchants":["Lunas Corner Cafe"],"wellKnown":false,"categoryId":"` + coffee + `"}]}`
	syncRows(t, h, p,
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -2).Unix(), "SQ *LUNAS CORNER CAFE"),
	)
	if len(h.payees.created) != 1 || h.payees.created[0] != "Whole Foods" {
		t.Fatalf("payees created = %v, want Whole Foods only", h.payees.created)
	}
	wf := txOf(t, h, bankLinkID(t, h, "a"))
	if !idIs(wf.CategoryID, groceries) || wf.PayeeID == nil {
		t.Fatalf("well-known row = %+v", wf)
	}
	if owners := payeeOwners(t, h, "Whole Foods"); len(owners) != 1 || owners[0] != userA {
		t.Fatalf("payee owners = %v", owners)
	}
	local := txOf(t, h, bankLinkID(t, h, "b"))
	if !idIs(local.CategoryID, coffee) || local.PayeeID != nil {
		t.Fatalf("local shop row = %+v, want a category and no payee", local)
	}
}

// A payee named like the merchant appeared while the AI was answering: the
// write re-reads the payees, every name compared normalized, and reuses it.
func TestAssignReusesPayeeByNormalisedName(t *testing.T) {
	h, p, c, _ := assignSetup(t)
	groceries := h.category(t, userA, "Groceries")
	var existing string
	c.onCall = func() { existing = h.payee(t, userA, "WHOLE FOODS!") }
	c.reply = `{"rows":[{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p, extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"))
	if len(h.payees.created) != 0 {
		t.Fatalf("payees created = %v", h.payees.created)
	}
	if tx := txOf(t, h, bankLinkID(t, h, "a")); !idIs(tx.PayeeID, existing) {
		t.Fatalf("transaction = %+v, want the existing payee %s", tx, existing)
	}
}

func TestAssignArchivedPayeeMatchMeansNoPayee(t *testing.T) {
	h, p, c, _ := assignSetup(t)
	groceries := h.category(t, userA, "Groceries")
	h.archivedPayee(t, userA, "Whole Foods")
	c.reply = `{"rows":[{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p, extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"))
	if len(h.payees.created) != 0 {
		t.Fatalf("payees created = %v", h.payees.created)
	}
	if tx := txOf(t, h, bankLinkID(t, h, "a")); !idIs(tx.CategoryID, groceries) || tx.PayeeID != nil {
		t.Fatalf("transaction = %+v, want the category only", tx)
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].PayeeID != nil || got[0].PayeeName != nil {
		t.Fatalf("rule suggestions = %+v, want no payee", got)
	}
}

func TestAssignOnePayeePerMerchantPerRun(t *testing.T) {
	h, p, c, _ := assignSetup(t)
	groceries := h.category(t, userA, "Groceries")
	c.reply = `{"rows":[` +
		`{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"},` +
		`{"key":"1","matchText":"WHOLEFDS","merchants":["WHOLE FOODS"],"wellKnown":true,"categoryId":"` + groceries + `"},` +
		`{"key":"2","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true}]}`
	syncRows(t, h, p,
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -2).Unix(), "WHOLEFDS MKT 555"),
		extTx("ACT-1", "c", "-7.00", now.AddDate(0, 0, -3).Unix(), "WHOLEFDS #3"),
	)
	if len(h.payees.created) != 1 {
		t.Fatalf("payees created = %v, want one", h.payees.created)
	}
	first := txOf(t, h, bankLinkID(t, h, "a")).PayeeID
	for _, id := range []string{"a", "b", "c"} {
		if tx := txOf(t, h, bankLinkID(t, h, id)); first == nil || !idIs(tx.PayeeID, first.String()) {
			t.Fatalf("row %s = %+v, want payee %v", id, tx, first)
		}
	}
	// the rule suggestion carries the payee the run created, not its name
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || !idIs(got[0].PayeeID, first.String()) || got[0].PayeeName != nil || len(got[0].LinkIDs) != 3 {
		t.Fatalf("rule suggestions = %+v", got)
	}
}

func TestAssignOffWritesNothing(t *testing.T) {
	h, p, c, facts := assignSetup(t)
	facts[userA] = ownerFact{language: "en", fillOff: true}
	groceries := h.category(t, userA, "Groceries")
	c.reply = `{"rows":[{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p, extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"))
	if tx := txOf(t, h, bankLinkID(t, h, "a")); tx.CategoryID != nil || tx.PayeeID != nil {
		t.Fatalf("transaction = %+v, want it untouched", tx)
	}
	if len(h.payees.created) != 0 || len(h.txns.updated) != 0 || len(assignRecords(t, h, userA)) != 0 {
		t.Fatalf("payees = %v, updates = %d, records = %+v", h.payees.created, len(h.txns.updated), assignRecords(t, h, userA))
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || !idIs(got[0].CategoryID, groceries) {
		t.Fatalf("rule suggestions = %+v", got)
	}
}

func TestAssignSharedAccountGoesToOwner(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.accounts.shared = true
	if _, err := h.svc.LinkAccount(context.Background(), vo.MustParseId(userA), model.LinkImportAccountRequest{SourceId: source, ExternalAccountId: "Apple Card", AccountId: acctB}); err != nil {
		t.Fatal(err)
	}
	h.category(t, userA, "Groceries")
	lebensmittel := h.category(t, userB, "Lebensmittel")
	c.reply = `{"rows":[{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + lebensmittel + `"}]}`
	if res := ingest(t, h, pushWithPayee("WHOLEFDS MKT 10234", "evt-2")); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("status = %s", res.Status)
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	tx := txOf(t, h, links[0].ID)
	if !idIs(tx.CategoryID, lebensmittel) || tx.PayeeID == nil {
		t.Fatalf("transaction = %+v", tx)
	}
	if owners := payeeOwners(t, h, "Whole Foods"); len(owners) != 1 || owners[0] != userB {
		t.Fatalf("payee owners = %v, want the account owner", owners)
	}
	if len(h.txns.updatedBy) != 1 || h.txns.updatedBy[0].String() != userB {
		t.Fatalf("updated by = %v, want the account owner", h.txns.updatedBy)
	}
	if got := assignRecords(t, h, userB); len(got) != 1 || got[0] != links[0].ID {
		t.Fatalf("owner records = %+v", got)
	}
	if got := assignRecords(t, h, userA); len(got) != 0 {
		t.Fatalf("importer records = %+v", got)
	}
}

// Edits made while the AI was answering win: a row given a category by hand
// is left alone, payee included, and no payee is created for it.
func TestAssignSkipsTransactionEditedMeanwhile(t *testing.T) {
	h, p, c, _ := assignSetup(t)
	groceries := h.category(t, userA, "Groceries")
	coffee := h.category(t, userA, "Coffee")
	food := h.category(t, userA, "Food")
	mine := h.payee(t, userA, "My Market")
	c.onCall = func() {
		a := txOf(t, h, bankLinkID(t, h, "a"))
		h.setTx(t, &a.ID, "category_id", food)
		h.setTx(t, &a.ID, "payee_id", mine)
		b := txOf(t, h, bankLinkID(t, h, "b"))
		h.setTx(t, &b.ID, "category_id", food)
	}
	c.reply = `{"rows":[` +
		`{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"},` +
		`{"key":"1","matchText":"STARBUCKS","merchants":["Starbucks"],"wellKnown":true,"categoryId":"` + coffee + `"}]}`
	syncRows(t, h, p,
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -2).Unix(), "STARBUCKS 0042"),
	)
	if a := txOf(t, h, bankLinkID(t, h, "a")); !idIs(a.CategoryID, food) || !idIs(a.PayeeID, mine) {
		t.Fatalf("row edited in full = %+v", a)
	}
	if b := txOf(t, h, bankLinkID(t, h, "b")); !idIs(b.CategoryID, food) || b.PayeeID != nil {
		t.Fatalf("row with its category set = %+v, want the hand category and no payee", b)
	}
	if len(h.payees.created) != 0 {
		t.Fatalf("payees created = %v, want none", h.payees.created)
	}
	if got := assignRecords(t, h, userA); len(got) != 0 {
		t.Fatalf("records = %+v, want none", got)
	}
}

// A payee the payee feature refuses skips that row with a WARN that names no
// payee; the other rows are still assigned, and the rule suggestion keeps the
// name for the user to save.
func TestAssignPayeeFailureSkipsOnlyThatRow(t *testing.T) {
	h, p, c, _ := assignSetup(t)
	groceries := h.category(t, userA, "Groceries")
	coffee := h.category(t, userA, "Coffee")
	h.payees.fail = errors.New("refused Whole Foods")
	c.reply = `{"rows":[` +
		`{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"},` +
		`{"key":"1","matchText":"CORNER SHOP","merchants":["Corner Shop"],"categoryId":"` + coffee + `"}]}`
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)
	syncRows(t, h, p,
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -2).Unix(), "CORNER SHOP"),
	)
	if a := txOf(t, h, bankLinkID(t, h, "a")); a.CategoryID != nil || a.PayeeID != nil {
		t.Fatalf("failed row = %+v, want it untouched", a)
	}
	if b := txOf(t, h, bankLinkID(t, h, "b")); !idIs(b.CategoryID, coffee) {
		t.Fatalf("other row = %+v", b)
	}
	out := buf.String()
	if !strings.Contains(out, "import assign row skipped") || !strings.Contains(out, "link_id="+bankLinkID(t, h, "a").String()) || strings.Contains(out, "Whole Foods") {
		t.Fatalf("log = %s", out)
	}
	var wf *model.ImportSuggestion
	for _, s := range openSuggestions(t, h, userA) {
		if strings.EqualFold(s.MatchText, "WHOLEFDS") {
			wf = &s
		}
	}
	if wf == nil || wf.PayeeID != nil || wf.PayeeName == nil || *wf.PayeeName != "Whole Foods" {
		t.Fatalf("rule suggestion = %+v", wf)
	}
}

// A row whose write fails after it created the merchant's payee rolls back
// to its own savepoint, payee included: the next row of that merchant creates
// it again, and only one is left.
func TestAssignFailedRowRollsBackItsPayee(t *testing.T) {
	h, p, c, _ := assignSetup(t)
	groceries := h.category(t, userA, "Groceries")
	h.txns.failUpdateAt = 1
	c.reply = `{"rows":[` +
		`{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"},` +
		`{"key":"1","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p,
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -2).Unix(), "WHOLEFDS MKT 555"),
	)
	if owners := payeeOwners(t, h, "Whole Foods"); len(owners) != 1 {
		t.Fatalf("payees named Whole Foods = %v, want one", owners)
	}
	if a := txOf(t, h, bankLinkID(t, h, "a")); a.CategoryID != nil || a.PayeeID != nil {
		t.Fatalf("failed row = %+v, want it untouched", a)
	}
	b := txOf(t, h, bankLinkID(t, h, "b"))
	if !idIs(b.CategoryID, groceries) || b.PayeeID == nil {
		t.Fatalf("second row = %+v", b)
	}
	if got := assignRecords(t, h, userA); len(got) != 1 || got[0] != bankLinkID(t, h, "b") {
		t.Fatalf("records = %+v, want only the second row", got)
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || !idIs(got[0].PayeeID, b.PayeeID.String()) {
		t.Fatalf("rule suggestions = %+v", got)
	}
}

// Rows the reuse step joins to an open suggestion get its values without an
// AI call, only for the fields they lack.
func TestAssignFromOpenSuggestionOnReuse(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	ruled := h.payee(t, userA, "Blue Bottle Coffee")
	// the row arrives with its payee set, so only the category is missing
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "blue bottle", PayeeID: ruled})
	catID, ruledID := vo.MustParseId(cat), vo.MustParseId(ruled)
	open := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
		CategoryID: &catID, PayeeID: &ruledID, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
	}
	if err := h.repo.InsertSuggestion(context.Background(), open); err != nil {
		t.Fatal(err)
	}
	ingest(t, h, tap)
	if len(c.calls) != 0 {
		t.Fatalf("an open suggestion covers the row: %+v", c.calls)
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if tx := txOf(t, h, links[0].ID); !idIs(tx.CategoryID, cat) || !idIs(tx.PayeeID, ruled) {
		t.Fatalf("transaction = %+v, want the suggestion's category and the payee kept", tx)
	}
	if got := assignRecords(t, h, userA); len(got) != 1 || got[0] != links[0].ID {
		t.Fatalf("records = %+v, want the row", got)
	}
}

// ClearSuggestions (AI turned off) deletes rule suggestions, never the
// record of what was assigned.
func TestClearSuggestionsKeepsAssignedLinks(t *testing.T) {
	h, c, _ := suggestSetup(t)
	cat := h.category(t, userA, "Coffee")
	_, links := seedAssigned(t, h, c, cat, "")
	if err := h.svc.ClearSuggestions(context.Background(), vo.MustParseId(userA)); err != nil {
		t.Fatal(err)
	}
	if got := openSuggestions(t, h, userA); len(got) != 0 {
		t.Fatalf("rule suggestions = %+v", got)
	}
	if got := assignRecords(t, h, userA); len(got) != 1 || got[0] != links[0].ID {
		t.Fatalf("records = %+v, want the assigned row", got)
	}
}

func TestRuleSuggestionCarriesPayeeName(t *testing.T) {
	h, p, c, facts := assignSetup(t)
	facts[userA] = ownerFact{language: "en", fillOff: true}
	groceries := h.category(t, userA, "Groceries")
	c.reply = `{"rows":[{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p, extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"))
	if len(h.payees.created) != 0 {
		t.Fatalf("payees created = %v, want none before the rule is saved", h.payees.created)
	}
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || got[0].PayeeID != nil || got[0].PayeeName == nil || *got[0].PayeeName != "Whole Foods" || !idIs(got[0].CategoryID, groceries) {
		t.Fatalf("rule suggestions = %+v", got)
	}
	items := suggestionList(t, h, userA)
	if len(items) != 1 || items[0].PayeeName != "Whole Foods" || items[0].PayeeId != "" || len(items[0].Transactions) != 1 {
		t.Fatalf("list = %+v", items)
	}
}

// A well-known merchant with no fitting category and no payee still gets a
// rule suggestion: the new payee alone.
func TestRuleSuggestionPayeeNameAlone(t *testing.T) {
	h, p, c, facts := assignSetup(t)
	facts[userA] = ownerFact{language: "en", fillOff: true}
	c.reply = `{"rows":[{"key":"0","matchText":"UBER","merchants":["Uber"],"wellKnown":true}]}`
	syncRows(t, h, p, extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "UBER *TRIP 1234"))
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d: a payee-less row may get a new payee even with no payees", len(c.calls))
	}
	got := openSuggestions(t, h, userA)
	if len(got) != 1 || got[0].CategoryID != nil || got[0].PayeeName == nil || *got[0].PayeeName != "Uber" {
		t.Fatalf("rule suggestions = %+v", got)
	}
}

func TestRuleSuggestionPayeeNameResolvesToExistingPayee(t *testing.T) {
	h, p, c, facts := assignSetup(t)
	facts[userA] = ownerFact{language: "en", fillOff: true}
	groceries := h.category(t, userA, "Groceries")
	c.reply = `{"rows":[{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p, extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"))

	byHand := h.payee(t, userA, "WHOLE FOODS")
	items := suggestionList(t, h, userA)
	if len(items) != 1 || items[0].PayeeId != byHand || items[0].PayeeName != "" {
		t.Fatalf("list = %+v, want the payee made by hand", items)
	}

	// with assignment on, a later row joins the suggestion and gets that payee
	facts[userA] = ownerFact{language: "en"}
	syncRows(t, h, p, extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 555"))
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d, want the open suggestion reused", len(c.calls))
	}
	if tx := txOf(t, h, bankLinkID(t, h, "b")); !idIs(tx.PayeeID, byHand) || !idIs(tx.CategoryID, groceries) {
		t.Fatalf("joined row = %+v", tx)
	}
	if len(h.payees.created) != 0 {
		t.Fatalf("payees created = %v", h.payees.created)
	}
}

// With assignment on, a row joining an open suggestion whose new payee does
// not exist yet gets it created, once.
func TestAssignFromOpenSuggestionCreatesItsPayee(t *testing.T) {
	h, p, c, facts := assignSetup(t)
	facts[userA] = ownerFact{language: "en", fillOff: true}
	groceries := h.category(t, userA, "Groceries")
	c.reply = `{"rows":[{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p, extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"))

	facts[userA] = ownerFact{language: "en"}
	syncRows(t, h, p,
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 555"),
		extTx("ACT-1", "c", "-7.00", now.AddDate(0, 0, -2).Unix(), "WHOLEFDS MKT 777"),
	)
	if len(c.calls) != 1 || len(h.payees.created) != 1 || h.payees.created[0] != "Whole Foods" {
		t.Fatalf("calls = %d, payees created = %v", len(c.calls), h.payees.created)
	}
	b, cc := txOf(t, h, bankLinkID(t, h, "b")), txOf(t, h, bankLinkID(t, h, "c"))
	if b.PayeeID == nil || !idIs(cc.PayeeID, b.PayeeID.String()) || !idIs(b.CategoryID, groceries) {
		t.Fatalf("joined rows = %+v, %+v", b, cc)
	}
	// the stored suggestion keeps its name and now reads as the new payee
	if items := suggestionList(t, h, userA); len(items) != 1 || items[0].PayeeId != b.PayeeID.String() || items[0].PayeeName != "" {
		t.Fatalf("list = %+v", items)
	}
}

func TestRuleSuggestionAgreesOnPayeeName(t *testing.T) {
	h, p, c, facts := assignSetup(t)
	facts[userA] = ownerFact{language: "en", fillOff: true}
	groceries := h.category(t, userA, "Groceries")
	c.reply = `{"rows":[{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p, extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"))
	link := bankLinkID(t, h, "a")
	tx := txOf(t, h, link)
	// the row carries the suggestion's values, its payee named like the
	// suggestion's new payee, and is on record as assigned
	wf := h.payee(t, userA, "whole foods")
	h.setTx(t, &tx.ID, "category_id", groceries)
	h.setTx(t, &tx.ID, "payee_id", wf)
	markAssigned(t, h, link)
	if items := suggestionList(t, h, userA); len(items) != 1 || len(items[0].Transactions) != 1 {
		t.Fatalf("list = %+v, want the agreeing row kept", items)
	}

	other := h.payee(t, userA, "Corner Market")
	h.setTx(t, &tx.ID, "payee_id", other)
	if items := suggestionList(t, h, userA); len(items) != 0 {
		t.Fatalf("list = %+v, want the disagreeing row gone", items)
	}
}

func TestRuleSuggestionsStayListedForAssignedRows(t *testing.T) {
	h, p, c, _ := assignSetup(t)
	groceries := h.category(t, userA, "Groceries")
	c.reply = `{"rows":[` +
		`{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"},` +
		`{"key":"1","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p,
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -2).Unix(), "WHOLEFDS MKT 555"),
	)
	a := txOf(t, h, bankLinkID(t, h, "a"))
	if a.PayeeID == nil || !idIs(a.CategoryID, groceries) {
		t.Fatalf("assigned = %+v", a)
	}
	items := suggestionList(t, h, userA)
	if len(items) != 1 || items[0].PayeeId != a.PayeeID.String() || items[0].PayeeName != "" || items[0].CategoryId != groceries || len(items[0].Transactions) != 2 {
		t.Fatalf("list = %+v", items)
	}
}

// lockOrderRepo records the transaction row locks and the link writes, in order.
type lockOrderRepo struct {
	imports.Repository
	events []string
}

func (r *lockOrderRepo) LockTransactionRow(ctx context.Context, id vo.Id) error {
	r.events = append(r.events, "lock "+id.String())
	return r.Repository.LockTransactionRow(ctx, id)
}

func (r *lockOrderRepo) UpdateLink(ctx context.Context, l *model.ImportTransactionLink) error {
	r.events = append(r.events, "write")
	return r.Repository.UpdateLink(ctx, l)
}

// Every row of a run is locked, in id order, before the first write: taking
// them in the run's own order while holding earlier ones could deadlock with
// another writer holding several of the same rows (PostgreSQL).
func TestAssignLocksAllRowsInIdOrderBeforeWriting(t *testing.T) {
	h, p, c, facts := assignSetup(t)
	rec := &lockOrderRepo{Repository: h.repo}
	h.withRepo(rec)
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	h.wireSuggest(c, facts)
	groceries := h.category(t, userA, "Groceries")
	c.reply = `{"rows":[` +
		`{"key":"0","matchText":"WHOLEFDS","categoryId":"` + groceries + `"},` +
		`{"key":"1","matchText":"WHOLEFDS","categoryId":"` + groceries + `"},` +
		`{"key":"2","matchText":"WHOLEFDS","categoryId":"` + groceries + `"}]}`
	// the job takes the newest row first: the reverse of the order the rows were created in
	syncRows(t, h, p,
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -3).Unix(), "WHOLEFDS MKT 10234"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -2).Unix(), "WHOLEFDS MKT 555"),
		extTx("ACT-1", "c", "-7.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS #3"),
	)
	var want []string
	for _, id := range []string{"a", "b", "c"} {
		tx := txOf(t, h, bankLinkID(t, h, id))
		if !idIs(tx.CategoryID, groceries) {
			t.Fatalf("row %s = %+v, want it filled", id, tx)
		}
		want = append(want, "lock "+tx.ID.String())
	}
	sort.Strings(want)
	first := slices.Index(rec.events, "write")
	// each row locks again on its own (a no-op by then)
	if first < len(want) || !slices.Equal(rec.events[:len(want)], want) {
		t.Fatalf("events = %v, want the locks %v before the first write", rec.events, want)
	}
}

func seedOpenSuggestion(t *testing.T, h *harness, categoryID, payeeID string) *model.ImportSuggestion {
	t.Helper()
	s := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
		Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
	}
	if categoryID != "" {
		id := vo.MustParseId(categoryID)
		s.CategoryID = &id
	}
	if payeeID != "" {
		id := vo.MustParseId(payeeID)
		s.PayeeID = &id
	}
	if err := h.repo.InsertSuggestion(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	return s
}

// With assignment on, an open suggestion that sets only the payee does not
// cover a row with no category either: the row goes to the AI for its
// category, and still joins that suggestion afterwards.
func TestAssignPayeeOnlyOpenSuggestionSendsUncategorisedRowToAI(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	open := seedOpenSuggestion(t, h, "", h.payee(t, userA, "Some Cafe"))
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	ingest(t, h, tap)
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d, want the row sent to the AI", len(c.calls))
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if tx := txOf(t, h, links[0].ID); !idIs(tx.CategoryID, cat) {
		t.Fatalf("transaction = %+v, want the AI's category", tx)
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].ID != open.ID || !slices.Contains(got[0].LinkIDs, links[0].ID) {
		t.Fatalf("rule suggestions = %+v, want the row joined to the open one", got)
	}
}

// The symmetric case: a category-only open suggestion leaves a well-known
// merchant's row without the payee the AI would create for it.
func TestAssignCategoryOnlyOpenSuggestionSendsPayeelessRowToAI(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	seedOpenSuggestion(t, h, cat, "")
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"wellKnown":true,"categoryId":"` + cat + `"}]}`
	ingest(t, h, tap)
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d, want the row sent to the AI", len(c.calls))
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	tx := txOf(t, h, links[0].ID)
	if !idIs(tx.CategoryID, cat) || tx.PayeeID == nil || len(h.payees.created) != 1 || h.payees.created[0] != "Blue Bottle" {
		t.Fatalf("transaction = %+v, payees created = %v", tx, h.payees.created)
	}
}

// With assignment off, a suggestion that fills one missing field still
// covers the row, as before.
func TestSuggestPartialOpenSuggestionCoversWithAssignmentOff(t *testing.T) {
	h, c, facts := suggestSetup(t)
	facts[userA] = ownerFact{language: "en", fillOff: true}
	h.mapCard(t, "Apple Card")
	open := seedOpenSuggestion(t, h, "", h.payee(t, userA, "Some Cafe"))
	h.category(t, userA, "Coffee")
	ingest(t, h, tap)
	if len(c.calls) != 0 {
		t.Fatalf("calls = %d, want the row covered", len(c.calls))
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].ID != open.ID || len(got[0].LinkIDs) != 1 {
		t.Fatalf("rule suggestions = %+v", got)
	}
}

// A well-known merchant the owner may already have a payee for (fuzzy
// candidates) gets a new payee only once the step 2 decision has answered
// "none" at or above the threshold: a failed, unusable, missing or unsure
// answer must not create "Blue Bottle" next to "Blue Bottle Coffee". The row
// still gets step 1's category.
func TestAssignNewPayeeOnlyWhenStepTwoPickedNone(t *testing.T) {
	step1 := `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"wellKnown":true,"categoryId":"%s"}]}`
	for _, tc := range []struct {
		name, step2 string
		created     bool
	}{
		{"decision_failed", `not json`, false},
		{"pick_not_a_candidate", `{"rows":[{"key":"0","choice":"p9"}]}`, false},
		{"answer_missing", `{"rows":[]}`, false},
		{"none_low_confidence", `{"rows":[{"key":"0","choice":"none","confidence":0.4}]}`, false},
		{"pick_low_confidence", `{"rows":[{"key":"0","choice":"p1","confidence":0.4}]}`, false},
		{"none", `{"rows":[{"key":"0","choice":"none","confidence":0.5}]}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, c, _ := suggestSetup(t)
			h.mapCard(t, "Apple Card")
			cat := h.category(t, userA, "Cafes")
			h.payee(t, userA, "Blue Bottle Coffee")
			c.replies = []string{strings.Replace(step1, "%s", cat, 1), tc.step2}
			ingest(t, h, tap)
			if len(c.calls) != 2 || c.calls[1].schema != "decision" {
				t.Fatalf("calls = %+v, want step 1 and a step 2 decision", c.calls)
			}
			links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
			tx := txOf(t, h, links[0].ID)
			if !idIs(tx.CategoryID, cat) {
				t.Fatalf("transaction = %+v, want step 1's category", tx)
			}
			if got := len(h.payees.created) == 1 && h.payees.created[0] == "Blue Bottle"; got != tc.created || (tx.PayeeID != nil) != tc.created {
				t.Fatalf("payees created = %v, transaction payee = %v, want created = %v", h.payees.created, tx.PayeeID, tc.created)
			}
			if !tc.created {
				if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].PayeeID != nil || got[0].PayeeName != nil {
					t.Fatalf("rule suggestions = %+v, want no payee", got)
				}
			}
		})
	}
}

// Without a decision model step 2 is never asked: a row with candidates gets
// its category and no new payee, while a row with no candidates still gets
// the well-known merchant's new payee (it never needed step 2).
func TestAssignNewPayeeWithoutDecider(t *testing.T) {
	step1 := `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"wellKnown":true,"categoryId":"%s"}]}`
	for _, tc := range []struct {
		name       string
		candidates bool
	}{
		{"with_candidates", true},
		{"no_candidates", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, c, _ := suggestSetup(t)
			h.svc.SetDecider(nil)
			h.mapCard(t, "Apple Card")
			cat := h.category(t, userA, "Cafes")
			if tc.candidates {
				h.payee(t, userA, "Blue Bottle Coffee")
			}
			c.reply = strings.Replace(step1, "%s", cat, 1)
			ingest(t, h, tap)
			if len(c.calls) != 1 {
				t.Fatalf("calls = %d, want step 1 only", len(c.calls))
			}
			links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
			tx := txOf(t, h, links[0].ID)
			if !idIs(tx.CategoryID, cat) {
				t.Fatalf("transaction = %+v, want step 1's category", tx)
			}
			created := !tc.candidates
			if got := len(h.payees.created) == 1 && h.payees.created[0] == "Blue Bottle"; got != created || (tx.PayeeID != nil) != created {
				t.Fatalf("payees created = %v, transaction payee = %v, want created = %v", h.payees.created, tx.PayeeID, created)
			}
		})
	}
}

// onLockRepo runs onLock once, at the first transaction row lock: something
// the owner did while the job waited for that lock.
type onLockRepo struct {
	imports.Repository
	onLock func()
}

func (r *onLockRepo) LockTransactionRow(ctx context.Context, id vo.Id) error {
	if f := r.onLock; f != nil {
		r.onLock = nil
		f()
	}
	return r.Repository.LockTransactionRow(ctx, id)
}

func archiveNamed(list []model.ImportNamed, id string) {
	for i := range list {
		if list[i].ID == id {
			list[i].Archived = true
		}
	}
}

// A category or payee archived while the job waited for the row locks is not
// written, and a new-payee name an archived payee took meanwhile is not created.
func TestAssignRereadsVocabularyAfterTheRowLocks(t *testing.T) {
	owner := vo.MustParseId(userA)
	for _, tc := range []struct {
		name         string
		existing     bool
		archive      func(h *harness, cat, payee string)
		wantCategory bool
		wantPayee    bool
	}{
		{name: "category_archived", archive: func(h *harness, cat, _ string) { archiveNamed(h.entities.categories[owner], cat) }, wantPayee: true},
		{name: "payee_archived", existing: true, archive: func(h *harness, _, payee string) { archiveNamed(h.entities.payees[owner], payee) }, wantCategory: true},
		{name: "new_payee_name_taken_by_archived", archive: func(h *harness, _, _ string) {
			h.entities.payees[owner] = append(h.entities.payees[owner], model.ImportNamed{ID: vo.NewId().String(), Name: "Blue Bottle", OwnerID: userA, Archived: true})
		}, wantCategory: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, c, facts := suggestSetup(t)
			rec := &onLockRepo{Repository: h.repo}
			h.withRepo(rec)
			h.wireSuggest(c, facts)
			h.mapCard(t, "Apple Card")
			cat := h.category(t, userA, "Cafes")
			var payee string
			if tc.existing {
				payee = h.payee(t, userA, "Blue Bottle")
			}
			rec.onLock = func() { tc.archive(h, cat, payee) }
			c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"wellKnown":true,"categoryId":"` + cat + `"}]}`
			ingest(t, h, tap)
			links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
			tx := txOf(t, h, links[0].ID)
			if (tx.CategoryID != nil) != tc.wantCategory || (tx.PayeeID != nil) != tc.wantPayee {
				t.Fatalf("transaction = %+v (payees created %v), want category %v, payee %v", tx, h.payees.created, tc.wantCategory, tc.wantPayee)
			}
			if tc.wantCategory && !idIs(tx.CategoryID, cat) {
				t.Fatalf("category = %v", tx.CategoryID)
			}
			if !tc.wantPayee && len(h.payees.created) != 0 {
				t.Fatalf("payees created = %v", h.payees.created)
			}
		})
	}
}

// A payee of the new name created by someone else while the row was being
// written: the refused create reuses it, or, when that payee is archived,
// the row still gets its category, without a payee.
func TestAssignPayeeNameTakenMeanwhile(t *testing.T) {
	for _, tc := range []struct {
		raced     string
		wantPayee bool
	}{{"active", true}, {"archived", false}} {
		t.Run(tc.raced, func(t *testing.T) {
			h, c, _ := suggestSetup(t)
			h.mapCard(t, "Apple Card")
			cat := h.category(t, userA, "Cafes")
			h.payees.raced = tc.raced
			c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"wellKnown":true,"categoryId":"` + cat + `"}]}`
			ingest(t, h, tap)
			links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
			tx := txOf(t, h, links[0].ID)
			want := ""
			if tc.wantPayee {
				want = h.payees.racedID
			}
			if !idIs(tx.CategoryID, cat) || !idIs(tx.PayeeID, want) {
				t.Fatalf("transaction = %+v, want category %s and payee %q", tx, cat, want)
			}
			if got := assignRecords(t, h, userA); len(got) != 1 || got[0] != links[0].ID {
				t.Fatalf("records = %+v", got)
			}
		})
	}
}

// suggestionLockRepo records the suggestion locks and the transaction row
// locks, in order, and can drop a suggestion as the job locks it.
type suggestionLockRepo struct {
	imports.Repository
	events []string
	onLock func(ctx context.Context, id vo.Id)
}

func (r *suggestionLockRepo) LockSuggestion(ctx context.Context, id vo.Id) (*model.ImportSuggestion, error) {
	r.events = append(r.events, "suggestion "+id.String())
	if f := r.onLock; f != nil {
		r.onLock = nil
		f(ctx, id)
	}
	return r.Repository.LockSuggestion(ctx, id)
}

func (r *suggestionLockRepo) LockTransactionRow(ctx context.Context, id vo.Id) error {
	r.events = append(r.events, "transaction")
	return r.Repository.LockTransactionRow(ctx, id)
}

// lockedBeforeRows: the suggestion was locked before the first transaction
// row, the order accept-suggestion takes them in (PostgreSQL deadlock).
func lockedBeforeRows(t *testing.T, events []string, suggestion vo.Id) {
	t.Helper()
	at := slices.Index(events, "suggestion "+suggestion.String())
	first := slices.Index(events, "transaction")
	if at < 0 || first < 0 || at > first {
		t.Fatalf("events = %v, want suggestion %s locked before the first transaction row", events, suggestion)
	}
}

// The reuse step locks the open suggestion it joins before it writes the
// joined rows.
func TestAssignReuseLocksSuggestionBeforeRows(t *testing.T) {
	h, p, c, facts := assignSetup(t)
	facts[userA] = ownerFact{language: "en", fillOff: true}
	groceries := h.category(t, userA, "Groceries")
	c.reply = `{"rows":[{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p, extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"))
	open := openSuggestions(t, h, userA)
	if len(open) != 1 {
		t.Fatalf("rule suggestions = %+v", open)
	}

	rec := &suggestionLockRepo{Repository: h.repo}
	h.withRepo(rec)
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	facts[userA] = ownerFact{language: "en"}
	h.wireSuggest(c, facts)
	syncRows(t, h, p, extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 555"))
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d, want the open suggestion reused", len(c.calls))
	}
	if tx := txOf(t, h, bankLinkID(t, h, "b")); !idIs(tx.CategoryID, groceries) {
		t.Fatalf("joined row = %+v", tx)
	}
	lockedBeforeRows(t, rec.events, open[0].ID)
}

// A suggestion gone by the time the reuse step locks it covers nothing: its
// row goes to the AI, and nothing is written from it.
func TestAssignReuseSuggestionGoneAtLock(t *testing.T) {
	h, p, c, facts := assignSetup(t)
	facts[userA] = ownerFact{language: "en", fillOff: true}
	groceries := h.category(t, userA, "Groceries")
	c.reply = `{"rows":[{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p, extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"))

	rec := &suggestionLockRepo{Repository: h.repo}
	rec.onLock = func(ctx context.Context, id vo.Id) {
		if err := h.repo.DeleteSuggestion(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	h.withRepo(rec)
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	facts[userA] = ownerFact{language: "en"}
	h.wireSuggest(c, facts)
	c.reply = `{"rows":[{"key":"0","matchText":"WHOLEFDS","categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p, extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 555"))
	if len(c.calls) != 2 {
		t.Fatalf("calls = %d, want the row sent to the AI", len(c.calls))
	}
	if tx := txOf(t, h, bankLinkID(t, h, "b")); !idIs(tx.CategoryID, groceries) || tx.PayeeID != nil {
		t.Fatalf("row = %+v, want the AI's category and no payee from the gone suggestion", tx)
	}
}

// After the AI call, the open suggestions the rows may join are locked before
// the first row is written.
func TestAssignAfterAILocksSuggestionBeforeRows(t *testing.T) {
	h, c, facts := suggestSetup(t)
	rec := &suggestionLockRepo{Repository: h.repo}
	h.withRepo(rec)
	h.wireSuggest(c, facts)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	open := seedOpenSuggestion(t, h, "", h.payee(t, userA, "Some Cafe"))
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cat + `"}]}`
	ingest(t, h, tap)
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d, want the row sent to the AI", len(c.calls))
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].ID != open.ID || !slices.Contains(got[0].LinkIDs, links[0].ID) {
		t.Fatalf("rule suggestions = %+v, want the row joined to the open one", got)
	}
	lockedBeforeRows(t, rec.events, open.ID)
}

// A new-payee name agrees with a row whose payee carries that name, even when
// two active payees do and the name reads as the other one.
func TestRuleSuggestionAgreesOnPayeeNameWithTwoSuchPayees(t *testing.T) {
	h, p, c, facts := assignSetup(t)
	facts[userA] = ownerFact{language: "en", fillOff: true}
	groceries := h.category(t, userA, "Groceries")
	c.reply = `{"rows":[{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p, extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"))
	link := bankLinkID(t, h, "a")
	tx := txOf(t, h, link)
	first := h.payee(t, userA, "Whole Foods")
	second := h.payee(t, userA, "WHOLE FOODS")
	h.setTx(t, &tx.ID, "category_id", groceries)
	h.setTx(t, &tx.ID, "payee_id", second)
	markAssigned(t, h, link)
	if items := suggestionList(t, h, userA); len(items) != 1 || items[0].PayeeId != first || len(items[0].Transactions) != 1 {
		t.Fatalf("list = %+v, want the agreeing row kept", items)
	}
}

// A reuse row the open suggestion could only half fill, its category archived
// while the job waited for the row lock, is not joined before the AI call: it
// goes to the AI, which finds its category.
func TestAssignReuseHalfFilledRowGoesToAI(t *testing.T) {
	owner := vo.MustParseId(userA)
	h, c, facts := suggestSetup(t)
	rec := &onLockRepo{Repository: h.repo}
	h.withRepo(rec)
	h.wireSuggest(c, facts)
	h.mapCard(t, "Apple Card")
	coffee := h.category(t, userA, "Coffee")
	cafes := h.category(t, userA, "Cafes")
	payee := h.payee(t, userA, "Blue Bottle Coffee")
	seedOpenSuggestion(t, h, coffee, payee)
	rec.onLock = func() { archiveNamed(h.entities.categories[owner], coffee) }
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cafes + `"}]}`
	ingest(t, h, tap)
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d, want the half-filled row sent to the AI", len(c.calls))
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if tx := txOf(t, h, links[0].ID); !idIs(tx.CategoryID, cafes) || !idIs(tx.PayeeID, payee) {
		t.Fatalf("transaction = %+v, want the AI's category and the suggestion's payee", tx)
	}
}

// The same row when the AI call fails: it carries the payee the reuse wrote,
// so it joins the open suggestion after all.
func TestAssignReuseHalfFilledRowRejoinsWhenTheAIFails(t *testing.T) {
	owner := vo.MustParseId(userA)
	h, c, facts := suggestSetup(t)
	rec := &onLockRepo{Repository: h.repo}
	h.withRepo(rec)
	h.wireSuggest(c, facts)
	h.mapCard(t, "Apple Card")
	coffee := h.category(t, userA, "Coffee")
	payee := h.payee(t, userA, "Blue Bottle Coffee")
	open := seedOpenSuggestion(t, h, coffee, payee)
	rec.onLock = func() { archiveNamed(h.entities.categories[owner], coffee) }
	c.err = errors.New("provider down")
	ingest(t, h, tap)
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d, want the half-filled row sent to the AI", len(c.calls))
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if tx := txOf(t, h, links[0].ID); tx.CategoryID != nil || !idIs(tx.PayeeID, payee) {
		t.Fatalf("transaction = %+v, want only the suggestion's payee", tx)
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].ID != open.ID || !slices.Contains(got[0].LinkIDs, links[0].ID) {
		t.Fatalf("rule suggestions = %+v, want the row joined to the open one", got)
	}
}

// The reverse half: the suggestion's payee is archived while the job waits
// for the row lock, so the reuse writes only its category and the row goes to
// the AI, whose payee then fills the payee the reuse left empty.
func TestAssignReuseCategoryOnlyRowGetsTheAIsPayee(t *testing.T) {
	owner := vo.MustParseId(userA)
	h, c, facts := suggestSetup(t)
	rec := &onLockRepo{Repository: h.repo}
	h.withRepo(rec)
	h.wireSuggest(c, facts)
	h.mapCard(t, "Apple Card")
	coffee := h.category(t, userA, "Coffee")
	cafes := h.category(t, userA, "Cafes")
	archived := h.payee(t, userA, "Blue Bottle Coffee")
	aiPayee := h.payee(t, userA, "Blue Bottle")
	seedOpenSuggestion(t, h, coffee, archived)
	rec.onLock = func() { archiveNamed(h.entities.payees[owner], archived) }
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","categoryId":"` + cafes + `","merchants":["Blue Bottle"],"payeeId":"` + aiPayee + `"}]}`
	ingest(t, h, tap)
	if len(c.calls) == 0 {
		t.Fatal("want the half-filled row sent to the AI")
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if tx := txOf(t, h, links[0].ID); !idIs(tx.CategoryID, coffee) || !idIs(tx.PayeeID, aiPayee) {
		t.Fatalf("transaction = %+v, want the suggestion's category and the AI's payee", tx)
	}
	if got := assignedBy(t, h, links[0].ID); got != model.ImportAssignedByAI {
		t.Fatalf("assigned by = %q, want ai", got)
	}
	// grouped by what it carries (Coffee), not by the AI's Cafes: it joins the
	// open Coffee suggestion, which agrees with it
	if got := openSuggestions(t, h, userA); len(got) != 1 || !idIs(got[0].CategoryID, coffee) || !slices.Contains(got[0].LinkIDs, links[0].ID) {
		t.Fatalf("rule suggestions = %+v, want the row under the Coffee suggestion", got)
	}
}

// The same half-filled row when the AI call fails: it still carries the open
// suggestion's category, so it joins that suggestion after all.
func TestAssignReuseCategoryOnlyRowRejoinsWhenTheAIFails(t *testing.T) {
	owner := vo.MustParseId(userA)
	h, c, facts := suggestSetup(t)
	rec := &onLockRepo{Repository: h.repo}
	h.withRepo(rec)
	h.wireSuggest(c, facts)
	h.mapCard(t, "Apple Card")
	coffee := h.category(t, userA, "Coffee")
	archived := h.payee(t, userA, "Blue Bottle Coffee")
	open := seedOpenSuggestion(t, h, coffee, archived)
	rec.onLock = func() { archiveNamed(h.entities.payees[owner], archived) }
	c.err = errors.New("provider down")
	ingest(t, h, tap)
	if len(c.calls) == 0 {
		t.Fatal("want the half-filled row sent to the AI")
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if tx := txOf(t, h, links[0].ID); !idIs(tx.CategoryID, coffee) {
		t.Fatalf("transaction = %+v, want the suggestion's category", tx)
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].ID != open.ID || !slices.Contains(got[0].LinkIDs, links[0].ID) {
		t.Fatalf("rule suggestions = %+v, want the row joined to the open one", got)
	}
}

// A row the AI assigned values that disagree with an open suggestion does
// not join it (the list would hide the row and release it): it opens its own
// suggestion, under the values it now carries, and both are listed.
func TestAssignedRowDoesNotJoinADisagreeingOpenSuggestion(t *testing.T) {
	h, c, _ := suggestSetup(t)
	coffee := h.category(t, userA, "Coffee")
	restaurants := h.category(t, userA, "Restaurants")
	py := h.payee(t, userA, "Blue Bottle")
	open, _ := seedSuggestion(t, h, c, coffee, "")

	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"categoryId":"` + restaurants + `"}]}`
	if res := ingest(t, h, pushWithPayee("Blue Bottle", "evt-new")); res.Status != model.ImportIngestStatusCreated {
		t.Fatalf("ingest: %s", res.Status)
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	var fresh model.ImportTransactionLink
	for _, l := range links {
		if l.ExternalTransactionID == "evt-new" {
			fresh = l
		}
	}
	if tx := txOf(t, h, fresh.ID); !idIs(tx.CategoryID, restaurants) || !idIs(tx.PayeeID, py) {
		t.Fatalf("transaction = %+v, want Restaurants and Blue Bottle", tx)
	}
	got := openSuggestions(t, h, userA)
	var own *model.ImportSuggestion
	for i := range got {
		switch got[i].ID {
		case open.ID:
			if len(got[i].LinkIDs) != 1 || slices.Contains(got[i].LinkIDs, fresh.ID) {
				t.Fatalf("the Coffee suggestion took the assigned row: %+v", got[i])
			}
		default:
			own = &got[i]
		}
	}
	if own == nil || !idIs(own.CategoryID, restaurants) || !idIs(own.PayeeID, py) || len(own.LinkIDs) != 1 || own.LinkIDs[0] != fresh.ID {
		t.Fatalf("suggestions = %+v, want one of its own for the assigned row", got)
	}
	if items := suggestionList(t, h, userA); len(items) != 2 {
		t.Fatalf("listed = %+v, want both suggestions", items)
	}
}

// An open suggestion that names a new payee, and a row the AI gives that
// payee, created in the same run: the row joins the suggestion rather than
// opening a second one for the merchant.
func TestAssignCreatedPayeeJoinsTheOpenSuggestionNamingIt(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	name := "Blue Bottle"
	open := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
		PayeeName: &name, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
	}
	if err := h.repo.InsertSuggestion(context.Background(), open); err != nil {
		t.Fatal(err)
	}
	c.reply = `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"wellKnown":true,"categoryId":"` + cat + `"}]}`
	ingest(t, h, tap)
	if len(c.calls) != 1 {
		t.Fatalf("calls = %d, want the row sent to the AI", len(c.calls))
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if tx := txOf(t, h, links[0].ID); !idIs(tx.CategoryID, cat) || tx.PayeeID == nil || len(h.payees.created) != 1 || h.payees.created[0] != name {
		t.Fatalf("transaction = %+v, payees created = %v", tx, h.payees.created)
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || got[0].ID != open.ID || !slices.Contains(got[0].LinkIDs, links[0].ID) {
		t.Fatalf("rule suggestions = %+v, want the row joined to the open one", got)
	}
}

// An open suggestion naming a new payee agrees with any payee of that name,
// as the list judges it: with two payees of one name, a row carrying the one
// the name does not resolve to still joins (and is not sent to the AI).
func TestAssignNamedSuggestionAgreesWithAnyPayeeOfThatName(t *testing.T) {
	h, c, _ := suggestSetup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Groceries")
	h.payee(t, userA, "Whole Foods")
	second := h.payee(t, userA, "WHOLE FOODS")
	h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "blue bottle", PayeeID: second})
	catID := vo.MustParseId(cat)
	name := "Whole Foods"
	open := &model.ImportSuggestion{
		ID: vo.NewId(), UserID: vo.MustParseId(userA), MatchField: model.ImportRuleMatchFieldExternalPayee, MatchText: "BLUE BOTTLE",
		CategoryID: &catID, PayeeName: &name, Status: model.ImportSuggestionStatusOpen, CreatedAt: now, UpdatedAt: now,
	}
	if err := h.repo.InsertSuggestion(context.Background(), open); err != nil {
		t.Fatal(err)
	}
	ingest(t, h, tap)
	if len(c.calls) != 0 {
		t.Fatalf("calls = %d, want the row joined without the AI", len(c.calls))
	}
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	if tx := txOf(t, h, links[0].ID); !idIs(tx.CategoryID, cat) || !idIs(tx.PayeeID, second) {
		t.Fatalf("transaction = %+v, want the suggestion's category and the payee kept", tx)
	}
	if got := openSuggestions(t, h, userA); len(got) != 1 || !slices.Contains(got[0].LinkIDs, links[0].ID) {
		t.Fatalf("rule suggestions = %+v, want the row joined", got)
	}
	if items := suggestionList(t, h, userA); len(items) != 1 || len(items[0].Transactions) != 1 {
		t.Fatalf("list = %+v, want the row listed", items)
	}
}

// A tap keeps the bank's merchant text as its description only while it has
// no payee: once the AI names the payee, the untouched text goes in the same
// write. Text the user changed stays, and so does the description of a row
// the AI gives only a category.
func TestAssignClearsAnUntouchedTapDescriptionWithItsPayee(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reply     func(cat string) string
		edit      string
		wantPayee bool
		want      string
	}{
		{"payee assigned", func(cat string) string {
			return `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"wellKnown":true,"categoryId":"` + cat + `"}]}`
		}, "", true, ""},
		{"description edited meanwhile", func(cat string) string {
			return `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"wellKnown":true,"categoryId":"` + cat + `"}]}`
		}, "with a friend", true, "with a friend"},
		{"category only", func(cat string) string {
			return `{"rows":[{"key":"0","matchText":"Blue Bottle","merchants":["Blue Bottle"],"wellKnown":false,"categoryId":"` + cat + `"}]}`
		}, "", false, "Blue Bottle"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, c, _ := suggestSetup(t)
			h.mapCard(t, "Apple Card")
			cat := h.category(t, userA, "Coffee")
			c.reply = tc.reply(cat)
			if tc.edit != "" {
				c.onCall = func() {
					links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
					h.setTx(t, links[0].TransactionID, "description", tc.edit)
				}
			}
			ingest(t, h, tap)
			links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
			tx := txOf(t, h, links[0].ID)
			if !idIs(tx.CategoryID, cat) || (tx.PayeeID != nil) != tc.wantPayee || tx.Description != tc.want {
				t.Fatalf("transaction = %+v, want payee %v and description %q", tx, tc.wantPayee, tc.want)
			}
		})
	}
}

// A bank row's description is the bank's record, not a stand-in for the
// payee: the AI's payee leaves it.
func TestAssignKeepsABankRowDescription(t *testing.T) {
	h, p, c, _ := assignSetup(t)
	groceries := h.category(t, userA, "Groceries")
	c.reply = `{"rows":[{"key":"0","matchText":"WHOLEFDS","merchants":["Whole Foods"],"wellKnown":true,"categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p, extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 10234"))
	tx := txOf(t, h, bankLinkID(t, h, "a"))
	if tx.PayeeID == nil || tx.Description != "WHOLEFDS MKT 10234" {
		t.Fatalf("bank row = %+v, want the payee and the bank's text", tx)
	}
}

// onWriteRepo runs onWrite once, right after the first link write it sees: a
// change committed by another request while the job is still on its rows.
type onWriteRepo struct {
	imports.Repository
	onWrite func()
}

func (r *onWriteRepo) UpdateLink(ctx context.Context, l *model.ImportTransactionLink) error {
	err := r.Repository.UpdateLink(ctx, l)
	if f := r.onWrite; f != nil {
		r.onWrite = nil
		f()
	}
	return err
}

// A category archived while earlier rows of the batch were written is not
// written to the later ones: each row checks its values again.
func TestAssignRechecksTheVocabularyPerRow(t *testing.T) {
	owner := vo.MustParseId(userA)
	h, p, c, facts := assignSetup(t)
	rec := &onWriteRepo{Repository: h.repo}
	h.withRepo(rec)
	h.svc.RegisterProvider(model.ImportProviderSimpleFIN, p)
	h.wireSuggest(c, facts)
	groceries := h.category(t, userA, "Groceries")
	c.onCall = func() { rec.onWrite = func() { archiveNamed(h.entities.categories[owner], groceries) } }
	c.reply = `{"rows":[` +
		`{"key":"0","matchText":"WHOLEFDS","categoryId":"` + groceries + `"},` +
		`{"key":"1","matchText":"WHOLEFDS","categoryId":"` + groceries + `"}]}`
	syncRows(t, h, p,
		extTx("ACT-1", "a", "-5.00", now.AddDate(0, 0, -2).Unix(), "WHOLEFDS MKT 10234"),
		extTx("ACT-1", "b", "-6.00", now.AddDate(0, 0, -1).Unix(), "WHOLEFDS MKT 555"),
	)
	filled := 0
	for _, id := range []string{"a", "b"} {
		if tx := txOf(t, h, bankLinkID(t, h, id)); idIs(tx.CategoryID, groceries) {
			filled++
		}
	}
	if filled != 1 {
		t.Fatalf("rows given the category = %d, want only the one written before it was archived", filled)
	}
}
