//go:build enginecompare

package wipetest

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/imports"
	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/infra/mailer"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

// noticeBox records the deleted notices the wipe sends.
type noticeBox struct {
	mu sync.Mutex
	to []string
}

func (b *noticeBox) Send(_ context.Context, m mailer.Message) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.to = append(b.to, m.To)
	return nil
}

func (b *noticeBox) count(to string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, x := range b.to {
		if x == to {
			n++
		}
	}
	return n
}

// yieldRig is the lock rig with the wipe's waits between attempts counted
// instead of slept, and its notices captured.
type yieldRig struct {
	*lockRig
	retries atomic.Int32
	box     *noticeBox
}

func newYieldRig(t *testing.T) *yieldRig {
	t.Helper()
	r := &yieldRig{lockRig: newLockRig(t), box: &noticeBox{}}
	db := r.db
	r.one.Users.SetDeletion(userrepo.NewDeletionRepo(db.Engine, db.TX), userrepo.NewAuditRepo(db.Engine, db.TX),
		userrepo.NewDeletionRequestRepo(db.Engine, db.TX), appuser.DeletionConfig{InactiveMonths: 12})
	r.one.Users.SetWipeRetrySleep(func(context.Context, time.Duration) error {
		r.retries.Add(1)
		return nil
	})
	r.one.Users.SetDeletionSender(mailer.NewDeletionSender(r.box, "noreply@wipe.test", "", ""))
	return r
}

func (r *yieldRig) verified(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		r.db.Exec(t, r.db.Rebind(`UPDATE users SET email_verified = ? WHERE id = ?`), true, id)
	}
}

func (r *yieldRig) wipe(userID string) <-chan wipeResult {
	out := make(chan wipeResult, 1)
	go func() {
		o, err := r.one.Users.Wipe(context.Background(), vo.MustParseId(userID), nil)
		out <- wipeResult{o, err}
	}()
	return out
}

func (r *yieldRig) deletedAudits(t *testing.T, userID string) int {
	t.Helper()
	return count(t, r.db, `SELECT COUNT(*) FROM users_audit WHERE user_id = ? AND event = ?`, userID, model.AuditDeleted)
}

func sqlState(err error) string {
	var st interface{ SQLState() string }
	if errors.As(err, &st) {
		return st.SQLState()
	}
	return ""
}

// holdRow locks one row on a connection of its own until the returned
// transaction ends.
func (r *lockRig) holdRow(t *testing.T, query string, args ...any) (*sql.Tx, int) {
	t.Helper()
	pool, pid := r.pool(t)
	tx, err := pool.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	if _, err := tx.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
	return tx, pid
}

func incomeOf(t *testing.T, r *lockRig, accountID string) string {
	t.Helper()
	var id string
	if err := r.monitor.QueryRow(`SELECT id FROM transactions WHERE account_id = $1 AND type = 1 LIMIT 1`, accountID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// A transaction that holds a row the wipe needs late (a transaction on U's
// account, reached by the users row's cascade) for longer than the wipe's
// lock timeout: every attempt backs out with 55P03, nothing of U changes, and
// the holder is never aborted. Once it commits, the wipe goes through.
func TestWipe_YieldsToALongHolder(t *testing.T) {
	r := newYieldRig(t)
	s := seedPair(t, r.db)
	ctx := context.Background()
	f := fixture.New(t, r.db)
	other := f.User(fixture.User{Email: "other@lock.test", Name: "W"})
	f.Account(fixture.Account{UserID: other, Name: "W cash"})
	r.verified(t, s.u, other)
	store := userrepo.NewDeletionRepo(r.db.Engine, r.db.TX)
	r.one.Users.SetDeletion(store, userrepo.NewAuditRepo(r.db.Engine, r.db.TX), userrepo.NewDeletionRequestRepo(r.db.Engine, r.db.TX),
		appuser.DeletionConfig{DeletionDays: 30, InactiveMonths: 12})
	for _, id := range []string{s.u, other} {
		if n, err := store.Mark(ctx, vo.MustParseId(id), model.DeletionReasonCLI, Today.AddDate(0, 0, -40)); err != nil || n != 1 {
			t.Fatalf("Mark: %d, %v", n, err)
		}
	}
	held := incomeOf(t, r.lockRig, s.uCash)
	holder, _ := r.holdRow(t, `SELECT 1 FROM transactions WHERE id = $1 FOR UPDATE`, held)

	wiped, _, failed, err := r.one.Users.WipeExpired(ctx)
	if err != nil || wiped != 1 || len(failed) != 1 || failed[0].UserID.String() != s.u || failed[0].ErrType != "sqlstate 55P03" {
		t.Fatalf("WipeExpired = %d, %+v, %v; want U failed on the lock timeout and the other user wiped", wiped, failed, err)
	}
	if got := r.retries.Load(); got != 3 {
		t.Fatalf("waits between attempts = %d, want 3 (four attempts)", got)
	}
	if _, err := r.one.Users.AdminDelete(ctx, s.uEmail); sqlState(err) != "55P03" {
		t.Fatalf("AdminDelete = %v, want the lock timeout", err)
	}
	if count(t, r.db, `SELECT COUNT(*) FROM users WHERE id = ?`, s.u) != 1 || r.deletedAudits(t, s.u) != 0 || r.box.count(s.uEmail) != 0 {
		t.Fatal("a wipe that backed out changed U or told U")
	}
	if count(t, r.db, `SELECT COUNT(*) FROM users WHERE id = ?`, other) != 0 || r.box.count("other@lock.test") != 1 {
		t.Fatal("the other user was not wiped in the same pass")
	}

	if _, err := holder.ExecContext(ctx, `UPDATE transactions SET description = 'kept' WHERE id = $1`, held); err != nil {
		t.Fatalf("the holder was aborted: %v", err)
	}
	if err := holder.Commit(); err != nil {
		t.Fatalf("the holder could not commit: %v", err)
	}
	if out, err := r.one.Users.AdminDelete(ctx, s.uEmail); err != nil || out != appuser.WipeDone {
		t.Fatalf("AdminDelete after the holder = %q, %v", out, err)
	}
	if r.deletedAudits(t, s.u) != 1 || r.box.count(s.uEmail) != 1 {
		t.Fatal("want exactly one deleted audit row and one notice")
	}
}

// The mark is read again under each attempt's locks: cancelled while the wipe
// waits to retry, the wipe ends not marked.
func TestWipe_MarkCancelledBeforeTheRetry(t *testing.T) {
	r := newYieldRig(t)
	s := seedPair(t, r.db)
	ctx := context.Background()
	r.verified(t, s.u)
	if err := r.one.Users.AdminMarkDeleted(ctx, s.uEmail); err != nil {
		t.Fatal(err)
	}
	holder, _ := r.holdRow(t, `SELECT 1 FROM transactions WHERE id = $1 FOR UPDATE`, incomeOf(t, r.lockRig, s.uCash))
	r.one.Users.SetWipeRetrySleep(func(ctx context.Context, _ time.Duration) error {
		r.retries.Add(1)
		_, err := userrepo.NewDeletionRepo(r.db.Engine, r.db.TX).Unmark(ctx, vo.MustParseId(s.u))
		return err
	})
	if out, err := r.one.Users.Wipe(ctx, vo.MustParseId(s.u), nil); err != nil || out != appuser.WipeNotMarked {
		t.Fatalf("Wipe = %q, %v; want not marked", out, err)
	}
	if r.retries.Load() != 1 || r.box.count(s.uEmail) != 0 || count(t, r.db, `SELECT COUNT(*) FROM users WHERE id = ?`, s.u) != 1 {
		t.Fatal("want one retry, no notice and U kept")
	}
	_ = holder.Rollback()
}

// pausingLinks parks the import queue writer right after it locked its link.
type pausingLinks struct {
	imports.Repository
	once   sync.Once
	onLock func()
}

func (p *pausingLinks) LockLink(ctx context.Context, id vo.Id) error {
	err := p.Repository.LockLink(ctx, id)
	p.once.Do(p.onLock)
	return err
}

type noAccountList struct{ imports.AccountReader }

func (noAccountList) AccountListForUser(context.Context, vo.Id) ([]model.AccountResult, error) {
	return nil, nil
}

// The import queue cycle: P's ImportQueuedEvent locks its link (which carries
// U's skip rule, so the wipe's clear rewrites it) and then writes on U's
// account; the wipe holds the account and waits on the link. The wipe backs
// out, P's import commits, and the wipe goes through on a later attempt. P's
// transaction was written into U's account, so the wipe deletes it with the
// account; P's link stays, as a tombstone with U's rule cleared.
func TestWipe_ImportQueueWriterWins(t *testing.T) {
	r := newYieldRig(t)
	s := seedPair(t, r.db)
	f := fixture.New(t, r.db)
	ctx := context.Background()
	src := f.ImportSource(fixture.ImportSource{UserID: s.p, Name: "P wallet"})
	link := f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: src, ExternalAccountID: "card-1",
		ExternalTransactionID: "tap-1", Status: model.ImportLinkStatusQueued, ExternalPayee: "Shop",
		ExternalAmount: "12.00000000", ExternalPostedAt: day(8, 10)})
	rule := f.ImportRule(fixture.ImportRule{UserID: s.u, Action: "skip", MatchValue: "Shop"})
	r.db.Exec(t, r.db.Rebind(`UPDATE import_transaction_links SET applied_rule_id = ? WHERE id = ?`), rule, link)
	r.verified(t, s.u)
	if err := r.one.Users.AdminMarkDeleted(ctx, s.uEmail); err != nil {
		t.Fatal(err)
	}

	locked := make(chan struct{})
	proceed, release := gate(t)
	repo := &pausingLinks{Repository: importsrepo.NewRepo(r.db.Engine, r.tx2), onLock: func() {
		close(locked)
		proceed()
	}}
	svc := imports.NewService(repo, noAccountList{}, nil, server.NewImportsTransactionWriter(r.two.Transactions), nil, nil, nil,
		r.tx2, fixedClock{}, imports.DefaultMatcherConfig())
	svc.EnableProvider(model.ImportProviderAppleWallet, "Apple Wallet", nil)
	writer := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		amount := vo.NewFlexString("12")
		_, err := svc.ImportQueuedEvent(ctx, vo.MustParseId(s.p), model.ImportQueuedEventRequest{LinkId: link,
			Transaction: model.CreateTransactionRequest{Type: "expense", Amount: amount, AccountId: s.uCash, Date: "2026-08-10 10:00:00"}})
		writer <- err
	}()
	select {
	case <-locked:
	case err := <-writer:
		t.Fatalf("the writer ended before locking its link: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the writer never locked its link")
	}

	wipe := r.wipe(s.u)
	r.blockedBy(t, "the wipe", r.pid1, r.pid2, make(chan error))
	release()

	select {
	case err := <-writer:
		if err != nil {
			t.Fatalf("P's import failed: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("P's import hung")
	}
	select {
	case res := <-wipe:
		if res.err != nil || res.outcome != appuser.WipeDone {
			t.Fatalf("wipe = %q, %v", res.outcome, res.err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the wipe hung")
	}
	if r.retries.Load() < 1 {
		t.Fatal("the wipe went through on its first attempt; it should have backed out for P's import")
	}
	if r.deletedAudits(t, s.u) != 1 || r.box.count(s.uEmail) != 1 {
		t.Fatal("want one deleted audit row and one notice")
	}
	if count(t, r.db, `SELECT COUNT(*) FROM import_transaction_links WHERE id = ? AND status = ? AND transaction_id IS NULL AND applied_rule_id IS NULL`,
		link, model.ImportLinkStatusLinked) != 1 {
		t.Fatal("P's link is not a tombstone without U's rule")
	}
}

// Writers that lock a transaction row (then the link) and move the account's
// revision only at their commit: the account owner's rule applied by
// ApplyRule to P's link into U's account, P deleting a transaction on U's
// account, and P editing one. Each is parked at its commit, after its row work; the wipe
// then waits on it, and when it reaches for U's account the wipe backs out.
func TestWipe_TransactionFirstWritersWin(t *testing.T) {
	for _, tc := range []string{"apply rule", "delete transaction", "update transaction"} {
		t.Run(tc, func(t *testing.T) {
			r := newYieldRig(t)
			s := seedPair(t, r.db)
			f := fixture.New(t, r.db)
			ctx := context.Background()
			txID := f.Transaction(fixture.Transaction{UserID: s.p, AccountID: s.uCash, Type: 0, Amount: "12", SpentAt: day(8, 10)})
			src := f.ImportSource(fixture.ImportSource{UserID: s.p, Name: "P wallet"})
			link := f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: src, ExternalAccountID: "card-1",
				ExternalTransactionID: "tap-1", TransactionID: txID, Status: model.ImportLinkStatusLinked, ExternalPayee: "Shop",
				ExternalAmount: "12.00000000", ExternalPostedAt: day(8, 10)})
			uCat := f.Category(fixture.Category{UserID: s.u, Name: "U shopping"})
			rule := f.ImportRule(fixture.ImportRule{UserID: s.u, MatchValue: "Shop", CategoryID: uCat})
			r.verified(t, s.u)
			if err := r.one.Users.AdminMarkDeleted(ctx, s.uEmail); err != nil {
				t.Fatal(err)
			}

			parked := make(chan struct{})
			proceed, release := gate(t)
			hooked := backend.WithCommitHook(context.Background(), func(context.Context) error {
				close(parked)
				proceed()
				return nil
			})
			writer := make(chan error, 1)
			var updated int
			var amount string
			go func() {
				ctx, cancel := context.WithTimeout(hooked, 30*time.Second)
				defer cancel()
				if tc == "apply rule" {
					res, err := r.two.Imports.ApplyRule(ctx, vo.MustParseId(s.u), model.ApplyImportRuleRequest{RuleId: rule, Scope: model.ImportRuleScopeAll})
					if err == nil {
						updated = res.Updated
					}
					writer <- err
					return
				}
				if tc == "update transaction" {
					res, err := r.two.Transactions.UpdateTransaction(ctx, vo.MustParseId(s.p), model.UpdateTransactionRequest{Id: txID,
						Type: "expense", Amount: vo.NewFlexString("13"), AccountId: s.uCash, Date: "2026-08-10 12:00:00"})
					if err == nil {
						amount = res.Item.Amount
					}
					writer <- err
					return
				}
				_, err := r.two.Transactions.DeleteTransaction(ctx, vo.MustParseId(s.p), model.DeleteTransactionRequest{Id: txID})
				writer <- err
			}()
			select {
			case <-parked:
			case err := <-writer:
				t.Fatalf("the writer ended before its commit: %v", err)
			case <-time.After(10 * time.Second):
				t.Fatal("the writer never reached its commit")
			}

			wipe := r.wipe(s.u)
			r.blockedBy(t, "the wipe", r.pid1, r.pid2, make(chan error))
			release()

			select {
			case err := <-writer:
				if err != nil {
					t.Fatalf("the writer failed: %v", err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("the writer hung")
			}
			if tc == "apply rule" && updated != 1 {
				t.Fatalf("ApplyRule updated %d rows, want 1", updated)
			}
			if tc == "update transaction" && amount != "13" {
				t.Fatalf("the edit returned amount %q, want 13", amount)
			}
			select {
			case res := <-wipe:
				if res.err != nil || res.outcome != appuser.WipeDone {
					t.Fatalf("wipe = %q, %v", res.outcome, res.err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("the wipe hung")
			}
			if r.retries.Load() < 1 {
				t.Fatal("the wipe went through on its first attempt; it should have backed out for the writer")
			}
			if r.deletedAudits(t, s.u) != 1 || r.box.count(s.uEmail) != 1 {
				t.Fatal("want one deleted audit row and one notice")
			}
			if count(t, r.db, `SELECT COUNT(*) FROM import_transaction_links WHERE id = ? AND transaction_id IS NULL AND applied_rule_id IS NULL AND applied_category_id IS NULL`, link) != 1 {
				t.Fatal("P's link is not a tombstone free of U's rows")
			}
		})
	}
}

// A role or database that sets lock_timeout makes even the wait for the
// global wipe lock fail with 55P03: that is a lock conflict of a top-level
// attempt like any other, and the wipe retries it.
func TestWipe_RetriesTheWipeLockWait(t *testing.T) {
	r := newYieldRig(t)
	s := seedPair(t, r.db)
	ctx := context.Background()
	r.verified(t, s.u)
	if err := r.one.Users.AdminMarkDeleted(ctx, s.uEmail); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.Raw.ExecContext(ctx, "SET lock_timeout = '100ms'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.db.Raw.ExecContext(context.Background(), "RESET lock_timeout") })
	holder, _ := r.holdRow(t, `SELECT pg_advisory_xact_lock(7203251127)`)
	r.one.Users.SetWipeRetrySleep(func(context.Context, time.Duration) error {
		if r.retries.Add(1) == 1 {
			return holder.Rollback()
		}
		return nil
	})
	if out, err := r.one.Users.Wipe(ctx, vo.MustParseId(s.u), nil); err != nil || out != appuser.WipeDone {
		t.Fatalf("Wipe = %q, %v; want deleted after waiting out the other wipe", out, err)
	}
	if r.retries.Load() != 1 || r.deletedAudits(t, s.u) != 1 || r.box.count(s.uEmail) != 1 {
		t.Fatalf("retries %d; want one retry, one deleted audit row and one notice", r.retries.Load())
	}
}
