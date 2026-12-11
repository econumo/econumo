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

// The reminder queries carry a partial-index conflict target and a kind
// filter that only the engine itself validates.
func TestDailyReminderQueriesRunOnEngine(t *testing.T) {
	db := dbtest.New(t)
	b := fixture.New(t, db)
	userID := b.User(fixture.User{})
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	expires := now.Add(12 * time.Hour)
	ctx := context.Background()

	var inserted, again int64
	var count int64
	var open, openIDs int
	if db.Engine == "postgresql" {
		q := pgsqlgen.New(db.Raw)
		p := pgsqlgen.InsertDailyReminderParams{ID: fixture.NewID(), UserID: userID, DueAtKey: "2026-12-15", FirstSeenAt: now, ActivatedAt: &now, UpdatedAt: now, ExpiresAt: &expires}
		inserted, _ = q.InsertDailyReminder(ctx, p)
		p.ID = fixture.NewID()
		again, _ = q.InsertDailyReminder(ctx, p)
		count, _ = q.CountDailyRemindersForDate(ctx, pgsqlgen.CountDailyRemindersForDateParams{UserID: userID, DueAtKey: "2026-12-15"})
		rows, err := q.ListOpenDailyReminders(ctx, userID)
		if err != nil {
			t.Fatal(err)
		}
		ids, err := q.ListUserIDsWithOpenDailyReminders(ctx)
		if err != nil {
			t.Fatal(err)
		}
		open, openIDs = len(rows), len(ids)
	} else {
		q := sqlitegen.New(db.Raw)
		p := sqlitegen.InsertDailyReminderParams{ID: fixture.NewID(), UserID: userID, DueAtKey: "2026-12-15", FirstSeenAt: now, ActivatedAt: &now, UpdatedAt: now, ExpiresAt: &expires}
		inserted, _ = q.InsertDailyReminder(ctx, p)
		p.ID = fixture.NewID()
		again, _ = q.InsertDailyReminder(ctx, p)
		count, _ = q.CountDailyRemindersForDate(ctx, sqlitegen.CountDailyRemindersForDateParams{UserID: userID, DueAtKey: "2026-12-15"})
		rows, err := q.ListOpenDailyReminders(ctx, userID)
		if err != nil {
			t.Fatal(err)
		}
		ids, err := q.ListUserIDsWithOpenDailyReminders(ctx)
		if err != nil {
			t.Fatal(err)
		}
		open, openIDs = len(rows), len(ids)
	}
	if inserted != 1 || again != 0 || count != 1 || open != 1 || openIDs != 1 {
		t.Fatalf("inserted=%d again=%d count=%d open=%d users=%d", inserted, again, count, open, openIDs)
	}
}
