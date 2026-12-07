package server_test

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	accountrepo "github.com/econumo/econumo/internal/account/repo"
	categoryrepo "github.com/econumo/econumo/internal/category/repo"
	connectionrepo "github.com/econumo/econumo/internal/connection/repo"
	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	payeerepo "github.com/econumo/econumo/internal/payee/repo"
	recurringrepo "github.com/econumo/econumo/internal/recurring/repo"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	transactionrepo "github.com/econumo/econumo/internal/transaction/repo"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

// perUserSettings answers each user's own range start (default 9-22, rule
// and Inbox on).
type perUserSettings struct {
	noSettings
	hours map[string]int
}

func (s perUserSettings) NotifySettings(_ context.Context, userID vo.Id) (model.NotifySettings, error) {
	ns := model.DefaultNotifySettings()
	if h, ok := s.hours[userID.String()]; ok {
		ns.From = h
	}
	return ns, nil
}

type settableClock struct{ t time.Time }

func (c *settableClock) Now() time.Time { return c.t }

// recipientsEnv is one account shared by its owner with a write member and a
// read-only member, each with a Telegram chat of their own.
type recipientsEnv struct {
	db                    *dbtest.DB
	f                     *fixture.Builder
	svc                   *appnotification.Service
	repo                  *notificationrepo.Repo
	users                 *userrepo.Repo
	client                *telegram.Fake
	clock                 *settableClock
	hours                 map[string]int
	owner, writer, reader string
	joint, pay            string
	loc                   *time.Location
	fence                 func(context.Context) error
}

var recipientsBot = telegram.Bot{ID: 7, Username: "econumo_test_bot"}

func newRecipientsEnv(t *testing.T, links bool) recipientsEnv {
	t.Helper()
	db := dbtest.New(t)
	f := fixture.New(t, db)
	ctx := context.Background()
	owner := f.User(fixture.User{Email: "owner@example.test"})
	writer := f.User(fixture.User{Email: "writer@example.test"})
	reader := f.User(fixture.User{Email: "reader@example.test"})
	joint := f.Account(fixture.Account{UserID: owner, Name: "Joint"})
	f.AccountAccess(joint, writer, int(model.RoleUser))
	f.AccountAccess(joint, reader, int(model.RoleGuest))
	f.Transaction(fixture.Transaction{UserID: owner, AccountID: joint, Type: 1, Amount: "50", SpentAt: "2026-12-01 09:00:00"})
	pay := f.At(time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)).
		Transaction(fixture.Transaction{UserID: writer, AccountID: joint, Type: 0, Amount: "80", SpentAt: "2026-12-07 00:00:00"})

	users := userrepo.NewRepo(db.Engine, db.TX)
	loc, _ := time.LoadLocation("America/Vancouver")
	tg := notificationrepo.NewDestinationRepo(db.Engine, db.TX)
	for i, u := range []string{owner, writer, reader} {
		if err := users.UpdateTimezone(ctx, vo.MustParseId(u), "America/Vancouver"); err != nil {
			t.Fatal(err)
		}
		if !links {
			continue
		}
		if err := tg.ConnectDestination(ctx, model.Destination{ID: vo.NewId(), UserID: vo.MustParseId(u), Provider: model.ProviderTelegram, SenderInstanceID: strconv.FormatInt(recipientsBot.ID, 10),
			Address: strconv.FormatInt(int64(601+i), 10), DisplayName: "chat", ConnectedAt: storedDay(2026, 12, 1)}, nil); err != nil {
			t.Fatal(err)
		}
	}

	accounts := accountrepo.NewRepo(db.Engine, db.TX)
	visible := visibleAccounts{joint: true}
	names := server.NewNotificationNames(payeerepo.NewRepo(db.Engine, db.TX), categoryrepo.NewRepo(db.Engine, db.TX), accounts, visible)
	repo := notificationrepo.NewRepo(db.Engine, db.TX)
	client := telegram.NewFake(recipientsBot)
	clock := &settableClock{}
	hours := map[string]int{}
	svc := appnotification.NewService(appnotification.Deps{
		Repo: repo, Destinations: tg,
		Users:        server.NewNotificationUsers(perUserSettings{hours: hours}, users),
		Accounts:     server.NewNotificationAccounts(accounts, visible, currencyrepo.New(db.Engine, db.TX)),
		Transactions: server.NewNotificationTransactions(transactionrepo.NewRepo(db.Engine, db.TX), names),
		Recurring:    server.NewNotificationRecurring(recurringrepo.NewRepo(db.Engine, db.TX), accounts, names),
		Tx:           db.TX, Clock: clock, TelegramAvailable: true, TelegramClient: client,
	})
	svc.SetBot(recipientsBot)
	return recipientsEnv{db: db, f: f, svc: svc, repo: repo, users: users, client: client, clock: clock, hours: hours,
		owner: owner, writer: writer, reader: reader, joint: joint, pay: pay, loc: loc,
		fence: func(context.Context) error { return nil }}
}

func (e recipientsEnv) at(hh, mm int) time.Time {
	return time.Date(2026, 12, 5, hh, mm, 0, 0, e.loc)
}

// reconcileAll runs one reconciler pass over the users the worker would pick.
func (e recipientsEnv) reconcileAll(t *testing.T, now time.Time) {
	t.Helper()
	ctx := context.Background()
	ids, err := e.svc.UsersToReconcile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if err := e.svc.ReconcileUser(ctx, id, now, e.fence); err != nil {
			t.Fatal(err)
		}
	}
}

func (e recipientsEnv) rows(t *testing.T, user string) []*model.Notification {
	t.Helper()
	rows, err := e.repo.ListForUser(context.Background(), vo.MustParseId(user))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func (e recipientsEnv) one(t *testing.T, user string, want model.NotificationState) *model.Notification {
	t.Helper()
	rows := e.rows(t, user)
	if len(rows) != 1 || rows[0].State != want || rows[0].PaymentID.String() != e.pay || rows[0].AccountID.String() != e.joint {
		t.Fatalf("rows of %s = %v, want one %s row on the joint account", user, describeRows(rows), want)
	}
	return rows[0]
}

func (e recipientsEnv) promote(t *testing.T) {
	t.Helper()
	e.reconcileAll(t, e.at(10, 0))
	e.reconcileAll(t, e.at(10, 5))
}

func (e recipientsEnv) dispatch(t *testing.T, now time.Time) []int64 {
	t.Helper()
	e.clock.t = now
	before := len(e.client.Sent())
	if err := e.svc.DispatchOnce(context.Background(), now, e.fence); err != nil {
		t.Fatal(err)
	}
	var chats []int64
	for _, m := range e.client.Sent()[before:] {
		chats = append(chats, m.ChatID)
	}
	slices.Sort(chats)
	return chats
}

func (e recipientsEnv) list(t *testing.T, user string) []model.NotificationListItem {
	t.Helper()
	res, err := e.svc.List(context.Background(), vo.MustParseId(user))
	if err != nil {
		t.Fatal(err)
	}
	return res.Items
}

// TestNotificationRecipients covers who is warned about a shared account:
// every user with write access, each judged and delivered to on their own.
func TestNotificationRecipients(t *testing.T) {
	t.Run("owner and write member each get a row and a message, read-only member nothing", func(t *testing.T) {
		e := newRecipientsEnv(t, true)
		ids, err := e.svc.UsersToReconcile(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(ids, vo.MustParseId(e.reader).Equal) || !slices.ContainsFunc(ids, vo.MustParseId(e.writer).Equal) {
			t.Fatalf("users to reconcile = %v, want the writer and not the reader", ids)
		}
		if err := e.svc.ReconcileUser(context.Background(), vo.MustParseId(e.reader), e.at(10, 0), e.fence); err != nil {
			t.Fatal(err)
		}
		e.promote(t)
		ownerRow := e.one(t, e.owner, model.NotificationActive)
		writerRow := e.one(t, e.writer, model.NotificationActive)
		if ownerRow.ID.Equal(writerRow.ID) || writerRow.Needed.String() != "30" {
			t.Fatalf("owner row %+v, writer row %+v", ownerRow, writerRow)
		}
		if rows := e.rows(t, e.reader); len(rows) != 0 {
			t.Fatalf("reader rows = %+v", rows)
		}

		if chats := e.dispatch(t, e.at(10, 6)); !slices.Equal(chats, []int64{601, 602}) {
			t.Fatalf("sent to chats %v, want the owner's and the writer's", chats)
		}
		for _, n := range []*model.Notification{ownerRow, writerRow} {
			ds, err := e.repo.Deliveries(context.Background(), n.ID)
			if err != nil || len(ds) != 1 || ds[0].Status != model.DeliverySent {
				t.Fatalf("deliveries of %s = %+v, %v", n.UserID, ds, err)
			}
		}
	})

	t.Run("list for the write member, not for the read-only member", func(t *testing.T) {
		e := newRecipientsEnv(t, false)
		e.promote(t)
		e.clock.t = e.at(10, 6)
		items := e.list(t, e.writer)
		if len(items) != 1 || items[0].AccountId != e.joint || items[0].AccountName != "Joint" || items[0].PaymentId != e.pay ||
			items[0].Needed != "30.00" {
			t.Fatalf("writer items = %+v", items)
		}
		if items := e.list(t, e.reader); len(items) != 0 {
			t.Fatalf("reader items = %+v", items)
		}
	})

	t.Run("dismissal by one recipient leaves the other's warning", func(t *testing.T) {
		e := newRecipientsEnv(t, false)
		e.promote(t)
		e.clock.t = e.at(10, 6)
		w := e.one(t, e.writer, model.NotificationActive)
		if _, err := e.svc.Dismiss(context.Background(), vo.MustParseId(e.writer), model.DismissNotificationRequest{Id: w.ID.String()}); err != nil {
			t.Fatal(err)
		}
		o := e.one(t, e.owner, model.NotificationActive)
		if _, err := e.svc.Dismiss(context.Background(), vo.MustParseId(e.writer), model.DismissNotificationRequest{Id: o.ID.String()}); err == nil {
			t.Fatal("the writer dismissed the owner's warning")
		}
		e.reconcileAll(t, e.at(10, 10))
		e.one(t, e.writer, model.NotificationDismissed)
		e.one(t, e.owner, model.NotificationActive)
		if items := e.list(t, e.owner); len(items) != 1 {
			t.Fatalf("owner items = %+v", items)
		}
		if items := e.list(t, e.writer); len(items) != 0 {
			t.Fatalf("writer items = %+v", items)
		}
	})

	t.Run("member's hidden folder hides the account only from the member", func(t *testing.T) {
		e := newRecipientsEnv(t, false)
		e.promote(t)
		folder := e.f.Folder(fixture.Folder{UserID: e.writer, Name: "Hidden", Hidden: true})
		e.f.AccountInFolder(folder, e.joint)
		e.reconcileAll(t, e.at(10, 10))
		e.one(t, e.writer, model.NotificationResolved)
		e.one(t, e.owner, model.NotificationActive)
	})

	t.Run("member's own range start", func(t *testing.T) {
		e := newRecipientsEnv(t, true)
		e.hours[e.writer] = 12
		e.promote(t)
		e.one(t, e.owner, model.NotificationActive)
		e.one(t, e.writer, model.NotificationCandidate)
		if chats := e.dispatch(t, e.at(10, 6)); !slices.Equal(chats, []int64{601}) {
			t.Fatalf("sent to chats %v, want the owner's only", chats)
		}
		e.reconcileAll(t, e.at(12, 0))
		e.one(t, e.writer, model.NotificationActive)
		if chats := e.dispatch(t, e.at(12, 1)); !slices.Equal(chats, []int64{602}) {
			t.Fatalf("sent to chats %v, want the writer's", chats)
		}
	})

	t.Run("member's own timezone", func(t *testing.T) {
		e := newRecipientsEnv(t, true)
		if err := e.users.UpdateTimezone(context.Background(), vo.MustParseId(e.writer), "Asia/Tokyo"); err != nil {
			t.Fatal(err)
		}
		tokyo, _ := time.LoadLocation("Asia/Tokyo")
		// 10:05 in Vancouver is the small hours of Dec 6 in Tokyo, before the
		// writer's window.
		e.promote(t)
		e.one(t, e.owner, model.NotificationActive)
		e.one(t, e.writer, model.NotificationCandidate)
		e.reconcileAll(t, time.Date(2026, 12, 6, 8, 59, 0, 0, tokyo))
		e.one(t, e.writer, model.NotificationCandidate)
		e.reconcileAll(t, time.Date(2026, 12, 6, 9, 0, 0, 0, tokyo))
		e.one(t, e.writer, model.NotificationActive)
	})

	t.Run("share made read-only: the member's row resolves and its message is not sent", func(t *testing.T) {
		e := newRecipientsEnv(t, true)
		e.promote(t)
		if _, err := e.db.Raw.Exec(e.db.Rebind("UPDATE accounts_access SET role = ? WHERE account_id = ? AND user_id = ?"),
			int(model.RoleGuest), e.joint, e.writer); err != nil {
			t.Fatal(err)
		}
		if chats := e.dispatch(t, e.at(10, 6)); !slices.Equal(chats, []int64{601}) {
			t.Fatalf("sent to chats %v, want the owner's only", chats)
		}
		e.one(t, e.writer, model.NotificationResolved)
		e.clock.t = e.at(10, 7)
		if items := e.list(t, e.writer); len(items) != 0 {
			t.Fatalf("writer items = %+v", items)
		}
		e.reconcileAll(t, e.at(10, 10))
		e.one(t, e.writer, model.NotificationResolved)
		e.one(t, e.owner, model.NotificationActive)
	})

	t.Run("share revoked: the reconciler resolves the member's row and its message is not sent", func(t *testing.T) {
		e := newRecipientsEnv(t, true)
		e.promote(t)
		if _, err := e.db.Raw.Exec(e.db.Rebind("DELETE FROM accounts_access WHERE account_id = ? AND user_id = ?"), e.joint, e.writer); err != nil {
			t.Fatal(err)
		}
		e.clock.t = e.at(10, 6)
		if items := e.list(t, e.writer); len(items) != 0 {
			t.Fatalf("writer items = %+v", items)
		}
		// The writer now has no account at all; the open row keeps them in
		// the reconciler's list.
		e.reconcileAll(t, e.at(10, 6))
		e.one(t, e.writer, model.NotificationResolved)
		if chats := e.dispatch(t, e.at(10, 7)); !slices.Equal(chats, []int64{601}) {
			t.Fatalf("sent to chats %v, want the owner's only", chats)
		}
	})
}

// TestNotificationRecipients_WriteRuleMatchesTransactions pins the watched
// account SQL to the transaction feature's write-access check (owner, or
// HasWriteGrant), so the two never drift apart.
func TestNotificationRecipients_WriteRuleMatchesTransactions(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	ctx := context.Background()
	owner := f.User(fixture.User{})
	grants := connectionrepo.NewAccountAccessResolver(connectionrepo.NewRepo(db.Engine, db.TX))
	accounts := server.NewNotificationAccounts(accountrepo.NewRepo(db.Engine, db.TX), visibleAccounts{}, currencyrepo.New(db.Engine, db.TX))
	n := 0
	for _, role := range []model.Role{model.RoleAdmin, model.RoleUser, model.RoleGuest} {
		for _, accepted := range []bool{true, false} {
			n++
			member := f.User(fixture.User{Email: fmt.Sprintf("member%d@example.test", n)})
			acct := f.Account(fixture.Account{UserID: owner})
			if accepted {
				f.AccountAccess(acct, member, int(role))
			} else {
				f.AccountAccessPending(acct, member, int(role))
			}
			want, err := grants.HasWriteGrant(ctx, vo.MustParseId(acct), vo.MustParseId(member))
			if err != nil {
				t.Fatal(err)
			}
			watched, err := accounts.WatchedAccounts(ctx, vo.MustParseId(member))
			if err != nil {
				t.Fatal(err)
			}
			got := slices.ContainsFunc(watched, func(a appnotification.WatchedAccount) bool { return a.ID.String() == acct })
			if got != want {
				t.Errorf("role %d accepted %v: watched = %v, HasWriteGrant = %v", role, accepted, got, want)
			}
		}
	}
}

func describeRows(rows []*model.Notification) []string {
	var out []string
	for _, n := range rows {
		out = append(out, fmt.Sprintf("%s %s %s", n.State, n.PaymentKind, n.PaymentID))
	}
	return out
}

// TestNotificationList_OmitsTransferTemplateToDeletedAccount: a recurring
// transfer whose recipient was soft-deleted can be neither posted nor
// removed, so the projection drops it; the list must not show its warning
// either, and must not touch the row.
func TestNotificationList_OmitsTransferTemplateToDeletedAccount(t *testing.T) {
	e := newRecipientsEnv(t, false)
	ctx := context.Background()
	savings := e.f.Account(fixture.Account{UserID: e.owner, Name: "Savings"})
	created := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	recipient := vo.MustParseId(savings)
	tpl := model.NewRecurringTransaction(model.RecurringNewState{
		ID: vo.NewId(), UserID: vo.MustParseId(e.owner), Type: model.TransactionTypeTransfer, AccountID: vo.MustParseId(e.joint),
		AccountRecipID: &recipient, Amount: "60", Schedule: model.RecurringScheduleMonthly,
		NextPaymentAt: storedDay(2026, 12, 6), ScheduledDay: 6, CreatedAt: created, UpdatedAt: created,
	})
	if err := recurringrepo.NewRepo(e.db.Engine, e.db.TX).Save(ctx, tpl); err != nil {
		t.Fatal(err)
	}
	// Brings the balance back to zero after the template so the real payment
	// crosses zero again and keeps its own warning.
	e.f.Transaction(fixture.Transaction{UserID: e.owner, AccountID: e.joint, Type: 1, Amount: "10", SpentAt: "2026-12-07 00:00:00"})
	e.promote(t)
	e.clock.t = e.at(10, 6)
	listed := func() []string {
		var out []string
		for _, it := range e.list(t, e.owner) {
			out = append(out, it.PaymentId)
		}
		return out
	}
	if got := listed(); !slices.Contains(got, tpl.ID.String()) {
		t.Fatalf("listed payments = %v, want the transfer template", got)
	}

	if _, err := e.db.Raw.Exec(e.db.Rebind("UPDATE accounts SET is_deleted = TRUE WHERE id = ?"), savings); err != nil {
		t.Fatal(err)
	}
	if got := listed(); slices.Contains(got, tpl.ID.String()) || !slices.Contains(got, e.pay) {
		t.Fatalf("listed payments = %v, want the real payment only", got)
	}
	for _, n := range e.rows(t, e.owner) {
		if n.PaymentID.Equal(tpl.ID) && n.State != model.NotificationActive {
			t.Fatalf("listing changed the template's row: %s", n.State)
		}
	}
}
