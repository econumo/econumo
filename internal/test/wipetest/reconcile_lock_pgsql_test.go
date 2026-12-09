//go:build enginecompare

package wipetest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/infra/storage/pgsql"
	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/vo"
	appuser "github.com/econumo/econumo/internal/user"
)

// reconcileFacts is the projection's input from memory: every watched account
// opens at 0 and the payments are the only rows, so each one is uncovered.
type reconcileFacts struct {
	notification.UserFacts
	notification.AccountFacts
	notification.TransactionFacts
	notification.RecurringFacts
	watched map[string][]vo.Id
	txs     []notification.RealTx
}

func (f *reconcileFacts) NotifySettings(context.Context, vo.Id) (model.NotifySettings, error) {
	return model.NotifySettings{LowBalance: true, Inbox: true, From: 0, To: 24}, nil
}
func (f *reconcileFacts) Location(context.Context, vo.Id) (*time.Location, error) {
	return time.UTC, nil
}
func (f *reconcileFacts) IsActive(context.Context, vo.Id) (bool, error) { return true, nil }
func (f *reconcileFacts) WatchedAccounts(_ context.Context, userID vo.Id) ([]notification.WatchedAccount, error) {
	var out []notification.WatchedAccount
	for _, id := range f.watched[userID.String()] {
		out = append(out, notification.WatchedAccount{ID: id, Name: "acc"})
	}
	return out, nil
}
func (f *reconcileFacts) OpeningBalance(context.Context, vo.Id, time.Time) (vo.DecimalNumber, error) {
	return vo.NewDecimal("0"), nil
}
func (f *reconcileFacts) InWindow(_ context.Context, accountID vo.Id, from, until time.Time) ([]notification.RealTx, error) {
	var out []notification.RealTx
	for _, r := range f.txs {
		if r.AccountID.Equal(accountID) && !r.SpentAt.Before(from) && r.SpentAt.Before(until) {
			out = append(out, r)
		}
	}
	return out, nil
}
func (f *reconcileFacts) OutgoingTemplates(context.Context, vo.Id) ([]*model.RecurringTransaction, error) {
	return nil, nil
}

// payment is an expense of 100 on accountID two days ahead, entered yesterday.
func (f *reconcileFacts) payment(accountID string) vo.Id {
	id := vo.NewId()
	f.txs = append(f.txs, notification.RealTx{ID: id, Type: model.TransactionTypeExpense, AccountID: vo.MustParseId(accountID),
		Amount: vo.NewDecimal("100"), SpentAt: time.Date(2026, 8, 19, 0, 0, 0, 0, time.UTC), CreatedAt: Today.Add(-24 * time.Hour), SortKey: "a0"})
	return id
}

// pausingRepo stops a reconcile right after it locked a notification row.
type pausingRepo struct {
	*notificationrepo.Repo
	onLock func()
}

func (p pausingRepo) LockRow(ctx context.Context, id vo.Id) error {
	err := p.Repo.LockRow(ctx, id)
	if p.onLock != nil {
		p.onLock()
	}
	return err
}

// reconciler is the notification service on the rig's second connection.
func (r *lockRig) reconciler(facts *reconcileFacts, repo notification.Repository) *notification.Service {
	return notification.NewService(notification.Deps{
		Repo: repo, Destinations: notificationrepo.NewDestinationRepo(r.db.Engine, r.tx2), Users: facts,
		Accounts: facts, Transactions: facts, Recurring: facts, Tx: r.tx2, Clock: fixedClock{},
		TelegramAvailable: true, TelegramClient: telegram.NewFake(telegram.Bot{ID: 42, Username: "econumo_test_bot"}),
	})
}

func (r *lockRig) reconcile(svc *notification.Service, userID string) <-chan error {
	return second(func(ctx context.Context) error {
		return svc.ReconcileUser(ctx, vo.MustParseId(userID), Today, func(context.Context) error { return nil })
	})
}

// reconcileIn runs the reconcile on its own context, bounded by d, not by the
// 10 s that second gives and the test's own waits share.
func (r *lockRig) reconcileIn(ctx context.Context, d time.Duration, svc *notification.Service, userID string) <-chan error {
	out := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, d)
		defer cancel()
		out <- svc.ReconcileUser(ctx, vo.MustParseId(userID), Today, func(context.Context) error { return nil })
	}()
	return out
}

// pool opens one more connection to the rig's schema.
func (r *lockRig) pool(t *testing.T) (*sql.DB, int) {
	t.Helper()
	ctx := context.Background()
	var schema string
	if err := r.monitor.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	raw, err := pgsql.OpenDB(os.Getenv("DATABASE_TEST_PGSQL_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	raw.SetMaxOpenConns(1)
	if _, err := raw.ExecContext(ctx, fmt.Sprintf(`SET search_path TO %q`, schema)); err != nil {
		t.Fatal(err)
	}
	var pid int
	if err := raw.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatal(err)
	}
	return raw, pid
}

// blockedBy polls until pid waits on holder. done reports the waiter
// finishing first, i.e. never blocking.
func (r *lockRig) blockedBy(t *testing.T, who string, pid, holder int, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("%s finished (err=%v) instead of waiting", who, err)
		default:
		}
		var blocked bool
		if err := r.monitor.QueryRow(`SELECT $2 = ANY(pg_blocking_pids($1))`, pid, holder).Scan(&blocked); err != nil {
			t.Fatalf("pg_blocking_pids: %v", err)
		}
		if blocked {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s never waited within 10s", who)
}

func isDeadlockErr(err error) bool {
	var pgErr *pgconn.PgError
	return (errors.As(err, &pgErr) && pgErr.Code == "40P01") || (err != nil && strings.Contains(err.Error(), "deadlock"))
}

func waitWipe(t *testing.T, wipe <-chan wipeResult) {
	t.Helper()
	select {
	case res := <-wipe:
		if isDeadlockErr(res.err) {
			t.Fatalf("the wipe deadlocked: %v", res.err)
		}
		if res.err != nil || res.outcome != appuser.WipeDone {
			t.Fatalf("wipe = %q, %v; want %q", res.outcome, res.err, appuser.WipeDone)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the wipe hung")
	}
}

func waitReconcile(t *testing.T, rec <-chan error) {
	t.Helper()
	select {
	case err := <-rec:
		if err != nil {
			t.Fatalf("reconcile: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the reconcile hung")
	}
}

func seedNotification(t *testing.T, r *lockRig, recipient, accountID string, payment vo.Id, state model.NotificationState) string {
	t.Helper()
	repo := notificationrepo.NewRepo(r.db.Engine, r.db.TX)
	first := Today.Add(-10 * time.Minute)
	date := time.Date(2026, 8, 19, 0, 0, 0, 0, time.UTC)
	amount, needed := vo.NewDecimal("100"), vo.NewDecimal("100")
	n := &model.Notification{ID: vo.NewId(), UserID: vo.MustParseId(recipient), AccountID: vo.MustParseId(accountID),
		Kind: model.NotificationKindLowBalance, State: state, PaymentKind: model.PaymentKindTransaction, PaymentID: payment,
		PaymentDate: &date, Amount: &amount, Needed: &needed, FirstSeenAt: first, UpdatedAt: first}
	if state == model.NotificationActive {
		n.ActivatedAt = &first
	}
	if err := repo.InsertLowBalance(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	return n.ID.String()
}

// A reconcile write that concerns the wiped user (recipient) or one of the
// wiped user's accounts runs while the wipe holds their rows: it must wait for
// the wipe, never lock or write a warning the wipe is deleting, and then end
// cleanly with nothing written.
func TestReconcile_WaitsForTheWipe(t *testing.T) {
	for _, tc := range []struct {
		name     string
		partner  bool
		retarget bool
	}{
		{"promotion of U's candidate", false, false},
		{"promotion of P's candidate about U's account", true, false},
		{"P's warning about U's account retargeted to P's own", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newLockRig(t)
			s := seedPair(t, r.db)
			ctx := context.Background()
			if err := r.one.Users.AdminMarkDeleted(ctx, s.uEmail); err != nil {
				t.Fatalf("AdminMarkDeleted: %v", err)
			}
			recipient := s.u
			if tc.partner {
				recipient = s.p
			}
			seedChannel(t, r.db, recipient, "tg:"+recipient)
			facts := &reconcileFacts{watched: map[string][]vo.Id{}}
			var n string
			var pay vo.Id
			if tc.retarget {
				pay = facts.payment(s.pCash)
				facts.watched[recipient] = []vo.Id{vo.MustParseId(s.pCash)}
				n = seedNotification(t, r, recipient, s.uCash, pay, model.NotificationActive)
			} else {
				pay = facts.payment(s.uCash)
				facts.watched[recipient] = []vo.Id{vo.MustParseId(s.uCash)}
				n = seedNotification(t, r, recipient, s.uCash, pay, model.NotificationCandidate)
			}
			// The wipe parks on this delivery inside its notification step, with
			// the users row and U's accounts already locked.
			parked := seedWarning(t, r.db, s.u, s.uCash)
			blocker, blockerPID := r.pool(t)
			hold, err := blocker.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = hold.Rollback() }()
			if _, err := hold.ExecContext(ctx, `SELECT 1 FROM notification_deliveries WHERE notification_id = $1 FOR UPDATE`, parked.id); err != nil {
				t.Fatal(err)
			}

			wipe := make(chan wipeResult, 1)
			go func() {
				o, err := r.one.Users.Wipe(context.Background(), vo.MustParseId(s.u), nil)
				wipe <- wipeResult{o, err}
			}()
			r.blockedBy(t, "the wipe", r.pid1, blockerPID, make(chan error))

			rec := r.reconcile(r.reconciler(facts, notificationrepo.NewRepo(r.db.Engine, r.tx2)), recipient)
			r.blockedBy(t, "the reconcile", r.pid2, r.pid1, rec)

			if err := hold.Rollback(); err != nil {
				t.Fatal(err)
			}
			waitWipe(t, wipe)
			waitReconcile(t, rec)
			if count(t, r.db, `SELECT COUNT(*) FROM notifications WHERE id = ? OR account_id = ?`, n, s.uCash) != 0 ||
				count(t, r.db, `SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?`, n) != 0 {
				t.Fatal("the warning or a delivery of it survived the wipe")
			}
			if count(t, r.db, `SELECT COUNT(*) FROM notifications WHERE user_id = ?`, s.u) != 0 {
				t.Fatal("a warning of U survived the wipe")
			}
			// A warning recreated for the payment would carry a new id.
			if count(t, r.db, `SELECT COUNT(*) FROM notifications WHERE user_id = ? AND payment_id = ?`, recipient, pay.String()) != 0 {
				t.Fatal("a warning for the payment was recreated during the wipe")
			}
		})
	}
}

// The reverse: a reconcile already holds its share locks and a warning when
// the wipe starts. The wipe must wait at its users or accounts row, before any
// notification table, and both finish.
func TestReconcile_HeldWhenTheWipeStarts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		partner bool
		waitsOn string
	}{
		{"U's candidate", false, "FROM users"},
		{"P's candidate about U's account", true, "FROM accounts"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newLockRig(t)
			s := seedPair(t, r.db)
			ctx := context.Background()
			if err := r.one.Users.AdminMarkDeleted(ctx, s.uEmail); err != nil {
				t.Fatalf("AdminMarkDeleted: %v", err)
			}
			recipient := s.u
			if tc.partner {
				recipient = s.p
			}
			seedChannel(t, r.db, recipient, "tg:"+recipient)
			facts := &reconcileFacts{watched: map[string][]vo.Id{recipient: {vo.MustParseId(s.uCash)}}}
			n := seedNotification(t, r, recipient, s.uCash, facts.payment(s.uCash), model.NotificationCandidate)

			locked := make(chan struct{})
			proceed, release := gate(t)
			repo := pausingRepo{Repo: notificationrepo.NewRepo(r.db.Engine, r.tx2), onLock: func() {
				close(locked)
				proceed()
			}}
			rec := r.reconcileIn(ctx, 60*time.Second, r.reconciler(facts, repo), recipient)
			select {
			case <-locked:
			case err := <-rec:
				t.Fatalf("the reconcile ended before locking the warning: %v", err)
			case <-time.After(10 * time.Second):
				t.Fatal("the reconcile never locked the warning")
			}

			wipe := make(chan wipeResult, 1)
			go func() {
				o, err := r.one.Users.Wipe(context.Background(), vo.MustParseId(s.u), nil)
				wipe <- wipeResult{o, err}
			}()
			r.blockedBy(t, "the wipe", r.pid1, r.pid2, make(chan error))
			var query string
			if err := r.monitor.QueryRow(`SELECT query FROM pg_stat_activity WHERE pid = $1`, r.pid1).Scan(&query); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(query, tc.waitsOn) || !strings.Contains(query, "FOR UPDATE") {
				t.Fatalf("the wipe waits on the reconcile during %q; want its %s FOR UPDATE", strings.Join(strings.Fields(query), " "), tc.waitsOn)
			}

			release()
			waitReconcile(t, rec)
			waitWipe(t, wipe)
			if count(t, r.db, `SELECT COUNT(*) FROM notifications WHERE id = ?`, n) != 0 ||
				count(t, r.db, `SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?`, n) != 0 {
				t.Fatal("the warning or its delivery survived the wipe")
			}
		})
	}
}

// Lock order of one reconcile write: the recipient's users row, then the
// accounts in id order, then notifications. The higher account held elsewhere
// stops the reconcile with the users row and the lower account share-locked
// and no warning touched.
func TestReconcile_TakesUserThenAccountsBeforeNotifications(t *testing.T) {
	r := newLockRig(t)
	s := seedPair(t, r.db)
	ctx := context.Background()
	seedChannel(t, r.db, s.p, "tg:p")
	lower, higher := s.uCash, s.pCash
	if higher < lower {
		lower, higher = higher, lower
	}
	facts := &reconcileFacts{watched: map[string][]vo.Id{s.p: {vo.MustParseId(s.uCash), vo.MustParseId(s.pCash)}}}
	nLower := seedNotification(t, r, s.p, lower, facts.payment(lower), model.NotificationCandidate)
	nHigher := seedNotification(t, r, s.p, higher, facts.payment(higher), model.NotificationCandidate)

	blocker, blockerPID := r.pool(t)
	hold, err := blocker.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback() }()
	if _, err := hold.ExecContext(ctx, `SELECT 1 FROM accounts WHERE id = $1 FOR UPDATE`, higher); err != nil {
		t.Fatal(err)
	}
	rec := r.reconcile(r.reconciler(facts, notificationrepo.NewRepo(r.db.Engine, r.tx2)), s.p)
	r.blockedBy(t, "the reconcile", r.pid2, blockerPID, rec)

	probe := func(query, id string) error {
		tx, err := r.monitor.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		_, err = tx.ExecContext(ctx, query, id)
		return err
	}
	for _, id := range []string{nLower, nHigher} {
		if err := probe(`SELECT 1 FROM notifications WHERE id = $1 FOR UPDATE NOWAIT`, id); err != nil {
			t.Fatalf("the reconcile locked a warning before its accounts: %v", err)
		}
	}
	var pgErr *pgconn.PgError
	if err := probe(`SELECT 1 FROM users WHERE id = $1 FOR UPDATE NOWAIT`, s.p); !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("the recipient's users row is not share-locked before the accounts (probe: %v)", err)
	}
	if err := probe(`SELECT 1 FROM accounts WHERE id = $1 FOR UPDATE NOWAIT`, lower); !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("the lower account is not share-locked before the higher one (probe: %v)", err)
	}

	if err := hold.Rollback(); err != nil {
		t.Fatal(err)
	}
	waitReconcile(t, rec)
	for _, id := range []string{nLower, nHigher} {
		if count(t, r.db, `SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?`, id) != 1 {
			t.Fatal("a promoted warning has no delivery")
		}
	}
}

// historical seeds P's dismissed and resolved warnings about U's account and
// nothing to project: a reconcile of P has nothing to write.
func historical(t *testing.T, r *lockRig, s pair) *reconcileFacts {
	t.Helper()
	seedNotification(t, r, s.p, s.uCash, vo.NewId(), model.NotificationDismissed)
	seedNotification(t, r, s.p, s.uCash, vo.NewId(), model.NotificationResolved)
	return &reconcileFacts{watched: map[string][]vo.Id{}}
}

// A recipient whose only rows are dismissed or resolved warnings about an
// account a wipe holds does not wait for that wipe: nothing is written, so
// nothing is locked, and the worker's lease is not held up.
func TestReconcile_HistoricalRowsDoNotWait(t *testing.T) {
	r := newLockRig(t)
	s := seedPair(t, r.db)
	ctx := context.Background()
	facts := historical(t, r, s)

	blocker, _ := r.pool(t)
	hold, err := blocker.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback() }()
	if _, err := hold.ExecContext(ctx, `SELECT 1 FROM accounts WHERE id = $1 FOR UPDATE`, s.uCash); err != nil {
		t.Fatal(err)
	}
	if _, err := hold.ExecContext(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, s.u); err != nil {
		t.Fatal(err)
	}
	rec := r.reconcile(r.reconciler(facts, notificationrepo.NewRepo(r.db.Engine, r.tx2)), s.p)
	select {
	case err := <-rec:
		if err != nil {
			t.Fatalf("reconcile: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the reconcile waited on the held account although it had nothing to write")
	}
}

// A reconcile with nothing to write takes no users or accounts lock.
func TestReconcile_EmptyPlanTakesNoLocks(t *testing.T) {
	r := newLockRig(t)
	s := seedPair(t, r.db)
	ctx := context.Background()
	facts := historical(t, r, s)

	atCommit := make(chan struct{})
	proceed, release := gate(t)
	hooked := backend.WithCommitHook(ctx, func(context.Context) error {
		close(atCommit)
		proceed()
		return nil
	})
	rec := r.reconcileIn(hooked, 30*time.Second, r.reconciler(facts, notificationrepo.NewRepo(r.db.Engine, r.tx2)), s.p)
	select {
	case <-atCommit:
	case err := <-rec:
		t.Fatalf("the reconcile committed without its write transaction's hook: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the reconcile never reached its commit")
	}
	for _, c := range []struct{ query, id string }{
		{`SELECT 1 FROM users WHERE id = $1 FOR UPDATE NOWAIT`, s.p},
		{`SELECT 1 FROM accounts WHERE id = $1 FOR UPDATE NOWAIT`, s.uCash},
	} {
		tx, err := r.monitor.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tx.ExecContext(ctx, c.query, c.id)
		_ = tx.Rollback()
		if err != nil {
			t.Fatalf("an empty reconcile holds a lock (%s): %v", c.query, err)
		}
	}
	release()
	waitReconcile(t, rec)
}
