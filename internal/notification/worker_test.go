package notification_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

type fakeLease struct {
	mu       sync.Mutex
	refuse   bool
	lost     bool
	gen      int64
	acquires int
	released int
	fences   int
	renewErr error
	// hangRenew makes Renew block until its context ends, like a stalled
	// database call.
	hangRenew bool
	// onRenew runs at the start of every Renew whose context is still live,
	// which liveRenews counts.
	onRenew    func()
	liveRenews int
}

func (l *fakeLease) Acquire(context.Context, string, time.Time) (int64, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.acquires++
	if l.refuse {
		return 0, false, nil
	}
	l.gen++
	l.lost = false
	return l.gen, true, nil
}

func (l *fakeLease) Renew(ctx context.Context, _ string, gen int64, _ time.Time) (bool, error) {
	l.mu.Lock()
	if ctx.Err() == nil {
		l.liveRenews++
		if l.onRenew != nil {
			l.onRenew()
		}
	}
	if l.hangRenew {
		l.mu.Unlock()
		<-ctx.Done()
		return false, ctx.Err()
	}
	defer l.mu.Unlock()
	if l.renewErr != nil {
		return false, l.renewErr
	}
	return !l.lost && gen == l.gen, nil
}

func (l *fakeLease) Fence(_ context.Context, _ string, gen int64, _ time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fences++
	if l.lost || gen != l.gen {
		return notification.ErrLeaseLost
	}
	return nil
}

func (l *fakeLease) Release(_ context.Context, _ string, gen int64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if gen == l.gen {
		l.released++
	}
	return nil
}

func (l *fakeLease) takeAway() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lost, l.refuse = true, true
}

func (l *fakeLease) giveBack() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refuse = false
}

func (l *fakeLease) counts() (acquires, fences int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.acquires, l.fences
}

// longPollClient blocks an empty poll until its context ends, like a real long
// poll with nothing to deliver, so the poller loop does not spin.
type longPollClient struct {
	*telegram.Fake
	mu    sync.Mutex
	polls int
	getMe int
	// stallGetMe makes that many first getMe calls hang until their context ends.
	stallGetMe int
}

func (c *longPollClient) GetMe(ctx context.Context) (telegram.Bot, error) {
	c.mu.Lock()
	c.getMe++
	stall := c.getMe <= c.stallGetMe
	c.mu.Unlock()
	if stall {
		<-ctx.Done()
		return telegram.Bot{}, ctx.Err()
	}
	return c.Fake.GetMe(ctx)
}

func (c *longPollClient) GetUpdates(ctx context.Context, offset *int64, timeout time.Duration) ([]telegram.Update, error) {
	c.mu.Lock()
	c.polls++
	c.mu.Unlock()
	updates, err := c.Fake.GetUpdates(ctx, offset, timeout)
	if err == nil && len(updates) == 0 {
		<-ctx.Done()
		return nil, telegram.ErrUnknown
	}
	return updates, err
}

func (c *longPollClient) calls() (getMe, polls int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.getMe, c.polls
}

type workerEnv struct {
	svc    *notification.Service
	client *longPollClient
	lease  *fakeLease
	worker *notification.Worker
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

// waitRecorder stands in for the poll loop's sleep: it records each requested
// wait and returns at once, or blocks until the context ends for a wait in hold.
type waitRecorder struct {
	mu    sync.Mutex
	waits []time.Duration
	hold  time.Duration
}

func (r *waitRecorder) sleep(ctx context.Context, d time.Duration) bool {
	r.mu.Lock()
	r.waits = append(r.waits, d)
	r.mu.Unlock()
	if r.hold != 0 && d == r.hold {
		<-ctx.Done()
		return false
	}
	time.Sleep(time.Millisecond)
	return ctx.Err() == nil
}

func (r *waitRecorder) recorded() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Duration(nil), r.waits...)
}

func newWorkerEnv(t *testing.T, conflictBackoff time.Duration) *workerEnv {
	return newWorkerEnvWithClock(t, conflictBackoff, fixedClock{tgNow})
}

func newWorkerEnvWithClock(t *testing.T, conflictBackoff time.Duration, clock port.Clock) *workerEnv {
	t.Helper()
	db := dbtest.New(t)
	e := &workerEnv{
		client: &longPollClient{Fake: telegram.NewFake(tgBot)},
		lease:  &fakeLease{},
	}
	e.svc = notification.NewService(notification.Deps{
		Repo:         notificationrepo.NewRepo(db.Engine, db.TX),
		Destinations: notificationrepo.NewDestinationRepo(db.Engine, db.TX),
		Users:        newFakeUsers(), Tx: db.TX, Clock: fixedClock{tgNow},
		TelegramAvailable: true, TelegramClient: e.client,
	})
	e.worker = notification.NewWorker(e.svc, e.lease, notification.NewPoller(e.svc), clock, "w1")
	e.worker.SetTimingsForTest(5*time.Millisecond, conflictBackoff)
	return e
}

func (e *workerEnv) run(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.worker.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestWorker_StartStopsOnCancel(t *testing.T) {
	e := newWorkerEnv(t, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	done := e.worker.Start(ctx)
	eventually(t, "the first poll", func() bool { _, p := e.client.calls(); return p >= 1 })
	eventually(t, "a dispatch fence", func() bool { _, f := e.lease.counts(); return f >= 1 })

	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("worker still running after its context was cancelled")
	}
	_, fences := e.lease.counts()
	_, polls := e.client.calls()
	time.Sleep(50 * time.Millisecond)
	if _, f := e.lease.counts(); f != fences {
		t.Fatalf("worker still writing after stop: fences %d -> %d", fences, f)
	}
	if _, p := e.client.calls(); p != polls {
		t.Fatalf("worker still polling after stop: polls %d -> %d", polls, p)
	}
}

func TestWorker_StopsOnLeaseLoss(t *testing.T) {
	e := newWorkerEnv(t, time.Minute)
	e.run(t)

	eventually(t, "the first poll", func() bool { _, p := e.client.calls(); return p >= 1 })
	eventually(t, "a dispatch fence", func() bool { _, f := e.lease.counts(); return f >= 1 })

	e.lease.takeAway()
	acquiresAtLoss, _ := e.lease.counts()
	eventually(t, "re-acquire attempts", func() bool { a, _ := e.lease.counts(); return a >= acquiresAtLoss+2 })

	_, fences := e.lease.counts()
	_, polls := e.client.calls()
	time.Sleep(50 * time.Millisecond)
	if _, f := e.lease.counts(); f != fences {
		t.Fatalf("worker still writing without the lease: fences %d -> %d", fences, f)
	}
	if _, p := e.client.calls(); p != polls {
		t.Fatalf("worker still polling without the lease: polls %d -> %d", polls, p)
	}

	e.lease.giveBack()
	eventually(t, "polling to resume", func() bool { _, p := e.client.calls(); return p > polls })
	eventually(t, "dispatching to resume", func() bool { _, f := e.lease.counts(); return f > fences })
	if getMe, _ := e.client.calls(); getMe != 1 {
		t.Fatalf("getMe calls = %d, want 1", getMe)
	}
}

type recordingHandler struct {
	mu   sync.Mutex
	msgs []string
}

func (h *recordingHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *recordingHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.Level >= slog.LevelWarn {
		h.msgs = append(h.msgs, r.Message)
	}
	return nil
}
func (h *recordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordingHandler) WithGroup(string) slog.Handler      { return h }

func (h *recordingHandler) warnings() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.msgs...)
}

func captureWarnings(t *testing.T) *recordingHandler {
	t.Helper()
	logs := &recordingHandler{}
	prev := slog.Default()
	slog.SetDefault(slog.New(logs))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return logs
}

func countMessage(msgs []string, want string) int {
	n := 0
	for _, m := range msgs {
		if m == want {
			n++
		}
	}
	return n
}

func TestWorker_ConflictBacksOff(t *testing.T) {
	logs := captureWarnings(t)
	e := newWorkerEnv(t, time.Hour)
	e.svc.SetBot(tgBot)
	waits := &waitRecorder{}
	e.worker.SetPollSleepForTest(waits.sleep)
	e.worker.SetPollWaitsForTest(time.Minute, []time.Duration{time.Minute}, 0)
	e.client.QueueGetUpdatesError(telegram.ErrConflict, telegram.ErrConflict)
	e.run(t)

	eventually(t, "the poll after two conflicts", func() bool { _, p := e.client.calls(); return p >= 3 })
	if got := waits.recorded(); !slices.Equal(got, []time.Duration{time.Hour, time.Hour}) {
		t.Fatalf("poll waits = %v, want the conflict backoff twice", got)
	}
	msgs := logs.warnings()
	if n := countMessage(msgs, "telegram updates taken by another consumer"); n != 1 || len(msgs) != 1 {
		t.Fatalf("warnings = %q, want one conflict warning", msgs)
	}
}

func TestWorker_RetryAfterWaitsTheLongerOfBackoffAndAfter(t *testing.T) {
	e := newWorkerEnv(t, time.Hour)
	e.svc.SetBot(tgBot)
	waits := &waitRecorder{}
	e.worker.SetPollSleepForTest(waits.sleep)
	e.worker.SetPollWaitsForTest(time.Minute, []time.Duration{3 * time.Minute}, 0)
	e.client.QueueGetUpdatesError(
		&telegram.RetryAfterError{After: 2 * time.Hour},
		&telegram.RetryAfterError{After: 0},
	)
	e.run(t)

	eventually(t, "the poll after two rate limits", func() bool { _, p := e.client.calls(); return p >= 3 })
	if got := waits.recorded(); !slices.Equal(got, []time.Duration{2 * time.Hour, 3 * time.Minute}) {
		t.Fatalf("poll waits = %v, want [2h 3m]", got)
	}
}

func TestWorker_BotUnknownWaitsQuietly(t *testing.T) {
	logs := captureWarnings(t)
	e := newWorkerEnv(t, time.Hour)
	failures := make([]error, 1000)
	for i := range failures {
		failures[i] = telegram.ErrPermanent
	}
	e.client.QueueGetMeError(failures...)
	waits := &waitRecorder{}
	e.worker.SetPollSleepForTest(waits.sleep)
	e.worker.SetPollWaitsForTest(7*time.Minute, []time.Duration{3 * time.Minute}, 0)
	e.run(t)

	eventually(t, "a few bot-unknown waits", func() bool { return len(waits.recorded()) >= 3 })
	for _, d := range waits.recorded() {
		if d != 7*time.Minute {
			t.Fatalf("poll waits = %v, want only the bot-unknown wait", waits.recorded())
		}
	}
	if _, polls := e.client.calls(); polls != 0 {
		t.Fatalf("polled %d times before getMe answered", polls)
	}
	if n := countMessage(logs.warnings(), "telegram poll failed"); n != 0 {
		t.Fatalf("bot-unknown logged %d poll warnings", n)
	}
}

func TestWorker_GetMeTimesOutAndRetries(t *testing.T) {
	e := newWorkerEnv(t, time.Hour)
	e.client.stallGetMe = 1
	e.run(t)

	eventually(t, "the bot to become known", e.svc.BotKnownForTest)
	if getMe, _ := e.client.calls(); getMe != 2 {
		t.Fatalf("getMe calls = %d, want 2", getMe)
	}
}

func TestWorker_LeaseLossClearsPollConflict(t *testing.T) {
	e := newWorkerEnv(t, time.Hour)
	e.svc.SetBot(tgBot)
	waits := &waitRecorder{hold: time.Hour}
	e.worker.SetPollSleepForTest(waits.sleep)
	e.client.QueueGetUpdatesError(telegram.ErrConflict)
	e.run(t)

	eventually(t, "the conflict backoff", func() bool { return len(waits.recorded()) >= 1 })
	if !e.svc.PollConflictForTest() {
		t.Fatal("conflict flag not set by a 409")
	}
	e.lease.takeAway()
	eventually(t, "the conflict flag to clear", func() bool { return !e.svc.PollConflictForTest() })
}

func TestWorker_PersistentRenewErrorsStopTheLoops(t *testing.T) {
	e := newWorkerEnvWithClock(t, time.Hour, realClock{})
	e.run(t)
	eventually(t, "the first poll", func() bool { _, p := e.client.calls(); return p >= 1 })

	e.lease.mu.Lock()
	e.lease.renewErr = errors.New("database unreachable")
	e.lease.refuse = true
	acquires := e.lease.acquires
	e.lease.mu.Unlock()

	eventually(t, "re-acquire attempts", func() bool { a, _ := e.lease.counts(); return a >= acquires+2 })
	_, polls := e.client.calls()
	time.Sleep(50 * time.Millisecond)
	if _, p := e.client.calls(); p != polls {
		t.Fatalf("still polling after the lease expired: polls %d -> %d", polls, p)
	}
}

func TestWorker_HungRenewsStopTheLoops(t *testing.T) {
	e := newWorkerEnvWithClock(t, time.Hour, realClock{})
	e.run(t)
	eventually(t, "the first poll", func() bool { _, p := e.client.calls(); return p >= 1 })

	e.lease.mu.Lock()
	e.lease.hangRenew = true
	e.lease.refuse = true
	acquires := e.lease.acquires
	e.lease.mu.Unlock()

	eventually(t, "re-acquire attempts", func() bool { a, _ := e.lease.counts(); return a >= acquires+2 })
	_, polls := e.client.calls()
	time.Sleep(50 * time.Millisecond)
	if _, p := e.client.calls(); p != polls {
		t.Fatalf("still polling after renews hung past the lease: polls %d -> %d", polls, p)
	}
}

// steppedClock moves only when a test steps it.
type steppedClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *steppedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *steppedClock) step(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// A renew that stalls past the lease's duration loses the lease as soon as it
// returns, judged by the clock after it, not one renew interval later.
func TestWorker_StalledRenewJudgedByTheClockAfterIt(t *testing.T) {
	db := dbtest.New(t)
	clock := &steppedClock{t: tgNow}
	lease := &fakeLease{}
	svc := notification.NewService(notification.Deps{
		Repo:         notificationrepo.NewRepo(db.Engine, db.TX),
		Destinations: notificationrepo.NewDestinationRepo(db.Engine, db.TX),
		Users:        newFakeUsers(), Tx: db.TX, Clock: clock,
	})
	w := notification.NewWorker(svc, lease, nil, clock, "w1")
	// lease duration 10 x 5 ms
	w.SetTimingsForTest(5*time.Millisecond, time.Minute)
	lease.renewErr = errors.New("database unreachable")
	// runs under lease.mu: the renew hangs for a whole lease duration, and no
	// later acquire succeeds
	lease.onRenew = func() {
		lease.refuse = true
		clock.step(50 * time.Millisecond)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := w.Start(ctx)
	defer func() { cancel(); <-done }()
	eventually(t, "a re-acquire after the lease was lost", func() bool { a, _ := lease.counts(); return a >= 2 })
	lease.mu.Lock()
	renews := lease.liveRenews
	lease.mu.Unlock()
	if renews != 1 {
		t.Fatalf("renews before the lease was dropped = %d, want 1", renews)
	}
}

func TestWorker_ReleasesTheLeaseOnStop(t *testing.T) {
	db := dbtest.New(t)
	lease := notificationrepo.NewLease(db.Engine, db.TX)
	svc := notification.NewService(notification.Deps{
		Repo:         notificationrepo.NewRepo(db.Engine, db.TX),
		Destinations: notificationrepo.NewDestinationRepo(db.Engine, db.TX),
		Users:        newFakeUsers(), Tx: db.TX, Clock: fixedClock{tgNow},
	})
	w := notification.NewWorker(svc, lease, nil, fixedClock{tgNow}, "w1")
	w.SetTimingsForTest(5*time.Millisecond, time.Minute)

	ctx, cancel := context.WithCancel(context.Background())
	done := w.Start(ctx)
	other := context.Background()
	eventually(t, "w1 to hold the lease", func() bool {
		return db.TX.WithTx(other, func(ctx context.Context) error {
			return lease.Fence(ctx, "w1", 1, tgNow)
		}) == nil
	})
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("worker still running after its context was cancelled")
	}
	gen, ok, err := lease.Acquire(other, "w2", tgNow)
	if err != nil || !ok {
		t.Fatalf("w2 acquire right after w1 stopped: ok=%v err=%v", ok, err)
	}
	if gen < 2 {
		t.Fatalf("generation %d did not increase past w1's", gen)
	}
}

func TestWorker_ReconcilesAtTheConfiguredInterval(t *testing.T) {
	for _, tc := range []struct {
		name     string
		interval time.Duration
		many     bool
	}{{"hourly: only the first pass", time.Hour, false}, {"short: keeps ticking", 10 * time.Millisecond, true}} {
		t.Run(tc.name, func(t *testing.T) {
			db := dbtest.New(t)
			users := newFakeUsers()
			svc := notification.NewService(notification.Deps{
				Repo:         notificationrepo.NewRepo(db.Engine, db.TX),
				Destinations: notificationrepo.NewDestinationRepo(db.Engine, db.TX),
				Users:        users, Tx: db.TX, Clock: fixedClock{tgNow},
			})
			w := notification.NewWorker(svc, &fakeLease{}, nil, fixedClock{tgNow}, "w1")
			w.SetTimingsForTest(5*time.Millisecond, time.Minute)
			w.SetCheckInterval(tc.interval)
			ctx, cancel := context.WithCancel(context.Background())
			done := w.Start(ctx)
			defer func() { cancel(); <-done }()
			eventually(t, "the first pass", func() bool { return users.reconcileLists.Load() >= 1 })
			if tc.many {
				eventually(t, "a second pass", func() bool { return users.reconcileLists.Load() >= 3 })
				return
			}
			time.Sleep(150 * time.Millisecond)
			if n := users.reconcileLists.Load(); n != 1 {
				t.Fatalf("reconcile passes = %d, want 1 within the interval", n)
			}
		})
	}
}

// storedPayment is a stored transaction for a warning to point at: the
// worker's purge deletes a warning whose payment is not stored.
func storedPayment(h *harness) vo.Id {
	return vo.MustParseId(h.f.Transaction(fixture.Transaction{
		UserID: h.user.String(), AccountID: h.account.String(), Type: 0, Amount: "120", SpentAt: "2026-12-07 00:00:00",
	}))
}

// A Telegram bot not known yet idles only the Telegram loop: push deliveries
// go out on the first tick.
func TestWorker_PushFlowsWhileTelegramUnknown(t *testing.T) {
	e := newDispatchEnv(t)
	e.svc = notification.NewService(notification.Deps{
		Repo: e.repo, Destinations: e.tg.r, Users: e.users, Clock: e.clock, TelegramAvailable: true,
		Tx: e.db.TX, Accounts: e.names, Transactions: e.names, Recurring: e.names, TelegramClient: e.client,
	})
	push := &pushSender{provider: model.ProviderWebPush}
	e.svc.AddSenderForTest(push)
	phone := e.connectDevice(model.ProviderWebPush, "https://push.example/phone")
	link := e.link()
	e.addTx(model.TransactionTypeIncome, "50", date(2026, 12, 1), date(2026, 12, 1))
	e.facts.txs = append(e.facts.txs, notification.RealTx{
		ID: storedPayment(e.harness), Type: model.TransactionTypeExpense, AccountID: e.account, Amount: vo.NewDecimal("120"),
		SpentAt: date(2026, 12, 7), CreatedAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), SortKey: "a0",
	})
	n := e.promote()
	now := e.at(2026, 12, 5, 10, 6)
	e.clock.t = now

	// No poller: getMe never runs, so the bot stays unknown.
	w := notification.NewWorker(e.svc, &fakeLease{}, nil, fixedClock{now}, "w1")
	w.SetTimingsForTest(5*time.Millisecond, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	done := w.Start(ctx)
	eventually(t, "the push to be sent", func() bool { return push.sentTo(phone.Address) == 1 })
	cancel()
	<-done

	if d := e.deliveryTo(n.ID, phone.ID); d.Status != model.DeliverySent {
		t.Fatalf("push delivery = %+v", d)
	}
	if d := e.deliveryTo(n.ID, link.ID); d.Status != model.DeliveryPending || d.Attempts != 0 || e.client.attempts() != 0 {
		t.Fatalf("telegram delivery = %+v, attempts %d", d, e.client.attempts())
	}
}

// Claim expiry runs in the maintenance loop, which runs with no sender.
func TestWorker_ExpiresClaimsWithoutSenders(t *testing.T) {
	h := newHarness(t, "America/Vancouver")
	svc := notification.NewService(notification.Deps{
		Repo: h.repo, Destinations: h.tg.r, Users: h.users, Tx: h.db.TX, Clock: fixedClock{tgNow},
		Accounts: h.facts, Transactions: h.facts, Recurring: h.facts,
	})
	if p := svc.Providers(); len(p) != 0 {
		t.Fatalf("providers = %v, want none", p)
	}
	n := &model.Notification{
		ID: vo.NewId(), UserID: h.user, AccountID: h.account, Kind: model.NotificationKindLowBalance,
		State: model.NotificationActive, PaymentKind: model.PaymentKindTransaction, PaymentID: storedPayment(h),
		FirstSeenAt: tgNow, UpdatedAt: tgNow,
	}
	if err := h.repo.Insert(h.ctx, n); err != nil {
		t.Fatal(err)
	}
	dest := model.Destination{ID: vo.NewId(), UserID: h.user, Provider: model.ProviderWebPush, Address: "https://push.example/a", ConnectedAt: tgNow}
	if err := h.tg.r.ConnectDestination(h.ctx, dest, nil); err != nil {
		t.Fatal(err)
	}
	if err := h.repo.InsertDelivery(h.ctx, model.Delivery{
		NotificationID: n.ID, DestinationID: dest.ID, Provider: dest.Provider, Status: model.DeliveryPending, NextAttemptAt: tgNow.Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	if ok, err := h.repo.ClaimDelivery(h.ctx, n.ID, dest.ID, "c1", tgNow.Add(-time.Hour), tgNow.Add(-time.Minute)); err != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, err)
	}

	w := notification.NewWorker(svc, &fakeLease{}, nil, fixedClock{tgNow}, "w1")
	w.SetTimingsForTest(5*time.Millisecond, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	done := w.Start(ctx)
	defer func() { cancel(); <-done }()
	eventually(t, "the expired claim to become unknown", func() bool {
		ds, err := h.repo.Deliveries(context.Background(), n.ID)
		return err == nil && len(ds) == 1 && ds[0].Status == model.DeliveryUnknown
	})
}

func TestWorker_RunsReminderPass(t *testing.T) {
	db := dbtest.New(t)
	users := newFakeUsers()
	svc := notification.NewService(notification.Deps{
		Repo:         notificationrepo.NewRepo(db.Engine, db.TX),
		Destinations: notificationrepo.NewDestinationRepo(db.Engine, db.TX),
		Users:        users, Tx: db.TX, Clock: fixedClock{tgNow},
	})
	w := notification.NewWorker(svc, &fakeLease{}, nil, fixedClock{tgNow}, "w1")
	w.SetTimingsForTest(5*time.Millisecond, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	done := w.Start(ctx)
	defer func() { cancel(); <-done }()
	eventually(t, "repeated reminder passes", func() bool { return users.candidateLists.Load() >= 3 })
}
