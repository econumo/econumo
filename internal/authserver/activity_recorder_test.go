package authserver

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
)

var (
	recUserA  = vo.MustParseId("0190a0aa-0000-7000-8000-0000000000a1")
	recClient = vo.MustParseId("0190a0aa-0000-7000-8000-0000000000c1")
	recGrantG = vo.MustParseId("0190a0aa-0000-7000-8000-0000000000e1")
	recGrantH = vo.MustParseId("0190a0aa-0000-7000-8000-0000000000e2")
	recGrantI = vo.MustParseId("0190a0aa-0000-7000-8000-0000000000e3")
)

type recClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *recClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *recClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func (c *recClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type fakeActivityRepo struct {
	ActivityRepository

	mu       sync.Mutex
	calls    [][]model.AppActivityRow
	written  []model.AppActivityRow
	ctxs     []context.Context
	batchErr error
	rowErr   func(row model.AppActivityRow) error
	block    bool
	delay    time.Duration
	rowCalls int
}

func (f *fakeActivityRepo) WriteActivity(ctx context.Context, rows []model.AppActivityRow) error {
	f.mu.Lock()
	f.ctxs = append(f.ctxs, ctx)
	f.calls = append(f.calls, rows)
	block, batchErr, delay := f.block, f.batchErr, f.delay
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
		}
	}
	if block {
		<-ctx.Done()
		return ctx.Err()
	}
	if batchErr != nil {
		return batchErr
	}
	f.mu.Lock()
	f.written = append(f.written, rows...)
	f.mu.Unlock()
	return nil
}

func (f *fakeActivityRepo) WriteActivityRow(ctx context.Context, row model.AppActivityRow) error {
	f.mu.Lock()
	f.ctxs = append(f.ctxs, ctx)
	f.rowCalls++
	rowErr := f.rowErr
	f.mu.Unlock()
	if rowErr != nil {
		if err := rowErr(row); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	f.mu.Lock()
	f.written = append(f.written, row)
	f.mu.Unlock()
	return nil
}

func (f *fakeActivityRepo) snapshot() ([][]model.AppActivityRow, []model.AppActivityRow, []context.Context) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]model.AppActivityRow(nil), f.calls...), append([]model.AppActivityRow(nil), f.written...), append([]context.Context(nil), f.ctxs...)
}

type warnRecord struct {
	msg   string
	attrs map[string]any
}

type warnCapture struct {
	mu    sync.Mutex
	warns []warnRecord
}

func (h *warnCapture) Enabled(context.Context, slog.Level) bool { return true }
func (h *warnCapture) Handle(_ context.Context, r slog.Record) error {
	if r.Level < slog.LevelWarn {
		return nil
	}
	attrs := map[string]any{}
	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = a.Value.Any()
		return true
	})
	h.mu.Lock()
	h.warns = append(h.warns, warnRecord{msg: r.Message, attrs: attrs})
	h.mu.Unlock()
	return nil
}
func (h *warnCapture) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *warnCapture) WithGroup(string) slog.Handler      { return h }

func (h *warnCapture) byMessage(msg string) []warnRecord {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []warnRecord
	for _, w := range h.warns {
		if w.msg == msg {
			out = append(out, w)
		}
	}
	return out
}

func captureWarns(t *testing.T) *warnCapture {
	t.Helper()
	h := &warnCapture{}
	prev := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return h
}

func newTestRecorder(t *testing.T, repo *fakeActivityRepo, opts ActivityRecorderOptions) (*ActivityRecorder, *recClock, *warnCapture) {
	t.Helper()
	clk := &recClock{t: time.Date(2026, 12, 7, 10, 4, 1, 500_000_000, time.UTC)}
	return NewActivityRecorder(repo, clk, opts), clk, captureWarns(t)
}

func writeEvent(grant vo.Id) activity.Event {
	return activity.Event{
		Attribution: activity.Attribution{UserID: recUserA, ClientID: recClient, GrantID: grant, AppName: "Notes"},
		Action:      activity.Action{Subject: activity.SubjectTransaction, Verb: activity.VerbAdded, Kind: activity.KindWrite},
		Outcome:     activity.OutcomeOK,
		// a resource keeps the event on the queue: only rows naming none fold
		ResourceType: activity.SubjectTransaction, ResourceID: "0190a0aa-0000-7000-8000-0000000000f1",
	}
}

func foldedEvent(grant vo.Id) activity.Event {
	return activity.Event{
		Attribution: activity.Attribution{UserID: recUserA, ClientID: recClient, GrantID: grant, AppName: "Notes"},
		Action:      activity.Generic(activity.KindRead),
		Outcome:     activity.OutcomeRefused,
		Folded:      true,
	}
}

func droppedTotal(r *ActivityRecorder, w *warnCapture) int {
	n := 0
	for _, rec := range w.byMessage("app activity dropped") {
		n += int(rec.attrs["dropped"].(int64))
	}
	r.dropMu.Lock()
	defer r.dropMu.Unlock()
	return n + r.dropped
}

func flush(t *testing.T, r *ActivityRecorder) {
	t.Helper()
	if err := r.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
}

func TestRecorder_FlushWritesInQueueOrderWithIncreasingIDs(t *testing.T) {
	repo := &fakeActivityRepo{}
	r, clk, _ := newTestRecorder(t, repo, ActivityRecorderOptions{})
	subjects := []activity.Subject{activity.SubjectTransaction, activity.SubjectAccount, activity.SubjectPayee}
	for _, s := range subjects {
		ev := writeEvent(recGrantG)
		ev.Subject = s
		r.Record(ev)
	}
	flush(t, r)
	calls, _, _ := repo.snapshot()
	if len(calls) != 1 || len(calls[0]) != 3 {
		t.Fatalf("calls = %d, want one call with 3 rows", len(calls))
	}
	want := clk.Now().UTC().Truncate(time.Second)
	for i, row := range calls[0] {
		if row.Subject != subjects[i] {
			t.Fatalf("row %d subject = %q, want %q (queue order)", i, row.Subject, subjects[i])
		}
		if !row.OccurredAt.Equal(want) {
			t.Fatalf("row %d at = %v, want %v", i, row.OccurredAt, want)
		}
		if row.Count != 1 || row.FoldKey != "" || row.UserID != recUserA || row.AppName != "Notes" {
			t.Fatalf("row %d = %+v", i, row)
		}
		if i > 0 && row.ID.String() <= calls[0][i-1].ID.String() {
			t.Fatalf("ids not strictly increasing: %s after %s", row.ID, calls[0][i-1].ID)
		}
	}
}

func TestRecorder_FoldedEventsFoldInMemory(t *testing.T) {
	repo := &fakeActivityRepo{}
	r, clk, _ := newTestRecorder(t, repo, ActivityRecorderOptions{})
	for _, sec := range []int{1, 15, 30, 45, 59} {
		clk.Set(time.Date(2026, 12, 7, 10, 4, sec, 0, time.UTC))
		r.Record(foldedEvent(recGrantG))
	}
	if n := len(r.queue); n != 0 {
		t.Fatalf("queue length = %d, want 0", n)
	}
	flush(t, r)
	calls, _, _ := repo.snapshot()
	if len(calls) != 1 || len(calls[0]) != 1 {
		t.Fatalf("calls = %v, want one call with one row", calls)
	}
	row := calls[0][0]
	if row.FoldKey != recGrantG.String()+"@2026-12-07 10:04" {
		t.Fatalf("fold key = %q", row.FoldKey)
	}
	if !row.OccurredAt.Equal(time.Date(2026, 12, 7, 10, 4, 0, 0, time.UTC)) || row.Count != 5 {
		t.Fatalf("at = %v, count = %d", row.OccurredAt, row.Count)
	}
	if row.Subject != activity.SubjectRequest || row.Verb != activity.VerbDenied || row.Kind != activity.KindRead ||
		row.Outcome != activity.OutcomeRefused || row.ResourceType != "" || row.ResourceID != "" || row.GrantID != recGrantG {
		t.Fatalf("fold row = %+v", row)
	}
}

func TestRecorder_FloodingGrantBesideOthers(t *testing.T) {
	repo := &fakeActivityRepo{}
	r, _, warns := newTestRecorder(t, repo, ActivityRecorderOptions{})
	for i := 0; i < 100000; i++ {
		r.Record(foldedEvent(recGrantG))
		if i%10000 == 0 {
			r.Record(writeEvent(recGrantH))
			r.Record(writeEvent(recGrantI))
		}
	}
	flush(t, r)
	calls, _, _ := repo.snapshot()
	if len(calls) != 1 || len(calls[0]) != 21 {
		t.Fatalf("calls = %d (first %d rows), want one call with 21 rows", len(calls), len(calls[0]))
	}
	per := map[vo.Id]int{}
	for _, row := range calls[0] {
		if row.FoldKey != "" {
			if row.GrantID != recGrantG || row.Count != 100000 {
				t.Fatalf("fold row = %+v", row)
			}
			continue
		}
		if row.Subject != activity.SubjectTransaction || row.Count != 1 {
			t.Fatalf("normal row altered: %+v", row)
		}
		per[row.GrantID]++
	}
	if per[recGrantH] != 10 || per[recGrantI] != 10 {
		t.Fatalf("normal rows per grant = %v", per)
	}
	if n := droppedTotal(r, warns); n != 0 {
		t.Fatalf("dropped = %d, want 0", n)
	}
}

func TestRecorder_FoldMapFullDropsNewKeys(t *testing.T) {
	repo := &fakeActivityRepo{}
	r, _, warns := newTestRecorder(t, repo, ActivityRecorderOptions{FoldKeys: 2})
	for i := 0; i < 3; i++ {
		r.Record(foldedEvent(recGrantG))
		r.Record(foldedEvent(recGrantH))
		r.Record(foldedEvent(recGrantI))
	}
	flush(t, r)
	calls, _, _ := repo.snapshot()
	if len(calls) != 1 || len(calls[0]) != 2 {
		t.Fatalf("calls = %v, want one call with 2 fold rows", calls)
	}
	for _, row := range calls[0] {
		if row.GrantID == recGrantI || row.Count != 3 {
			t.Fatalf("fold row = %+v, want G or H with count 3", row)
		}
	}
	if n := droppedTotal(r, warns); n != 3 {
		t.Fatalf("dropped = %d, want 3", n)
	}
	if n := len(warns.byMessage("app activity dropped")); n != 1 {
		t.Fatalf("drop WARNs = %d, want 1", n)
	}
}

func TestRecorder_FoldRowsStayWithinTheBatchSize(t *testing.T) {
	repo := &fakeActivityRepo{}
	r, _, warns := newTestRecorder(t, repo, ActivityRecorderOptions{BatchSize: 2})
	r.Record(writeEvent(recGrantG))
	for _, g := range []vo.Id{recGrantG, recGrantH, recGrantI} {
		r.Record(foldedEvent(g))
		r.Record(foldedEvent(g))
	}
	flush(t, r)
	calls, _, _ := repo.snapshot()
	if len(calls) != 2 || len(calls[0]) != 2 || len(calls[1]) != 2 {
		t.Fatalf("calls = %v, want two calls of 2 rows", calls)
	}
	folded := 0
	for _, call := range calls {
		for _, row := range call {
			if row.FoldKey != "" {
				folded += row.Count
			}
		}
	}
	if folded != 6 {
		t.Fatalf("folded count = %d, want 6", folded)
	}
	if n := droppedTotal(r, warns); n != 0 {
		t.Fatalf("dropped = %d, want 0", n)
	}
}

func TestRecorder_FullQueueDropsAndWarnsOncePerMinute(t *testing.T) {
	repo := &fakeActivityRepo{}
	r, clk, warns := newTestRecorder(t, repo, ActivityRecorderOptions{QueueSize: 1})
	start := time.Now()
	for i := 0; i < 5; i++ {
		r.Record(writeEvent(recGrantG))
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("Record took %v", d)
	}
	got := warns.byMessage("app activity dropped")
	if len(got) != 1 || got[0].attrs["dropped"] != int64(1) {
		t.Fatalf("drop WARNs = %+v, want one with dropped=1", got)
	}
	clk.Advance(59 * time.Second)
	r.Record(writeEvent(recGrantG))
	if n := len(warns.byMessage("app activity dropped")); n != 1 {
		t.Fatalf("a second WARN within the minute: %d", n)
	}
	clk.Advance(2 * time.Second)
	r.Record(writeEvent(recGrantG))
	got = warns.byMessage("app activity dropped")
	if len(got) != 2 || got[1].attrs["dropped"] != int64(5) {
		t.Fatalf("drop WARNs = %+v, want a second one with dropped=5", got)
	}
	for _, w := range got {
		if len(w.attrs) != 1 {
			t.Fatalf("drop WARN carries more than the count: %+v", w.attrs)
		}
	}
}

func TestRecorder_BatchErrorFallsBackPerRow(t *testing.T) {
	repo := &fakeActivityRepo{batchErr: errors.New("foreign key")}
	r, _, warns := newTestRecorder(t, repo, ActivityRecorderOptions{})
	for _, s := range []activity.Subject{activity.SubjectAccount, activity.SubjectPayee, activity.SubjectTag} {
		ev := writeEvent(recGrantG)
		ev.Subject = s
		r.Record(ev)
	}
	repo.rowErr = func(row model.AppActivityRow) error {
		if row.Subject == activity.SubjectPayee {
			return errors.New("gone")
		}
		return nil
	}
	flush(t, r)
	_, written, _ := repo.snapshot()
	if len(written) != 2 || written[0].Subject != activity.SubjectAccount || written[1].Subject != activity.SubjectTag {
		t.Fatalf("written = %+v, want rows 1 and 3", written)
	}
	failed := warns.byMessage("app activity write failed")
	if len(failed) != 1 || failed[0].attrs["rows"] != int64(3) || failed[0].attrs["err_type"] != "*errors.errorString" || len(failed[0].attrs) != 2 {
		t.Fatalf("write-failed WARNs = %+v", failed)
	}
	if n := droppedTotal(r, warns); n != 1 {
		t.Fatalf("dropped = %d, want 1", n)
	}
}

// The batch spends most of the budget before failing, so a fallback with a
// budget of its own, or one per row, would get past the first blocked row.
func TestRecorder_FlushBudgetCoversFallback(t *testing.T) {
	// The batch fails well inside the budget; the first fallback row call then
	// blocks until the budget ends, so exactly one row call starts however the
	// runner schedules, and a second budget would show as a fresh context.
	repo := &fakeActivityRepo{batchErr: errors.New("busy"), delay: 50 * time.Millisecond}
	repo.rowErr = func(model.AppActivityRow) error {
		repo.mu.Lock()
		seen := repo.ctxs[len(repo.ctxs)-1]
		repo.mu.Unlock()
		<-seen.Done()
		return seen.Err()
	}
	r, _, warns := newTestRecorder(t, repo, ActivityRecorderOptions{FlushTimeout: 500 * time.Millisecond})
	for i := 0; i < 10; i++ {
		r.Record(writeEvent(recGrantG))
	}
	start := time.Now()
	flush(t, r)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Flush took %v", d)
	}
	_, _, ctxs := repo.snapshot()
	for i, c := range ctxs {
		if c != ctxs[0] {
			t.Fatalf("context %d differs from the batch's: the fallback has a budget of its own", i)
		}
		if c.Err() == nil {
			t.Fatalf("context %d is not done", i)
		}
	}
	repo.mu.Lock()
	rowCalls := repo.rowCalls
	repo.mu.Unlock()
	if rowCalls != 1 {
		t.Fatalf("WriteActivityRow calls = %d, want 1 before the budget ended", rowCalls)
	}
	if n := droppedTotal(r, warns); n != 10 {
		t.Fatalf("dropped = %d, want 10", n)
	}
}

func TestRecorder_LostFoldRowDropsItsCount(t *testing.T) {
	cases := map[string]func(*fakeActivityRepo){
		"row write fails": func(f *fakeActivityRepo) {
			f.rowErr = func(model.AppActivityRow) error { return errors.New("gone") }
		},
		"budget spent": func(f *fakeActivityRepo) { f.delay = time.Second },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			repo := &fakeActivityRepo{batchErr: errors.New("busy")}
			setup(repo)
			r, _, warns := newTestRecorder(t, repo, ActivityRecorderOptions{FlushTimeout: 30 * time.Millisecond})
			for i := 0; i < 7; i++ {
				r.Record(foldedEvent(recGrantG))
			}
			flush(t, r)
			if n := droppedTotal(r, warns); n != 7 {
				t.Fatalf("dropped = %d, want the fold row's count 7", n)
			}
		})
	}
	t.Run("discarded", func(t *testing.T) {
		repo := &fakeActivityRepo{}
		r, _, warns := newTestRecorder(t, repo, ActivityRecorderOptions{})
		for i := 0; i < 7; i++ {
			r.Record(foldedEvent(recGrantG))
		}
		r.Record(writeEvent(recGrantH))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := r.Flush(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("Flush = %v, want context.Canceled", err)
		}
		if n := droppedTotal(r, warns); n != 8 {
			t.Fatalf("dropped = %d, want 8 events", n)
		}
	})
}

func TestRecorder_WriteFailedWarnsOncePerMinute(t *testing.T) {
	repo := &fakeActivityRepo{batchErr: errors.New("down")}
	r, clk, warns := newTestRecorder(t, repo, ActivityRecorderOptions{})
	batch := func(n int) {
		for i := 0; i < n; i++ {
			r.Record(writeEvent(recGrantG))
		}
		flush(t, r)
	}
	batch(3)
	batch(4)
	clk.Advance(59 * time.Second)
	batch(5)
	got := warns.byMessage("app activity write failed")
	if len(got) != 1 || got[0].attrs["rows"] != int64(3) {
		t.Fatalf("write-failed WARNs = %+v, want one with rows=3", got)
	}
	clk.Advance(2 * time.Second)
	batch(6)
	got = warns.byMessage("app activity write failed")
	if len(got) != 2 || got[1].attrs["rows"] != int64(15) {
		t.Fatalf("write-failed WARNs = %+v, want a second one with rows=15", got)
	}
}

func TestRecorder_DrainOnStop(t *testing.T) {
	repo := &fakeActivityRepo{}
	r, _, _ := newTestRecorder(t, repo, ActivityRecorderOptions{})
	for i := 0; i < 10; i++ {
		r.Record(writeEvent(recGrantG))
	}
	<-r.wake
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := r.Start(ctx)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("writer did not stop")
	}
	if _, written, _ := repo.snapshot(); len(written) != 10 {
		t.Fatalf("written = %d, want 10", len(written))
	}
}

func TestRecorder_DrainIsBounded(t *testing.T) {
	repo := &fakeActivityRepo{block: true}
	r, _, _ := newTestRecorder(t, repo, ActivityRecorderOptions{DrainTimeout: 50 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	done := r.Start(ctx)
	r.Record(writeEvent(recGrantG))
	deadline := time.Now().Add(5 * time.Second)
	for {
		if calls, _, _ := repo.snapshot(); len(calls) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the writer never started a write")
		}
		time.Sleep(time.Millisecond)
	}
	r.Record(writeEvent(recGrantG))
	cancel()
	start := time.Now()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("done did not close within 1 s of cancel")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("drain took %v", d)
	}
}

func TestRecorder_NotStartedStaysBounded(t *testing.T) {
	repo := &fakeActivityRepo{}
	r, _, warns := newTestRecorder(t, repo, ActivityRecorderOptions{QueueSize: 8, FoldKeys: 2})
	for i := 0; i < 1000; i++ {
		r.Record(writeEvent(recGrantG))
		r.Record(foldedEvent(vo.NewId()))
	}
	if n := len(r.queue); n != 8 {
		t.Fatalf("queue = %d, want its size 8", n)
	}
	r.foldMu.Lock()
	folds := len(r.folds)
	r.foldMu.Unlock()
	if folds != 2 {
		t.Fatalf("fold keys = %d, want 2", folds)
	}
	if n := droppedTotal(r, warns); n != 992+998 {
		t.Fatalf("dropped = %d, want %d", n, 992+998)
	}
}

func TestRecorder_ConcurrentRecordsAreAllAccounted(t *testing.T) {
	repo := &fakeActivityRepo{}
	r, _, warns := newTestRecorder(t, repo, ActivityRecorderOptions{QueueSize: 64, BatchSize: 16})
	ctx, cancel := context.WithCancel(context.Background())
	done := r.Start(ctx)
	const workers, each = 8, 500
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				if i%2 == 0 {
					r.Record(writeEvent(recGrantH))
				} else {
					r.Record(foldedEvent(recGrantG))
				}
			}
		}(w)
	}
	wg.Wait()
	cancel()
	<-done
	_, written, _ := repo.snapshot()
	total := 0
	for _, row := range written {
		total += row.Count
	}
	if got := total + droppedTotal(r, warns); got != workers*each {
		t.Fatalf("written %d + dropped = %d, want %d", total, got, workers*each)
	}
	for _, w := range warns.byMessage("app activity dropped") {
		if strings.Contains(w.msg, "Notes") {
			t.Fatal("a WARN names the app")
		}
	}
}

func bareEvent(source activity.Source, action activity.Action, outcome activity.Outcome) activity.Event {
	return activity.Event{
		Attribution: activity.Attribution{UserID: recUserA, ClientID: recClient, GrantID: recGrantG, AppName: "Backup", Source: source},
		Action:      action,
		Outcome:     outcome,
	}
}

func TestRecorder_RepeatsNamingNoResourceFoldPerMinute(t *testing.T) {
	repo := &fakeActivityRepo{}
	r, clk, warns := newTestRecorder(t, repo, ActivityRecorderOptions{})
	readOK := bareEvent(activity.SourceToken, activity.Unclassified(activity.KindRead), activity.OutcomeOK)
	readRefused := bareEvent(activity.SourceToken, activity.Unclassified(activity.KindRead), activity.OutcomeRefused)
	deniedRead := bareEvent(activity.SourceApp, activity.Generic(activity.KindRead), activity.OutcomeRefused)
	deniedWrite := bareEvent(activity.SourceApp, activity.Generic(activity.KindWrite), activity.OutcomeRefused)
	for i := 0; i < 3; i++ {
		r.Record(readOK)
		r.Record(readRefused)
		r.Record(deniedRead)
		r.Record(deniedWrite)
		r.Record(writeEvent(recGrantG))
	}
	clk.Set(time.Date(2026, 12, 7, 10, 5, 2, 0, time.UTC))
	r.Record(readOK)
	if n := len(r.folds); n != 0 {
		t.Fatalf("fold map holds %d keys: repeats merge at flush, on the bounded queue", n)
	}
	flush(t, r)
	_, written, _ := repo.snapshot()
	type key struct {
		subject activity.Subject
		verb    activity.Verb
		kind    activity.Kind
		outcome activity.Outcome
		minute  int
	}
	got := map[key]int{}
	resourceRows := 0
	for _, row := range written {
		if row.ResourceID != "" {
			if row.FoldKey != "" || row.Count != 1 {
				t.Fatalf("a row naming a resource folded: %+v", row)
			}
			resourceRows++
			continue
		}
		if row.FoldKey == "" {
			t.Fatalf("a row naming no resource has no fold key: %+v", row)
		}
		k := key{row.Subject, row.Verb, row.Kind, row.Outcome, row.OccurredAt.Minute()}
		if _, dup := got[k]; dup {
			t.Fatalf("two rows for %+v", k)
		}
		got[k] = row.Count
	}
	want := map[key]int{
		{activity.SubjectRequest, activity.VerbRead, activity.KindRead, activity.OutcomeOK, 4}:         3,
		{activity.SubjectRequest, activity.VerbRead, activity.KindRead, activity.OutcomeRefused, 4}:    3,
		{activity.SubjectRequest, activity.VerbDenied, activity.KindRead, activity.OutcomeRefused, 4}:  3,
		{activity.SubjectRequest, activity.VerbDenied, activity.KindWrite, activity.OutcomeRefused, 4}: 3,
		{activity.SubjectRequest, activity.VerbRead, activity.KindRead, activity.OutcomeOK, 5}:         1,
	}
	if len(got) != len(want) || resourceRows != 3 {
		t.Fatalf("rows = %v (+%d with a resource), want %v (+3)", got, resourceRows, want)
	}
	for k, n := range want {
		if got[k] != n {
			t.Fatalf("count of %+v = %d, want %d", k, got[k], n)
		}
	}
	if n := droppedTotal(r, warns); n != 0 {
		t.Fatalf("dropped = %d, want 0", n)
	}
}

func TestRecorder_RepeatFoldKeepsTheRowItShows(t *testing.T) {
	repo := &fakeActivityRepo{}
	r, clk, _ := newTestRecorder(t, repo, ActivityRecorderOptions{})
	ev := bareEvent(activity.SourceToken, activity.Unclassified(activity.KindWrite), activity.OutcomeOK)
	clk.Set(time.Date(2026, 12, 7, 10, 4, 7, 0, time.UTC))
	r.Record(ev)
	clk.Set(time.Date(2026, 12, 7, 10, 4, 40, 0, time.UTC))
	r.Record(ev)
	flush(t, r)
	_, written, _ := repo.snapshot()
	if len(written) != 1 {
		t.Fatalf("written = %+v, want one row", written)
	}
	row := written[0]
	if row.Count != 2 || !row.OccurredAt.Equal(time.Date(2026, 12, 7, 10, 4, 7, 0, time.UTC)) {
		t.Fatalf("count = %d, at = %v, want 2 at the first request's time", row.Count, row.OccurredAt)
	}
	if row.Source != activity.SourceToken || row.AppName != "Backup" || row.ClientID != recClient || row.GrantID != recGrantG ||
		row.Subject != activity.SubjectRequest || row.Verb != activity.VerbSent || row.Kind != activity.KindWrite || row.Outcome != activity.OutcomeOK {
		t.Fatalf("row = %+v", row)
	}
	if !strings.HasPrefix(row.FoldKey, "r|") || !strings.HasSuffix(row.FoldKey, "|2026-12-07 10:04") {
		t.Fatalf("fold key = %q", row.FoldKey)
	}
}

func TestRecorder_RepeatsAcrossBatchesShareTheFoldKey(t *testing.T) {
	repo := &fakeActivityRepo{}
	r, _, _ := newTestRecorder(t, repo, ActivityRecorderOptions{BatchSize: 2})
	ev := bareEvent(activity.SourceToken, activity.Unclassified(activity.KindRead), activity.OutcomeOK)
	r.Record(writeEvent(recGrantG))
	r.Record(ev)
	r.Record(writeEvent(recGrantG))
	r.Record(ev)
	flush(t, r)
	calls, _, _ := repo.snapshot()
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2 batches", len(calls))
	}
	var keys []string
	for _, call := range calls {
		for _, row := range call {
			if row.ResourceID == "" {
				keys = append(keys, row.FoldKey)
			}
		}
	}
	if len(keys) != 2 || keys[0] == "" || keys[0] != keys[1] {
		t.Fatalf("fold keys = %q, want one key twice for the store's upsert to merge", keys)
	}
}
