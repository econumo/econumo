package imports_test

import (
	"context"
	"testing"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// rowLockHook runs onLock once, at the first transaction row lock, in the
// caller's transaction: a write another writer committed while this one
// waited for the lock. A path that reads the row before the lock builds its
// update from the older read and reverts that write.
type rowLockHook struct {
	imports.Repository
	onLock func(ctx context.Context, id vo.Id)
	locked []vo.Id
}

func (r *rowLockHook) LockTransactionRow(ctx context.Context, id vo.Id) error {
	r.locked = append(r.locked, id)
	if f := r.onLock; f != nil {
		r.onLock = nil
		f(ctx, id)
	}
	return r.Repository.LockTransactionRow(ctx, id)
}

func (h *harness) setTxIn(ctx context.Context, t *testing.T, id vo.Id, column, value string) {
	t.Helper()
	if _, err := h.db.TX.Querier(ctx).ExecContext(ctx, h.db.Rebind(`UPDATE transactions SET `+column+` = ? WHERE id = ?`), value, id.String()); err != nil {
		t.Fatal(err)
	}
}

// apply-rule locks the row and reads it again before it writes: a payee set
// while it waited survives the rule's category.
func TestApplyRuleRereadsTheRowUnderItsLock(t *testing.T) {
	h := setup(t)
	h.mapCard(t, "Apple Card")
	cat := h.category(t, userA, "Coffee")
	py := h.payee(t, userA, "Blue Bottle")
	ingest(t, h, tap)
	links, _ := h.repo.ListLinksBySource(context.Background(), vo.MustParseId(source))
	rule := h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "blue bottle", CategoryID: cat})
	rec := &rowLockHook{Repository: h.repo, onLock: func(ctx context.Context, id vo.Id) { h.setTxIn(ctx, t, id, "payee_id", py) }}
	h.withRepo(rec)

	res, err := h.svc.ApplyRule(context.Background(), vo.MustParseId(userA), model.ApplyImportRuleRequest{RuleId: rule, Scope: model.ImportRuleScopeAll, IncludeEdited: true})
	if err != nil {
		t.Fatal(err)
	}
	tx := txOf(t, h, links[0].ID)
	if res.Updated != 1 || !idIs(tx.CategoryID, cat) || !idIs(tx.PayeeID, py) {
		t.Fatalf("updated = %d, transaction = %+v, want the rule's category and the payee set meanwhile", res.Updated, tx)
	}
}

// accept locks the rows and reads them again before it writes: a payee set
// while it waited survives the suggestion's category.
func TestAcceptRereadsTheRowUnderItsLock(t *testing.T) {
	h, c, _ := suggestSetup(t)
	cat := h.category(t, userA, "Coffee")
	py := h.payee(t, userA, "Blue Bottle")
	s, links := seedSuggestion(t, h, c, cat, "")
	rule := h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "blue bottle", CategoryID: cat})
	rec := &rowLockHook{Repository: h.repo, onLock: func(ctx context.Context, id vo.Id) { h.setTxIn(ctx, t, id, "payee_id", py) }}
	h.withRepo(rec)

	res, err := h.svc.AcceptSuggestion(context.Background(), vo.MustParseId(userA), model.AcceptImportSuggestionRequest{Id: s.ID.String(), RuleId: rule})
	if err != nil {
		t.Fatal(err)
	}
	tx := txOf(t, h, links[0].ID)
	if res.Updated != 1 || !idIs(tx.CategoryID, cat) || !idIs(tx.PayeeID, py) {
		t.Fatalf("updated = %d, transaction = %+v, want the suggestion's category and the payee set meanwhile", res.Updated, tx)
	}
}

// accept locks every row it may write in id order, after the suggestion.
func TestAcceptLocksRowsInIDOrder(t *testing.T) {
	h, c, _ := suggestSetup(t)
	cat := h.category(t, userA, "Coffee")
	s, links := seedSuggestion(t, h, c, cat, "", "Blue Bottle", "SQ *BLUE BOTTLE #12", "Blue Bottle #3")
	rule := h.f.ImportRule(fixture.ImportRule{UserID: userA, MatchValue: "blue bottle", CategoryID: cat})
	rec := &rowLockHook{Repository: h.repo}
	h.withRepo(rec)
	if _, err := h.svc.AcceptSuggestion(context.Background(), vo.MustParseId(userA), model.AcceptImportSuggestionRequest{Id: s.ID.String(), RuleId: rule}); err != nil {
		t.Fatal(err)
	}
	if len(rec.locked) != len(links) {
		t.Fatalf("locked = %v, want every row", rec.locked)
	}
	for i := 1; i < len(rec.locked); i++ {
		if rec.locked[i-1].String() >= rec.locked[i].String() {
			t.Fatalf("locked = %v, want id order", rec.locked)
		}
	}
}

// The tip-adopt correction locks the candidate and reads it again: a category
// set while it waited is carried by the amount update, not reverted.
func TestTipAdoptRereadsTheCandidateUnderItsLock(t *testing.T) {
	h := setup(t)
	src2, cand, ev := seedTipCandidate(t, h)
	cat := h.category(t, userA, "Coffee")
	rec := &rowLockHook{Repository: h.repo, onLock: func(ctx context.Context, id vo.Id) { h.setTxIn(ctx, t, id, "category_id", cat) }}
	h.withRepo(rec)
	eventID := vo.MustParseId(h.f.ImportEvent(fixture.ImportEvent{SourceID: source2, Payload: "{}"}))
	status, amountUpdated, err := h.svc.ApplyEventForTest(context.Background(), src2, eventID, ev, nil, true)
	if err != nil || status != model.ImportIngestStatusMatched || !amountUpdated {
		t.Fatalf("status=%s amountUpdated=%v err=%v", status, amountUpdated, err)
	}
	if len(rec.locked) != 1 || rec.locked[0] != cand {
		t.Fatalf("locked = %v, want the candidate", rec.locked)
	}
	if got := h.txns.updated; len(got) != 1 || got[0].CategoryId == nil || *got[0].CategoryId != cat {
		t.Fatalf("update = %+v, want the category set meanwhile", got)
	}
}
