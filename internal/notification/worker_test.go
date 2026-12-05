package notification_test

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/test/dbtest"
)

type fakeLease struct {
	mu       sync.Mutex
	refuse   bool
	lost     bool
	gen      int64
	acquires int
	fences   int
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

func (l *fakeLease) Renew(_ context.Context, _ string, gen int64, _ time.Time) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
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
}

func (c *longPollClient) GetMe(ctx context.Context) (telegram.Bot, error) {
	c.mu.Lock()
	c.getMe++
	c.mu.Unlock()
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

func newWorkerEnv(t *testing.T, conflictBackoff time.Duration) *workerEnv {
	t.Helper()
	db := dbtest.New(t)
	e := &workerEnv{
		client: &longPollClient{Fake: telegram.NewFake(tgBot)},
		lease:  &fakeLease{},
	}
	e.svc = notification.NewService(notification.Deps{
		Repo:     notificationrepo.NewRepo(db.Engine, db.TX),
		Telegram: notificationrepo.NewTelegramRepo(db.Engine, db.TX),
		Users:    newFakeUsers(), Tx: db.TX, Clock: fixedClock{tgNow},
		TelegramAvailable: true, TelegramClient: e.client,
	})
	e.worker = notification.NewWorker(e.svc, e.lease, notification.NewPoller(e.svc), fixedClock{tgNow}, "w1")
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
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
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

func TestWorker_ConflictBacksOff(t *testing.T) {
	logs := &recordingHandler{}
	prev := slog.Default()
	slog.SetDefault(slog.New(logs))
	t.Cleanup(func() { slog.SetDefault(prev) })

	const backoff = 300 * time.Millisecond
	e := newWorkerEnv(t, backoff)
	e.client.QueueGetUpdatesError(telegram.ErrConflict, telegram.ErrConflict)
	e.run(t)

	eventually(t, "the first poll", func() bool { _, p := e.client.calls(); return p >= 1 })
	time.Sleep(backoff / 3)
	if _, p := e.client.calls(); p != 1 {
		t.Fatalf("polled %d times inside the conflict backoff, want 1", p)
	}
	eventually(t, "the poll after two conflicts", func() bool { _, p := e.client.calls(); return p >= 3 })

	var conflicts int
	for _, m := range logs.warnings() {
		if m == "telegram updates taken by another consumer" {
			conflicts++
		} else {
			t.Errorf("unexpected warning %q", m)
		}
	}
	if conflicts != 1 {
		t.Fatalf("conflict warnings = %d, want 1", conflicts)
	}
}
