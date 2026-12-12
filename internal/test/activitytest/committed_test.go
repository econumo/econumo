package activitytest

import (
	"context"
	"errors"
	"testing"

	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
)

// A use case's report runs right after its WithTx returned nil. Inside a
// caller's transaction (a recurring post, an import) that is only a savepoint
// release, so the report must wait for the outer commit and vanish on its
// rollback. This drives the real transaction manager.
func TestReportCommitted_RealTransactionManager(t *testing.T) {
	db := dbtest.New(t)
	errOuter := errors.New("outer rolls back")

	for _, c := range []struct {
		name     string
		outer    error
		reported bool
	}{{"outer commits", nil, true}, {"outer rolls back", errOuter, false}} {
		t.Run(c.name, func(t *testing.T) {
			ctx, entry := activity.With(context.Background())
			id := vo.NewId()
			err := db.TX.WithTx(ctx, func(outer context.Context) error {
				if err := db.TX.WithTx(outer, func(context.Context) error { return nil }); err != nil {
					return err
				}
				activity.ReportCommitted(outer, db.TX, activity.SubjectTransaction, id)
				if typ, got := entry.Resource(); typ != "" || got != "" {
					t.Fatalf("reported before the outer commit: %q %q", typ, got)
				}
				return c.outer
			})
			if !errors.Is(err, c.outer) {
				t.Fatalf("WithTx: %v", err)
			}
			typ, got := entry.Resource()
			if c.reported && (typ != activity.SubjectTransaction || got != id.String()) {
				t.Fatalf("the outer commit must report it, got %q %q", typ, got)
			}
			if !c.reported && (typ != "" || got != "") {
				t.Fatalf("a rolled-back write names nothing, got %q %q", typ, got)
			}
		})
	}

	ctx, entry := activity.With(context.Background())
	id := vo.NewId()
	if err := db.TX.WithTx(ctx, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	activity.ReportCommitted(ctx, db.TX, activity.SubjectAccount, id)
	if typ, got := entry.Resource(); typ != activity.SubjectAccount || got != id.String() {
		t.Fatalf("after an outermost commit the report is immediate, got %q %q", typ, got)
	}
}
