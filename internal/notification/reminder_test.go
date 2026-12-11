package notification_test

import (
	"context"
	"database/sql"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
)

// LoggedBetween answers from the stored rows' real creation instants, so a
// wrong day bound shows up as a wrong verdict.
func (f *fakeFacts) LoggedBetween(_ context.Context, _ vo.Id, from, until time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.txs {
		if !r.CreatedAt.Before(from) && r.CreatedAt.Before(until) {
			return true, nil
		}
	}
	return false, nil
}

func TestReminderDayOf_HalfHourZone(t *testing.T) {
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 18, 40, 0, 0, time.UTC)
	date, start, end, closeAt := notification.ReminderDayOfForTest(now, kolkata, 22)
	if date != "2026-12-11" {
		t.Fatalf("date = %s, want 2026-12-11", date)
	}
	if want := time.Date(2026, 12, 10, 18, 30, 0, 0, time.UTC); !start.Equal(want) {
		t.Fatalf("start = %s, want %s", start.UTC(), want)
	}
	if want := time.Date(2026, 12, 11, 18, 30, 0, 0, time.UTC); !end.Equal(want) {
		t.Fatalf("end = %s, want %s", end.UTC(), want)
	}
	if want := time.Date(2026, 12, 11, 16, 30, 0, 0, time.UTC); !closeAt.Equal(want) {
		t.Fatalf("close = %s, want %s", closeAt.UTC(), want)
	}
}

func TestReminderDayOf_DSTDayIsShort(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	_, start, end, _ := notification.ReminderDayOfForTest(time.Date(2026, 3, 29, 12, 0, 0, 0, berlin), berlin, 22)
	if got := end.Sub(start); got != 23*time.Hour {
		t.Fatalf("day length = %s, want 23h", got)
	}
}

func TestEffectiveExpiry_ShortenedAndExtended(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 20, 10, 0, 0, berlin)
	stored := time.Date(2026, 12, 10, 22, 0, 0, 0, berlin)
	n := &model.Notification{ExpiresAt: &stored}
	if got, want := notification.EffectiveExpiryForTest(n, now, berlin, 21), time.Date(2026, 12, 10, 21, 0, 0, 0, berlin); !got.Equal(want) {
		t.Fatalf("shortened close: expiry = %s, want %s", got, want)
	}
	if got := notification.EffectiveExpiryForTest(n, now, berlin, 23); !got.Equal(stored) {
		t.Fatalf("extended close: expiry = %s, want the stored %s", got, stored)
	}
	if got, want := notification.EffectiveExpiryForTest(&model.Notification{}, now, berlin, 23), time.Date(2026, 12, 10, 23, 0, 0, 0, berlin); !got.Equal(want) {
		t.Fatalf("no stored expiry: expiry = %s, want %s", got, want)
	}
}

// reminderHarness opts the harness user in to a 20:00 reminder in Berlin.
func reminderHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, "Europe/Berlin")
	optInReminder(h)
	return h
}

// optInReminder turns on a 20:00 reminder for the harness user.
func optInReminder(h *harness) {
	t := h.t
	s := model.DefaultNotifySettings()
	s.Reminder, s.ReminderHour = true, 20
	h.users.settings[h.user] = s
	h.users.latestReminder = func(id vo.Id) string {
		var d sql.NullString
		q := h.db.Rebind(`SELECT MAX(due_at_key) FROM notifications WHERE user_id = ? AND kind = 'daily_reminder'`)
		if err := h.db.Raw.QueryRow(q, id.String()).Scan(&d); err != nil {
			t.Fatal(err)
		}
		return d.String
	}
}

// remind runs one pass and answers how many write transactions it fenced.
func (h *harness) remind(now time.Time) int {
	h.t.Helper()
	fences := 0
	if err := h.svc.RemindPass(h.ctx, now, func(context.Context) error { fences++; return nil }); err != nil {
		h.t.Fatalf("RemindPass at %s: %v", now, err)
	}
	return fences
}

func (h *harness) openReminders() []*model.Notification {
	h.t.Helper()
	rows, err := h.repo.OpenReminders(h.ctx, h.user)
	if err != nil {
		h.t.Fatal(err)
	}
	return rows
}

func (h *harness) hasReminder(date string) bool {
	h.t.Helper()
	ok, err := h.repo.HasReminder(h.ctx, h.user, date)
	if err != nil {
		h.t.Fatal(err)
	}
	return ok
}

func (h *harness) logged(createdAt time.Time) {
	h.addTx(model.TransactionTypeExpense, "5", date(createdAt.Year(), createdAt.Month(), createdAt.Day()), createdAt)
}

func TestRemindPass_CreatesOnceAndDelivers(t *testing.T) {
	h := reminderHarness(t)
	h.link()
	now := h.at(2026, 12, 10, 20, 10)
	h.remind(now)
	open := h.openReminders()
	if len(open) != 1 {
		t.Fatalf("open reminders = %d, want 1", len(open))
	}
	n := open[0]
	if n.DueAtKey != "2026-12-10" || n.State != model.NotificationActive || n.ActivatedAt == nil {
		t.Fatalf("reminder = %+v", n)
	}
	if want := h.at(2026, 12, 10, 22, 0); n.ExpiresAt == nil || !n.ExpiresAt.Equal(want) {
		t.Fatalf("expires_at = %v, want %s", n.ExpiresAt, want)
	}
	if ds := h.deliveries(n.ID); len(ds) != 1 || ds[0].Status != model.DeliveryPending {
		t.Fatalf("deliveries = %+v, want one pending", ds)
	}

	h.remind(h.at(2026, 12, 10, 20, 15))
	if open := h.openReminders(); len(open) != 1 || !open[0].ID.Equal(n.ID) {
		t.Fatalf("second pass: open reminders = %+v", open)
	}
	if ds := h.deliveries(n.ID); len(ds) != 1 {
		t.Fatalf("second pass: deliveries = %d, want 1", len(ds))
	}
}

func TestRemindPass_NothingWhenLogged(t *testing.T) {
	h := reminderHarness(t)
	h.logged(h.at(2026, 12, 10, 9, 0))
	h.remind(h.at(2026, 12, 10, 20, 10))
	if h.hasReminder("2026-12-10") {
		t.Fatal("reminded on a day with a logged transaction")
	}
}

func TestRemindPass_NothingWhenReadonly(t *testing.T) {
	h := reminderHarness(t)
	h.users.readonly[h.user] = true
	h.remind(h.at(2026, 12, 10, 20, 10))
	if h.hasReminder("2026-12-10") {
		t.Fatal("reminded a readonly user")
	}
}

func TestRemindPass_NothingWhenNoWritableAccount(t *testing.T) {
	h := reminderHarness(t)
	h.users.noAccount[h.user] = true
	h.remind(h.at(2026, 12, 10, 20, 10))
	if h.hasReminder("2026-12-10") {
		t.Fatal("reminded a user with no writable account")
	}
}

func TestRemindPass_SameSecondCommitCounts(t *testing.T) {
	for name, createdAt := range map[string]func(h *harness) time.Time{
		"created at the pass's own second": func(h *harness) time.Time { return h.at(2026, 12, 10, 20, 10) },
		"created at local midnight":        func(h *harness) time.Time { return h.at(2026, 12, 10, 0, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			h := reminderHarness(t)
			h.logged(createdAt(h))
			h.remind(h.at(2026, 12, 10, 20, 10))
			if h.hasReminder("2026-12-10") {
				t.Fatal("a transaction created inside today did not count")
			}
		})
	}
}

func TestRemindPass_YesterdayCountsNot(t *testing.T) {
	h := reminderHarness(t)
	h.logged(h.at(2026, 12, 9, 23, 59).Add(59 * time.Second))
	h.remind(h.at(2026, 12, 10, 20, 10))
	if !h.hasReminder("2026-12-10") {
		t.Fatal("yesterday's transaction suppressed today's reminder")
	}
}

func TestRemindPass_ResolvesOpenRowWhenLoggedLater(t *testing.T) {
	h := reminderHarness(t)
	h.remind(h.at(2026, 12, 10, 20, 10))
	open := h.openReminders()
	if len(open) != 1 {
		t.Fatalf("open reminders = %d, want 1 (Inbox only)", len(open))
	}
	h.logged(h.at(2026, 12, 10, 20, 20))
	h.remind(h.at(2026, 12, 10, 20, 25))
	if len(h.openReminders()) != 0 {
		t.Fatal("reminder still open after a transaction was logged")
	}
	n, err := h.repo.Get(h.ctx, open[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if n.State != model.NotificationResolved {
		t.Fatalf("state = %s, want resolved", n.State)
	}
	h.removeTx(h.facts.txs[0].ID)
	h.remind(h.at(2026, 12, 10, 20, 30))
	if n, _ := h.repo.Get(h.ctx, open[0].ID); n.State != model.NotificationResolved || len(h.openReminders()) != 0 {
		t.Fatalf("resolved reminder came back: %+v", n)
	}
}

func TestRemindPass_ResolvesYesterdaysRow(t *testing.T) {
	h := reminderHarness(t)
	h.link()
	h.remind(h.at(2026, 12, 10, 20, 10))
	open := h.openReminders()
	if len(open) != 1 {
		t.Fatalf("open reminders = %d, want 1", len(open))
	}
	h.remind(h.at(2026, 12, 11, 8, 0))
	if len(h.openReminders()) != 0 {
		t.Fatal("yesterday's reminder still open")
	}
	if ds := h.deliveries(open[0].ID); len(ds) != 1 || ds[0].Status != model.DeliverySkipped {
		t.Fatalf("deliveries = %+v, want one skipped", ds)
	}
}

func TestRemindPass_OptOutBeforeInsert(t *testing.T) {
	h := reminderHarness(t)
	h.users.onLock = func() {
		s := h.users.settings[h.user]
		s.Reminder = false
		h.users.settings[h.user] = s
	}
	if fences := h.remind(h.at(2026, 12, 10, 20, 10)); fences == 0 {
		t.Fatal("the pass never reached the locked re-check")
	}
	if h.hasReminder("2026-12-10") {
		t.Fatal("inserted a reminder after the user opted out")
	}
}

func TestRemindPass_NoWriteWhenNothingChanges(t *testing.T) {
	t.Run("before the reminder hour", func(t *testing.T) {
		h := reminderHarness(t)
		if fences := h.remind(h.at(2026, 12, 10, 19, 55)); fences != 0 {
			t.Fatalf("fences = %d, want 0", fences)
		}
	})
	t.Run("already logged today", func(t *testing.T) {
		h := reminderHarness(t)
		h.logged(h.at(2026, 12, 10, 9, 0))
		if fences := h.remind(h.at(2026, 12, 10, 20, 10)); fences != 0 {
			t.Fatalf("fences = %d, want 0", fences)
		}
	})
	t.Run("today's reminder already open and due", func(t *testing.T) {
		h := reminderHarness(t)
		h.remind(h.at(2026, 12, 10, 20, 10))
		if fences := h.remind(h.at(2026, 12, 10, 20, 15)); fences != 0 {
			t.Fatalf("fences = %d, want 0", fences)
		}
	})
	t.Run("opted out", func(t *testing.T) {
		h := reminderHarness(t)
		s := h.users.settings[h.user]
		s.Reminder = false
		h.users.settings[h.user] = s
		if fences := h.remind(h.at(2026, 12, 10, 20, 10)); fences != 0 {
			t.Fatalf("fences = %d, want 0", fences)
		}
	})
}

func TestWorker_ReminderLoopStopsOnLeaseLoss(t *testing.T) {
	h := reminderHarness(t)
	w := notification.NewWorker(h.svc, &fakeLease{}, nil, fixedClock{h.at(2026, 12, 10, 20, 10)}, "w1")
	w.SetTimingsForTest(5*time.Millisecond, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var lost atomic.Int32
	done := make(chan struct{})
	go func() {
		w.ReminderLoopForTest(ctx, func(context.Context) error { return notification.ErrLeaseLost }, func() { lost.Add(1) })
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("reminder loop still running after the lease was lost")
	}
	if n := lost.Load(); n != 1 {
		t.Fatalf("lost called %d times, want 1", n)
	}
	if h.hasReminder("2026-12-10") {
		t.Fatal("inserted a reminder without the lease")
	}
}
