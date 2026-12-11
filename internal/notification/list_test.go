package notification_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// listFacts adds per-account currency precision to the in-memory facts the
// list projects from.
type listFacts struct {
	*namingFacts
	digits map[vo.Id]int
}

func (l *listFacts) Currency(_ context.Context, accountID vo.Id) (notification.CurrencyInfo, error) {
	return notification.CurrencyInfo{Code: "USD", Symbol: "$", FractionDigits: l.digits[accountID]}, nil
}

type listEnv struct {
	*harness
	facts *listFacts
	now   time.Time
	keys  int
}

func newListEnv(t *testing.T) *listEnv {
	t.Helper()
	h := newHarness(t, "America/Vancouver")
	e := &listEnv{
		harness: h,
		facts: &listFacts{
			namingFacts: &namingFacts{fakeFacts: h.facts, labels: map[vo.Id]notification.PaymentLabel{}},
			digits:      map[vo.Id]int{h.account: 2},
		},
		now: h.at(2026, 12, 5, 10, 0),
	}
	h.svc = notification.NewService(notification.Deps{
		Repo: h.repo, Destinations: h.tg.r, Users: h.users, Clock: fixedClock{e.now}, TelegramAvailable: true,
		Tx: h.db.TX, Accounts: e.facts, Transactions: e.facts, Recurring: e.facts,
	})
	return e
}

// seed stores a row with the given (possibly stale) needed amount. An active
// row is backed by its payment, entered in advance: a real expense ordered
// after the ones seeded before it, or a monthly template due on paymentDate.
func (e *listEnv) seed(user, account vo.Id, state model.NotificationState, kind model.PaymentKind, paymentDate time.Time, amount, needed string) *model.Notification {
	e.t.Helper()
	a, nd := vo.NewDecimal(amount), vo.NewDecimal(needed)
	activated := e.now.Add(-time.Hour)
	n := &model.Notification{
		ID: vo.NewId(), UserID: user, AccountID: account, Kind: model.NotificationKindLowBalance, State: state,
		PaymentKind: kind, PaymentID: vo.NewId(), PaymentDate: &paymentDate, Amount: &a, Needed: &nd,
		FirstSeenAt: activated.Add(-5 * time.Minute), ActivatedAt: &activated, UpdatedAt: activated,
	}
	if kind == model.PaymentKindRecurring {
		n.DueAtKey = paymentDate.Format(time.DateOnly)
	}
	if err := e.repo.Insert(e.ctx, n); err != nil {
		e.t.Fatal(err)
	}
	if state != model.NotificationActive {
		return n
	}
	if kind == model.PaymentKindRecurring {
		e.harness.facts.templates[account] = append(e.harness.facts.templates[account], &model.RecurringTransaction{
			ID: n.PaymentID, UserID: user, Type: model.TransactionTypeExpense, AccountID: account, Amount: amount,
			Schedule: model.RecurringScheduleMonthly, NextPaymentAt: paymentDate, ScheduledDay: int16(paymentDate.Day()),
		})
		return n
	}
	e.keys++
	e.harness.facts.txs = append(e.harness.facts.txs, notification.RealTx{
		ID: n.PaymentID, Type: model.TransactionTypeExpense, AccountID: account, Amount: a,
		SpentAt: paymentDate, CreatedAt: date(2026, 12, 1), SortKey: fmt.Sprintf("a%03d", e.keys),
	})
	return n
}

func (e *listEnv) payment(id vo.Id) *notification.RealTx {
	for i := range e.harness.facts.txs {
		if e.harness.facts.txs[i].ID.Equal(id) {
			return &e.harness.facts.txs[i]
		}
	}
	e.t.Fatalf("no payment %s", id)
	return nil
}

func (e *listEnv) newUser() vo.Id {
	id := vo.NewId()
	return vo.MustParseId(e.f.User(fixture.User{ID: id.String(), Email: id.String() + "@example.test"}))
}

func (e *listEnv) newAccount(owner vo.Id) vo.Id {
	return vo.MustParseId(e.f.Account(fixture.Account{UserID: owner.String()}))
}

func (e *listEnv) list() []model.NotificationListItem {
	e.t.Helper()
	res, err := e.svc.List(e.ctx, e.user)
	if err != nil {
		e.t.Fatal(err)
	}
	return res.Items
}

func ids(items []model.NotificationListItem) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Id
	}
	return out
}

func TestList_OrderAndFields(t *testing.T) {
	e := newListEnv(t)
	eur := vo.NewId()
	euroAccount := e.newAccount(e.user)
	e.harness.facts.watched[e.user] = append(e.harness.facts.watched[e.user],
		notification.WatchedAccount{ID: euroAccount, Name: "Alpha EUR", CurrencyID: eur})
	e.facts.digits[euroAccount] = 2

	e.addTx(model.TransactionTypeIncome, "20", date(2026, 12, 1), date(2026, 12, 1))
	late := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 7), "120.5", "70.123456")
	early := e.seed(e.user, euroAccount, model.NotificationActive, model.PaymentKindRecurring, date(2026, 12, 6), "40", "9.999")
	sameDayAlpha := e.seed(e.user, euroAccount, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 7), "15", "5")
	lateSecond := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 7), "10", "1")
	e.seed(e.user, e.account, model.NotificationResolved, model.PaymentKindTransaction, date(2026, 12, 6), "10", "1")
	e.seed(e.user, e.account, model.NotificationDismissed, model.PaymentKindTransaction, date(2026, 12, 6), "10", "1")
	e.seed(e.user, e.account, model.NotificationCandidate, model.PaymentKindTransaction, date(2026, 12, 6), "10", "1")
	e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 4), "10", "1")
	e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 9), "10", "1")
	rent := ""
	e.facts.labels[late.PaymentID] = notification.PaymentLabel{Kind: notification.NameKindPayment, Name: &rent}

	items := e.list()
	want := []string{early.ID.String(), sameDayAlpha.ID.String(), late.ID.String(), lateSecond.ID.String()}
	if got := ids(items); len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] || got[3] != want[3] {
		t.Fatalf("order = %v, want %v", got, want)
	}

	first := items[0]
	if first.AccountId != euroAccount.String() || first.AccountName != "Alpha EUR" || first.CurrencyId != eur.String() {
		t.Fatalf("account fields = %+v", first)
	}
	if first.Kind != "low_balance" || first.PaymentKind != "recurring" || first.PaymentId != early.PaymentID.String() || first.PaymentDate != "2026-12-06" {
		t.Fatalf("payment fields = %+v", first)
	}
	if first.Amount != "40.00" || first.Needed != "40.00" || first.NameKind != "payment" || first.Name == nil || *first.Name != "Rent" {
		t.Fatalf("amounts/name = %+v", first)
	}
	third := items[2]
	// The active row dated Dec 4 is already past: its payment is in the
	// opening balance (20 - 10).
	if third.CurrencyId != fixture.USD || third.Amount != "120.50" || third.Needed != "110.50" {
		t.Fatalf("usd row = %+v", third)
	}
	if third.Name == nil || *third.Name != "" || third.NameKind != "payment" {
		t.Fatalf("nameless payment = %+v, want empty name", third)
	}
}

func TestList_PrecisionFollowsTheAccountCurrency(t *testing.T) {
	e := newListEnv(t)
	e.facts.digits[e.account] = 0
	e.addTx(model.TransactionTypeIncome, "500.8", date(2026, 12, 1), date(2026, 12, 1))
	e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "1200.4", "1")
	items := e.list()
	if len(items) != 1 || items[0].Amount != "1200" || items[0].Needed != "700" {
		t.Fatalf("items = %+v", items)
	}
}

// Amount and Needed stay plain decimals; the SPA formats them with the
// currency facts and the caller's recipe carried next to them.
func TestList_CarriesTheFormattingFacts(t *testing.T) {
	e := newListEnv(t)
	e.addTx(model.TransactionTypeIncome, "50", date(2026, 12, 1), date(2026, 12, 1))
	e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "1234.5", "1")

	res, err := e.svc.List(e.ctx, e.user)
	if err != nil {
		t.Fatal(err)
	}
	if res.NumberFormat != nil {
		t.Fatalf("numberFormat = %q, want null without a stored recipe", *res.NumberFormat)
	}
	if len(res.Items) != 1 {
		t.Fatalf("items = %+v", res.Items)
	}
	it := res.Items[0]
	if it.CurrencyCode != "USD" || it.CurrencySymbol != "$" || it.Amount != "1234.50" || it.Needed != "1184.50" {
		t.Fatalf("item = %+v", it)
	}

	e.users.recipes[e.user] = deRecipe()
	res, err = e.svc.List(e.ctx, e.user)
	if err != nil {
		t.Fatal(err)
	}
	want := deRecipe().JSON()
	if res.NumberFormat == nil || *res.NumberFormat != want {
		t.Fatalf("numberFormat = %v, want %s", res.NumberFormat, want)
	}
	if res.Items[0].Amount != "1234.50" {
		t.Fatalf("amount changed with a recipe: %q", res.Items[0].Amount)
	}
}

// The recipe is listed even when there is nothing to list.
func TestList_NumberFormatWithoutItems(t *testing.T) {
	e := newListEnv(t)
	e.users.recipes[e.user] = deRecipe()
	res, err := e.svc.List(e.ctx, e.user)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 0 || res.NumberFormat == nil || *res.NumberFormat != deRecipe().JSON() {
		t.Fatalf("result = %+v", res)
	}
}

func TestList_OmitsPaymentsNoLongerUncovered(t *testing.T) {
	e := newListEnv(t)
	deleted := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	skipped := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindRecurring, date(2026, 12, 6), "120", "70")
	redated := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	kept := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	e.removeTx(deleted.PaymentID)
	e.harness.facts.templates[e.account] = nil
	e.payment(redated.PaymentID).SpentAt = date(2026, 12, 20)

	if got := ids(e.list()); len(got) != 1 || got[0] != kept.ID.String() {
		t.Fatalf("items = %v, want only %s", got, kept.ID)
	}
	if n := e.state(skipped.ID); n != model.NotificationActive {
		t.Fatalf("listing changed a row: %s", n)
	}
}

func TestList_TopUpHidesTheWarning(t *testing.T) {
	e := newListEnv(t)
	e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	if items := e.list(); len(items) != 1 {
		t.Fatalf("items = %+v, want the warning", items)
	}
	e.addTx(model.TransactionTypeIncome, "200", date(2026, 12, 5), date(2026, 12, 5))
	if items := e.list(); len(items) != 0 {
		t.Fatalf("items = %+v, want none after the top-up", items)
	}
}

// The stored row is only as fresh as the last reconciliation; the list shows
// what the projection says now.
func TestList_UsesTheFreshProjection(t *testing.T) {
	e := newListEnv(t)
	n := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	e.addTx(model.TransactionTypeIncome, "100", date(2026, 12, 5), date(2026, 12, 5))
	p := e.payment(n.PaymentID)
	p.SpentAt, p.Amount = date(2026, 12, 8), vo.NewDecimal("130")

	items := e.list()
	if len(items) != 1 || items[0].PaymentDate != "2026-12-08" || items[0].Amount != "130.00" || items[0].Needed != "30.00" {
		t.Fatalf("items = %+v, want Dec 8, 130.00, needing 30.00", items)
	}
	stored, err := e.repo.Get(e.ctx, n.ID)
	if err != nil || stored.Needed.String() != "70" || !stored.PaymentDate.Equal(date(2026, 12, 6)) {
		t.Fatalf("listing wrote the row: %+v, %v", stored, err)
	}
}

func (e *listEnv) state(id vo.Id) model.NotificationState {
	e.t.Helper()
	n, err := e.repo.Get(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return n.State
}

func TestList_OmitsRowsOfAccountsNoLongerWatched(t *testing.T) {
	e := newListEnv(t)
	e.seed(e.user, e.newAccount(e.user), model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	if items := e.list(); len(items) != 0 {
		t.Fatalf("items = %+v, want none", items)
	}
}

func TestList_EmptyWhileTheRuleIsOff(t *testing.T) {
	e := newListEnv(t)
	e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	e.users.settings[e.user] = model.NotifySettings{LowBalance: false, Inbox: true, From: 9, To: model.NotifyToDef}
	items := e.list()
	if items == nil || len(items) != 0 {
		t.Fatalf("items = %#v, want an empty list", items)
	}
}

func TestList_EmptyWhileTheInboxIsOff(t *testing.T) {
	e := newListEnv(t)
	e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	if items := e.list(); len(items) != 1 {
		t.Fatalf("items = %+v, want the warning", items)
	}
	e.users.settings[e.user] = model.NotifySettings{LowBalance: true, Inbox: false, From: 9, To: 22}
	if items := e.list(); items == nil || len(items) != 0 {
		t.Fatalf("items = %#v, want an empty list", items)
	}
	e.users.settings[e.user] = model.DefaultNotifySettings()
	if items := e.list(); len(items) != 1 {
		t.Fatalf("items = %+v, want the warning back", items)
	}
}

func TestList_HiddenRecipientNameNull(t *testing.T) {
	e := newListEnv(t)
	hidden := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	visible := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 7), "120", "70")
	savings := "Savings"
	e.facts.labels[hidden.PaymentID] = notification.PaymentLabel{Kind: notification.NameKindTransfer}
	e.facts.labels[visible.PaymentID] = notification.PaymentLabel{Kind: notification.NameKindTransfer, Name: &savings}

	items := e.list()
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
	if items[0].NameKind != "transfer" || items[0].Name != nil {
		t.Fatalf("hidden recipient = %+v, want transfer with null name", items[0])
	}
	if items[1].NameKind != "transfer" || items[1].Name == nil || *items[1].Name != "Savings" {
		t.Fatalf("visible recipient = %+v", items[1])
	}
}

func TestList_OnlyTheCallersRows(t *testing.T) {
	e := newListEnv(t)
	other := e.newUser()
	e.harness.facts.watched[other] = e.harness.facts.watched[e.user]
	e.seed(other, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	if items := e.list(); len(items) != 0 {
		t.Fatalf("items = %+v, want none", items)
	}
}

func TestDismiss_HidesTheRowForGood(t *testing.T) {
	e := newListEnv(t)
	n := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	for range 2 {
		if _, err := e.svc.Dismiss(e.ctx, e.user, vo.NewId(), model.DismissNotificationRequest{Id: n.ID.String()}); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.state(n.ID); got != model.NotificationDismissed {
		t.Fatalf("state = %s", got)
	}
	if items := e.list(); len(items) != 0 {
		t.Fatalf("items = %+v", items)
	}
	e.reconcile(e.now)
	if got := e.state(n.ID); got != model.NotificationDismissed {
		t.Fatalf("reconcile reopened a dismissed row: %s", got)
	}
}

func TestDismiss_ForeignIDNotFound(t *testing.T) {
	e := newListEnv(t)
	other := e.newUser()
	foreign := e.seed(other, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	candidate := e.seed(e.user, e.account, model.NotificationCandidate, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")

	for _, id := range []string{foreign.ID.String(), candidate.ID.String(), vo.NewId().String(), "not-an-id"} {
		_, err := e.svc.Dismiss(e.ctx, e.user, vo.NewId(), model.DismissNotificationRequest{Id: id})
		requireCode(t, err, errs.CodeNotificationNotFound)
	}
	if got := e.state(foreign.ID); got != model.NotificationActive {
		t.Fatalf("foreign row = %s", got)
	}
	if got := e.state(candidate.ID); got != model.NotificationCandidate {
		t.Fatalf("candidate row = %s", got)
	}
}

func TestDismiss_LeavesDeliveriesToTheDispatcher(t *testing.T) {
	e := newListEnv(t)
	n := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	link := e.link()
	if err := e.repo.InsertDelivery(e.ctx, model.Delivery{
		NotificationID: n.ID, Provider: model.ProviderTelegram, DestinationID: link.ID, Status: model.DeliveryPending, NextAttemptAt: e.now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Dismiss(e.ctx, e.user, vo.NewId(), model.DismissNotificationRequest{Id: n.ID.String()}); err != nil {
		t.Fatal(err)
	}
	ds := e.deliveries(n.ID)
	if len(ds) != 1 || ds[0].Status != model.DeliveryPending {
		t.Fatalf("deliveries = %+v, want the pending one untouched", ds)
	}
}

func (e *dispatchEnv) listReminder(now time.Time) *model.NotificationReminderItem {
	e.t.Helper()
	e.clock.t = now
	res, err := e.svc.List(e.ctx, e.user)
	if err != nil {
		e.t.Fatal(err)
	}
	if len(res.Items) != 0 {
		e.t.Fatalf("items = %+v, want no low balance warnings", res.Items)
	}
	return res.Reminder
}

// utc is an instant as the API writes datetimes.
func (e *dispatchEnv) utc(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05") }

func TestList_ReminderFields(t *testing.T) {
	e, n := reminderEnv(t, noDestinations)
	r := e.listReminder(e.at(2026, 12, 10, 20, 20))
	want := model.NotificationReminderItem{Id: n.ID.String(), Date: "2026-12-10", ExpiresAt: e.utc(e.at(2026, 12, 10, 22, 0))}
	if r == nil || *r != want {
		t.Fatalf("reminder = %+v, want %+v", r, want)
	}
}

func TestList_ExpiresAtIsEffective(t *testing.T) {
	e, n := reminderEnv(t, noDestinations)
	now := e.at(2026, 12, 10, 20, 20)
	e.setReminderSettings(func(s *model.NotifySettings) { s.To = 21 })
	if r := e.listReminder(now); r == nil || r.ExpiresAt != e.utc(e.at(2026, 12, 10, 21, 0)) {
		t.Fatalf("shortened: reminder = %+v, want expiry at 21:00 local", r)
	}
	e.setReminderSettings(func(s *model.NotifySettings) { s.To = 23 })
	if r := e.listReminder(now); r == nil || r.ExpiresAt != e.utc(e.at(2026, 12, 10, 22, 0)) {
		t.Fatalf("extended: reminder = %+v, want the stored 22:00 local", r)
	}
	if r := e.listReminder(e.at(2026, 12, 10, 22, 0)); r != nil {
		t.Fatalf("at the stored expiry: reminder = %+v, want none", r)
	}
	if s := e.get(n.ID).State; s != model.NotificationActive {
		t.Fatalf("the list wrote the row: state = %s", s)
	}
}

func TestList_NotDueHidesWithoutWriting(t *testing.T) {
	e, n := reminderEnv(t, withTelegram)
	e.logged(e.at(2026, 12, 10, 20, 15))
	if r := e.listReminder(e.at(2026, 12, 10, 20, 20)); r != nil {
		t.Fatalf("reminder = %+v, want none after a logged transaction", r)
	}
	if s := e.get(n.ID).State; s != model.NotificationActive {
		t.Fatalf("state = %s, want active (only the pass resolves)", s)
	}
	if d := e.deliveryVia(n.ID, model.ProviderTelegram); d.Status != model.DeliveryPending {
		t.Fatalf("delivery = %+v, want pending", d)
	}
}

func TestList_ReminderHiddenWhenInboxOff(t *testing.T) {
	e, _ := reminderEnv(t, noDestinations)
	e.setReminderSettings(func(s *model.NotifySettings) { s.Inbox = false })
	if r := e.listReminder(e.at(2026, 12, 10, 20, 20)); r != nil {
		t.Fatalf("reminder = %+v, want none with the Inbox off", r)
	}
}
