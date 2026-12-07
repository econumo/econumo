package imports

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

type runLimiter struct{ allow, reserve int }

func (l *runLimiter) Allow(context.Context, string, string) error { l.allow++; return nil }
func (l *runLimiter) Reserve(string, string) error                { l.reserve++; return nil }

type fixedClock struct{ t time.Time }

func (c *fixedClock) Now() time.Time { return c.t }

func TestCountClassifyRun_Budgets(t *testing.T) {
	l := &runLimiter{}
	clk := &fixedClock{time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
	s := &Service{limiter: l, clk: clk}
	caller, run := vo.NewId(), vo.NewId().String()
	count := func(n int) {
		t.Helper()
		if err := s.countClassifyRun(context.Background(), caller, run, n); err != nil {
			t.Fatal(err)
		}
	}
	count(1999)
	count(1)
	if l.reserve != 1 {
		t.Fatalf("within the merchant budget: reserve %d", l.reserve)
	}
	memo := s.classifyMemo(caller, run, caller, model.ClassifyOptions{AICategories: true}, true)
	s.rememberClassify(caller, run, memo, []*classifyGroup{{memoKey: "k", answered: true, categorySettled: true}}, map[bool][]string{false: {"Health"}})
	count(1)
	if l.reserve != 2 {
		t.Fatalf("over the merchant budget: reserve %d, want a new count", l.reserve)
	}
	if kept := s.classifyMemo(caller, run, caller, model.ClassifyOptions{AICategories: true}, true); len(kept.answers) != 1 || len(kept.coined[false]) != 1 {
		t.Fatalf("a recount dropped what the run settled: %+v", kept)
	}
	clk.t = clk.t.Add(classifyRunTTL)
	count(1)
	if l.reserve != 3 {
		t.Fatalf("after the TTL: reserve %d, want a new count", l.reserve)
	}
}

func TestCountClassifyRun_SmallReasksAreNotChunks(t *testing.T) {
	l := &runLimiter{}
	s := &Service{limiter: l, clk: &fixedClock{time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}}
	caller, run := vo.NewId(), vo.NewId().String()
	count := func(n int) {
		t.Helper()
		if err := s.countClassifyRun(context.Background(), caller, run, n); err != nil {
			t.Fatal(err)
		}
	}
	for range classifyRunChunks {
		count(classifyRunSmall + 1)
	}
	// fixed rows asked one by one after the run's chunks ride on its count
	for range classifyRunSmallAsks {
		count(1)
	}
	if l.reserve != 1 {
		t.Fatalf("chunks then small re-asks: reserve %d, want 1", l.reserve)
	}
	count(1)
	if l.reserve != 2 {
		t.Fatalf("past the small re-ask budget: reserve %d, want a new count", l.reserve)
	}
	count(classifyRunSmall + 1)
	if l.reserve != 2 {
		t.Fatalf("the new count covers chunks again: reserve %d", l.reserve)
	}
}

type flakyDecider struct{ calls atomic.Int32 }

func (d *flakyDecider) Decide(ctx context.Context, _ string, req ai.DecisionRequest) (map[string]ai.Answer, error) {
	if d.calls.Add(1) == 1 {
		return nil, errors.New("provider down")
	}
	time.Sleep(200 * time.Millisecond)
	return map[string]ai.Answer{}, nil
}

// Six parts, at most four in flight: the first fails at once, so the parts
// waiting for a slot (at least two) are never sent.
func TestDecisionLatch_StopsAfterAFailedPart(t *testing.T) {
	d := &flakyDecider{}
	latch := &decisionLatch{}
	req := ai.DecisionRequest{Questions: map[string]ai.Question{}}
	for i := 0; i < 6; i++ {
		req.Questions["q"+strconv.Itoa(i)] = ai.Question{Type: ai.QuestionChoice}
	}
	var mu sync.Mutex
	checks := 0
	stateFor := latch.stateFor(nil, func(context.Context) error { mu.Lock(); checks++; mu.Unlock(); return nil })
	_, err := ai.DecideAllParts(context.Background(), latchedDecider{d, latch}, "u", req, 1, stateFor)
	if err == nil || latch.err() == nil {
		t.Fatalf("err = %v, latch = %v", err, latch.err())
	}
	n := d.calls.Load()
	if n < 1 || n > 4 {
		t.Fatalf("parts sent = %d, want only those in flight before the failure", n)
	}
	if checks != int(n) {
		t.Fatalf("checks = %d, parts sent = %d", checks, n)
	}
}
