package authserver

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	authrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

type countingActivityRepo struct {
	*authrepo.ActivityRepo
	rowWrites atomic.Int64
}

func (c *countingActivityRepo) WriteActivityRow(ctx context.Context, row model.AppActivityRow) error {
	c.rowWrites.Add(1)
	return c.ActivityRepo.WriteActivityRow(ctx, row)
}

// Each round deletes user B in a transaction left open while the batch runs:
// B's insert passes the guard (the deletion is not committed yet), then waits
// on the foreign-key row lock; committing the deletion fails the batch on the
// foreign key, which is the race the per-row fallback exists for.
func TestRecorder_PGDeletionRacingInsertKeepsOthers(t *testing.T) {
	db := dbtest.New(t)
	if db.Engine != "postgresql" {
		t.Skipf("the deletion race needs PostgreSQL row locks; engine is %q (run with DBTEST_ENGINE=pgsql)", db.Engine)
	}
	db.Raw.SetMaxOpenConns(4)
	ctx := context.Background()
	f := fixture.New(t, db)
	userA := vo.MustParseId(f.User(fixture.User{Name: "a", Email: "race-a@example.test"}))
	repo := &countingActivityRepo{ActivityRepo: authrepo.NewActivityRepo(db.Engine, db.TX)}
	warns := captureWarns(t)
	clk := &recClock{t: time.Date(2026, 12, 7, 10, 4, 1, 0, time.UTC)}

	// Requests, not rows: repeats naming no resource share a row.
	countRows := func(user vo.Id) int {
		t.Helper()
		var n int
		if err := db.Raw.QueryRowContext(ctx, `SELECT COALESCE(SUM(count), 0) FROM app_activity WHERE user_id = $1`, user.String()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	for round := 0; round < 30; round++ {
		clk.Advance(61 * time.Second)
		userB := vo.MustParseId(f.User(fixture.User{Name: "b", Email: fmt.Sprintf("race-b-%d@example.test", round)}))
		rec := NewActivityRecorder(repo, clk, ActivityRecorderOptions{FlushTimeout: 10 * time.Second})
		for i := 0; i < 20; i++ {
			user := userA
			if i%2 == 1 {
				user = userB
			}
			rec.Record(activity.Event{
				Attribution: activity.Attribution{UserID: user, ClientID: recClient, GrantID: recGrantG, AppName: "Notes"},
				Action:      activity.Action{Subject: activity.SubjectTransaction, Verb: activity.VerbAdded, Kind: activity.KindWrite},
				Outcome:     activity.OutcomeOK,
			})
		}
		before := countRows(userA)
		rowWritesBefore := repo.rowWrites.Load()

		del, err := db.Raw.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		var delPID int
		if err := del.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&delPID); err != nil {
			_ = del.Rollback()
			t.Fatal(err)
		}
		if _, err := del.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userB.String()); err != nil {
			_ = del.Rollback()
			t.Fatal(err)
		}

		flushed := make(chan error, 1)
		go func() { flushed <- rec.Flush(ctx) }()

		// Never t.Fatal while the deletion is open: the batch would wait on it.
		blocked := false
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if err := db.Raw.QueryRowContext(ctx,
				`SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid)))`, delPID).Scan(&blocked); err != nil || blocked {
				break
			}
		}
		commitErr := del.Commit()
		flushErr := <-flushed

		if commitErr != nil {
			t.Fatalf("round %d: commit the deletion: %v", round, commitErr)
		}
		if !blocked {
			t.Fatalf("round %d: the batch never waited on the deletion", round)
		}
		if flushErr != nil {
			t.Fatalf("round %d: Flush returned %v", round, flushErr)
		}
		if got := countRows(userA) - before; got != 10 {
			t.Fatalf("round %d: A gained %d rows, want 10", round, got)
		}
		if n := countRows(userB); n != 0 {
			t.Fatalf("round %d: the deleted user has %d rows", round, n)
		}
		if repo.rowWrites.Load() == rowWritesBefore {
			t.Fatalf("round %d: the per-row fallback did not run", round)
		}
	}
	if n := len(warns.byMessage("app activity write failed")); n != 30 {
		t.Fatalf("write-failed WARNs = %d, want one per round", n)
	}
}
