//go:build enginecompare

package wipetest

import (
	"context"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// importPair is the lock pair plus P's Apple Wallet source and a queued tap
// of P's that belongs on U's shared account.
type importPair struct {
	pair
	source, link string
}

func seedImportPair(t *testing.T, r *lockRig) importPair {
	t.Helper()
	s := seedPair(t, r.db)
	f := fixture.New(t, r.db)
	src := f.ImportSource(fixture.ImportSource{UserID: s.p, Name: "P wallet"})
	link := f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: src, ExternalAccountID: "card-1",
		ExternalTransactionID: "tap-1", Status: model.ImportLinkStatusQueued, ExternalPayee: "Shop",
		ExternalAmount: "12.00000000", ExternalPostedAt: day(8, 10)})
	return importPair{pair: s, source: src, link: link}
}

// parkWipeAfterAccounts makes the wipe stop inside Erase after it locked U's
// accounts and before it clears import references: a third connection holds
// P's grant on U's account, which UnwindGrantsOf deletes.
func parkWipeAfterAccounts(t *testing.T, r *lockRig, s pair) (release func()) {
	t.Helper()
	blocker, blockerPID := r.pool(t)
	ctx := context.Background()
	hold, err := blocker.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hold.Rollback() })
	if _, err := hold.ExecContext(ctx, `SELECT 1 FROM accounts_access WHERE account_id = $1 AND user_id = $2 FOR UPDATE`, s.uCash, s.p); err != nil {
		t.Fatal(err)
	}
	wipe := make(chan wipeResult, 1)
	go func() {
		o, err := r.one.Users.Wipe(context.Background(), vo.MustParseId(s.u), nil)
		wipe <- wipeResult{o, err}
	}()
	r.blockedBy(t, "the wipe", r.pid1, blockerPID, make(chan error))
	r.wipeCh = wipe
	return func() { _ = hold.Rollback() }
}

func (r *lockRig) importQueued(s importPair, req model.CreateTransactionRequest) <-chan error {
	out := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err := r.two.Imports.ImportQueuedEvent(ctx, vo.MustParseId(s.p), model.ImportQueuedEventRequest{LinkId: s.link, Transaction: req})
		out <- err
	}()
	return out
}

func expenseOn(accountID string) model.CreateTransactionRequest {
	return model.CreateTransactionRequest{Type: "expense", Amount: vo.NewFlexString("12"), AccountId: accountID, Date: "2026-08-10 10:00:00"}
}

// P imports a queued tap onto U's shared account while U's wipe runs. The tap
// carries U's skip rule (rules are the account owner's), so the wipe's clear
// of import references must rewrite P's link. The queue writer locks the link
// and then writes on U's account; the wipe must not hold the account and then
// wait on that link.
func TestWipe_ImportQueueWriterDoesNotDeadlock(t *testing.T) {
	r := newLockRig(t)
	s := seedImportPair(t, r)
	f := fixture.New(t, r.db)
	rule := f.ImportRule(fixture.ImportRule{UserID: s.u, Action: "skip", MatchValue: "Shop"})
	r.db.Exec(t, r.db.Rebind(`UPDATE import_transaction_links SET applied_rule_id = ? WHERE id = ?`), rule, s.link)
	ctx := context.Background()
	if err := r.one.Users.AdminMarkDeleted(ctx, s.uEmail); err != nil {
		t.Fatalf("AdminMarkDeleted: %v", err)
	}

	release := parkWipeAfterAccounts(t, r, s.pair)
	writer := r.importQueued(s, expenseOn(s.uCash))
	r.blockedBy(t, "the queue writer", r.pid2, r.pid1, writer)
	release()

	var werr error
	select {
	case werr = <-writer:
	case <-time.After(20 * time.Second):
		t.Fatal("the queue writer hung")
	}
	var res wipeResult
	select {
	case res = <-r.wipeCh:
	case <-time.After(20 * time.Second):
		t.Fatal("the wipe hung")
	}
	if isDeadlockErr(werr) || isDeadlockErr(res.err) {
		t.Fatalf("deadlock: queue writer err = %v, wipe err = %v", werr, res.err)
	}
	if res.err != nil || res.outcome != "deleted" {
		t.Fatalf("wipe = %q, %v", res.outcome, res.err)
	}
	t.Logf("the queue writer ended with: %v", werr)
	if count(t, r.db, `SELECT COUNT(*) FROM transactions WHERE account_id = ?`, s.uCash) != 0 {
		t.Fatal("a transaction on U's account survived the wipe")
	}
	if count(t, r.db, `SELECT COUNT(*) FROM import_transaction_links WHERE applied_rule_id = ?`, rule) != 0 {
		t.Fatal("a link still names U's deleted rule")
	}
}

// A queue writer whose link names none of U's rows yet, and that would set
// one (U's category, on U's account), locks the link and then waits on U's
// account. The wipe never waits on that link (its committed state matches no
// clear), and nothing names U's category after the wipe.
func TestWipe_ImportQueueWriterSettingAReferenceWaits(t *testing.T) {
	r := newLockRig(t)
	s := seedImportPair(t, r)
	f := fixture.New(t, r.db)
	uCat := f.Category(fixture.Category{UserID: s.u, Name: "U food"})
	ctx := context.Background()
	if err := r.one.Users.AdminMarkDeleted(ctx, s.uEmail); err != nil {
		t.Fatalf("AdminMarkDeleted: %v", err)
	}

	release := parkWipeAfterAccounts(t, r, s.pair)
	req := expenseOn(s.uCash)
	req.CategoryId = &uCat
	writer := r.importQueued(s, req)
	r.blockedBy(t, "the queue writer", r.pid2, r.pid1, writer)
	release()

	select {
	case res := <-r.wipeCh:
		if isDeadlockErr(res.err) || res.err != nil || res.outcome != "deleted" {
			t.Fatalf("wipe = %q, %v", res.outcome, res.err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the wipe waited on the writer's link")
	}
	select {
	case werr := <-writer:
		if isDeadlockErr(werr) {
			t.Fatalf("the queue writer deadlocked: %v", werr)
		}
		t.Logf("the queue writer ended with: %v", werr)
	case <-time.After(20 * time.Second):
		t.Fatal("the queue writer hung")
	}
	if count(t, r.db, `SELECT COUNT(*) FROM import_transaction_links WHERE applied_category_id = ?`, uCat) != 0 {
		t.Fatal("a link names U's deleted category")
	}
}
