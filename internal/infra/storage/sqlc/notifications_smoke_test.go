package sqlc_test

import (
	"context"
	"testing"
	"time"

	pgsqlgen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/pgsql"
	sqlitegen "github.com/econumo/econumo/internal/infra/storage/sqlc/gen/sqlite"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

// A query that sqlc cannot parse is generated with its placeholder left in the
// SQL and only fails at runtime, so every engine runs the list-by-states query.
func TestNotificationQueriesRunOnEngine(t *testing.T) {
	db := dbtest.New(t)
	b := fixture.New(t, db)
	userID := b.User(fixture.User{})
	accountID := b.Account(fixture.Account{UserID: userID})
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	ts := now.Format("2006-01-02 15:04:05")
	for _, state := range []string{"active", "candidate", "resolved"} {
		db.Exec(t, db.Rebind(`INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, first_seen_at, updated_at) VALUES (?, ?, 'low_balance', ?, ?, 'transaction', ?, '', ?, ?)`),
			fixture.NewID(), userID, state, accountID, fixture.NewID(), ts, ts)
	}

	ctx := context.Background()
	states := `["active","candidate"]`
	var got int
	if db.Engine == "postgresql" {
		q := pgsqlgen.New(db.Raw)
		rows, err := q.ListNotificationsByUserStates(ctx, pgsqlgen.ListNotificationsByUserStatesParams{UserID: userID, States: states})
		if err != nil {
			t.Fatal(err)
		}
		got = len(rows)
		gen, err := q.AcquireNotificationLease(ctx, pgsqlgen.AcquireNotificationLeaseParams{Owner: "a", ExpiresAt: now.Add(time.Minute), ExpiresAt_2: now, Owner_2: "a"})
		if err != nil || gen != 1 {
			t.Fatalf("acquire: %d %v", gen, err)
		}
	} else {
		q := sqlitegen.New(db.Raw)
		rows, err := q.ListNotificationsByUserStates(ctx, sqlitegen.ListNotificationsByUserStatesParams{UserID: userID, States: states})
		if err != nil {
			t.Fatal(err)
		}
		got = len(rows)
		gen, err := q.AcquireNotificationLease(ctx, sqlitegen.AcquireNotificationLeaseParams{Owner: "a", ExpiresAt: now.Add(time.Minute), ExpiresAt_2: now, Owner_2: "a"})
		if err != nil || gen != 1 {
			t.Fatalf("acquire: %d %v", gen, err)
		}
	}
	if got != 2 {
		t.Fatalf("states filter returned %d rows, want 2", got)
	}
}
