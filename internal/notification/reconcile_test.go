package notification_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const testBotID = 42

// fakeFacts serves accounts, transactions and templates from memory. The
// opening balance and the window are computed from the same rows by their
// bounds, so a wrong bound shows up as a wrong projection.
type fakeFacts struct {
	notification.AccountFacts
	notification.TransactionFacts
	notification.RecurringFacts
	watched   map[vo.Id][]notification.WatchedAccount
	txs       []notification.RealTx
	templates map[vo.Id][]*model.RecurringTransaction
	// mu guards the recorded bounds: the worker reads facts from several loops.
	mu      sync.Mutex
	befores []time.Time
	windows [][2]time.Time
}

func (f *fakeFacts) WatchedAccounts(_ context.Context, userID vo.Id) ([]notification.WatchedAccount, error) {
	return f.watched[userID], nil
}

func (f *fakeFacts) OpeningBalance(_ context.Context, accountID vo.Id, before time.Time) (vo.DecimalNumber, error) {
	f.mu.Lock()
	f.befores = append(f.befores, before)
	f.mu.Unlock()
	sum := vo.NewDecimal("0")
	for _, r := range f.txs {
		if !r.SpentAt.Before(before) {
			continue
		}
		switch {
		case r.Type == model.TransactionTypeIncome && r.AccountID.Equal(accountID):
			sum = sum.Add(r.Amount)
		case r.AccountID.Equal(accountID):
			sum = sum.Sub(r.Amount)
		case r.RecipientID != nil && r.RecipientID.Equal(accountID):
			sum = sum.Add(r.AmountRecipient)
		}
	}
	return sum, nil
}

func (f *fakeFacts) InWindow(_ context.Context, accountID vo.Id, from, until time.Time) ([]notification.RealTx, error) {
	f.mu.Lock()
	f.windows = append(f.windows, [2]time.Time{from, until})
	f.mu.Unlock()
	var out []notification.RealTx
	for _, r := range f.txs {
		onAccount := r.AccountID.Equal(accountID) || (r.RecipientID != nil && r.RecipientID.Equal(accountID))
		if onAccount && !r.SpentAt.Before(from) && r.SpentAt.Before(until) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeFacts) OutgoingTemplates(_ context.Context, accountID vo.Id) ([]*model.RecurringTransaction, error) {
	return f.templates[accountID], nil
}

type harness struct {
	t       *testing.T
	ctx     context.Context
	db      *dbtest.DB
	f       *fixture.Builder
	repo    *notificationrepo.Repo
	tg      tgStore
	users   *fakeUsers
	facts   *fakeFacts
	svc     *notification.Service
	user    vo.Id
	account vo.Id
	loc     *time.Location
}

func newHarness(t *testing.T, zone string) *harness {
	t.Helper()
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	db := dbtest.New(t)
	f := fixture.New(t, db)
	user := vo.MustParseId(f.User(fixture.User{}))
	account := vo.MustParseId(f.Account(fixture.Account{UserID: user.String(), Name: "Checking"}))
	h := &harness{
		t: t, ctx: context.Background(), db: db, f: f,
		repo:  notificationrepo.NewRepo(db.Engine, db.TX),
		tg:    newTgStore(notificationrepo.NewDestinationRepo(db.Engine, db.TX)),
		users: newFakeUsers(),
		facts: &fakeFacts{
			watched:   map[vo.Id][]notification.WatchedAccount{user: {{ID: account, Name: "Checking", CurrencyID: vo.MustParseId(fixture.USD)}}},
			templates: map[vo.Id][]*model.RecurringTransaction{},
		},
		user: user, account: account, loc: loc,
	}
	h.users.locs[user] = loc
	h.svc = notification.NewService(notification.Deps{
		Repo: h.repo, Destinations: h.tg.r, Users: h.users, Clock: fixedClock{}, TelegramAvailable: true,
		Tx: db.TX, Accounts: h.facts, Transactions: h.facts, Recurring: h.facts,
		TelegramClient: telegram.NewFake(telegram.Bot{ID: testBotID, Username: "econumo_test_bot"}),
	})
	return h
}

// at is an instant given as the owner's local wall clock.
func (h *harness) at(y int, m time.Month, d, hh, mm int) time.Time {
	return time.Date(y, m, d, hh, mm, 0, 0, h.loc)
}

// day is a stored date (UTC-typed wall clock, like spent_at).
func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func (h *harness) addTx(typ model.TransactionType, amount string, spentAt, createdAt time.Time) vo.Id {
	id := vo.NewId()
	h.facts.txs = append(h.facts.txs, notification.RealTx{
		ID: id, Type: typ, AccountID: h.account, Amount: vo.NewDecimal(amount),
		SpentAt: spentAt, CreatedAt: createdAt, SortKey: "a0",
	})
	return id
}

func (h *harness) removeTx(id vo.Id) {
	h.facts.txs = slices.DeleteFunc(h.facts.txs, func(r notification.RealTx) bool { return r.ID.Equal(id) })
}

func (h *harness) link() tgLink {
	l := tgLink{ID: vo.NewId(), UserID: h.user, BotID: testBotID, ChatID: 1001, DisplayName: "me", ConnectedAt: date(2026, 12, 1)}
	if err := h.tg.SaveLink(h.ctx, l); err != nil {
		h.t.Fatal(err)
	}
	return l
}

func (h *harness) reconcile(now time.Time) {
	h.t.Helper()
	if err := h.svc.ReconcileUser(h.ctx, h.user, now, func(context.Context) error { return nil }); err != nil {
		h.t.Fatalf("ReconcileUser at %s: %v", now, err)
	}
}

func (h *harness) rows() []*model.Notification {
	h.t.Helper()
	rows, err := h.repo.ListLowBalance(h.ctx, h.user)
	if err != nil {
		h.t.Fatal(err)
	}
	return rows
}

func (h *harness) only() *model.Notification {
	h.t.Helper()
	rows := h.rows()
	if len(rows) != 1 {
		h.t.Fatalf("rows = %d, want 1: %+v", len(rows), rows)
	}
	return rows[0]
}

func (h *harness) deliveries(id vo.Id) []model.Delivery {
	h.t.Helper()
	ds, err := h.repo.Deliveries(h.ctx, id)
	if err != nil {
		h.t.Fatal(err)
	}
	return ds
}

func (h *harness) state(want model.NotificationState) *model.Notification {
	h.t.Helper()
	n := h.only()
	if n.State != want {
		h.t.Fatalf("state = %s, want %s", n.State, want)
	}
	return n
}

// shortOfRent sets up an opening of 50 and a 120 debit on Dec 7 entered on
// Dec 1, so the debit needs 70.
func (h *harness) shortOfRent() vo.Id {
	h.addTx(model.TransactionTypeIncome, "50", date(2026, 12, 1), date(2026, 12, 1))
	return h.addTx(model.TransactionTypeExpense, "120", date(2026, 12, 7), time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
}

func (h *harness) promote() *model.Notification {
	h.t.Helper()
	h.reconcile(h.at(2026, 12, 5, 10, 0))
	h.reconcile(h.at(2026, 12, 5, 10, 5))
	return h.state(model.NotificationActive)
}

func TestReconcile_CandidateThenPromote(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	rent := h.shortOfRent()
	link := h.link()

	h.reconcile(h.at(2026, 12, 5, 10, 0))
	n := h.state(model.NotificationCandidate)
	if n.PaymentKind != model.PaymentKindTransaction || !n.PaymentID.Equal(rent) || n.DueAtKey != "" || !n.AccountID.Equal(h.account) {
		t.Fatalf("identity = %+v", n)
	}
	if n.Amount.String() != "120" || n.Needed.String() != "70" || !n.PaymentDate.Equal(date(2026, 12, 7)) {
		t.Fatalf("facts amount=%s needed=%s date=%v", n.Amount, n.Needed, n.PaymentDate)
	}
	if !n.FirstSeenAt.Equal(h.at(2026, 12, 5, 10, 0)) {
		t.Fatalf("first_seen_at = %v", n.FirstSeenAt)
	}

	h.reconcile(h.at(2026, 12, 5, 10, 3))
	h.state(model.NotificationCandidate)
	if ds := h.deliveries(n.ID); len(ds) != 0 {
		t.Fatalf("deliveries before promotion: %+v", ds)
	}

	h.reconcile(h.at(2026, 12, 5, 10, 5))
	n = h.state(model.NotificationActive)
	if n.ActivatedAt == nil || !n.ActivatedAt.Equal(h.at(2026, 12, 5, 10, 5)) {
		t.Fatalf("activated_at = %v", n.ActivatedAt)
	}
	ds := h.deliveries(n.ID)
	if len(ds) != 1 || ds[0].Provider != model.ProviderTelegram || ds[0].Status != model.DeliveryPending || !ds[0].DestinationID.Equal(link.ID) {
		t.Fatalf("deliveries = %+v", ds)
	}
}

func TestReconcile_PromoteWithoutLinkCreatesNoDelivery(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.shortOfRent()
	n := h.promote()
	if ds := h.deliveries(n.ID); len(ds) != 0 {
		t.Fatalf("deliveries = %+v", ds)
	}
}

// The dispatcher decides about the bot at claim time; promotion binds the
// delivery to whatever link exists.
func TestReconcile_PromoteBindsLinkOfAnyBot(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.shortOfRent()
	l := h.link()
	l.BotID = testBotID + 1
	if err := h.tg.SaveLink(h.ctx, l); err != nil {
		t.Fatal(err)
	}
	n := h.promote()
	if ds := h.deliveries(n.ID); len(ds) != 1 || !ds[0].DestinationID.Equal(l.ID) || ds[0].Status != model.DeliveryPending {
		t.Fatalf("deliveries = %+v", ds)
	}
}

func TestReconcile_NoPromotionOutsideWindow(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.shortOfRent()
	h.reconcile(h.at(2026, 12, 4, 23, 0))
	h.state(model.NotificationCandidate)
	h.reconcile(h.at(2026, 12, 5, 8, 59))
	h.state(model.NotificationCandidate)
	h.reconcile(h.at(2026, 12, 5, 9, 0))
	h.state(model.NotificationActive)
}

func TestReconcile_NoPromotionAtOrAfterTen(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.shortOfRent()
	h.reconcile(h.at(2026, 12, 5, 21, 50))
	h.reconcile(h.at(2026, 12, 5, 22, 0))
	h.state(model.NotificationCandidate)
}

func TestReconcile_CoveredCandidateDeleted(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.shortOfRent()
	h.reconcile(h.at(2026, 12, 5, 10, 0))
	h.state(model.NotificationCandidate)

	h.addTx(model.TransactionTypeIncome, "100", date(2026, 12, 5), h.at(2026, 12, 5, 10, 1))
	h.reconcile(h.at(2026, 12, 5, 10, 2))
	if rows := h.rows(); len(rows) != 0 {
		t.Fatalf("covered candidate kept: %+v", rows)
	}
}

func (h *harness) markSent(id vo.Id, now time.Time) {
	h.t.Helper()
	ds := h.deliveries(id)
	if len(ds) != 1 {
		h.t.Fatalf("deliveries = %+v", ds)
	}
	ok, err := h.repo.ClaimDelivery(h.ctx, id, ds[0].DestinationID, "claim-1", now, now.Add(2*time.Minute))
	if err != nil || !ok {
		h.t.Fatalf("claim: ok=%v err=%v", ok, err)
	}
	if err := h.repo.FinishDelivery(h.ctx, model.Delivery{
		NotificationID: id, DestinationID: ds[0].DestinationID, Provider: model.ProviderTelegram, ClaimID: "claim-1",
		Status: model.DeliverySent, NextAttemptAt: now, SentAt: &now,
	}); err != nil {
		h.t.Fatal(err)
	}
}

func TestReconcile_ResolveAndReopenNoSecondDelivery(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.shortOfRent()
	h.link()
	n := h.promote()
	firstActivated := *n.ActivatedAt
	h.markSent(n.ID, h.at(2026, 12, 5, 10, 6))

	topUp := h.addTx(model.TransactionTypeIncome, "100", date(2026, 12, 5), h.at(2026, 12, 5, 11, 0))
	h.reconcile(h.at(2026, 12, 5, 11, 5))
	resolved := h.state(model.NotificationResolved)
	if resolved.ResolvedAt == nil || !resolved.ResolvedAt.Equal(h.at(2026, 12, 5, 11, 5)) {
		t.Fatalf("resolved_at = %v", resolved.ResolvedAt)
	}

	h.removeTx(topUp)
	h.reconcile(h.at(2026, 12, 5, 23, 30))
	n = h.state(model.NotificationActive)
	if n.ResolvedAt != nil || !n.ActivatedAt.Equal(firstActivated) {
		t.Fatalf("reopened row: resolved_at=%v activated_at=%v", n.ResolvedAt, n.ActivatedAt)
	}
	ds := h.deliveries(n.ID)
	if len(ds) != 1 || ds[0].Status != model.DeliverySent {
		t.Fatalf("deliveries after reopen = %+v", ds)
	}
}

func TestReconcile_ReopenParkedDeliveryStillPending(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.shortOfRent()
	h.link()
	n := h.promote()

	topUp := h.addTx(model.TransactionTypeIncome, "100", date(2026, 12, 5), h.at(2026, 12, 5, 10, 7))
	h.reconcile(h.at(2026, 12, 5, 10, 10))
	h.state(model.NotificationResolved)
	if ds := h.deliveries(n.ID); len(ds) != 1 || ds[0].Status != model.DeliveryPending {
		t.Fatalf("parked delivery = %+v", ds)
	}

	h.removeTx(topUp)
	h.reconcile(h.at(2026, 12, 5, 10, 15))
	h.state(model.NotificationActive)
	if ds := h.deliveries(n.ID); len(ds) != 1 || ds[0].Status != model.DeliveryPending {
		t.Fatalf("delivery after reopen = %+v", ds)
	}
}

func TestReconcile_DismissedNeverReopens(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.shortOfRent()
	n := h.promote()
	n.State = model.NotificationDismissed
	if err := h.repo.Save(h.ctx, n); err != nil {
		t.Fatal(err)
	}

	h.reconcile(h.at(2026, 12, 5, 10, 10))
	h.state(model.NotificationDismissed)
	topUp := h.addTx(model.TransactionTypeIncome, "100", date(2026, 12, 5), h.at(2026, 12, 5, 10, 11))
	h.reconcile(h.at(2026, 12, 5, 10, 15))
	h.removeTx(topUp)
	h.reconcile(h.at(2026, 12, 5, 10, 20))
	h.reconcile(h.at(2026, 12, 5, 10, 30))
	h.state(model.NotificationDismissed)
}

func TestReconcile_ResolvesIneligible(t *testing.T) {
	cases := map[string]func(h *harness){
		"account deleted": func(h *harness) { delete(h.facts.watched, h.user) },
		"account moved into a hidden folder": func(h *harness) {
			h.facts.watched[h.user] = nil
		},
		"rule turned off": func(h *harness) {
			h.users.settings[h.user] = model.NotifySettings{LowBalance: false, Inbox: true, From: 9, To: model.NotifyToDef}
		},
		"user deactivated": func(h *harness) { h.users.inactive[h.user] = true },
	}
	for name, makeIneligible := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "America/Vancouver")
			h.shortOfRent()
			active := h.promote()
			// A second payment still a candidate when the account stops being watched.
			h.addTx(model.TransactionTypeExpense, "30", date(2026, 12, 8), date(2026, 12, 1))
			h.reconcile(h.at(2026, 12, 5, 10, 6))
			if len(h.rows()) != 2 {
				t.Fatalf("setup rows = %+v", h.rows())
			}

			makeIneligible(h)
			h.reconcile(h.at(2026, 12, 5, 10, 8))
			n := h.only()
			if !n.ID.Equal(active.ID) || n.State != model.NotificationResolved {
				t.Fatalf("after ineligible: %+v", n)
			}
		})
	}
}

func TestReconcile_PastDateResolves(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.shortOfRent()
	h.promote()
	h.reconcile(h.at(2026, 12, 7, 23, 59))
	h.state(model.NotificationActive)
	h.reconcile(h.at(2026, 12, 8, 0, 1))
	h.state(model.NotificationResolved)
}

func TestReconcile_ActiveFollowsChangedFacts(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	rent := h.shortOfRent()
	h.promote()
	for i := range h.facts.txs {
		if h.facts.txs[i].ID.Equal(rent) {
			h.facts.txs[i].Amount = vo.NewDecimal("150")
			h.facts.txs[i].SpentAt = date(2026, 12, 6)
		}
	}
	h.reconcile(h.at(2026, 12, 5, 10, 10))
	n := h.state(model.NotificationActive)
	if n.Amount.String() != "150" || n.Needed.String() != "100" || !n.PaymentDate.Equal(date(2026, 12, 6)) {
		t.Fatalf("facts amount=%s needed=%s date=%v", n.Amount, n.Needed, n.PaymentDate)
	}
	if !n.UpdatedAt.Equal(h.at(2026, 12, 5, 10, 10)) {
		t.Fatalf("updated_at = %v", n.UpdatedAt)
	}
}

func TestReconcile_RecurringOccurrence(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.addTx(model.TransactionTypeIncome, "50", date(2026, 12, 1), date(2026, 12, 1))
	tpl := &model.RecurringTransaction{
		ID: vo.NewId(), UserID: h.user, Type: model.TransactionTypeExpense, AccountID: h.account,
		Amount: "80", Schedule: model.RecurringScheduleMonthly, NextPaymentAt: date(2026, 12, 6), ScheduledDay: 6,
	}
	h.facts.templates[h.account] = []*model.RecurringTransaction{tpl}
	h.reconcile(h.at(2026, 12, 5, 10, 0))
	n := h.state(model.NotificationCandidate)
	if n.PaymentKind != model.PaymentKindRecurring || !n.PaymentID.Equal(tpl.ID) || n.DueAtKey != "2026-12-06" || n.Needed.String() != "30" {
		t.Fatalf("recurring row = %+v needed=%s", n, n.Needed)
	}
}

func TestReconcile_OwnerZoneMidnight(t *testing.T) {
	h := newHarness(t, "Pacific/Kiritimati")
	now := time.Date(2026, 12, 4, 10, 10, 0, 0, time.UTC)
	if local := now.In(h.loc); local.Day() != 5 || local.Hour() != 0 {
		t.Fatalf("fixture: local time %v", local)
	}
	h.addTx(model.TransactionTypeIncome, "50", date(2026, 12, 1), date(2026, 12, 1))
	// Dated Dec 4: yesterday for the owner, so it is part of the opening balance.
	h.addTx(model.TransactionTypeExpense, "20", date(2026, 12, 4), date(2026, 12, 2))
	pay := h.addTx(model.TransactionTypeExpense, "40", date(2026, 12, 5), date(2026, 12, 2))

	h.reconcile(now)
	n := h.state(model.NotificationCandidate)
	if !n.PaymentID.Equal(pay) || !n.PaymentDate.Equal(date(2026, 12, 5)) || n.Needed.String() != "10" {
		t.Fatalf("row = %+v needed=%s", n, n.Needed)
	}
	if len(h.facts.befores) != 1 || !h.facts.befores[0].Equal(date(2026, 12, 5)) {
		t.Fatalf("opening before = %v, want 2026-12-05", h.facts.befores)
	}
	if w := h.facts.windows; len(w) != 1 || !w[0][0].Equal(date(2026, 12, 5)) || !w[0][1].Equal(date(2026, 12, 9)) {
		t.Fatalf("window = %v, want [2026-12-05, 2026-12-09)", w)
	}
}

func TestReconcile_CreatedAtComparedInOwnerZone(t *testing.T) {
	cases := []struct {
		name      string
		createdAt time.Time
		warned    bool
	}{
		// 06:00 UTC on Dec 5 is 22:00 on Dec 4 in Vancouver: entered in advance.
		{"created yesterday in owner zone", time.Date(2026, 12, 5, 6, 0, 0, 0, time.UTC), true},
		// 09:00 UTC on Dec 5 is 01:00 on Dec 5 in Vancouver: spent today.
		{"created today in owner zone", time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, "America/Vancouver")
			h.addTx(model.TransactionTypeIncome, "50", date(2026, 12, 1), date(2026, 12, 1))
			h.addTx(model.TransactionTypeExpense, "80", date(2026, 12, 5), c.createdAt)
			h.reconcile(time.Date(2026, 12, 5, 18, 0, 0, 0, time.UTC))
			if got := len(h.rows()) == 1; got != c.warned {
				t.Fatalf("warned = %v, want %v (rows %+v)", got, c.warned, h.rows())
			}
		})
	}
}

func TestReconcile_LeaseLostWritesNothing(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.shortOfRent()
	h.link()
	h.reconcile(h.at(2026, 12, 5, 10, 0))
	before := h.state(model.NotificationCandidate)
	h.addTx(model.TransactionTypeExpense, "30", date(2026, 12, 8), date(2026, 12, 1))

	err := h.svc.ReconcileUser(h.ctx, h.user, h.at(2026, 12, 5, 10, 5), func(context.Context) error { return notification.ErrLeaseLost })
	if !errors.Is(err, notification.ErrLeaseLost) {
		t.Fatalf("err = %v, want ErrLeaseLost", err)
	}
	n := h.state(model.NotificationCandidate)
	if !n.UpdatedAt.Equal(before.UpdatedAt) || n.ActivatedAt != nil {
		t.Fatalf("row changed: %+v", n)
	}
	if ds := h.deliveries(n.ID); len(ds) != 0 {
		t.Fatalf("deliveries = %+v", ds)
	}
}

func TestReconcile_FenceRunsInsideTheWrite(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.shortOfRent()
	lease := notificationrepo.NewLease(h.db.Engine, h.db.TX)
	now := h.at(2026, 12, 5, 10, 0)
	gen, ok, err := lease.Acquire(h.ctx, "worker-a", now)
	if err != nil || !ok {
		t.Fatalf("acquire: ok=%v err=%v", ok, err)
	}
	fence := func(ctx context.Context) error { return lease.Fence(ctx, "worker-a", gen, now) }
	if err := h.svc.ReconcileUser(h.ctx, h.user, now, fence); err != nil {
		t.Fatal(err)
	}
	h.state(model.NotificationCandidate)

	if _, ok, err := lease.Acquire(h.ctx, "worker-b", now.Add(notification.LeaseDuration+time.Second)); err != nil || !ok {
		t.Fatalf("takeover: ok=%v err=%v", ok, err)
	}
	later := now.Add(notification.LeaseDuration + 2*time.Second)
	stale := func(ctx context.Context) error { return lease.Fence(ctx, "worker-a", gen, later) }
	if err := h.svc.ReconcileUser(h.ctx, h.user, later, stale); !errors.Is(err, notification.ErrLeaseLost) {
		t.Fatalf("err = %v, want ErrLeaseLost", err)
	}
	h.state(model.NotificationCandidate)
}

func TestProjectAccount(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	rent := h.shortOfRent()
	got, err := h.svc.ProjectAccount(h.ctx, h.user, h.account, h.at(2026, 12, 5, 10, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].ID.Equal(rent) || got[0].Needed.String() != "70" {
		t.Fatalf("uncovered = %+v", got)
	}

	other, err := h.svc.ProjectAccount(h.ctx, h.user, vo.NewId(), h.at(2026, 12, 5, 10, 0))
	if err != nil || len(other) != 0 {
		t.Fatalf("unwatched account: %+v, %v", other, err)
	}
	h.users.settings[h.user] = model.NotifySettings{LowBalance: false, Inbox: true, From: 9, To: model.NotifyToDef}
	off, err := h.svc.ProjectAccount(h.ctx, h.user, h.account, h.at(2026, 12, 5, 10, 0))
	if err != nil || len(off) != 0 {
		t.Fatalf("rule off: %+v, %v", off, err)
	}
}

func TestService_UsersToReconcile(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.shortOfRent()
	h.reconcile(h.at(2026, 12, 5, 10, 0))
	owner := vo.MustParseId(h.f.User(fixture.User{ID: "88888888-8888-8888-8888-888888888888"}))
	h.users.owners = []vo.Id{owner, h.user}

	got, err := h.svc.UsersToReconcile(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !slices.ContainsFunc(got, owner.Equal) || !slices.ContainsFunc(got, h.user.Equal) {
		t.Fatalf("users = %v", got)
	}
}

func TestReconcile_WindowAcrossDSTChange(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.addTx(model.TransactionTypeIncome, "50", date(2026, 10, 1), date(2026, 10, 1))
	last := h.addTx(model.TransactionTypeExpense, "80", date(2026, 11, 3), date(2026, 10, 1))
	h.addTx(model.TransactionTypeExpense, "500", date(2026, 11, 4), date(2026, 10, 1))

	// Clocks go back on Nov 1; the window still ends after the third day.
	h.reconcile(h.at(2026, 10, 31, 23, 59))
	if w := h.facts.windows; len(w) != 1 || !w[0][0].Equal(date(2026, 10, 31)) || !w[0][1].Equal(date(2026, 11, 4)) {
		t.Fatalf("window = %v, want [2026-10-31, 2026-11-04)", w)
	}
	n := h.state(model.NotificationCandidate)
	if !n.PaymentID.Equal(last) {
		t.Fatalf("row = %+v", n)
	}

	h.reconcile(h.at(2026, 11, 1, 23, 30))
	if w := h.facts.windows[1]; !w[0].Equal(date(2026, 11, 1)) || !w[1].Equal(date(2026, 11, 5)) {
		t.Fatalf("window after the change = %v, want [2026-11-01, 2026-11-05)", w)
	}
}

func TestReconcile_PromotionFollowsTheRange(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.users.settings[h.user] = model.NotifySettings{LowBalance: true, Inbox: true, From: 12, To: 14}
	h.shortOfRent()
	h.reconcile(h.at(2026, 12, 5, 10, 0))
	h.reconcile(h.at(2026, 12, 5, 11, 59))
	h.state(model.NotificationCandidate)
	h.reconcile(h.at(2026, 12, 5, 12, 0))
	h.state(model.NotificationActive)
}

func TestReconcile_NoPromotionAtOrAfterTheRangeEnd(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.users.settings[h.user] = model.NotifySettings{LowBalance: true, Inbox: true, From: 5, To: 14}
	h.shortOfRent()
	h.reconcile(h.at(2026, 12, 5, 13, 50))
	h.reconcile(h.at(2026, 12, 5, 14, 0))
	h.state(model.NotificationCandidate)
	h.reconcile(h.at(2026, 12, 6, 5, 0))
	h.state(model.NotificationActive)
}

// The look-ahead is fixed at 3 days: a payment on the third day after today
// warns, one on the fourth does not.
func TestReconcile_LookAheadFixedAtThreeDays(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.addTx(model.TransactionTypeIncome, "50", date(2026, 12, 1), date(2026, 12, 1))
	third := h.addTx(model.TransactionTypeExpense, "80", date(2026, 12, 8), date(2026, 12, 1))
	h.addTx(model.TransactionTypeExpense, "500", date(2026, 12, 9), date(2026, 12, 1))
	h.reconcile(h.at(2026, 12, 5, 10, 0))
	if w := h.facts.windows; len(w) != 1 || !w[0][0].Equal(date(2026, 12, 5)) || !w[0][1].Equal(date(2026, 12, 9)) {
		t.Fatalf("window = %v, want [2026-12-05, 2026-12-09)", w)
	}
	if n := h.state(model.NotificationCandidate); !n.PaymentID.Equal(third) {
		t.Fatalf("row = %+v", n)
	}
}

// The Inbox switch only hides the list: warnings are still reconciled and
// promoted, so Telegram keeps its deliveries.
func TestReconcile_InboxOffStillPromotesAndDelivers(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.users.settings[h.user] = model.NotifySettings{LowBalance: true, Inbox: false, From: 9, To: 22}
	h.shortOfRent()
	h.link()
	n := h.promote()
	if ds := h.deliveries(n.ID); len(ds) != 1 || ds[0].Status != model.DeliveryPending {
		t.Fatalf("deliveries = %+v", ds)
	}
}

func TestReconcile_RekeyBetweenReadAndWriteIsLeftForNextPass(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.addTx(model.TransactionTypeIncome, "50", date(2026, 12, 1), date(2026, 12, 1))
	tpl := &model.RecurringTransaction{
		ID: vo.NewId(), UserID: h.user, Type: model.TransactionTypeExpense, AccountID: h.account,
		Amount: "80", Schedule: model.RecurringScheduleMonthly, NextPaymentAt: date(2026, 12, 7), ScheduledDay: 7,
	}
	h.facts.templates[h.account] = []*model.RecurringTransaction{tpl}
	h.link()
	n := h.promote()

	posted := h.addTx(model.TransactionTypeExpense, "90", date(2026, 12, 6), h.at(2026, 12, 5, 10, 30))
	fence := func(ctx context.Context) error {
		return h.svc.RecurringPosted(ctx, tpl.ID, tpl.NextPaymentAt, posted)
	}
	if err := h.svc.ReconcileUser(h.ctx, h.user, h.at(2026, 12, 5, 11, 5), fence); err != nil {
		t.Fatal(err)
	}
	got := h.state(model.NotificationActive)
	if got.ID != n.ID || got.PaymentKind != model.PaymentKindTransaction || !got.PaymentID.Equal(posted) {
		t.Fatalf("row = %+v", got)
	}
}

func (h *harness) expenseTemplate(next time.Time) {
	created := date(2026, 11, 1)
	h.facts.templates[h.account] = append(h.facts.templates[h.account], model.NewRecurringTransaction(model.RecurringNewState{
		ID: vo.NewId(), UserID: h.user, Type: model.TransactionTypeExpense, AccountID: h.account,
		Amount: "10", Schedule: model.RecurringScheduleMonthly,
		NextPaymentAt: next, ScheduledDay: int16(next.Day()), CreatedAt: created, UpdatedAt: created,
	}))
}

func TestReconcile_NothingLeavingSkipsTheOpeningBalance(t *testing.T) {
	now := func(h *harness) time.Time { return h.at(2026, 12, 5, 10, 0) }
	cases := []struct {
		name  string
		setup func(h *harness)
		reads int
	}{
		{"empty account", func(h *harness) {}, 0},
		{"income in the window", func(h *harness) {
			h.addTx(model.TransactionTypeIncome, "50", date(2026, 12, 7), date(2026, 12, 1))
		}, 0},
		{"debit past the window", func(h *harness) {
			h.addTx(model.TransactionTypeExpense, "50", date(2027, 3, 1), date(2026, 12, 1))
		}, 0},
		{"template past the window", func(h *harness) { h.expenseTemplate(date(2027, 3, 1)) }, 0},
		{"future-dated debit", func(h *harness) {
			h.addTx(model.TransactionTypeExpense, "50", date(2026, 12, 7), date(2026, 12, 1))
		}, 1},
		{"only an overdue template", func(h *harness) { h.expenseTemplate(date(2026, 12, 1)) }, 1},
		{"template due in the window", func(h *harness) { h.expenseTemplate(date(2026, 12, 8)) }, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, "UTC")
			c.setup(h)
			h.reconcile(now(h))
			if len(h.facts.befores) != c.reads {
				t.Fatalf("opening balance read %d times, want %d", len(h.facts.befores), c.reads)
			}
		})
	}
}

// A reconcile for a user whose users row is gone (wiped while the worker
// listed it) writes nothing and reports no failure.
func TestReconcile_RecipientGoneWritesNothing(t *testing.T) {
	h := newHarness(t, "UTC")
	h.shortOfRent()
	gone := vo.NewId()
	h.users.locs[gone] = time.UTC
	h.facts.watched[gone] = h.facts.watched[h.user]
	if err := h.svc.ReconcileUser(h.ctx, gone, h.at(2026, 12, 5, 10, 0), func(context.Context) error { return nil }); err != nil {
		t.Fatalf("ReconcileUser for a gone user: %v", err)
	}
	rows, err := h.repo.ListLowBalance(h.ctx, gone)
	if err != nil || len(rows) != 0 {
		t.Fatalf("rows for the gone user = %+v, %v", rows, err)
	}
}

// A warning on an account whose row is gone is skipped; the recipient's other
// accounts are still reconciled.
func TestReconcile_AccountGoneWritesNothingForIt(t *testing.T) {
	h := newHarness(t, "UTC")
	h.shortOfRent()
	missing := vo.NewId()
	h.facts.watched[h.user] = append(h.facts.watched[h.user], notification.WatchedAccount{ID: missing, Name: "Gone"})
	h.facts.txs = append(h.facts.txs, notification.RealTx{ID: vo.NewId(), Type: model.TransactionTypeExpense, AccountID: missing,
		Amount: vo.NewDecimal("30"), SpentAt: date(2026, 12, 6), CreatedAt: date(2026, 12, 1), SortKey: "a0"})
	h.reconcile(h.at(2026, 12, 5, 10, 0))
	n := h.state(model.NotificationCandidate)
	if !n.AccountID.Equal(h.account) {
		t.Fatalf("candidate on %s, want only the live account %s", n.AccountID, h.account)
	}
}

func TestReconcile_LeavesActiveReminderAlone(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	h.shortOfRent()
	h.link()
	now := h.at(2026, 12, 5, 10, 0)
	expires := now.Add(12 * time.Hour)
	reminder := &model.Notification{
		ID: vo.NewId(), UserID: h.user, Kind: model.NotificationKindDailyReminder, State: model.NotificationActive,
		DueAtKey: "2026-12-05", FirstSeenAt: now, ActivatedAt: &now, UpdatedAt: now, ExpiresAt: &expires,
	}
	if ok, err := h.repo.InsertReminder(h.ctx, reminder); err != nil || !ok {
		t.Fatalf("insert reminder: %v %v", ok, err)
	}

	h.reconcile(now)
	h.reconcile(h.at(2026, 12, 5, 10, 5))
	h.reconcile(h.at(2026, 12, 6, 10, 0))

	got, err := h.repo.Get(h.ctx, reminder.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.NotificationActive || !got.UpdatedAt.Equal(now) {
		t.Fatalf("reminder touched by the low-balance pass: %+v", got)
	}
	for _, r := range h.rows() {
		if r.Kind != model.NotificationKindLowBalance {
			t.Fatalf("low-balance list returned %s", r.Kind)
		}
	}
}
