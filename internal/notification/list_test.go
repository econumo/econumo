package notification_test

import (
	"context"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// listFacts answers the list's re-validation from memory: a payment debits
// its account unless it was moved away, and each account has its own
// currency precision.
type listFacts struct {
	*namingFacts
	digits map[vo.Id]int
	moved  map[vo.Id]bool
}

func (l *listFacts) Currency(_ context.Context, accountID vo.Id) (string, int, error) {
	return "", l.digits[accountID], nil
}

func (l *listFacts) StillDebits(_ context.Context, txID, _ vo.Id) (bool, error) {
	return !l.moved[txID], nil
}

func (l *listFacts) TemplateStillDebits(_ context.Context, templateID, _ vo.Id, _ string) (bool, error) {
	return !l.moved[templateID], nil
}

type listEnv struct {
	*harness
	facts *listFacts
	now   time.Time
}

func newListEnv(t *testing.T) *listEnv {
	t.Helper()
	h := newHarness(t, "America/Vancouver")
	e := &listEnv{
		harness: h,
		facts: &listFacts{
			namingFacts: &namingFacts{fakeFacts: h.facts, labels: map[vo.Id]notification.PaymentLabel{}},
			digits:      map[vo.Id]int{h.account: 2},
			moved:       map[vo.Id]bool{},
		},
		now: h.at(2026, 12, 5, 10, 0),
	}
	h.svc = notification.NewService(notification.Deps{
		Repo: h.repo, Telegram: h.tg, Users: h.users, Clock: fixedClock{e.now}, TelegramAvailable: true,
		Tx: h.db.TX, Accounts: e.facts, Transactions: e.facts, Recurring: e.facts,
	})
	return e
}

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
	return n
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
	if first.Amount != "40.00" || first.Needed != "10.00" || first.NameKind != "payment" || first.Name == nil || *first.Name != "Rent" {
		t.Fatalf("amounts/name = %+v", first)
	}
	third := items[2]
	if third.CurrencyId != fixture.USD || third.Amount != "120.50" || third.Needed != "70.12" {
		t.Fatalf("usd row = %+v", third)
	}
	if third.Name == nil || *third.Name != "" || third.NameKind != "payment" {
		t.Fatalf("nameless payment = %+v, want empty name", third)
	}
}

func TestList_PrecisionFollowsTheAccountCurrency(t *testing.T) {
	e := newListEnv(t)
	e.facts.digits[e.account] = 0
	e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "1200.4", "699.6")
	items := e.list()
	if len(items) != 1 || items[0].Amount != "1200" || items[0].Needed != "700" {
		t.Fatalf("items = %+v", items)
	}
}

func TestList_OmitsMovedPayment(t *testing.T) {
	e := newListEnv(t)
	moved := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	movedTemplate := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindRecurring, date(2026, 12, 6), "120", "70")
	kept := e.seed(e.user, e.account, model.NotificationActive, model.PaymentKindTransaction, date(2026, 12, 6), "120", "70")
	e.facts.moved[moved.PaymentID] = true
	e.facts.moved[movedTemplate.PaymentID] = true

	if got := ids(e.list()); len(got) != 1 || got[0] != kept.ID.String() {
		t.Fatalf("items = %v, want only %s", got, kept.ID)
	}
	if n := e.state(kept.ID); n != model.NotificationActive {
		t.Fatalf("listing changed a row: %s", n)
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
	e.users.settings[e.user] = notifySettings{enabled: false, days: 3, hour: 9}
	items := e.list()
	if items == nil || len(items) != 0 {
		t.Fatalf("items = %#v, want an empty list", items)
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
		if _, err := e.svc.Dismiss(e.ctx, e.user, model.DismissNotificationRequest{Id: n.ID.String()}); err != nil {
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
		_, err := e.svc.Dismiss(e.ctx, e.user, model.DismissNotificationRequest{Id: id})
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
		NotificationID: n.ID, Channel: model.ChannelTelegram, LinkID: link.ID, Status: model.DeliveryPending, NextAttemptAt: e.now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Dismiss(e.ctx, e.user, model.DismissNotificationRequest{Id: n.ID.String()}); err != nil {
		t.Fatal(err)
	}
	ds := e.deliveries(n.ID)
	if len(ds) != 1 || ds[0].Status != model.DeliveryPending {
		t.Fatalf("deliveries = %+v, want the pending one untouched", ds)
	}
}
