package imports

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

func TestBridgeLeases(t *testing.T) {
	src, at := vo.NewId(), time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)
	var l bridgeLeases
	take := func(session string, first bool, at time.Time) (*bridgeTurn, leaseState) {
		turn, state, err := l.take(context.Background(), src, session, first, true, at)
		if err != nil {
			t.Fatal(err)
		}
		return turn, state
	}
	a, state := take("a", true, at)
	if state != leaseNew {
		t.Fatalf("first = %v", state)
	}
	a.asked()
	a.done(at, false, false)
	if _, state := take("b", true, at.Add(leaseTime)); state != leaseBusy {
		t.Fatalf("within the minute = %v", state)
	}
	if a, state = take("a", false, at.Add(time.Hour)); state != leaseHeld {
		t.Fatalf("nobody else came = %v", state)
	}
	if _, state := take("b", true, at.Add(3*time.Hour)); state != leaseBusy {
		t.Fatalf("a request still at the bridge = %v", state)
	}
	a.done(at.Add(3*time.Hour), false, false)
	b, state := take("b", true, at.Add(3*time.Hour+leaseTime+time.Second))
	if state != leaseNew {
		t.Fatalf("after the minute = %v", state)
	}
	b.asked()
	b.done(at, false, true)
	if _, state := take("a", false, at); state != leaseLost {
		t.Fatalf("a displaced session = %v", state)
	}
	if _, state := take("b", false, at); state != leaseHeld {
		t.Fatalf("a finished session asks for its answer again = %v", state)
	}
	other := vo.NewId()
	for range 2 {
		turn, state, _ := l.take(context.Background(), other, "c", true, true, at)
		if state != leaseNew {
			t.Fatalf("a session that never reached the bridge = %v", state)
		}
		turn.done(at, false, true)
	}
}

func TestBridgeLeases_OneRequestOfASessionAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := vo.NewId()
		var l bridgeLeases
		first, _, _ := l.take(context.Background(), src, "a", true, true, time.Now())
		got := make(chan leaseState, 1)
		go func() {
			turn, state, _ := l.take(context.Background(), src, "a", false, true, time.Now())
			got <- state
			turn.done(time.Now(), false, true)
		}()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, _, err := l.take(ctx, src, "a", false, true, time.Now()); err == nil {
			t.Fatal("a browser that went away kept waiting")
		}
		synctest.Wait()
		select {
		case <-got:
			t.Fatal("two requests of one session at once")
		default:
		}
		first.asked()
		first.done(time.Now(), false, false)
		if state := <-got; state != leaseHeld {
			t.Fatalf("state = %v", state)
		}
	})
}
