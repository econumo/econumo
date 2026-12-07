package notification_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// namingFacts adds the display facts the dispatcher reads to fakeFacts.
type namingFacts struct {
	*fakeFacts
	labels map[vo.Id]notification.PaymentLabel
	// currencyErrs fail the next Currency calls, one each.
	currencyErrs []error
}

func (n *namingFacts) AccountName(context.Context, vo.Id, vo.Id) (string, bool, error) {
	return "Checking", true, nil
}

func (n *namingFacts) Currency(context.Context, vo.Id) (string, int, error) {
	if len(n.currencyErrs) > 0 {
		err := n.currencyErrs[0]
		n.currencyErrs = n.currencyErrs[1:]
		return "", 0, err
	}
	return "USD", 2, nil
}

func (n *namingFacts) PaymentName(_ context.Context, _, id vo.Id) (notification.PaymentLabel, error) {
	if v, ok := n.labels[id]; ok {
		return v, nil
	}
	rent := "Rent"
	return notification.PaymentLabel{Kind: notification.NameKindPayment, Name: &rent}, nil
}

func (n *namingFacts) TemplateName(ctx context.Context, viewer, id vo.Id) (notification.PaymentLabel, error) {
	return n.PaymentName(ctx, viewer, id)
}

// countingClient counts every send attempt; the fake records only the ones
// that succeed.
type countingClient struct {
	*telegram.Fake
	mu     sync.Mutex
	calls  int
	onSend func()
}

func (c *countingClient) SendMessage(ctx context.Context, chatID int64, text string) error {
	c.mu.Lock()
	c.calls++
	hook := c.onSend
	c.mu.Unlock()
	if hook != nil {
		hook()
	}
	return c.Fake.SendMessage(ctx, chatID, text)
}

func (c *countingClient) attempts() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

type dispatchEnv struct {
	*harness
	client *countingClient
	names  *namingFacts
	clock  *movingClock
	fences int
	// failFence makes the numbered fence call (1-based) fail.
	failFence map[int]error
	// onFence runs at the numbered fence call (1-based), before it answers.
	onFence map[int]func()
}

func newDispatchEnv(t *testing.T) *dispatchEnv {
	t.Helper()
	h := newHarness(t, "America/Vancouver")
	e := &dispatchEnv{
		harness:   h,
		client:    &countingClient{Fake: telegram.NewFake(telegram.Bot{ID: testBotID, Username: "econumo_test_bot"})},
		names:     &namingFacts{fakeFacts: h.facts, labels: map[vo.Id]notification.PaymentLabel{}},
		clock:     &movingClock{},
		failFence: map[int]error{},
		onFence:   map[int]func(){},
	}
	h.svc = notification.NewService(notification.Deps{
		Repo: h.repo, Destinations: h.tg.r, Users: h.users, Clock: e.clock, TelegramAvailable: true,
		Tx: h.db.TX, Accounts: e.names, Transactions: e.names, Recurring: e.names,
		TelegramClient: e.client, AppURL: "https://user:secret@econumo.example/app?x=1",
	})
	h.svc.SetBot(telegram.Bot{ID: testBotID, Username: "econumo_test_bot"})
	return e
}

func (e *dispatchEnv) fence(context.Context) error {
	e.fences++
	if hook := e.onFence[e.fences]; hook != nil {
		hook()
	}
	return e.failFence[e.fences]
}

// dispatch runs one poll at now; the clock reads now until a test moves it.
func (e *dispatchEnv) dispatch(now time.Time) {
	e.t.Helper()
	e.clock.t = now
	if err := e.svc.DispatchOnce(e.ctx, now, e.fence); err != nil {
		e.t.Fatalf("DispatchOnce at %s: %v", now, err)
	}
}

func (e *dispatchEnv) delivery(id vo.Id) model.Delivery {
	e.t.Helper()
	ds := e.deliveries(id)
	if len(ds) != 1 {
		e.t.Fatalf("deliveries = %+v, want 1", ds)
	}
	return ds[0]
}

func (e *dispatchEnv) get(id vo.Id) *model.Notification {
	e.t.Helper()
	n, err := e.repo.Get(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

// promoted returns an active warning for a 120 rent on Dec 7 against 50,
// promoted at 10:05 local on Dec 5 with a pending Telegram delivery.
func (e *dispatchEnv) promoted() (*model.Notification, vo.Id, tgLink) {
	e.t.Helper()
	rent := e.shortOfRent()
	link := e.link()
	n := e.promote()
	if d := e.delivery(n.ID); d.Status != model.DeliveryPending {
		e.t.Fatalf("delivery after promotion = %+v", d)
	}
	return n, rent, link
}

func TestDispatch_SendsOnceAndMarksSent(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, link := e.promoted()

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	sent := e.client.Sent()
	if len(sent) != 1 || sent[0].ChatID != link.ChatID {
		t.Fatalf("sent = %+v", sent)
	}
	for _, want := range []string{"Checking", "Rent: 120.00 USD", "on Dec 7", "Add 70.00 USD", "https://econumo.example/app/inbox"} {
		if !strings.Contains(sent[0].Text, want) {
			t.Errorf("message %q lacks %q", sent[0].Text, want)
		}
	}
	if strings.Contains(sent[0].Text, "secret") || strings.Contains(sent[0].Text, "x=1") {
		t.Errorf("message leaks ECONUMO_URL parts: %q", sent[0].Text)
	}
	d := e.delivery(n.ID)
	if d.Status != model.DeliverySent || d.Attempts != 1 || d.SentAt == nil || !d.SentAt.Equal(e.at(2026, 12, 5, 10, 6)) {
		t.Fatalf("delivery = %+v", d)
	}

	e.dispatch(e.at(2026, 12, 5, 10, 7))
	e.dispatch(e.at(2026, 12, 5, 12, 0))
	if e.client.attempts() != 1 {
		t.Fatalf("send attempts = %d, want 1", e.client.attempts())
	}
}

func TestDispatch_UsesTheFreshNeededAmount(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	e.addTx(model.TransactionTypeIncome, "20", date(2026, 12, 2), date(2026, 12, 2))

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if sent := e.client.Sent(); len(sent) != 1 || !strings.Contains(sent[0].Text, "Add 50.00 USD") {
		t.Fatalf("sent = %+v", sent)
	}
	if got := e.get(n.ID); got.Needed.String() != "50" {
		t.Fatalf("stored needed = %s", got.Needed)
	}
}

func TestDispatch_NoInboxLinkWhileTheInboxIsOff(t *testing.T) {
	e := newDispatchEnv(t)
	e.promoted()
	e.users.settings[e.user] = model.NotifySettings{LowBalance: true, Inbox: false, From: 9, To: model.NotifyToDef}

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	sent := e.client.Sent()
	if len(sent) != 1 || !strings.Contains(sent[0].Text, "Add 70.00 USD") || strings.Contains(sent[0].Text, "inbox") {
		t.Fatalf("sent = %+v", sent)
	}
}

func TestDispatch_OutsideWindowWaits(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	e.users.settings[e.user] = model.NotifySettings{LowBalance: true, Inbox: true, From: 21, To: model.NotifyToDef}

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	d := e.delivery(n.ID)
	if e.client.attempts() != 0 || d.Status != model.DeliveryPending || d.Attempts != 0 {
		t.Fatalf("sent outside the window: attempts=%d delivery=%+v", e.client.attempts(), d)
	}
	if !d.NextAttemptAt.Equal(e.at(2026, 12, 5, 11, 6)) {
		t.Fatalf("next attempt = %v, want an hourly recheck", d.NextAttemptAt.In(e.loc))
	}

	e.dispatch(e.at(2026, 12, 5, 20, 59))
	if e.client.attempts() != 0 {
		t.Fatal("sent before the range start")
	}
	if d := e.delivery(n.ID); !d.NextAttemptAt.Equal(e.at(2026, 12, 5, 21, 0)) {
		t.Fatalf("next attempt = %v, want the window start", d.NextAttemptAt.In(e.loc))
	}
	e.dispatch(e.at(2026, 12, 5, 21, 0))
	if e.client.attempts() != 1 || e.delivery(n.ID).Status != model.DeliverySent {
		t.Fatalf("not sent at the window start: attempts=%d", e.client.attempts())
	}
}

func TestDispatch_ResolvedRowParked(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	topUp := e.addTx(model.TransactionTypeIncome, "100", date(2026, 12, 2), date(2026, 12, 2))
	e.reconcile(e.at(2026, 12, 5, 10, 6))
	e.state(model.NotificationResolved)

	e.dispatch(e.at(2026, 12, 5, 10, 7))
	if d := e.delivery(n.ID); e.client.attempts() != 0 || d.Status != model.DeliveryPending {
		t.Fatalf("parked delivery: attempts=%d delivery=%+v", e.client.attempts(), d)
	}

	e.removeTx(topUp)
	e.reconcile(e.at(2026, 12, 5, 10, 8))
	e.state(model.NotificationActive)
	e.dispatch(e.at(2026, 12, 5, 10, 9))
	if d := e.delivery(n.ID); e.client.attempts() != 1 || d.Status != model.DeliverySent {
		t.Fatalf("reopened row not sent: attempts=%d delivery=%+v", e.client.attempts(), d)
	}
}

func TestDispatch_TopUpBetweenPromotionAndSendResolves(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	e.addTx(model.TransactionTypeIncome, "100", date(2026, 12, 2), date(2026, 12, 2))

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if e.client.attempts() != 0 {
		t.Fatal("sent after a top-up")
	}
	if got := e.get(n.ID); got.State != model.NotificationResolved {
		t.Fatalf("state = %s, want resolved", got.State)
	}
	if d := e.delivery(n.ID); d.Status != model.DeliveryPending || d.Attempts != 0 {
		t.Fatalf("delivery = %+v, want parked", d)
	}
}

// The recipient stops being eligible after the dispatch snapshot was read and
// before the claim: the claim transaction re-checks and nothing is sent.
func TestDispatch_EligibilityLostAfterTheSnapshotDoesNotSend(t *testing.T) {
	for _, tc := range []struct {
		name string
		flip func(e *dispatchEnv)
	}{
		{name: "rule off", flip: func(e *dispatchEnv) {
			ns := model.DefaultNotifySettings()
			ns.LowBalance = false
			e.users.settings[e.user] = ns
		}},
		{name: "account no longer watched", flip: func(e *dispatchEnv) {
			e.facts.watched[e.user] = nil
		}},
		{name: "user deactivated", flip: func(e *dispatchEnv) {
			e.users.inactive[e.user] = true
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newDispatchEnv(t)
			n, _, _ := e.promoted()
			// Fence calls: 1 expires claims, 2 opens the claim transaction,
			// which runs after the snapshot was read.
			e.onFence[2] = func() { tc.flip(e) }

			e.dispatch(e.at(2026, 12, 5, 10, 6))
			if e.client.attempts() != 0 {
				t.Fatal("sent to a recipient who is no longer eligible")
			}
			if got := e.get(n.ID); got.State != model.NotificationResolved {
				t.Fatalf("state = %s, want resolved", got.State)
			}
			if d := e.delivery(n.ID); d.Status != model.DeliveryPending || d.Attempts != 0 {
				t.Fatalf("delivery = %+v, want parked", d)
			}
		})
	}
}

func TestDispatch_5xxBecomesUnknownNoRetry(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	e.client.QueueSendError(telegram.ErrUnknown)

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	d := e.delivery(n.ID)
	if d.Status != model.DeliveryUnknown || d.Attempts != 1 || d.ErrorKind != "unknown" {
		t.Fatalf("delivery = %+v", d)
	}
	e.dispatch(e.at(2026, 12, 5, 11, 0))
	e.dispatch(e.at(2026, 12, 5, 15, 0))
	if e.client.attempts() != 1 {
		t.Fatalf("send attempts = %d, want 1", e.client.attempts())
	}
}

func TestDispatch_TemporaryBacksOff(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	at := e.at(2026, 12, 5, 10, 6)
	for i, wait := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, time.Hour} {
		e.client.QueueSendError(telegram.ErrTemporary)
		e.dispatch(at)
		d := e.delivery(n.ID)
		if d.Status != model.DeliveryPending || d.Attempts != i+1 || !d.NextAttemptAt.Equal(at.Add(wait)) {
			t.Fatalf("attempt %d: delivery = %+v, want next at +%s", i+1, d, wait)
		}
		e.dispatch(at.Add(wait - time.Second))
		if e.client.attempts() != i+1 {
			t.Fatalf("attempt %d: retried before the backoff", i+1)
		}
		at = at.Add(wait)
	}

	e.client.QueueSendError(&telegram.RetryAfterError{After: 3 * time.Hour})
	e.dispatch(at)
	if d := e.delivery(n.ID); !d.NextAttemptAt.Equal(at.Add(3 * time.Hour)) {
		t.Fatalf("retry_after not honoured: next = %v", d.NextAttemptAt)
	}
	at = at.Add(3 * time.Hour)
	e.client.QueueSendError(&telegram.RetryAfterError{})
	e.dispatch(at)
	if d := e.delivery(n.ID); !d.NextAttemptAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("retry_after 0: next = %v, want the normal backoff", d.NextAttemptAt)
	}
	at = at.Add(time.Hour)
	e.dispatch(at)
	if d := e.delivery(n.ID); d.Status != model.DeliverySent {
		t.Fatalf("delivery = %+v, want sent", d)
	}
}

// A shutdown that cancels the worker during a send still records its result:
// a temporary failure left `sending` would turn unknown after the restart and
// never be sent.
func TestDispatch_OutcomeRecordedAfterShutdownCancels(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	e.client.onSend = cancel
	e.client.QueueSendError(telegram.ErrTemporary)

	at := e.at(2026, 12, 5, 10, 6)
	e.clock.t = at
	_ = e.svc.DispatchOnce(ctx, at, e.fence)
	if d := e.delivery(n.ID); d.Status != model.DeliveryPending || d.Attempts != 1 || d.ErrorKind != "temporary" {
		t.Fatalf("delivery = %+v, want pending after a temporary failure", d)
	}

	e.client.onSend = nil
	e.dispatch(at.Add(time.Minute))
	if d := e.delivery(n.ID); d.Status != model.DeliverySent {
		t.Fatalf("delivery = %+v, want sent after the restart", d)
	}
}

func TestDispatch_BlockedRemovesThatLinkOnly(t *testing.T) {
	e := newDispatchEnv(t)
	rent := e.shortOfRent()
	gym := e.addTx(model.TransactionTypeExpense, "10", date(2026, 12, 8), date(2026, 12, 1))
	link := e.link()
	e.reconcile(e.at(2026, 12, 5, 10, 0))
	e.reconcile(e.at(2026, 12, 5, 10, 5))
	bob := vo.MustParseId(e.f.User(fixture.User{Email: "bob@example.test"}))
	bobLink := tgLink{ID: vo.NewId(), UserID: bob, BotID: testBotID, ChatID: 2002, DisplayName: "bob", ConnectedAt: date(2026, 12, 1)}
	if err := e.tg.SaveLink(e.ctx, bobLink); err != nil {
		t.Fatal(err)
	}
	e.client.QueueSendError(telegram.ErrBlocked)

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if e.client.attempts() != 1 {
		t.Fatalf("send attempts = %d, want 1", e.client.attempts())
	}
	statuses := map[model.DeliveryStatus]int{}
	for _, n := range e.rows() {
		d := e.delivery(n.ID)
		statuses[d.Status]++
		if d.Status == model.DeliveryFailed && d.ErrorKind != "blocked" {
			t.Errorf("failed delivery = %+v", d)
		}
	}
	if statuses[model.DeliveryFailed] != 1 || statuses[model.DeliverySkipped] != 1 {
		t.Fatalf("statuses = %v (rent %s, gym %s)", statuses, rent, gym)
	}
	if l, err := e.tg.Link(e.ctx, e.user); err != nil || l != nil {
		t.Fatalf("blocked link kept: %+v, %v", l, err)
	}
	if l, err := e.tg.Link(e.ctx, bob); err != nil || l == nil || !l.ID.Equal(bobLink.ID) {
		t.Fatalf("other user's link touched: %+v, %v (own was %s)", l, err, link.ID)
	}
}

func TestDispatch_BlockedKeepsANewerLink(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, old := e.promoted()
	e.client.QueueSendError(telegram.ErrBlocked)
	// The 403 is recorded after the user connected again: only the link the
	// delivery was bound to may go.
	e.failFence[3] = errors.New("outcome write failed")
	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if err := e.tg.DeleteLink(e.ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	fresh := e.link()
	e.dispatch(e.at(2026, 12, 5, 10, 7))

	if d := e.delivery(n.ID); d.Status != model.DeliveryFailed {
		t.Fatalf("delivery = %+v", d)
	}
	if l, err := e.tg.Link(e.ctx, e.user); err != nil || l == nil || !l.ID.Equal(fresh.ID) {
		t.Fatalf("newer link removed: %+v, %v", l, err)
	}
}

func TestDispatch_LinkReplacedSkips(t *testing.T) {
	t.Run("removed", func(t *testing.T) {
		e := newDispatchEnv(t)
		n, _, link := e.promoted()
		if err := e.tg.DeleteLink(e.ctx, link.ID); err != nil {
			t.Fatal(err)
		}
		e.dispatch(e.at(2026, 12, 5, 10, 6))
		if d := e.delivery(n.ID); e.client.attempts() != 0 || d.Status != model.DeliverySkipped {
			t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
		}
	})
	t.Run("replaced", func(t *testing.T) {
		e := newDispatchEnv(t)
		n, _, link := e.promoted()
		if err := e.tg.DeleteLink(e.ctx, link.ID); err != nil {
			t.Fatal(err)
		}
		e.link()
		e.dispatch(e.at(2026, 12, 5, 10, 6))
		if d := e.delivery(n.ID); e.client.attempts() != 0 || d.Status != model.DeliverySkipped {
			t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
		}
	})
	t.Run("another bot", func(t *testing.T) {
		e := newDispatchEnv(t)
		e.shortOfRent()
		l := tgLink{ID: vo.NewId(), UserID: e.user, BotID: testBotID + 1, ChatID: 1001, DisplayName: "me", ConnectedAt: date(2026, 12, 1)}
		if err := e.tg.SaveLink(e.ctx, l); err != nil {
			t.Fatal(err)
		}
		n := e.promote()
		e.dispatch(e.at(2026, 12, 5, 10, 6))
		if d := e.delivery(n.ID); e.client.attempts() != 0 || d.Status != model.DeliverySkipped {
			t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
		}
	})
}

func TestDispatch_LifetimeExpiredSkips(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	e.users.settings[e.user] = model.NotifySettings{LowBalance: true, Inbox: true, From: 21, To: model.NotifyToDef}
	e.dispatch(e.at(2026, 12, 5, 10, 6))

	e.users.settings[e.user] = model.NotifySettings{LowBalance: true, Inbox: true, From: 9, To: model.NotifyToDef}
	e.dispatch(e.at(2026, 12, 6, 10, 5))
	if d := e.delivery(n.ID); e.client.attempts() != 0 || d.Status != model.DeliverySkipped || d.ErrorKind != "expired" {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
}

func TestDispatch_PastPaymentDateSkips(t *testing.T) {
	e := newDispatchEnv(t)
	e.addTx(model.TransactionTypeExpense, "10", date(2026, 12, 5), date(2026, 12, 1))
	e.link()
	e.reconcile(e.at(2026, 12, 5, 21, 30))
	n := e.only()
	e.reconcile(e.at(2026, 12, 5, 21, 35))
	e.state(model.NotificationActive)

	e.dispatch(e.at(2026, 12, 6, 9, 0))
	if d := e.delivery(n.ID); e.client.attempts() != 0 || d.Status != model.DeliverySkipped || d.ErrorKind != "past" {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
}

// A payment redated from yesterday into the future between ticks is judged by
// the fresh projection, not the stored past date.
func TestDispatch_RedatedIntoTheFutureSends(t *testing.T) {
	e := newDispatchEnv(t)
	tx := e.addTx(model.TransactionTypeExpense, "10", date(2026, 12, 5), date(2026, 12, 1))
	e.link()
	e.reconcile(e.at(2026, 12, 5, 21, 30))
	n := e.only()
	e.reconcile(e.at(2026, 12, 5, 21, 35))
	e.state(model.NotificationActive)
	for i := range e.facts.txs {
		if e.facts.txs[i].ID.Equal(tx) {
			e.facts.txs[i].SpentAt = date(2026, 12, 7)
		}
	}

	e.dispatch(e.at(2026, 12, 6, 9, 0))
	if d := e.delivery(n.ID); e.client.attempts() != 1 || d.Status != model.DeliverySent {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
	if got := e.get(n.ID); got.PaymentDate == nil || !got.PaymentDate.Equal(date(2026, 12, 7)) {
		t.Fatalf("stored payment date = %v, want Dec 7", got.PaymentDate)
	}
}

func TestDispatch_DismissedSkips(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	n.State = model.NotificationDismissed
	if err := e.repo.Save(e.ctx, n); err != nil {
		t.Fatal(err)
	}
	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if d := e.delivery(n.ID); e.client.attempts() != 0 || d.Status != model.DeliverySkipped {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
}

func TestDispatch_SentWriteFailureNeverResends(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	// Fence calls: 1 expires claims, 2 claims, 3 records the outcome.
	e.failFence[3] = errors.New("database gone")

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if d := e.delivery(n.ID); e.client.attempts() != 1 || d.Status != model.DeliverySending {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}

	// Past the claim: the retried write still lands, and nothing is sent again.
	e.dispatch(e.at(2026, 12, 5, 10, 20))
	e.dispatch(e.at(2026, 12, 5, 10, 21))
	d := e.delivery(n.ID)
	if e.client.attempts() != 1 || d.Status != model.DeliverySent || d.SentAt == nil {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
}

func TestDispatch_LeaseLostStops(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	e.failFence[2] = notification.ErrLeaseLost
	e.clock.t = e.at(2026, 12, 5, 10, 6)
	if err := e.svc.DispatchOnce(e.ctx, e.at(2026, 12, 5, 10, 6), e.fence); !errors.Is(err, notification.ErrLeaseLost) {
		t.Fatalf("err = %v, want ErrLeaseLost", err)
	}
	if d := e.delivery(n.ID); e.client.attempts() != 0 || d.Status != model.DeliveryPending {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
}

func TestDispatch_WaitsForTheBot(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	e.svc = notification.NewService(notification.Deps{
		Repo: e.repo, Destinations: e.tg.r, Users: e.users, Clock: fixedClock{}, TelegramAvailable: true,
		Tx: e.db.TX, Accounts: e.names, Transactions: e.names, Recurring: e.names, TelegramClient: e.client,
	})
	if err := e.svc.DispatchOnce(e.ctx, e.at(2026, 12, 5, 10, 6), e.fence); !errors.Is(err, notification.ErrBotUnknown) {
		t.Fatalf("err = %v, want ErrBotUnknown", err)
	}
	noToken := notification.NewService(notification.Deps{Repo: e.repo, Destinations: e.tg.r, Users: e.users, Tx: e.db.TX})
	if err := noToken.DispatchOnce(e.ctx, e.at(2026, 12, 5, 10, 6), e.fence); err != nil {
		t.Fatalf("no token: %v", err)
	}
	if d := e.delivery(n.ID); e.client.attempts() != 0 || d.Status != model.DeliveryPending {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
}

func TestDispatch_HiddenTransferNamedTransfer(t *testing.T) {
	e := newDispatchEnv(t)
	n, rent, _ := e.promoted()
	e.names.labels[rent] = notification.PaymentLabel{Kind: notification.NameKindTransfer}
	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if sent := e.client.Sent(); len(sent) != 1 || !strings.Contains(sent[0].Text, "Transfer: 120.00 USD") {
		t.Fatalf("sent = %+v (row %s)", sent, n.ID)
	}
}

func TestDispatch_VisibleTransferNamesRecipient(t *testing.T) {
	e := newDispatchEnv(t)
	_, rent, _ := e.promoted()
	savings := "Savings"
	e.names.labels[rent] = notification.PaymentLabel{Kind: notification.NameKindTransfer, Name: &savings}
	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if sent := e.client.Sent(); len(sent) != 1 || !strings.Contains(sent[0].Text, "Transfer to Savings: 120.00 USD") {
		t.Fatalf("sent = %+v", sent)
	}
}

func TestDispatch_WindowJudgedPerDelivery(t *testing.T) {
	e := newDispatchEnv(t)
	e.shortOfRent()
	e.addTx(model.TransactionTypeExpense, "10", date(2026, 12, 8), date(2026, 12, 1))
	e.link()
	e.reconcile(e.at(2026, 12, 5, 10, 0))
	e.reconcile(e.at(2026, 12, 5, 10, 5))
	// The first send takes the batch past 22:00.
	e.client.onSend = func() { e.clock.t = e.at(2026, 12, 5, 22, 0) }

	e.dispatch(e.at(2026, 12, 5, 21, 59))
	if e.client.attempts() != 1 {
		t.Fatalf("send attempts = %d, want 1", e.client.attempts())
	}
	statuses := map[model.DeliveryStatus]int{}
	for _, n := range e.rows() {
		d := e.delivery(n.ID)
		statuses[d.Status]++
		if d.Status == model.DeliveryPending && !d.NextAttemptAt.Equal(e.at(2026, 12, 5, 23, 0)) {
			t.Errorf("waiting delivery next = %v", d.NextAttemptAt.In(e.loc))
		}
	}
	if statuses[model.DeliverySent] != 1 || statuses[model.DeliveryPending] != 1 {
		t.Fatalf("statuses = %v", statuses)
	}
}

func TestDispatch_FailingChecksDeferTheDelivery(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	e.names.currencyErrs = []error{errors.New("currency lookup failed")}

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	d := e.delivery(n.ID)
	if e.client.attempts() != 0 || d.Status != model.DeliveryPending || d.ErrorKind != "prepare" ||
		d.Attempts != 1 || !d.NextAttemptAt.Equal(e.at(2026, 12, 5, 10, 7)) {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
	e.dispatch(e.at(2026, 12, 5, 10, 7))
	if d := e.delivery(n.ID); e.client.attempts() != 1 || d.Status != model.DeliverySent {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
}

func TestDispatch_LateSentWriteAfterClaimExpiry(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	// Fence calls: 1 expire, 2 claim, 3 outcome (fails); next poll: 4 retry
	// (fails), 5 expire; next poll: 6 retry.
	e.failFence[3] = errors.New("database gone")
	e.failFence[4] = errors.New("database still gone")

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	e.dispatch(e.at(2026, 12, 5, 10, 20))
	if d := e.delivery(n.ID); d.Status != model.DeliveryUnknown {
		t.Fatalf("delivery after the claim expired = %+v, want unknown", d)
	}
	e.dispatch(e.at(2026, 12, 5, 10, 21))
	d := e.delivery(n.ID)
	if e.client.attempts() != 1 || d.Status != model.DeliverySent || d.SentAt == nil {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
}

func TestDispatch_SendsOnlyInsideTheRange(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, _ := e.promoted()
	e.users.settings[e.user] = model.NotifySettings{LowBalance: true, Inbox: true, From: 7, To: 10}

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if e.client.attempts() != 0 {
		t.Fatal("sent at or after the range end")
	}
	if d := e.delivery(n.ID); !d.NextAttemptAt.Equal(e.at(2026, 12, 5, 11, 6)) {
		t.Fatalf("next attempt = %v, want an hourly recheck", d.NextAttemptAt.In(e.loc))
	}
	e.dispatch(e.at(2026, 12, 6, 6, 30))
	if e.client.attempts() != 0 {
		t.Fatal("sent before the range start")
	}
	if d := e.delivery(n.ID); !d.NextAttemptAt.Equal(e.at(2026, 12, 6, 7, 0)) {
		t.Fatalf("next attempt = %v, want the range start", d.NextAttemptAt.In(e.loc))
	}
	e.dispatch(e.at(2026, 12, 6, 7, 0))
	if e.client.attempts() != 1 || e.delivery(n.ID).Status != model.DeliverySent {
		t.Fatalf("not sent at the range start: attempts=%d", e.client.attempts())
	}
}
