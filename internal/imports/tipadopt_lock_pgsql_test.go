//go:build enginecompare

package imports_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/infra/storage/pgsql"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// A classification write (the AI job, a hand edit) holds the candidate's row
// while the bank's posted amount tip-adopts it. The correction must wait for
// it and carry its category: built from the candidate list read before, it
// would write the old, empty category back. The race needs a second
// connection: every other suite pins its database to one.
func TestTipAdoptWaitsForAConcurrentClassification(t *testing.T) {
	h := setup(t)
	if h.db.Engine != "postgresql" {
		t.Skipf("the race needs two real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", h.db.Engine)
	}
	ctx := context.Background()
	src2, cand, ev := seedTipCandidate(t, h)
	cat := h.category(t, userA, "Coffee")
	eventID := vo.MustParseId(h.f.ImportEvent(fixture.ImportEvent{SourceID: source2, Payload: "{}"}))

	var schema string
	if err := h.db.Raw.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatalf("read current_schema: %v", err)
	}
	raw2, err := pgsql.OpenDB(os.Getenv("DATABASE_TEST_PGSQL_URL"))
	if err != nil {
		t.Fatalf("open second pool: %v", err)
	}
	t.Cleanup(func() { _ = raw2.Close() })
	raw2.SetMaxOpenConns(1)
	if _, err := raw2.ExecContext(ctx, fmt.Sprintf(`SET search_path TO %q`, schema)); err != nil {
		t.Fatalf("set search_path on the second pool: %v", err)
	}
	tx2 := backend.NewTxManager(raw2)

	locked, release := make(chan struct{}), make(chan struct{})
	writeDone := make(chan error, 1)
	go func() {
		writeDone <- tx2.WithTx(ctx, func(ctx context.Context) error {
			q := tx2.Querier(ctx)
			if _, err := q.ExecContext(ctx, `SELECT id FROM transactions WHERE id = $1 FOR UPDATE`, cand.String()); err != nil {
				return err
			}
			if _, err := q.ExecContext(ctx, `UPDATE transactions SET category_id = $1 WHERE id = $2`, cat, cand.String()); err != nil {
				return err
			}
			close(locked)
			<-release
			return nil
		})
	}()
	select {
	case <-locked:
	case err := <-writeDone:
		t.Fatalf("the classification ended before holding the row: %v", err)
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("the classification never took the row")
	}

	type result struct {
		status        string
		amountUpdated bool
		err           error
	}
	adopted := make(chan result, 1)
	go func() {
		status, amountUpdated, err := h.svc.ApplyEventForTest(ctx, src2, eventID, ev, nil, true)
		adopted <- result{status, amountUpdated, err}
	}()
	// Never t.Fatal while the classification is parked: the cleanup DROP
	// SCHEMA would wait on its lock. Release first, assert after.
	select {
	case r := <-adopted:
		adopted <- r
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-writeDone; err != nil {
		t.Fatalf("classification: %v", err)
	}
	select {
	case r := <-adopted:
		if r.err != nil || r.status != model.ImportIngestStatusMatched || !r.amountUpdated {
			t.Fatalf("tip-adopt: %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the tip-adopt never completed")
	}
	tx, err := h.txns.GetByID(ctx, cand)
	if err != nil {
		t.Fatal(err)
	}
	if !idIs(tx.CategoryID, cat) {
		t.Fatalf("category = %v, want the one written meanwhile", tx.CategoryID)
	}
}
