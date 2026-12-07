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
		if err := s.countClassifyRun(context.Background(), caller, run, n, false); err != nil {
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
	count := func(n int, fresh bool) {
		t.Helper()
		if err := s.countClassifyRun(context.Background(), caller, run, n, fresh); err != nil {
			t.Fatal(err)
		}
	}
	for range classifyRunChunks {
		count(classifyRunSmall+1, true)
	}
	// fixed rows the run never sent, asked one by one after its chunks, ride on its count
	for range classifyRunSmallAsks {
		count(1, true)
	}
	if l.reserve != 1 {
		t.Fatalf("chunks then small re-asks: reserve %d, want 1", l.reserve)
	}
	count(1, true)
	if l.reserve != 2 {
		t.Fatalf("past the small re-ask budget: reserve %d, want a new count", l.reserve)
	}
	// a small request with a merchant the run sent before is a chunk (the new count holds no chunk yet)
	for range classifyRunChunks {
		count(1, false)
	}
	if l.reserve != 2 {
		t.Fatalf("within the chunks: reserve %d", l.reserve)
	}
	count(1, false)
	if l.reserve != 3 {
		t.Fatalf("a re-ask of a sent merchant is charged as a chunk: reserve %d, want 3", l.reserve)
	}
}

func TestCountClassifyRun_ProviderCallBudget(t *testing.T) {
	l := &runLimiter{}
	s := &Service{limiter: l, clk: &fixedClock{time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}}
	caller, run := vo.NewId(), vo.NewId().String()
	if err := s.countClassifyRun(context.Background(), caller, run, 1, true); err != nil {
		t.Fatal(err)
	}
	c := &classifyAI{s: s, caller: caller, runID: run}
	for i := range classifyRunChats {
		if err := c.spend(false); err != nil {
			t.Fatalf("chat %d: %v", i, err)
		}
	}
	if err := c.spend(false); !errors.Is(err, errClassifyBudget) {
		t.Fatalf("chat past the budget: %v", err)
	}
	for range classifyRunParts {
		if err := c.spend(true); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.spend(true); !errors.Is(err, errClassifyBudget) {
		t.Fatalf("part past the budget: %v", err)
	}
	if c.outcome(errClassifyBudget) != model.ClassifyAISkippedLimited {
		t.Fatal("a spent budget reads as limited")
	}
	// the run's next request counts again, with a fresh budget
	if err := s.countClassifyRun(context.Background(), caller, run, 1, true); err != nil || l.reserve != 2 {
		t.Fatalf("after a spent budget: reserve %d, err %v", l.reserve, err)
	}
	if err := c.spend(false); err != nil {
		t.Fatalf("new count's budget: %v", err)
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

func TestClassifyGroups_OnlyFullySettledRowsSkipTheCap(t *testing.T) {
	var rows []model.ClassifyRowInput
	for i := range classifyMaxMerchants {
		rows = append(rows, model.ClassifyRowInput{Key: strconv.Itoa(i), Type: "expense", Text: "New " + strconv.Itoa(i)})
	}
	rows = append(rows, model.ClassifyRowInput{Key: "late", Type: "expense", Text: "Known"})
	memo := &classifyMemo{answers: map[string]classifyMemoAnswer{"expense\x00known": {categorySettled: true}}}
	results := make([]model.ClassifyRowResult, len(rows))
	if _, capped := classifyGroups(rows, results, model.ClassifyOptions{AICategories: true}, memo.settles); capped != 0 {
		t.Errorf("a settled category need took a place under the cap: capped %d", capped)
	}
	// the payee need is not settled: the row is asked, so it counts under the cap
	if _, capped := classifyGroups(rows, results, model.ClassifyOptions{AICategories: true, AIPayees: true}, memo.settles); capped != 1 {
		t.Errorf("an unsettled payee need skipped the cap: capped %d", capped)
	}
}
