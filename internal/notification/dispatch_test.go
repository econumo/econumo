package notification_test

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// namingFacts adds the display facts the dispatcher reads to fakeFacts.
type namingFacts struct {
	*fakeFacts
	labels map[vo.Id]notification.PaymentLabel
	symbol string
	// currencyErrs fail the next Currency calls, one each.
	currencyErrs []error
}

func (n *namingFacts) AccountName(context.Context, vo.Id, vo.Id) (string, bool, error) {
	return "Checking", true, nil
}

func (n *namingFacts) Currency(context.Context, vo.Id) (notification.CurrencyInfo, error) {
	if len(n.currencyErrs) > 0 {
		err := n.currencyErrs[0]
		n.currencyErrs = n.currencyErrs[1:]
		return notification.CurrencyInfo{}, err
	}
	return notification.CurrencyInfo{Code: "USD", Symbol: n.symbol, FractionDigits: 2}, nil
}

// The two name lookups share one label map, so each refuses an id it knows
// to be of the other kind: a swap of the lookups fails the fixtures.
func (n *namingFacts) PaymentName(_ context.Context, _, id vo.Id) (notification.PaymentLabel, error) {
	for _, ts := range n.templates {
		for _, tpl := range ts {
			if tpl.ID.Equal(id) {
				return notification.PaymentLabel{}, errors.New("PaymentName asked for a recurring template")
			}
		}
	}
	return n.label(id), nil
}

func (n *namingFacts) TemplateName(_ context.Context, _, id vo.Id) (notification.PaymentLabel, error) {
	for _, tx := range n.txs {
		if tx.ID.Equal(id) {
			return notification.PaymentLabel{}, errors.New("TemplateName asked for a transaction")
		}
	}
	return n.label(id), nil
}

func (n *namingFacts) label(id vo.Id) notification.PaymentLabel {
	if v, ok := n.labels[id]; ok {
		return v
	}
	rent := "Rent"
	return notification.PaymentLabel{Kind: notification.NameKindPayment, Name: &rent}
}

// countingClient counts every send attempt; the fake records only the ones
// that succeed.
type countingClient struct {
	*telegram.Fake
	mu     sync.Mutex
	calls  int
	onSend func()
	// budget is the time the last send's context had left when it was called.
	budget time.Duration
}

func (c *countingClient) SendMessage(ctx context.Context, chatID int64, text string) error {
	c.mu.Lock()
	c.calls++
	if dl, ok := ctx.Deadline(); ok {
		c.budget = time.Until(dl)
	}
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
	// gen is the lease generation the env dispatches under.
	gen int64
	// finishErr fails the service's writes of a send outcome (sent, failed,
	// unknown) for a destination, standing in for an outcome write that keeps
	// failing.
	finishErr map[vo.Id]error
	// getGone makes every notification read answer not-found, standing in
	// for a row deleted after the due list was read.
	getGone bool
	// beforeClaim runs between a delivery's snapshot read and its claim
	// transaction; beforeSend at the first row read after the claim committed,
	// which is the pre-send re-read.
	beforeClaim, beforeSend func()
	snapshotRead, claimed   bool
	// txs counts the service's top-level write transactions.
	txs int
}

// hookedTx runs the env's beforeClaim when a transaction follows a snapshot
// read, and arms beforeSend once that transaction commits.
type hookedTx struct {
	notification.TxManager
	e *dispatchEnv
}

func (t hookedTx) WithReadSnapshot(ctx context.Context, fn func(ctx context.Context) error) error {
	err := t.TxManager.WithReadSnapshot(ctx, fn)
	t.e.snapshotRead = err == nil
	return err
}

func (t hookedTx) WithTx(ctx context.Context, fn func(ctx context.Context) error) error {
	t.e.txs++
	claim := t.e.snapshotRead
	t.e.snapshotRead = false
	if claim && t.e.beforeClaim != nil {
		t.e.beforeClaim()
	}
	err := t.TxManager.WithTx(ctx, fn)
	t.e.claimed = claim && err == nil
	return err
}

func (r hookedRepo) Get(ctx context.Context, id vo.Id) (*model.Notification, error) {
	if r.e.claimed && r.e.beforeSend != nil {
		r.e.claimed = false
		r.e.beforeSend()
	}
	if r.e.getGone {
		return nil, errs.NewNotFound("Notification not found")
	}
	return r.Repository.Get(ctx, id)
}

// hookedRepo fails the outcome writes listed in the env's finishErr.
type hookedRepo struct {
	notification.Repository
	e *dispatchEnv
}

func (r hookedRepo) FinishDelivery(ctx context.Context, d model.Delivery) error {
	outcome := d.Status == model.DeliverySent || d.Status == model.DeliveryFailed || d.Status == model.DeliveryUnknown
	if err := r.e.finishErr[d.DestinationID]; err != nil && outcome {
		return err
	}
	return r.Repository.FinishDelivery(ctx, d)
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
		gen:       1,
		finishErr: map[vo.Id]error{},
	}
	h.svc = notification.NewService(notification.Deps{
		Repo: hookedRepo{Repository: h.repo, e: e}, Destinations: h.tg.r, Users: h.users, Clock: e.clock, TelegramAvailable: true,
		Tx: hookedTx{TxManager: h.db.TX, e: e}, Accounts: e.names, Transactions: e.names, Recurring: e.names,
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

func (e *dispatchEnv) lease() notification.LeaseHold {
	return notification.LeaseHold{Generation: e.gen, Fence: e.fence}
}

// maintain runs one maintenance pass at now.
func (e *dispatchEnv) maintain(now time.Time) {
	e.t.Helper()
	e.clock.t = now
	if err := e.svc.MaintainOnce(e.ctx, now, e.lease()); err != nil {
		e.t.Fatalf("MaintainOnce at %s: %v", now, err)
	}
}

// dispatch runs one maintenance pass and one poll of every provider at now;
// the clock reads now until a test moves it.
func (e *dispatchEnv) dispatch(now time.Time) {
	e.t.Helper()
	e.maintain(now)
	for _, p := range e.svc.Providers() {
		if err := e.svc.DispatchOnce(e.ctx, p, now, e.lease()); err != nil {
			e.t.Fatalf("DispatchOnce(%s) at %s: %v", p, now, err)
		}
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

// The recipient's stored number format shapes both channels' text; the
// payment is big enough to show the group mark.
func TestDispatch_FollowsTheRecipientsNumberFormat(t *testing.T) {
	e := newDispatchEnv(t)
	e.users.recipes[e.user] = deRecipe()
	e.names.symbol = "€"
	push := &pushSender{provider: model.ProviderWebPush}
	e.svc.AddSenderForTest(push)
	e.connectDevice(model.ProviderWebPush, "https://push.example/phone")
	e.link()
	e.addTx(model.TransactionTypeIncome, "50", date(2026, 12, 1), date(2026, 12, 1))
	e.addTx(model.TransactionTypeExpense, "1234.5", date(2026, 12, 7), time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	e.promote()

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	sent := e.client.Sent()
	if len(sent) != 1 || len(push.msgs) != 1 || push.msgs[0].Push == nil {
		t.Fatalf("telegram = %+v, push = %+v", sent, push.msgs)
	}
	for channel, text := range map[string]string{"telegram": sent[0].Text, "push": push.msgs[0].Push.Body} {
		for _, want := range []string{"Rent: 1.234,50\u00a0€,", "Add 1.184,50\u00a0€ to cover"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s text %q lacks %q", channel, text, want)
			}
		}
		if strings.Contains(text, "USD") {
			t.Errorf("%s text %q names the code", channel, text)
		}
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
	_ = e.svc.DispatchOnce(ctx, model.ProviderTelegram, at, e.lease())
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
	// Fence call 1 opens the claim transaction.
	e.failFence[1] = notification.ErrLeaseLost
	e.clock.t = e.at(2026, 12, 5, 10, 6)
	if err := e.svc.DispatchOnce(e.ctx, model.ProviderTelegram, e.at(2026, 12, 5, 10, 6), e.lease()); !errors.Is(err, notification.ErrLeaseLost) {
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
	if err := e.svc.DispatchOnce(e.ctx, model.ProviderTelegram, e.at(2026, 12, 5, 10, 6), e.lease()); !errors.Is(err, notification.ErrBotUnknown) {
		t.Fatalf("err = %v, want ErrBotUnknown", err)
	}
	noToken := notification.NewService(notification.Deps{Repo: e.repo, Destinations: e.tg.r, Users: e.users, Tx: e.db.TX})
	if err := noToken.DispatchOnce(e.ctx, model.ProviderTelegram, e.at(2026, 12, 5, 10, 6), e.lease()); err != nil {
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
	// (fails), 5 expire, 6 the dispatcher's retry (fails); next poll: 7 retry.
	e.failFence[3] = errors.New("database gone")
	e.failFence[4] = errors.New("database still gone")
	e.failFence[6] = errors.New("database still gone")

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

// deliveryTo is the notification's delivery bound to destination.
func (e *dispatchEnv) deliveryTo(notificationID, destination vo.Id) model.Delivery {
	e.t.Helper()
	for _, d := range e.deliveries(notificationID) {
		if d.DestinationID.Equal(destination) {
			return d
		}
	}
	e.t.Fatalf("no delivery of %s to %s", notificationID, destination)
	return model.Delivery{}
}

func (e *dispatchEnv) insertDelivery(notificationID vo.Id, dest model.Destination, next time.Time) {
	e.t.Helper()
	if err := e.repo.InsertDelivery(e.ctx, model.Delivery{
		NotificationID: notificationID, DestinationID: dest.ID, Provider: dest.Provider,
		Status: model.DeliveryPending, NextAttemptAt: next,
	}); err != nil {
		e.t.Fatal(err)
	}
}

// A blocked answer whose delivery was claimed by someone else since records
// nothing and leaves the destination alone.
func TestRecordOutcome_LostClaimTouchesNoDestination(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, link := e.promoted()
	e.client.QueueSendError(telegram.ErrBlocked)
	// Fence calls: 1 expire, 2 claim, 3 outcome (fails).
	e.failFence[3] = errors.New("outcome write failed")
	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if _, err := e.db.Raw.ExecContext(e.ctx, e.db.Rebind("UPDATE notification_deliveries SET claim_id = ? WHERE notification_id = ?"), "taken", n.ID.String()); err != nil {
		t.Fatal(err)
	}
	before := e.delivery(n.ID)

	e.maintain(e.at(2026, 12, 5, 10, 7))
	if d := e.delivery(n.ID); d.Status != before.Status || d.Status != model.DeliverySending || d.Attempts != before.Attempts ||
		d.ClaimID != "taken" || d.ErrorKind != before.ErrorKind || !d.NextAttemptAt.Equal(before.NextAttemptAt) || d.SentAt != nil {
		t.Fatalf("delivery = %+v, want unchanged %+v", d, before)
	}
	if l, err := e.tg.Link(e.ctx, e.user); err != nil || l == nil || !l.ID.Equal(link.ID) {
		t.Fatalf("link = %+v, %v", l, err)
	}
	e.maintain(e.at(2026, 12, 5, 10, 8))
	if e.client.attempts() != 1 {
		t.Fatalf("send attempts = %d, want 1", e.client.attempts())
	}
}

// An outcome produced under one lease generation and written under the next
// records the delivery's result but changes nothing on the destination.
func TestRecordOutcome_OlderGenerationRecordsWithoutEffect(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, link := e.promoted()
	e.client.QueueSendError(telegram.ErrBlocked)
	// Fence calls: 1 expire, 2 claim, 3 outcome (fails).
	e.failFence[3] = errors.New("outcome write failed")
	e.dispatch(e.at(2026, 12, 5, 10, 6))

	e.gen = 2
	// Fence calls: 4 retry (fails), 5 expire.
	e.failFence[4] = errors.New("outcome write still failing")
	e.maintain(e.at(2026, 12, 5, 10, 20))
	if d := e.delivery(n.ID); d.Status != model.DeliveryUnknown || d.ClaimID == "" {
		t.Fatalf("delivery after the claim expired = %+v, want unknown with its claim", d)
	}
	e.maintain(e.at(2026, 12, 5, 10, 21))
	if d := e.delivery(n.ID); d.Status != model.DeliveryFailed || d.ErrorKind != "blocked" || d.Attempts != 1 {
		t.Fatalf("delivery = %+v, want the blocked result recorded", d)
	}
	if l, err := e.tg.Link(e.ctx, e.user); err != nil || l == nil || !l.ID.Equal(link.ID) {
		t.Fatalf("link removed under a newer generation: %+v, %v", l, err)
	}
	if e.client.attempts() != 1 {
		t.Fatalf("send attempts = %d, want 1", e.client.attempts())
	}
}

// A delivery whose destination still has an unwritten outcome waits for it,
// without a send, so the effects on one destination land in send order.
func TestDispatch_OutcomesApplyInOrder(t *testing.T) {
	e := newDispatchEnv(t)
	e.shortOfRent()
	e.addTx(model.TransactionTypeExpense, "10", date(2026, 12, 8), date(2026, 12, 1))
	e.link()
	e.reconcile(e.at(2026, 12, 5, 10, 0))
	e.reconcile(e.at(2026, 12, 5, 10, 5))
	// Fence calls: 1 expire, 2 first claim, 3 its outcome (fails), 4 the
	// second delivery's park.
	e.failFence[3] = errors.New("outcome write failed")
	at := e.at(2026, 12, 5, 10, 6)

	e.dispatch(at)
	if e.client.attempts() != 1 {
		t.Fatalf("send attempts = %d, want 1", e.client.attempts())
	}
	statuses := map[model.DeliveryStatus]int{}
	for _, n := range e.rows() {
		d := e.delivery(n.ID)
		statuses[d.Status]++
		if d.Status == model.DeliveryPending && (d.Attempts != 0 || !d.NextAttemptAt.Equal(at.Add(time.Minute))) {
			t.Fatalf("parked delivery = %+v", d)
		}
	}
	if statuses[model.DeliverySending] != 1 || statuses[model.DeliveryPending] != 1 {
		t.Fatalf("statuses = %v, want one awaiting its write and one parked", statuses)
	}

	e.dispatch(at.Add(time.Minute))
	if e.client.attempts() != 2 {
		t.Fatalf("send attempts = %d, want 2", e.client.attempts())
	}
	for _, n := range e.rows() {
		if d := e.delivery(n.ID); d.Status != model.DeliverySent || d.Attempts != 1 {
			t.Fatalf("delivery = %+v, want sent once", d)
		}
	}
}

// One device whose outcome write keeps failing never stops the others, even
// when more than a batch of its rows come first.
func TestDispatch_FailingWriteDoesNotBlockOthers(t *testing.T) {
	t.Run("same and next tick", func(t *testing.T) {
		e := newDispatchEnv(t)
		sender := &pushSender{}
		e.svc.UseSenderForTest(sender)
		x, y := e.connectDevice(testPush, "x"), e.connectDevice(testPush, "y")
		e.finishErr[x.ID] = errors.New("write for x fails")
		e.shortOfRent()
		e.addTx(model.TransactionTypeExpense, "10", date(2026, 12, 8), date(2026, 12, 1))
		e.reconcile(e.at(2026, 12, 5, 10, 0))
		e.reconcile(e.at(2026, 12, 5, 10, 5))
		at := e.at(2026, 12, 5, 10, 6)

		e.dispatch(at)
		if sender.sentTo("x") != 1 || sender.sentTo("y") != 2 {
			t.Fatalf("sent x=%d y=%d, want 1 and 2", sender.sentTo("x"), sender.sentTo("y"))
		}
		var sending, parked int
		for _, n := range e.rows() {
			if d := e.deliveryTo(n.ID, y.ID); d.Status != model.DeliverySent {
				t.Fatalf("y delivery = %+v", d)
			}
			switch d := e.deliveryTo(n.ID, x.ID); {
			case d.Status == model.DeliverySending:
				sending++
			case d.Status == model.DeliveryPending && d.Attempts == 0 && d.NextAttemptAt.Equal(at.Add(time.Minute)):
				parked++
			default:
				t.Fatalf("x delivery = %+v", d)
			}
		}
		if sending != 1 || parked != 1 {
			t.Fatalf("x deliveries: sending %d, parked %d", sending, parked)
		}

		e.addTx(model.TransactionTypeExpense, "5", date(2026, 12, 8), date(2026, 12, 1))
		e.reconcile(e.at(2026, 12, 5, 10, 7))
		e.reconcile(e.at(2026, 12, 5, 10, 12))
		e.dispatch(e.at(2026, 12, 5, 10, 12))
		if sender.sentTo("x") != 1 || sender.sentTo("y") != 3 {
			t.Fatalf("sent x=%d y=%d, want 1 and 3", sender.sentTo("x"), sender.sentTo("y"))
		}
		for _, n := range e.rows() {
			if d := e.deliveryTo(n.ID, y.ID); d.Status != model.DeliverySent {
				t.Fatalf("y delivery = %+v", d)
			}
		}
	})
	t.Run("more than a batch waits", func(t *testing.T) {
		e := newDispatchEnv(t)
		sender := &pushSender{}
		e.svc.UseSenderForTest(sender)
		for range 61 {
			e.addTx(model.TransactionTypeExpense, "10", date(2026, 12, 7), date(2026, 12, 1))
		}
		e.reconcile(e.at(2026, 12, 5, 10, 0))
		e.reconcile(e.at(2026, 12, 5, 10, 5))
		rows := e.rows()
		if len(rows) != 61 {
			t.Fatalf("rows = %d, want 61", len(rows))
		}
		x, y := e.connectDevice(testPush, "x"), e.connectDevice(testPush, "y")
		e.finishErr[x.ID] = errors.New("write for x fails")
		at := e.at(2026, 12, 5, 10, 6)
		e.insertDelivery(rows[0].ID, x, at)
		e.dispatch(at)
		if sender.sentTo("x") != 1 {
			t.Fatalf("sent to x = %d, want 1", sender.sentTo("x"))
		}
		for _, n := range rows[1:] {
			e.insertDelivery(n.ID, x, at.Add(30*time.Second))
		}
		e.insertDelivery(rows[0].ID, y, at.Add(40*time.Second))

		tick := at.Add(time.Minute)
		e.dispatch(tick)
		if sender.sentTo("y") != 0 {
			t.Fatal("y sent in the first tick: the batch did not fill with x's rows")
		}
		e.dispatch(tick)
		if sender.sentTo("y") != 1 || sender.sentTo("x") != 1 {
			t.Fatalf("sent x=%d y=%d, want 1 and 1", sender.sentTo("x"), sender.sentTo("y"))
		}
		if d := e.deliveryTo(rows[0].ID, y.ID); d.Status != model.DeliverySent {
			t.Fatalf("y delivery = %+v", d)
		}
		for _, n := range rows[1:] {
			if d := e.deliveryTo(n.ID, x.ID); d.Status != model.DeliveryPending || d.Attempts != 0 || !d.NextAttemptAt.Equal(tick.Add(time.Minute)) {
				t.Fatalf("x delivery = %+v, want parked", d)
			}
		}
	})
}

// A send the sender chose not to make waits for the deadline: no attempt is
// counted, the previous attempt's error kind is cleared and nothing is logged.
func TestDispatch_NotAttemptedWaitsUntilDeadline(t *testing.T) {
	e := newDispatchEnv(t)
	sender := &pushSender{errs: map[string]error{"d": notification.ErrSendTemporary}}
	e.svc.UseSenderForTest(sender)
	e.connectDevice(testPush, "d")
	e.shortOfRent()
	n := e.promote()
	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if d := e.delivery(n.ID); d.Status != model.DeliveryPending || d.ErrorKind != "temporary" || d.Attempts != 1 {
		t.Fatalf("delivery after a temporary failure = %+v", d)
	}

	logs := captureWarnings(t)
	sender.mu.Lock()
	sender.errs["d"] = notification.ErrSendNotAttempted
	sender.mu.Unlock()
	e.dispatch(e.at(2026, 12, 5, 10, 7))
	d := e.delivery(n.ID)
	if sender.attempts() != 2 || d.Status != model.DeliveryPending || d.Attempts != 1 || d.ErrorKind != "" ||
		!d.NextAttemptAt.Equal(n.ActivatedAt.Add(24*time.Hour)) {
		t.Fatalf("attempts=%d delivery=%+v, want pending until the deadline", sender.attempts(), d)
	}
	if got := countMessage(logs.warnings(), "notification send failed"); got != 0 {
		t.Fatalf("send failure warnings = %d, want 0", got)
	}
}

// A row parked behind an outcome that is never written ends at its
// lifetime instead of being parked for good.
func TestDispatch_ParkedRowExpiresAtItsLifetime(t *testing.T) {
	e := newDispatchEnv(t)
	sender := &pushSender{}
	e.svc.UseSenderForTest(sender)
	x := e.connectDevice(testPush, "x")
	e.finishErr[x.ID] = errors.New("write for x fails")
	e.shortOfRent()
	e.addTx(model.TransactionTypeExpense, "10", date(2026, 12, 8), date(2026, 12, 1))
	e.reconcile(e.at(2026, 12, 5, 10, 0))
	e.reconcile(e.at(2026, 12, 5, 10, 5))

	at := e.at(2026, 12, 5, 10, 6)
	e.dispatch(at)
	var parked vo.Id
	for _, n := range e.rows() {
		if d := e.deliveryTo(n.ID, x.ID); d.Status == model.DeliveryPending && d.NextAttemptAt.Equal(at.Add(time.Minute)) {
			parked = n.ID
		}
	}
	if parked.IsZero() || sender.sentTo("x") != 1 {
		t.Fatalf("parked = %v, sent = %d", parked, sender.sentTo("x"))
	}

	e.dispatch(e.at(2026, 12, 5, 22, 0).Add(-time.Minute))
	if d := e.deliveryTo(parked, x.ID); d.Status != model.DeliveryPending {
		t.Fatalf("parked delivery inside its lifetime = %+v", d)
	}
	e.dispatch(e.at(2026, 12, 6, 10, 5))
	if d := e.deliveryTo(parked, x.ID); d.Status != model.DeliverySkipped || d.ErrorKind != "expired" || d.Attempts != 0 {
		t.Fatalf("parked delivery past its lifetime = %+v", d)
	}
	if sender.sentTo("x") != 1 {
		t.Fatalf("sent = %d, want 1", sender.sentTo("x"))
	}
}

// statusErr is a send error that carries an HTTP status.
type statusErr struct {
	code  int
	class error
}

func (e statusErr) Error() string   { return "push: status" }
func (e statusErr) Unwrap() error   { return e.class }
func (e statusErr) HTTPStatus() int { return e.code }

// attrHandler records the attributes of each WARN line by message.
type attrHandler struct {
	mu    sync.Mutex
	lines map[string][]map[string]any
}

func (h *attrHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *attrHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Level < slog.LevelWarn {
		return nil
	}
	attrs := map[string]any{}
	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.Any()
		return true
	})
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines[r.Message] = append(h.lines[r.Message], attrs)
	return nil
}
func (h *attrHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *attrHandler) WithGroup(string) slog.Handler      { return h }

// A non-Telegram send failure logs only the destination, the outcome class
// and the HTTP status; a forbidden answer fails the delivery as permanent.
func TestDispatch_PushFailureWarnCarriesOnlyClassAndStatus(t *testing.T) {
	logs := &attrHandler{lines: map[string][]map[string]any{}}
	prev := slog.Default()
	slog.SetDefault(slog.New(logs))
	t.Cleanup(func() { slog.SetDefault(prev) })
	e := newDispatchEnv(t)
	sender := &pushSender{errs: map[string]error{"d": statusErr{code: 403, class: notification.ErrSendForbidden}}}
	e.svc.UseSenderForTest(sender)
	dest := e.connectDevice(testPush, "d")
	e.shortOfRent()
	n := e.promote()

	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if d := e.delivery(n.ID); d.Status != model.DeliveryFailed || d.ErrorKind != "permanent" || d.Attempts != 1 {
		t.Fatalf("delivery = %+v", d)
	}
	lines := logs.lines["notification send failed"]
	want := map[string]any{"destination_id": dest.ID.String(), "err_type": "forbidden", "http_status": int64(403)}
	if len(lines) != 1 || !maps.Equal(lines[0], want) {
		t.Fatalf("warn lines = %v, want one %v", lines, want)
	}
}

func TestDispatch_RetryBeyondLifetimeExpires(t *testing.T) {
	t.Run("retry after past the lifetime", func(t *testing.T) {
		e := newDispatchEnv(t)
		sender := &pushSender{errs: map[string]error{"d": notification.SendRetryAfter{After: 2 * time.Hour}}}
		e.svc.UseSenderForTest(sender)
		e.connectDevice(testPush, "d")
		e.shortOfRent()
		n := e.promote()

		e.dispatch(e.at(2026, 12, 6, 9, 5))
		if d := e.delivery(n.ID); sender.attempts() != 1 || d.Status != model.DeliverySkipped || d.ErrorKind != "expired" || d.Attempts != 1 {
			t.Fatalf("attempts=%d delivery=%+v", sender.attempts(), d)
		}
	})
	t.Run("telegram temporary inside the lifetime", func(t *testing.T) {
		e := newDispatchEnv(t)
		n, _, _ := e.promoted()
		e.client.QueueSendError(telegram.ErrTemporary)
		at := e.at(2026, 12, 5, 11, 5)
		e.dispatch(at)
		if d := e.delivery(n.ID); d.Status != model.DeliveryPending || d.ErrorKind != "temporary" || !d.NextAttemptAt.Equal(at.Add(time.Minute)) {
			t.Fatalf("delivery = %+v", d)
		}
	})
}

// A build without a handler for a kind leaves its deliveries for a build that
// has one, and gives up only once the row's delivery lifetime is over.
func TestPrepare_UnhandledKindWaitsThenSkips(t *testing.T) {
	e := newDispatchEnv(t)
	e.svc.DropKindForTest(model.NotificationKindDailyReminder)
	link := e.link()
	now := e.at(2026, 12, 5, 10, 0)
	expires := now.Add(12 * time.Hour)
	reminder := &model.Notification{
		ID: vo.NewId(), UserID: e.user, Kind: model.NotificationKindDailyReminder, State: model.NotificationActive,
		DueAtKey: "2026-12-05", FirstSeenAt: now, ActivatedAt: &now, UpdatedAt: now, ExpiresAt: &expires,
	}
	if ok, err := e.repo.InsertReminder(e.ctx, reminder); err != nil || !ok {
		t.Fatalf("insert reminder: %v %v", ok, err)
	}
	if err := e.repo.InsertDelivery(e.ctx, model.Delivery{
		NotificationID: reminder.ID, DestinationID: link.ID, Provider: model.ProviderTelegram,
		Status: model.DeliveryPending, NextAttemptAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	e.dispatch(now)
	d := e.delivery(reminder.ID)
	if d.Status != model.DeliveryPending || d.Attempts != 0 || !d.NextAttemptAt.Equal(now.Add(15*time.Minute)) {
		t.Fatalf("delivery = %+v, want pending until %s", d, now.Add(15*time.Minute))
	}

	e.dispatch(now.Add(15 * time.Minute))
	if d := e.delivery(reminder.ID); d.Status != model.DeliveryPending || !d.NextAttemptAt.Equal(now.Add(30*time.Minute)) {
		t.Fatalf("delivery = %+v, want pending again", d)
	}

	end := now.Add(24 * time.Hour)
	e.dispatch(end)
	d = e.delivery(reminder.ID)
	if d.Status != model.DeliverySkipped || d.ErrorKind != "kind" || d.Attempts != 0 {
		t.Fatalf("delivery = %+v, want skipped as kind", d)
	}
	if e.client.attempts() != 0 {
		t.Fatalf("send attempts = %d, want 0", e.client.attempts())
	}
}

// A row of an unhandled kind parked behind an unwritten outcome keeps
// waiting for a build that handles it, and ends as kind, not expired.
func TestDispatch_ParkedUnhandledKindEndsAsKind(t *testing.T) {
	e := newDispatchEnv(t)
	e.svc.DropKindForTest(model.NotificationKindDailyReminder)
	sender := &pushSender{}
	e.svc.UseSenderForTest(sender)
	x := e.connectDevice(testPush, "x")
	e.finishErr[x.ID] = errors.New("write for x fails")
	e.shortOfRent()
	e.reconcile(e.at(2026, 12, 5, 10, 0))
	e.reconcile(e.at(2026, 12, 5, 10, 5))
	e.dispatch(e.at(2026, 12, 5, 10, 6))
	if sender.sentTo("x") != 1 {
		t.Fatalf("sent = %d, want the low-balance send whose write fails", sender.sentTo("x"))
	}

	now := e.at(2026, 12, 5, 10, 6)
	expires := now.Add(12 * time.Hour)
	reminder := &model.Notification{
		ID: vo.NewId(), UserID: e.user, Kind: model.NotificationKindDailyReminder, State: model.NotificationActive,
		DueAtKey: "2026-12-05", FirstSeenAt: now, ActivatedAt: &now, UpdatedAt: now, ExpiresAt: &expires,
	}
	if ok, err := e.repo.InsertReminder(e.ctx, reminder); err != nil || !ok {
		t.Fatalf("insert reminder: %v %v", ok, err)
	}
	e.insertDelivery(reminder.ID, x, now)

	logs := captureWarnings(t)
	at := e.at(2026, 12, 5, 10, 7)
	e.dispatch(at)
	if d := e.deliveryTo(reminder.ID, x.ID); d.Status != model.DeliveryPending || d.Attempts != 0 || !d.NextAttemptAt.Equal(at.Add(15*time.Minute)) {
		t.Fatalf("parked reminder delivery = %+v, want pending for 15 minutes", d)
	}
	if got := countMessage(logs.warnings(), "notification kind not handled"); got != 1 {
		t.Fatalf("kind warnings = %d, want 1", got)
	}

	e.dispatch(now.Add(24 * time.Hour))
	if d := e.deliveryTo(reminder.ID, x.ID); d.Status != model.DeliverySkipped || d.ErrorKind != "kind" || d.Attempts != 0 {
		t.Fatalf("parked reminder delivery past its end = %+v, want skipped as kind", d)
	}
	if sender.sentTo("x") != 1 {
		t.Fatalf("sent = %d, want 1", sender.sentTo("x"))
	}
}

// reminderEnv opts the dispatch env's user in to a 20:00 reminder and runs the
// pass at 20:10 local, which creates today's row closing at 22:00.
func reminderEnv(t *testing.T, connect func(e *dispatchEnv)) (*dispatchEnv, *model.Notification) {
	t.Helper()
	e := newDispatchEnv(t)
	optInReminder(e.harness)
	connect(e)
	now := e.at(2026, 12, 10, 20, 10)
	e.clock.t = now
	e.remind(now)
	open := e.openReminders()
	if len(open) != 1 {
		t.Fatalf("open reminders = %d, want 1", len(open))
	}
	return e, open[0]
}

func withTelegram(e *dispatchEnv) { e.link() }

func withPush(sender *pushSender) func(e *dispatchEnv) {
	return func(e *dispatchEnv) {
		e.svc.AddSenderForTest(sender)
		e.connectDevice(model.ProviderWebPush, "https://push.example/phone")
	}
}

// dispatchTo polls one provider at now, the clock reading now.
func (e *dispatchEnv) dispatchTo(provider string, now time.Time) {
	e.t.Helper()
	e.clock.t = now
	if err := e.svc.DispatchOnce(e.ctx, provider, now, e.lease()); err != nil {
		e.t.Fatalf("DispatchOnce(%s) at %s: %v", provider, now, err)
	}
}

func (e *dispatchEnv) deliveryVia(id vo.Id, provider string) model.Delivery {
	e.t.Helper()
	for _, d := range e.deliveries(id) {
		if d.Provider == provider {
			return d
		}
	}
	e.t.Fatalf("no %s delivery for %s", provider, id)
	return model.Delivery{}
}

func (e *dispatchEnv) setReminderSettings(change func(*model.NotifySettings)) {
	s := e.users.settings[e.user]
	change(&s)
	e.users.settings[e.user] = s
}

// requireSkipped checks the delivery was skipped for reason and the row left
// to the pass: dispatch only judges.
func (e *dispatchEnv) requireSkipped(n *model.Notification, provider, reason string) {
	e.t.Helper()
	if d := e.deliveryVia(n.ID, provider); d.Status != model.DeliverySkipped || d.ErrorKind != reason {
		e.t.Fatalf("delivery = %+v, want skipped %q", d, reason)
	}
	if got := e.get(n.ID); got.State != model.NotificationActive {
		e.t.Fatalf("dispatch changed the row: state = %s", got.State)
	}
}

func TestDispatch_ReminderSendsTelegramWithLink(t *testing.T) {
	e, n := reminderEnv(t, withTelegram)
	e.dispatchTo(model.ProviderTelegram, e.at(2026, 12, 10, 20, 11))
	want := "Anything to log today?\nYou haven't added any spending today. It takes a minute.\n\n" +
		"Add transaction: https://econumo.example/app/?add=transaction&src=telegram"
	if got := lastText(t, e.client.Fake); got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	if d := e.deliveryVia(n.ID, model.ProviderTelegram); d.Status != model.DeliverySent {
		t.Fatalf("delivery = %+v, want sent", d)
	}
	if got := e.get(n.ID); got.State != model.NotificationActive {
		t.Fatalf("state = %s, want active", got.State)
	}
}

// A transaction logged (in the fake facts) after the snapshot read and before
// the claim: the judgement runs in prepare, inside the claim, so it sees it,
// and only this delivery is skipped. This is not a real-commit race; the
// notification tests have no real transaction store.
func TestDispatch_ReminderLoggedBeforeClaim(t *testing.T) {
	push := &pushSender{provider: model.ProviderWebPush}
	e, n := reminderEnv(t, func(e *dispatchEnv) { withTelegram(e); withPush(push)(e) })
	e.beforeClaim = func() { e.logged(e.at(2026, 12, 10, 20, 11)) }
	e.dispatchTo(model.ProviderTelegram, e.at(2026, 12, 10, 20, 12))
	if got := e.client.attempts(); got != 0 {
		t.Fatalf("telegram attempts = %d, want 0", got)
	}
	e.requireSkipped(n, model.ProviderTelegram, "resolved")
	if d := e.deliveryVia(n.ID, model.ProviderWebPush); d.Status != model.DeliveryPending {
		t.Fatalf("sibling delivery = %+v, want pending", d)
	}
}

func TestDispatch_ReminderSwitchedOffBeforeClaim(t *testing.T) {
	e, n := reminderEnv(t, withTelegram)
	e.beforeClaim = func() { e.setReminderSettings(func(s *model.NotifySettings) { s.Reminder = false }) }
	e.dispatchTo(model.ProviderTelegram, e.at(2026, 12, 10, 20, 12))
	if got := e.client.attempts(); got != 0 {
		t.Fatalf("telegram attempts = %d, want 0", got)
	}
	e.requireSkipped(n, model.ProviderTelegram, "resolved")
}

// The window now closes at 21:00, before the stored 22:00: the push expires
// at the new close.
func TestDispatch_ReminderShortenedWindow(t *testing.T) {
	push := &pushSender{provider: model.ProviderWebPush}
	e, n := reminderEnv(t, withPush(push))
	e.setReminderSettings(func(s *model.NotifySettings) { s.To = 21 })
	e.dispatchTo(model.ProviderWebPush, e.at(2026, 12, 10, 20, 15))
	if len(push.msgs) != 1 {
		t.Fatalf("push sends = %d, want 1", len(push.msgs))
	}
	m, closes := push.msgs[0], e.at(2026, 12, 10, 21, 0)
	if !m.Deadline.Equal(closes) || m.Push == nil || m.Push.Expires != closes.Unix() {
		t.Fatalf("message = %+v, want deadline and expiry %s", m, closes)
	}
	if m.Push.URL != "/?add=transaction&src=push" || m.Push.Tag != n.ID.String() || m.Push.Title != "Anything to log today?" {
		t.Fatalf("push = %+v", *m.Push)
	}
}

// The close moves from 22 to 21 after the claim, still in the future: the
// message goes, held to the new close.
func TestDispatch_ReminderCloseMovedEarlierAfterClaim(t *testing.T) {
	push := &pushSender{provider: model.ProviderWebPush}
	e, _ := reminderEnv(t, withPush(push))
	e.beforeSend = func() { e.setReminderSettings(func(s *model.NotifySettings) { s.To = 21 }) }
	e.dispatchTo(model.ProviderWebPush, e.at(2026, 12, 10, 20, 30))
	if len(push.msgs) != 1 {
		t.Fatalf("push sends = %d, want 1", len(push.msgs))
	}
	m, closes := push.msgs[0], e.at(2026, 12, 10, 21, 0)
	if !m.Deadline.Equal(closes) || !m.Lifetime.Equal(closes) || m.Push == nil || m.Push.Expires != closes.Unix() {
		t.Fatalf("message = %+v, want deadline, lifetime and expiry %s", m, closes)
	}
}

func TestDispatch_ReminderSendContextEndsAtExpiry(t *testing.T) {
	e, _ := reminderEnv(t, withTelegram)
	e.dispatchTo(model.ProviderTelegram, e.at(2026, 12, 10, 21, 59).Add(50*time.Second))
	if got := e.client.attempts(); got != 1 {
		t.Fatalf("telegram attempts = %d, want 1", got)
	}
	if e.client.budget <= 0 || e.client.budget > 10*time.Second {
		t.Fatalf("send context budget = %s, want at most the 10s left", e.client.budget)
	}
}

func TestDispatch_ClockPassesExpiryAfterClaim(t *testing.T) {
	e, n := reminderEnv(t, withTelegram)
	e.beforeSend = func() { e.clock.t = e.at(2026, 12, 10, 22, 0) }
	e.dispatchTo(model.ProviderTelegram, e.at(2026, 12, 10, 21, 59))
	if got := e.client.attempts(); got != 0 {
		t.Fatalf("telegram attempts = %d, want 0", got)
	}
	e.requireSkipped(n, model.ProviderTelegram, "expired")
}

func TestDispatch_OptOutOrShorterCloseAfterClaim(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*model.NotifySettings)
		reason string
	}{
		"opt-out":        {func(s *model.NotifySettings) { s.Reminder = false }, "resolved"},
		"close 22 to 21": {func(s *model.NotifySettings) { s.To = 21 }, "expired"},
	} {
		t.Run(name, func(t *testing.T) {
			e, n := reminderEnv(t, withTelegram)
			e.beforeSend = func() { e.setReminderSettings(tc.change) }
			e.dispatchTo(model.ProviderTelegram, e.at(2026, 12, 10, 21, 30))
			if got := e.client.attempts(); got != 0 {
				t.Fatalf("telegram attempts = %d, want 0", got)
			}
			e.requireSkipped(n, model.ProviderTelegram, tc.reason)
		})
	}
}

func TestDispatch_ReminderTelegramRetryAfterPastExpiry(t *testing.T) {
	t.Run("past the expiry", func(t *testing.T) {
		e, n := reminderEnv(t, withTelegram)
		e.client.QueueSendError(&telegram.RetryAfterError{After: 2 * time.Hour})
		e.dispatchTo(model.ProviderTelegram, e.at(2026, 12, 10, 20, 15))
		e.requireSkipped(n, model.ProviderTelegram, "expired")
	})
	t.Run("inside the window", func(t *testing.T) {
		e, n := reminderEnv(t, withTelegram)
		e.client.QueueSendError(&telegram.RetryAfterError{After: 10 * time.Minute})
		e.dispatchTo(model.ProviderTelegram, e.at(2026, 12, 10, 20, 15))
		if d := e.deliveryVia(n.ID, model.ProviderTelegram); d.Status != model.DeliveryPending || !d.NextAttemptAt.Equal(e.at(2026, 12, 10, 20, 25)) {
			t.Fatalf("delivery = %+v, want pending until 20:25", d)
		}
	})
}
