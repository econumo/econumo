package server_test

import (
	"context"
	"slices"
	"testing"
	"time"

	accountrepo "github.com/econumo/econumo/internal/account/repo"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	recurringrepo "github.com/econumo/econumo/internal/recurring/repo"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	transactionrepo "github.com/econumo/econumo/internal/transaction/repo"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

func storedDay(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func TestNotificationFacts_Adapters(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	ctx := context.Background()
	user := f.User(fixture.User{})
	acct := f.Account(fixture.Account{UserID: user, Name: "Checking"})
	other := f.Account(fixture.Account{UserID: user, Name: "Savings"})

	accounts := server.NewNotificationAccounts(accountrepo.NewRepo(db.Engine, db.TX))
	watched, err := accounts.WatchedAccounts(ctx, vo.MustParseId(user))
	if err != nil || len(watched) != 2 {
		t.Fatalf("watched = %+v, err = %v", watched, err)
	}

	f.Transaction(fixture.Transaction{UserID: user, AccountID: acct, Type: 1, Amount: "100", SpentAt: "2026-12-04 23:59:59"})
	f.Transaction(fixture.Transaction{UserID: user, AccountID: acct, Type: 0, Amount: "30", SpentAt: "2026-12-05 00:00:00"})
	created := time.Date(2026, 12, 3, 7, 30, 0, 0, time.UTC)
	transfer := f.At(created).Transaction(fixture.Transaction{
		UserID: user, AccountID: other, Type: 2, Amount: "20", SpentAt: "2026-12-06 10:00:00",
		AccountRecipientID: acct, AmountRecipient: "19.5",
	})
	f.Transaction(fixture.Transaction{UserID: user, AccountID: acct, Type: 0, Amount: "5", SpentAt: "2026-12-09 00:00:00"})

	opening, err := accounts.OpeningBalance(ctx, vo.MustParseId(acct), storedDay(2026, 12, 5))
	if err != nil || opening.String() != "100" {
		t.Fatalf("opening = %s, err = %v", opening, err)
	}

	txs := server.NewNotificationTransactions(transactionrepo.NewRepo(db.Engine, db.TX))
	rows, err := txs.InWindow(ctx, vo.MustParseId(acct), storedDay(2026, 12, 5), storedDay(2026, 12, 9))
	if err != nil || len(rows) != 2 {
		t.Fatalf("window rows = %+v, err = %v", rows, err)
	}
	var tr *appnotification.RealTx
	for i := range rows {
		if rows[i].ID.String() == transfer {
			tr = &rows[i]
		}
	}
	if tr == nil || tr.RecipientID == nil || tr.RecipientID.String() != acct || tr.AmountRecipient.String() != "19.5" ||
		tr.Amount.String() != "20" || tr.RecipientSortKey == "" || !tr.CreatedAt.Equal(created) {
		t.Fatalf("transfer = %+v", tr)
	}

	rec := recurringrepo.NewRepo(db.Engine, db.TX)
	open := model.NewRecurringTransaction(model.RecurringNewState{
		ID: vo.NewId(), UserID: vo.MustParseId(user), Type: model.TransactionTypeExpense, AccountID: vo.MustParseId(acct),
		Amount: "10", Schedule: model.RecurringScheduleMonthly, NextPaymentAt: storedDay(2026, 12, 6), ScheduledDay: 6,
		CreatedAt: created, UpdatedAt: created,
	})
	done := model.NewRecurringTransaction(model.RecurringNewState{
		ID: vo.NewId(), UserID: vo.MustParseId(user), Type: model.TransactionTypeExpense, AccountID: vo.MustParseId(acct),
		Amount: "10", Schedule: model.RecurringScheduleMonthly, NextPaymentAt: storedDay(2026, 12, 6), ScheduledDay: 6,
		CreatedAt: created, UpdatedAt: created,
	})
	done.CompletedAt = &created
	gone := f.Account(fixture.Account{UserID: user, Name: "Closed", Deleted: true})
	newTransfer := func(recipient string) *model.RecurringTransaction {
		r := vo.MustParseId(recipient)
		return model.NewRecurringTransaction(model.RecurringNewState{
			ID: vo.NewId(), UserID: vo.MustParseId(user), Type: model.TransactionTypeTransfer, AccountID: vo.MustParseId(acct),
			AccountRecipID: &r, Amount: "10", Schedule: model.RecurringScheduleMonthly, NextPaymentAt: storedDay(2026, 12, 6), ScheduledDay: 6,
			CreatedAt: created, UpdatedAt: created,
		})
	}
	toLive, toDeleted := newTransfer(other), newTransfer(gone)
	for _, rt := range []*model.RecurringTransaction{open, done, toLive, toDeleted} {
		if err := rec.Save(ctx, rt); err != nil {
			t.Fatal(err)
		}
	}
	templates, err := server.NewNotificationRecurring(rec, accountrepo.NewRepo(db.Engine, db.TX)).OutgoingTemplates(ctx, vo.MustParseId(acct))
	var ids []vo.Id
	for _, tpl := range templates {
		ids = append(ids, tpl.ID)
	}
	if err != nil || len(ids) != 2 || !slices.ContainsFunc(ids, open.ID.Equal) || !slices.ContainsFunc(ids, toLive.ID.Equal) {
		t.Fatalf("templates = %v, want the open expense and the transfer to a live account; err = %v", ids, err)
	}
}

type reconcileEnv struct {
	db    *dbtest.DB
	f     *fixture.Builder
	svc   *appnotification.Service
	repo  *notificationrepo.Repo
	user  string
	acct  string
	loc   *time.Location
	fence func(context.Context) error
}

func newReconcileEnv(t *testing.T) reconcileEnv {
	t.Helper()
	db := dbtest.New(t)
	f := fixture.New(t, db)
	ctx := context.Background()
	user := f.User(fixture.User{})
	acct := f.Account(fixture.Account{UserID: user, Name: "Checking"})
	users := userrepo.NewRepo(db.Engine, db.TX)
	if err := users.UpdateTimezone(ctx, vo.MustParseId(user), "America/Vancouver"); err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("America/Vancouver")
	repo := notificationrepo.NewRepo(db.Engine, db.TX)
	svc := appnotification.NewService(appnotification.Deps{
		Repo: repo, Telegram: notificationrepo.NewTelegramRepo(db.Engine, db.TX),
		Users:        server.NewNotificationUsers(noSettings{}, users),
		Accounts:     server.NewNotificationAccounts(accountrepo.NewRepo(db.Engine, db.TX)),
		Transactions: server.NewNotificationTransactions(transactionrepo.NewRepo(db.Engine, db.TX)),
		Recurring:    server.NewNotificationRecurring(recurringrepo.NewRepo(db.Engine, db.TX), accountrepo.NewRepo(db.Engine, db.TX)),
		Tx:           db.TX,
	})
	return reconcileEnv{db: db, f: f, svc: svc, repo: repo, user: user, acct: acct, loc: loc,
		fence: func(context.Context) error { return nil }}
}

func (e reconcileEnv) reconcile(t *testing.T, hh, mm int) []*model.Notification {
	t.Helper()
	ctx := context.Background()
	if err := e.svc.ReconcileUser(ctx, vo.MustParseId(e.user), time.Date(2026, 12, 5, hh, mm, 0, 0, e.loc), e.fence); err != nil {
		t.Fatal(err)
	}
	rows, err := e.repo.ListForUser(ctx, vo.MustParseId(e.user))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// TestNotificationFacts_ReconcileOverRealStorage runs the reconciler on the
// production adapters: stored spent_at wall clock, created_at instants,
// deletion and hidden folders.
func TestNotificationFacts_ReconcileOverRealStorage(t *testing.T) {
	setup := func(t *testing.T) (reconcileEnv, string) {
		e := newReconcileEnv(t)
		e.f.Transaction(fixture.Transaction{UserID: e.user, AccountID: e.acct, Type: 1, Amount: "50", SpentAt: "2026-12-01 09:00:00"})
		// 06:00 UTC on Dec 5 is 22:00 on Dec 4 in Vancouver: entered in advance.
		pay := e.f.At(time.Date(2026, 12, 5, 6, 0, 0, 0, time.UTC)).
			Transaction(fixture.Transaction{UserID: e.user, AccountID: e.acct, Type: 0, Amount: "80", SpentAt: "2026-12-05 00:00:00"})
		return e, pay
	}
	promote := func(t *testing.T, e reconcileEnv, pay string) {
		t.Helper()
		e.reconcile(t, 10, 0)
		rows := e.reconcile(t, 10, 5)
		if len(rows) != 1 || rows[0].State != model.NotificationActive || rows[0].PaymentID.String() != pay ||
			rows[0].Needed.String() != "30" || !rows[0].PaymentDate.Equal(storedDay(2026, 12, 5)) {
			t.Fatalf("rows = %+v", rows)
		}
	}

	t.Run("promoted from stored rows", func(t *testing.T) {
		e, pay := setup(t)
		promote(t, e, pay)
	})
	t.Run("account deleted resolves", func(t *testing.T) {
		e, pay := setup(t)
		promote(t, e, pay)
		if _, err := e.db.Raw.Exec(e.db.Rebind("UPDATE accounts SET is_deleted = TRUE WHERE id = ?"), e.acct); err != nil {
			t.Fatal(err)
		}
		if rows := e.reconcile(t, 10, 10); len(rows) != 1 || rows[0].State != model.NotificationResolved {
			t.Fatalf("rows = %+v", rows)
		}
	})
	t.Run("account moved into a hidden folder resolves", func(t *testing.T) {
		e, pay := setup(t)
		promote(t, e, pay)
		folder := e.f.Folder(fixture.Folder{UserID: e.user, Name: "Hidden", Hidden: true})
		e.f.AccountInFolder(folder, e.acct)
		if rows := e.reconcile(t, 10, 10); len(rows) != 1 || rows[0].State != model.NotificationResolved {
			t.Fatalf("rows = %+v", rows)
		}
	})
}
