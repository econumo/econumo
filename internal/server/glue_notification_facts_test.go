package server_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	accountrepo "github.com/econumo/econumo/internal/account/repo"
	categoryrepo "github.com/econumo/econumo/internal/category/repo"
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

func storedDay(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func TestNotificationFacts_Adapters(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	ctx := context.Background()
	user := f.User(fixture.User{})
	acct := f.Account(fixture.Account{UserID: user, Name: "Checking"})
	other := f.Account(fixture.Account{UserID: user, Name: "Savings"})

	accounts := server.NewNotificationAccounts(accountrepo.NewRepo(db.Engine, db.TX), visibleAccounts{}, currencyrepo.New(db.Engine, db.TX))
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

	txs := server.NewNotificationTransactions(transactionrepo.NewRepo(db.Engine, db.TX), nil)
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
	templates, err := server.NewNotificationRecurring(rec, accountrepo.NewRepo(db.Engine, db.TX), nil).OutgoingTemplates(ctx, vo.MustParseId(acct))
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
		Repo: repo, Destinations: notificationrepo.NewDestinationRepo(db.Engine, db.TX),
		Users:        server.NewNotificationUsers(noSettings{}, users),
		Accounts:     server.NewNotificationAccounts(accountrepo.NewRepo(db.Engine, db.TX), visibleAccounts{}, currencyrepo.New(db.Engine, db.TX)),
		Transactions: server.NewNotificationTransactions(transactionrepo.NewRepo(db.Engine, db.TX), nil),
		Recurring:    server.NewNotificationRecurring(recurringrepo.NewRepo(db.Engine, db.TX), accountrepo.NewRepo(db.Engine, db.TX), nil),
		Tx:           db.TX,
		// a sender for promotion to bind Telegram deliveries to
		TelegramAvailable: true, TelegramClient: telegram.NewFake(telegram.Bot{ID: 7, Username: "econumo_test_bot"}),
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
	rows, err := e.repo.ListLowBalance(ctx, vo.MustParseId(e.user))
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

// visibleAccounts stands in for the account service's visible list.
type visibleAccounts map[string]bool

func (v visibleAccounts) VisibleAccountIDs(context.Context, vo.Id) ([]vo.Id, error) {
	var out []vo.Id
	for id, ok := range v {
		if ok {
			out = append(out, vo.MustParseId(id))
		}
	}
	return out, nil
}

func TestNotificationFacts_Names(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	ctx := context.Background()
	user := f.User(fixture.User{})
	viewer := vo.MustParseId(user)
	eur := f.Currency(fixture.Currency{Code: "EUR", Symbol: "€"})
	acct := f.Account(fixture.Account{UserID: user, Name: "Check\u202eing", CurrencyID: eur})
	seen := f.Account(fixture.Account{UserID: user, Name: "Savings"})
	hidden := f.Account(fixture.Account{UserID: user, Name: "Secret"})
	payee := f.Payee(fixture.Payee{UserID: user, Name: "Land\x07lord"})
	category := f.Category(fixture.Category{UserID: user, Name: "Housing"})
	visible := visibleAccounts{acct: true, seen: true}

	accountsRepo := accountrepo.NewRepo(db.Engine, db.TX)
	names := server.NewNotificationNames(payeerepo.NewRepo(db.Engine, db.TX), categoryrepo.NewRepo(db.Engine, db.TX), accountsRepo, visible)
	txs := server.NewNotificationTransactions(transactionrepo.NewRepo(db.Engine, db.TX), names)
	accounts := server.NewNotificationAccounts(accountsRepo, visible, currencyrepo.New(db.Engine, db.TX))

	name, vis, err := accounts.AccountName(ctx, viewer, vo.MustParseId(acct))
	if err != nil || name != "Checking" || !vis {
		t.Fatalf("AccountName = %q, %v, %v", name, vis, err)
	}
	if _, vis, _ := accounts.AccountName(ctx, viewer, vo.MustParseId(hidden)); vis {
		t.Fatal("hidden account reported visible")
	}
	if c, err := accounts.Currency(ctx, vo.MustParseId(acct)); err != nil || c.Code != "EUR" || c.Symbol != "€" || c.FractionDigits != 2 {
		t.Fatalf("Currency = %+v, %v", c, err)
	}

	tx := func(ft fixture.Transaction) vo.Id {
		ft.UserID, ft.AccountID, ft.Amount, ft.SpentAt = user, acct, "10", "2026-12-06 00:00:00"
		return vo.MustParseId(f.Transaction(ft))
	}
	long := strings.Repeat("d", 100)
	cases := []struct {
		label string
		id    vo.Id
		kind  appnotification.NameKind
		want  *string
	}{
		{"payee first", tx(fixture.Transaction{PayeeID: payee, CategoryID: category, Description: "memo"}), appnotification.NameKindPayment, ptr("Landlord")},
		{"then category", tx(fixture.Transaction{CategoryID: category, Description: "memo"}), appnotification.NameKindPayment, ptr("Housing")},
		{"then description, cut", tx(fixture.Transaction{Description: long}), appnotification.NameKindPayment, ptr(strings.Repeat("d", 64) + "…")},
		{"nothing", tx(fixture.Transaction{}), appnotification.NameKindPayment, ptr("")},
		{"visible recipient", tx(fixture.Transaction{Type: 2, AccountRecipientID: seen, AmountRecipient: "10"}), appnotification.NameKindTransfer, ptr("Savings")},
		{"hidden recipient", tx(fixture.Transaction{Type: 2, AccountRecipientID: hidden, AmountRecipient: "10"}), appnotification.NameKindTransfer, nil},
	}
	for _, c := range cases {
		got, err := txs.PaymentName(ctx, viewer, c.id)
		if err != nil {
			t.Fatalf("%s: %v", c.label, err)
		}
		if got.Kind != c.kind || (got.Name == nil) != (c.want == nil) || (got.Name != nil && *got.Name != *c.want) {
			t.Errorf("%s: label = %s %v, want %s %v", c.label, got.Kind, deref(got.Name), c.kind, deref(c.want))
		}
	}

	// A hard-deleted recipient leaves the transfer's recipient NULL; the
	// projection and the balance still count it out of the source.
	orphaned := tx(fixture.Transaction{Type: 2, AccountRecipientID: seen, AmountRecipient: "10"})
	if _, err := db.Raw.ExecContext(ctx, db.Rebind("UPDATE transactions SET account_recipient_id = NULL WHERE id = ?"), orphaned.String()); err != nil {
		t.Fatal(err)
	}
	if rows, err := txs.InWindow(ctx, vo.MustParseId(acct), storedDay(2026, 12, 6), storedDay(2026, 12, 7)); err != nil ||
		!slices.ContainsFunc(rows, func(r appnotification.RealTx) bool { return r.ID == orphaned && r.RecipientID == nil }) {
		t.Fatalf("window rows = %+v, %v; want the transfer with no recipient", rows, err)
	}

	rec := recurringrepo.NewRepo(db.Engine, db.TX)
	p := vo.MustParseId(payee)
	created := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	tpl := model.NewRecurringTransaction(model.RecurringNewState{
		ID: vo.NewId(), UserID: viewer, Type: model.TransactionTypeExpense, AccountID: vo.MustParseId(acct), PayeeID: &p,
		Amount: "10", Schedule: model.RecurringScheduleMonthly, NextPaymentAt: storedDay(2026, 12, 6), ScheduledDay: 6,
		CreatedAt: created, UpdatedAt: created,
	})
	if err := rec.Save(ctx, tpl); err != nil {
		t.Fatal(err)
	}
	templates := server.NewNotificationRecurring(rec, accountsRepo, names)
	if got, err := templates.TemplateName(ctx, viewer, tpl.ID); err != nil || got.Kind != appnotification.NameKindPayment || got.Name == nil || *got.Name != "Landlord" {
		t.Fatalf("TemplateName = %+v, %v", got, err)
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// TestNotificationFacts_DispatchOverRealStorage sends one warning through the
// production adapters, which run inside the dispatcher's claim transaction.
func TestNotificationFacts_DispatchOverRealStorage(t *testing.T) {
	e := newReconcileEnv(t)
	ctx := context.Background()
	user := vo.MustParseId(e.user)
	savings := e.f.Account(fixture.Account{UserID: e.user, Name: "Savings"})
	e.f.Transaction(fixture.Transaction{UserID: e.user, AccountID: e.acct, Type: 1, Amount: "50", SpentAt: "2026-12-01 09:00:00"})
	e.f.At(time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)).Transaction(fixture.Transaction{
		UserID: e.user, AccountID: e.acct, Type: 2, Amount: "80", SpentAt: "2026-12-07 00:00:00",
		AccountRecipientID: savings, AmountRecipient: "80",
	})
	bot := telegram.Bot{ID: 7, Username: "econumo_test_bot"}
	tg := notificationrepo.NewDestinationRepo(e.db.Engine, e.db.TX)
	if err := tg.ConnectDestination(ctx, model.Destination{ID: vo.NewId(), UserID: user, Provider: model.ProviderTelegram, SenderInstanceID: strconv.FormatInt(bot.ID, 10), Address: strconv.FormatInt(501, 10), DisplayName: "me", ConnectedAt: storedDay(2026, 12, 1)}, nil); err != nil {
		t.Fatal(err)
	}
	e.reconcile(t, 10, 0)
	rows := e.reconcile(t, 10, 5)
	if len(rows) != 1 || rows[0].State != model.NotificationActive {
		t.Fatalf("rows = %+v", rows)
	}

	accounts := accountrepo.NewRepo(e.db.Engine, e.db.TX)
	visible := visibleAccounts{e.acct: true, savings: true}
	names := server.NewNotificationNames(payeerepo.NewRepo(e.db.Engine, e.db.TX), categoryrepo.NewRepo(e.db.Engine, e.db.TX), accounts, visible)
	client := telegram.NewFake(bot)
	svc := appnotification.NewService(appnotification.Deps{
		Repo: e.repo, Destinations: tg,
		Users:        server.NewNotificationUsers(noSettings{}, userrepo.NewRepo(e.db.Engine, e.db.TX)),
		Accounts:     server.NewNotificationAccounts(accounts, visible, currencyrepo.New(e.db.Engine, e.db.TX)),
		Transactions: server.NewNotificationTransactions(transactionrepo.NewRepo(e.db.Engine, e.db.TX), names),
		Recurring:    server.NewNotificationRecurring(recurringrepo.NewRepo(e.db.Engine, e.db.TX), accounts, names),
		Tx:           e.db.TX, TelegramAvailable: true, TelegramClient: client,
	})
	svc.SetBot(bot)
	if err := svc.DispatchOnce(ctx, model.ProviderTelegram, time.Date(2026, 12, 5, 10, 6, 0, 0, e.loc), appnotification.LeaseHold{Generation: 1, Fence: e.fence}); err != nil {
		t.Fatal(err)
	}
	sent := client.Sent()
	if len(sent) != 1 || sent[0].ChatID != 501 {
		t.Fatalf("sent = %+v", sent)
	}
	for _, want := range []string{"Checking", "Transfer to Savings: 80.00 USD", "on Dec 7", "Add 30.00 USD"} {
		if !strings.Contains(sent[0].Text, want) {
			t.Errorf("message %q lacks %q", sent[0].Text, want)
		}
	}
	ds, err := e.repo.Deliveries(ctx, rows[0].ID)
	if err != nil || len(ds) != 1 || ds[0].Status != model.DeliverySent {
		t.Fatalf("deliveries = %+v, %v", ds, err)
	}
}

// TestNotificationFacts_CreditCardLimitOverRealStorage drives a credit card's
// warning through the production adapters: the kind and limit come from the
// stored account row.
func TestNotificationFacts_CreditCardLimitOverRealStorage(t *testing.T) {
	fence := func(context.Context) error { return nil }
	setup := func(t *testing.T) *cardEnv {
		t.Helper()
		db := dbtest.New(t)
		f := fixture.New(t, db)
		ctx := context.Background()
		user := f.User(fixture.User{})
		card := f.Account(fixture.Account{UserID: user, Name: "Card"})
		users := userrepo.NewRepo(db.Engine, db.TX)
		if err := users.UpdateTimezone(ctx, vo.MustParseId(user), "America/Vancouver"); err != nil {
			t.Fatal(err)
		}
		loc, _ := time.LoadLocation("America/Vancouver")
		accounts := accountrepo.NewRepo(db.Engine, db.TX)
		e := &cardEnv{repo: notificationrepo.NewRepo(db.Engine, db.TX), accounts: accounts, client: telegram.NewFake(recipientsBot),
			clock: &settableClock{}, user: vo.MustParseId(user), card: vo.MustParseId(card), loc: loc}
		e.setLimit(t, "2000")

		f.Transaction(fixture.Transaction{UserID: user, AccountID: card, Type: 0, Amount: "1800", SpentAt: "2026-12-01 09:00:00"})
		created := storedDay(2026, 12, 1)
		if err := recurringrepo.NewRepo(db.Engine, db.TX).Save(ctx, model.NewRecurringTransaction(model.RecurringNewState{
			ID: vo.NewId(), UserID: e.user, Type: model.TransactionTypeExpense, AccountID: e.card,
			Amount: "300", Schedule: model.RecurringScheduleMonthly, NextPaymentAt: storedDay(2026, 12, 6), ScheduledDay: 6,
			CreatedAt: created, UpdatedAt: created,
		})); err != nil {
			t.Fatal(err)
		}
		tg := notificationrepo.NewDestinationRepo(db.Engine, db.TX)
		if err := tg.ConnectDestination(ctx, model.Destination{ID: vo.NewId(), UserID: e.user, Provider: model.ProviderTelegram,
			SenderInstanceID: strconv.FormatInt(recipientsBot.ID, 10), Address: "701", DisplayName: "me", ConnectedAt: created}, nil); err != nil {
			t.Fatal(err)
		}
		visible := visibleAccounts{card: true}
		names := server.NewNotificationNames(payeerepo.NewRepo(db.Engine, db.TX), categoryrepo.NewRepo(db.Engine, db.TX), accounts, visible)
		e.svc = appnotification.NewService(appnotification.Deps{
			Repo: e.repo, Destinations: tg,
			Users:        server.NewNotificationUsers(noSettings{}, users),
			Accounts:     server.NewNotificationAccounts(accounts, visible, currencyrepo.New(db.Engine, db.TX)),
			Transactions: server.NewNotificationTransactions(transactionrepo.NewRepo(db.Engine, db.TX), names),
			Recurring:    server.NewNotificationRecurring(recurringrepo.NewRepo(db.Engine, db.TX), accounts, names),
			Tx:           db.TX, Clock: e.clock, TelegramAvailable: true, TelegramClient: e.client,
		})
		e.svc.SetBot(recipientsBot)

		e.reconcile(t, 10, 0)
		rows := e.reconcile(t, 10, 5)
		if len(rows) != 1 || rows[0].State != model.NotificationActive || !rows[0].Needed.Equals(vo.NewDecimal("100")) {
			t.Fatalf("rows = %+v, want one active warning needing 100", describeRows(rows))
		}
		if ds, err := e.repo.Deliveries(ctx, rows[0].ID); err != nil || len(ds) != 1 || ds[0].Status != model.DeliveryPending {
			t.Fatalf("deliveries = %+v, %v", ds, err)
		}
		e.clock.t = e.at(10, 6)
		if items := e.list(t); len(items) != 1 || items[0].Needed != "100.00" {
			t.Fatalf("inbox = %+v, want needed 100.00", items)
		}
		return e
	}

	t.Run("raised limit hides it and sends nothing", func(t *testing.T) {
		e := setup(t)
		e.setLimit(t, "3000")
		if items := e.list(t); len(items) != 0 {
			t.Fatalf("inbox = %+v, want empty", items)
		}
		if err := e.svc.DispatchOnce(context.Background(), model.ProviderTelegram, e.at(10, 6), appnotification.LeaseHold{Generation: 1, Fence: fence}); err != nil {
			t.Fatal(err)
		}
		if sent := e.client.Sent(); len(sent) != 0 {
			t.Fatalf("sent = %+v", sent)
		}
	})
	t.Run("raised limit resolves on the next reconcile", func(t *testing.T) {
		e := setup(t)
		e.setLimit(t, "3000")
		if rows := e.reconcile(t, 10, 6); len(rows) != 1 || rows[0].State != model.NotificationResolved {
			t.Fatalf("rows = %v, want resolved", describeRows(rows))
		}
	})
}

type cardEnv struct {
	svc      *appnotification.Service
	repo     *notificationrepo.Repo
	accounts *accountrepo.Repo
	client   *telegram.Fake
	clock    *settableClock
	user     vo.Id
	card     vo.Id
	loc      *time.Location
}

func (e *cardEnv) at(hh, mm int) time.Time { return time.Date(2026, 12, 5, hh, mm, 0, 0, e.loc) }

func (e *cardEnv) setLimit(t *testing.T, limit string) {
	t.Helper()
	ctx := context.Background()
	a, err := e.accounts.GetByID(ctx, e.card)
	if err != nil {
		t.Fatal(err)
	}
	d := vo.NewDecimal(limit)
	a.Kind, a.NegativeLimit = model.KindCreditCard, &d
	if err := e.accounts.SaveKind(ctx, a); err != nil {
		t.Fatal(err)
	}
}

func (e *cardEnv) reconcile(t *testing.T, hh, mm int) []*model.Notification {
	t.Helper()
	ctx := context.Background()
	if err := e.svc.ReconcileUser(ctx, e.user, e.at(hh, mm), func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	rows, err := e.repo.ListLowBalance(ctx, e.user)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func (e *cardEnv) list(t *testing.T) []model.NotificationListItem {
	t.Helper()
	res, err := e.svc.List(context.Background(), e.user)
	if err != nil {
		t.Fatal(err)
	}
	return res.Items
}
