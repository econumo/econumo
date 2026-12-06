package main

import (
	"errors"
	"testing"
	"time"
)

type fakeLaunch struct {
	clock       time.Time
	start       time.Time
	visibleFrom time.Duration
	lockFrom    time.Duration
	lockErr     error
	focused     int
	locks       int
	released    bool
}

const never = time.Duration(1 << 62)

func newFakeLaunch(visibleFrom, lockFrom time.Duration) *fakeLaunch {
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	return &fakeLaunch{clock: t0, start: t0, visibleFrom: visibleFrom, lockFrom: lockFrom}
}

func (f *fakeLaunch) elapsed() time.Duration { return f.clock.Sub(f.start) }

func (f *fakeLaunch) run() (func(), error) {
	return waitForRunningCopy(
		func() bool { return f.elapsed() >= f.visibleFrom },
		func() { f.focused++ },
		func() (func(), error) {
			f.locks++
			if f.lockErr != nil {
				return nil, f.lockErr
			}
			if f.elapsed() >= f.lockFrom {
				return func() { f.released = true }, nil
			}
			return nil, errAlreadyRunning
		},
		func() time.Time { return f.clock },
		func(d time.Duration) { f.clock = f.clock.Add(d) },
		10*time.Second, 100*time.Millisecond)
}

func TestWaitForRunningCopy_WindowAppearsIsFocused(t *testing.T) {
	f := newFakeLaunch(3*time.Second, never)
	release, err := f.run()
	if err != nil || release != nil {
		t.Fatalf("got release %v, err %v; want neither", release != nil, err)
	}
	if f.focused != 1 {
		t.Fatalf("focused %d times, want 1", f.focused)
	}
	if f.elapsed() != 3*time.Second {
		t.Fatalf("gave up after %v, want 3s", f.elapsed())
	}
}

func TestWaitForRunningCopy_VisibleWindowWinsOverAFreeLock(t *testing.T) {
	f := newFakeLaunch(0, 0)
	release, err := f.run()
	if err != nil || release != nil || f.focused != 1 || f.locks != 0 {
		t.Fatalf("release %v, err %v, focused %d, locks %d", release != nil, err, f.focused, f.locks)
	}
}

func TestWaitForRunningCopy_LockFreedStartsNormally(t *testing.T) {
	f := newFakeLaunch(never, 2*time.Second)
	release, err := f.run()
	if err != nil || release == nil {
		t.Fatalf("got release %v, err %v; want the lock", release != nil, err)
	}
	if f.focused != 0 {
		t.Fatal("a hidden window must not be focused")
	}
	release()
	if !f.released {
		t.Fatal("the returned release is not the lock's")
	}
}

func TestWaitForRunningCopy_NothingEndsAtTheDeadline(t *testing.T) {
	f := newFakeLaunch(never, never)
	release, err := f.run()
	if err != nil || release != nil || f.focused != 0 {
		t.Fatalf("release %v, err %v, focused %d", release != nil, err, f.focused)
	}
	if f.elapsed() < 10*time.Second || f.elapsed() > 10*time.Second+100*time.Millisecond {
		t.Fatalf("gave up after %v, want about 10s", f.elapsed())
	}
}

func TestWaitForRunningCopy_OtherLockErrorIsReturned(t *testing.T) {
	f := newFakeLaunch(never, never)
	boom := errors.New("permission denied")
	f.lockErr = boom
	release, err := f.run()
	if !errors.Is(err, boom) || release != nil {
		t.Fatalf("release %v, err %v; want %v", release != nil, err, boom)
	}
}
