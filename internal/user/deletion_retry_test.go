package user_test

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	appuser "github.com/econumo/econumo/internal/user"
)

// sqlStateErr stands for a driver error carrying a SQLSTATE, as pgx's
// *pgconn.PgError does.
type sqlStateErr struct{ code string }

func (e sqlStateErr) Error() string    { return "driver error " + e.code }
func (e sqlStateErr) SQLState() string { return e.code }

// flakyWiper fails its first Erase calls with errs, in order, then succeeds.
type flakyWiper struct {
	errs  []error
	calls int
	after func(attempt int)
}

func (w *flakyWiper) LockBudgets(context.Context, vo.Id) error { return nil }
func (w *flakyWiper) Erase(context.Context, vo.Id) error {
	w.calls++
	if w.after != nil {
		w.after(w.calls)
	}
	if w.calls <= len(w.errs) {
		return w.errs[w.calls-1]
	}
	return nil
}

// sleeps records the waits between attempts without sleeping.
type sleeps struct{ got []time.Duration }

func (s *sleeps) sleep(_ context.Context, d time.Duration) error {
	s.got = append(s.got, d)
	return nil
}

func newRetryEnv(t *testing.T, wiper *flakyWiper) (*passEnv, *sleeps) {
	t.Helper()
	e := newNoticeEnv(t, inactive30)
	e.store.bounded = true
	e.svc.SetDataWiper(wiper)
	sl := &sleeps{}
	e.svc.SetWipeRetrySleep(sl.sleep)
	return e, sl
}

func wantBackoff(t *testing.T, got []time.Duration, bases ...time.Duration) {
	t.Helper()
	if len(got) != len(bases) {
		t.Fatalf("waits = %v, want %d of them", got, len(bases))
	}
	for i, b := range bases {
		if got[i] < b*3/4 || got[i] > b*5/4 {
			t.Fatalf("wait %d = %s, want %s with jitter", i+1, got[i], b)
		}
	}
}

func TestRetryableWipeError(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{sqlStateErr{"55P03"}, true},
		{fmt.Errorf("erase: %w", fmt.Errorf("lock: %w", sqlStateErr{"40P01"})), true},
		{fmt.Errorf("commit transaction: %w", sqlStateErr{"40001"}), true},
		{sqlStateErr{"23505"}, false},
		{errors.New("plain"), false},
		{context.Canceled, false},
		{context.DeadlineExceeded, false},
		{fmt.Errorf("query: %w", driver.ErrBadConn), false},
		{fmt.Errorf("commit transaction: %w", errors.New("conn closed")), false},
	} {
		if got := appuser.RetryableWipeErrorForTest(c.err); got != c.want {
			t.Errorf("retryable(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

func TestWipe_RetriesALockConflictThenSucceeds(t *testing.T) {
	w := &flakyWiper{errs: []error{sqlStateErr{"55P03"}, sqlStateErr{"40P01"}}}
	e, sl := newRetryEnv(t, w)
	u := e.user(t, "gone@pass.test", time.Hour)
	e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
	logs := captureLog(t)

	out, err := e.svc.AdminDelete(context.Background(), "gone@pass.test")
	if err != nil || out != appuser.WipeDone {
		t.Fatalf("AdminDelete = %q, %v", out, err)
	}
	if w.calls != 3 {
		t.Fatalf("attempts = %d, want 3", w.calls)
	}
	wantBackoff(t, sl.got, 200*time.Millisecond, 600*time.Millisecond)
	if rows := e.auditRows(t, model.AuditDeleted); len(rows) != 1 {
		t.Fatalf("deleted audit rows = %d, want 1", len(rows))
	}
	e.wantNotices(t, "gone@pass.test")
	if n := strings.Count(logs.String(), "deletion: wipe will retry"); n != 2 {
		t.Fatalf("retry WARNs = %d, want 2:\n%s", n, logs.String())
	}
	if !strings.Contains(logs.String(), "err_type=\"sqlstate 55P03\"") || !strings.Contains(logs.String(), "attempt=1") ||
		strings.Contains(logs.String(), "gone@pass.test") {
		t.Fatalf("retry log = %s", logs.String())
	}
}

func TestWipe_GivesUpAfterFourAttempts(t *testing.T) {
	ctx := context.Background()
	t.Run("user:delete", func(t *testing.T) {
		lock := sqlStateErr{"55P03"}
		w := &flakyWiper{errs: []error{lock, lock, lock, lock, lock}}
		e, sl := newRetryEnv(t, w)
		u := e.user(t, "gone@pass.test", time.Hour)
		e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
		_, err := e.svc.AdminDelete(ctx, "gone@pass.test")
		var st interface{ SQLState() string }
		if !errors.As(err, &st) || st.SQLState() != "55P03" {
			t.Fatalf("AdminDelete = %v, want the lock timeout", err)
		}
		if w.calls != 4 {
			t.Fatalf("attempts = %d, want 4", w.calls)
		}
		wantBackoff(t, sl.got, 200*time.Millisecond, 600*time.Millisecond, 1500*time.Millisecond)
		if !e.exists(t, u) || len(e.auditRows(t, model.AuditDeleted)) != 0 {
			t.Fatal("a failed wipe changed something")
		}
		e.wantNotices(t)
	})
	t.Run("the daily pass", func(t *testing.T) {
		lock := sqlStateErr{"55P03"}
		w := &flakyWiper{errs: []error{lock, lock, lock, lock}}
		e, _ := newRetryEnv(t, w)
		first := e.user(t, "first@pass.test", 40*day)
		second := e.user(t, "second@pass.test", 40*day)
		e.mark(t, first, model.DeletionReasonCLI, e.clk.now.Add(-32*day))
		e.mark(t, second, model.DeletionReasonCLI, e.clk.now.Add(-31*day))
		wiped, _, failed, err := e.svc.WipeExpired(ctx)
		if err != nil || wiped != 1 || len(failed) != 1 || !failed[0].UserID.Equal(first) || failed[0].ErrType != "sqlstate 55P03" {
			t.Fatalf("WipeExpired = %d, %+v, %v", wiped, failed, err)
		}
		if !e.exists(t, first) || e.exists(t, second) {
			t.Fatal("want the first user kept and the second wiped")
		}
		e.wantNotices(t, "second@pass.test")
	})
}

func TestWipe_OtherFailuresAreNotRetried(t *testing.T) {
	for _, failure := range []error{sqlStateErr{"23505"}, errors.New("plain"), fmt.Errorf("commit transaction: %w", driver.ErrBadConn)} {
		t.Run(failure.Error(), func(t *testing.T) { wantOneAttempt(t, failure) })
	}
}

func wantOneAttempt(t *testing.T, failure error) {
	t.Helper()
	w := &flakyWiper{errs: []error{failure}}
	e, sl := newRetryEnv(t, w)
	u := e.user(t, "gone@pass.test", time.Hour)
	e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
	if _, err := e.svc.AdminDelete(context.Background(), "gone@pass.test"); !errors.Is(err, failure) {
		t.Fatalf("AdminDelete = %v, want %v unchanged", err, failure)
	}
	if w.calls != 1 || len(sl.got) != 0 {
		t.Fatalf("%v: attempts = %d, waits = %v; want one attempt", failure, w.calls, sl.got)
	}
}

// A failure late in an attempt (the commit hook, after the wipe's work) rolls
// the attempt back whole; a retried late failure commits exactly once.
func TestWipe_LateFailureRollsTheAttemptBack(t *testing.T) {
	ctx := context.Background()
	t.Run("not retryable", func(t *testing.T) {
		w := &flakyWiper{}
		e, sl := newRetryEnv(t, w)
		u := e.user(t, "gone@pass.test", time.Hour)
		e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
		late := errors.New("refused at commit")
		hooked := backend.WithCommitHook(ctx, func(context.Context) error { return late })
		if _, err := e.svc.Wipe(hooked, u, nil); !errors.Is(err, late) {
			t.Fatalf("Wipe = %v, want the hook's error", err)
		}
		if w.calls != 1 || len(sl.got) != 0 || !e.exists(t, u) || len(e.auditRows(t, model.AuditDeleted)) != 0 {
			t.Fatalf("attempts %d, waits %v; the attempt must roll back whole and not be retried", w.calls, sl.got)
		}
		e.wantNotices(t)
	})
	t.Run("retryable", func(t *testing.T) {
		w := &flakyWiper{}
		e, _ := newRetryEnv(t, w)
		u := e.user(t, "gone@pass.test", time.Hour)
		e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
		fired := 0
		hooked := backend.WithCommitHook(ctx, func(context.Context) error {
			fired++
			if fired == 1 {
				return sqlStateErr{"40001"}
			}
			return nil
		})
		if out, err := e.svc.Wipe(hooked, u, nil); err != nil || out != appuser.WipeDone {
			t.Fatalf("Wipe = %q, %v", out, err)
		}
		if w.calls != 2 || e.exists(t, u) || len(e.auditRows(t, model.AuditDeleted)) != 1 {
			t.Fatalf("attempts %d; want two attempts and one committed deletion", w.calls)
		}
		e.wantNotices(t, "gone@pass.test")
	})
}

// The mark is read again under each attempt's lock: cancelled between
// attempts, the wipe ends not marked and sends nothing.
func TestWipe_MarkCancelledBetweenAttempts(t *testing.T) {
	w := &flakyWiper{errs: []error{sqlStateErr{"55P03"}}}
	e, _ := newRetryEnv(t, w)
	u := e.user(t, "gone@pass.test", time.Hour)
	e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
	e.svc.SetWipeRetrySleep(func(ctx context.Context, _ time.Duration) error {
		_, err := e.store.Unmark(ctx, u)
		return err
	})
	if out, err := e.svc.Wipe(context.Background(), u, nil); err != nil || out != appuser.WipeNotMarked {
		t.Fatalf("Wipe = %q, %v; want not marked", out, err)
	}
	if !e.exists(t, u) {
		t.Fatal("the user must stay")
	}
	e.wantNotices(t)
}

// The wait between attempts ends as soon as its context does.
func TestWaitBeforeWipeRetry_StopsOnCancel(t *testing.T) {
	e := newNoticeEnv(t, inactive30)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := appuser.WaitBeforeWipeRetryForTest(e.svc, cancelled, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait on a cancelled context = %v, want context.Canceled", err)
	}
	ctx, cancelLater := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- appuser.WaitBeforeWipeRetryForTest(e.svc, ctx, time.Hour) }()
	cancelLater()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("wait cancelled meanwhile = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the wait ignored its context")
	}
}

// A wait ended by cancellation stops the wipe: no further attempt.
func TestWipe_CancelledDuringBackoff(t *testing.T) {
	w := &flakyWiper{errs: []error{sqlStateErr{"55P03"}, sqlStateErr{"55P03"}}}
	e, _ := newRetryEnv(t, w)
	u := e.user(t, "gone@pass.test", time.Hour)
	e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
	ctx, cancel := context.WithCancel(context.Background())
	e.svc.SetWipeRetrySleep(func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	})
	if _, err := e.svc.Wipe(ctx, u, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wipe = %v, want the context's error", err)
	}
	if w.calls != 1 {
		t.Fatalf("attempts = %d, want 1", w.calls)
	}
}

// A nested wipe and a SQLite wipe make one attempt, and only a top-level
// wipe asks to bound its lock waits.
func TestWipe_OneAttemptWhenNotBounded(t *testing.T) {
	t.Run("nested", func(t *testing.T) {
		w := &flakyWiper{errs: []error{sqlStateErr{"55P03"}}}
		e, sl := newRetryEnv(t, w)
		u := e.user(t, "gone@pass.test", time.Hour)
		e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
		err := e.db.TX.WithTx(context.Background(), func(ctx context.Context) error {
			_, err := e.svc.Wipe(ctx, u, nil)
			return err
		})
		if err == nil || w.calls != 1 || len(sl.got) != 0 || e.store.boundCalls != 0 {
			t.Fatalf("nested: err %v, attempts %d, waits %v, bound calls %d; want one unbounded attempt", err, w.calls, sl.got, e.store.boundCalls)
		}
	})
	t.Run("an engine without bounded waits", func(t *testing.T) {
		w := &flakyWiper{errs: []error{sqlStateErr{"55P03"}}}
		e, sl := newRetryEnv(t, w)
		if e.db.Engine != "sqlite" {
			t.Skipf("the real store bounds waits on %s", e.db.Engine)
		}
		e.store.bounded = false
		u := e.user(t, "gone@pass.test", time.Hour)
		e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
		if _, err := e.svc.Wipe(context.Background(), u, nil); err == nil {
			t.Fatal("Wipe must fail")
		}
		if w.calls != 1 || len(sl.got) != 0 || e.store.boundCalls != 0 {
			t.Fatalf("attempts %d, waits %v, bound calls %d; want one attempt and no bound statement", w.calls, sl.got, e.store.boundCalls)
		}
	})
	t.Run("a store that does not bound waits", func(t *testing.T) {
		w := &flakyWiper{errs: []error{sqlStateErr{"55P03"}}}
		e, sl := newRetryEnv(t, w)
		e.store.bounded, e.store.unbounded = false, true
		u := e.user(t, "gone@pass.test", time.Hour)
		e.mark(t, u, model.DeletionReasonCLI, e.clk.now)
		if _, err := e.svc.Wipe(context.Background(), u, nil); err == nil {
			t.Fatal("Wipe must fail")
		}
		if w.calls != 1 || len(sl.got) != 0 || e.store.boundCalls != 0 {
			t.Fatalf("attempts %d, waits %v, bound calls %d; want one attempt and no bound statement", w.calls, sl.got, e.store.boundCalls)
		}
	})
}
