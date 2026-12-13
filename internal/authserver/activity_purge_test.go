package authserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	authrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

type purgeCall struct {
	before time.Time
	limit  int
}

type fakePurgeRepo struct {
	ActivityRepository

	mu     sync.Mutex
	calls  []purgeCall
	result func(n int) (int64, error)
	seen   chan purgeCall
}

func (f *fakePurgeRepo) PurgeActivity(ctx context.Context, before time.Time, limit int) (int64, error) {
	f.mu.Lock()
	c := purgeCall{before: before, limit: limit}
	f.calls = append(f.calls, c)
	n := len(f.calls)
	f.mu.Unlock()
	if f.seen != nil {
		select {
		case f.seen <- c:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	return f.result(n)
}

func (f *fakePurgeRepo) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type countingPurgeRepo struct {
	*authrepo.ActivityRepo
	purged []int64
}

func (c *countingPurgeRepo) PurgeActivity(ctx context.Context, before time.Time, limit int) (int64, error) {
	n, err := c.ActivityRepo.PurgeActivity(ctx, before, limit)
	c.purged = append(c.purged, n)
	return n, err
}

func fakeTicker(p *ActivityPurger) (chan time.Time, chan time.Duration) {
	tick := make(chan time.Time)
	every := make(chan time.Duration, 1)
	p.newTicker = func(d time.Duration) (<-chan time.Time, func()) {
		every <- d
		return tick, func() {}
	}
	return tick, every
}

func waitPurge(t *testing.T, seen <-chan purgeCall) purgeCall {
	t.Helper()
	select {
	case c := <-seen:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no purge call")
		return purgeCall{}
	}
}

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("purger did not stop")
	}
}

func TestPurger_DeletesOlderThan90DaysInBatches(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	user := vo.MustParseId(f.User(fixture.User{Name: "a", Email: "purge-a@example.test"}))
	now := time.Date(2026, 12, 7, 10, 4, 1, 0, time.UTC)
	row := func(at time.Time) model.AppActivityRow {
		return model.AppActivityRow{
			ID: vo.NewId(), UserID: user, ClientID: recClient, GrantID: recGrantG, AppName: "Notes", Source: activity.SourceApp,
			Subject: activity.SubjectTransaction, Verb: activity.VerbAdded, Kind: activity.KindWrite,
			Outcome: activity.OutcomeOK, Count: 1, OccurredAt: at,
		}
	}
	var rows []model.AppActivityRow
	for range 2500 {
		rows = append(rows, row(now.Add(-91*24*time.Hour)))
	}
	for range 3 {
		rows = append(rows, row(now.Add(-89*24*time.Hour)))
	}
	repo := &countingPurgeRepo{ActivityRepo: authrepo.NewActivityRepo(db.Engine, db.TX)}
	if err := repo.WriteActivity(context.Background(), rows); err != nil {
		t.Fatal(err)
	}

	p := NewActivityPurger(repo, &recClock{t: now})
	p.purge(context.Background())

	if !slices.Equal(repo.purged, []int64{1000, 1000, 500}) {
		t.Fatalf("purged per call = %v, want [1000 1000 500]", repo.purged)
	}
	var left int
	if err := db.Raw.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM app_activity`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 3 {
		t.Fatalf("rows left = %d, want 3", left)
	}
}

func TestPurger_StopsOnCancel(t *testing.T) {
	repo := &fakePurgeRepo{result: func(int) (int64, error) { return activityPurgeBatch, nil }, seen: make(chan purgeCall)}
	p := NewActivityPurger(repo, &recClock{t: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)})
	fakeTicker(p)
	ctx, cancel := context.WithCancel(context.Background())
	done := p.Start(ctx)
	waitPurge(t, repo.seen)
	waitPurge(t, repo.seen)
	cancel()
	waitDone(t, done)
	n := repo.callCount()
	if n < 2 || n > 3 {
		t.Fatalf("calls = %d, want the two seen plus at most the one in flight", n)
	}
}

func TestPurger_StatementGetsBoundedContext(t *testing.T) {
	var deadlines []bool
	repo := &fakePurgeRepo{}
	repo.result = func(int) (int64, error) { return 0, nil }
	p := NewActivityPurger(&deadlineRepo{fakePurgeRepo: repo, deadlines: &deadlines}, &recClock{t: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)})
	p.purge(context.Background())
	if !slices.Equal(deadlines, []bool{true}) {
		t.Fatalf("statement deadlines = %v, want one bounded statement", deadlines)
	}
}

type deadlineRepo struct {
	*fakePurgeRepo
	deadlines *[]bool
}

func (d *deadlineRepo) PurgeActivity(ctx context.Context, before time.Time, limit int) (int64, error) {
	dl, ok := ctx.Deadline()
	*d.deadlines = append(*d.deadlines, ok && time.Until(dl) <= activityPurgeStatementTimeout)
	return d.fakePurgeRepo.PurgeActivity(ctx, before, limit)
}

func TestPurger_ErrorEndsPassWithStaticWarn(t *testing.T) {
	warns := captureWarns(t)
	repo := &fakePurgeRepo{result: func(n int) (int64, error) {
		if n == 2 {
			return 0, errors.New("disk I/O error near amount 12.50")
		}
		return activityPurgeBatch, nil
	}}
	p := NewActivityPurger(repo, &recClock{t: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)})
	p.purge(context.Background())
	if n := repo.callCount(); n != 2 {
		t.Fatalf("calls = %d, want the pass to end at the failing batch", n)
	}
	got := warns.byMessage("app activity purge failed")
	if len(got) != 1 {
		t.Fatalf("purge warns = %+v, want one", got)
	}
	if len(got[0].attrs) != 1 || got[0].attrs["err_type"] != "*errors.errorString" {
		t.Fatalf("warn attrs = %v, want err_type only", got[0].attrs)
	}
}

func TestPurger_CancelMidStatementLogsNothing(t *testing.T) {
	warns := captureWarns(t)
	ctx, cancel := context.WithCancel(context.Background())
	repo := &fakePurgeRepo{}
	repo.result = func(int) (int64, error) {
		cancel()
		return 0, context.Canceled
	}
	p := NewActivityPurger(repo, &recClock{t: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)})
	p.purge(ctx)
	if got := warns.byMessage("app activity purge failed"); len(got) != 0 {
		t.Fatalf("a shutdown mid-statement is not a failure: %+v", got)
	}
}

func TestPurger_RunsOnBootThenHourly(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	clk := &recClock{t: now}
	repo := &fakePurgeRepo{result: func(int) (int64, error) { return 0, nil }, seen: make(chan purgeCall, 4)}
	p := NewActivityPurger(repo, clk)
	tick, every := fakeTicker(p)
	ctx, cancel := context.WithCancel(context.Background())
	done := p.Start(ctx)
	defer func() { cancel(); waitDone(t, done) }()

	first := waitPurge(t, repo.seen)
	if want := now.Add(-model.AppActivityRetention); !first.before.Equal(want) || first.limit != activityPurgeBatch {
		t.Fatalf("boot pass = %+v, want before %s limit %d", first, want, activityPurgeBatch)
	}
	select {
	case d := <-every:
		if d != time.Hour {
			t.Fatalf("interval = %s, want 1h", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no ticker")
	}
	select {
	case c := <-repo.seen:
		t.Fatalf("a second pass before the interval: %+v", c)
	case <-time.After(5 * time.Millisecond):
	}

	clk.Advance(time.Hour)
	tick <- clk.Now()
	second := waitPurge(t, repo.seen)
	if want := now.Add(time.Hour - model.AppActivityRetention); !second.before.Equal(want) {
		t.Fatalf("hourly pass before = %s, want %s", second.before, want)
	}
}

type countingCodeRepo struct {
	*authrepo.Repo
	purged []int64
}

func (c *countingCodeRepo) PurgeExpiredCodes(ctx context.Context, before time.Time, limit int) (int64, error) {
	n, err := c.Repo.PurgeExpiredCodes(ctx, before, limit)
	c.purged = append(c.purged, n)
	return n, err
}

// The scheduled pass also clears expired codes, in batches, so a server whose
// clients never refresh does not keep every code it issued.
func TestPurger_DeletesExpiredCodesInBatches(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	user := f.User(fixture.User{Name: "a", Email: "purge-codes@example.test"})
	client := f.OAuthClient(fixture.OAuthClient{Name: "Claude", RedirectURIs: []string{"https://claude.test/cb"}, IsGlobal: true})
	now := time.Date(2026, 12, 7, 10, 4, 1, 0, time.UTC)
	insert := func(hash string, expires time.Time) {
		db.Exec(t, db.Rebind(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource,
			credentials_generation, created_at, expires_at, scope) VALUES (?, ?, ?, 'x', 'c', 'r', 1, ?, ?, 'mcp')`),
			hash, client, user, now.Add(-time.Hour), expires)
	}
	for i := range codePurgeBatch + 5 {
		insert(fmt.Sprintf("old-%d", i), now.Add(-time.Minute))
	}
	insert("live", now.Add(time.Minute))

	codes := &countingCodeRepo{Repo: authrepo.NewRepo(db.Engine, db.TX)}
	repo := &fakePurgeRepo{result: func(int) (int64, error) { return 0, nil }}
	NewActivityPurger(repo, &recClock{t: now}).WithExpiredCodes(codes).purge(context.Background())

	if !slices.Equal(codes.purged, []int64{codePurgeBatch, 5}) {
		t.Fatalf("codes purged per call = %v, want [%d 5]", codes.purged, codePurgeBatch)
	}
	var left []string
	rows, err := db.Raw.QueryContext(context.Background(), `SELECT code_hash FROM oauth_authorization_codes`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			t.Fatal(err)
		}
		left = append(left, h)
	}
	if !slices.Equal(left, []string{"live"}) {
		t.Fatalf("codes left = %v, want [live]", left)
	}
}
