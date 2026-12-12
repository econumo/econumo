package migrations_test

import (
	"context"
	"database/sql"
	"reflect"
	"slices"
	"testing"

	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const reminderMigrationPrev = "20261214000000"

func TestMigration20261215_Upgrade(t *testing.T) {
	checkReminderUpgrade(t, dbtest.NewSQLiteAt(t, reminderMigrationPrev))
}

func TestMigration20261215_Fresh(t *testing.T) {
	checkReminderFresh(t, dbtest.NewSQLiteAt, dbtest.NewSQLite)
}

func TestMigration20261215_ShapeCheck(t *testing.T) {
	checkReminderShape(t, dbtest.NewSQLite(t))
}

const reminderTS = "2026-12-15 10:00:00"

func reminderIndexes(t *testing.T, db *dbtest.DB) []string {
	t.Helper()
	q := `SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name = 'notifications' AND name NOT LIKE 'sqlite_%'`
	if db.Engine == "postgresql" {
		q = `SELECT indexname FROM pg_indexes WHERE schemaname = current_schema() AND tablename = 'notifications' AND indexname NOT LIKE '%_pkey'`
	}
	rows, err := db.Raw.QueryContext(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// The head schema: the app notification migrations after this one add the
// notifications_app_* indexes.
var wantReminderIndexes = []string{
	"notifications_app_client_idx",
	"notifications_app_expiry_idx",
	"notifications_app_identity_uniq",
	"notifications_app_oldest_idx",
	"notifications_identity_uniq",
	"notifications_payment_idx",
	"notifications_reminder_uniq",
	"notifications_user_state_idx",
}

func insertLowBalance(db *dbtest.DB, t *testing.T, id, userID, accountID, paymentID, dueKey string) error {
	t.Helper()
	_, err := db.Raw.Exec(db.Rebind(`INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, first_seen_at, updated_at) VALUES (?, ?, 'low_balance', 'active', ?, 'transaction', ?, ?, ?, ?)`),
		id, userID, accountID, paymentID, dueKey, reminderTS, reminderTS)
	return err
}

func insertReminder(db *dbtest.DB, t *testing.T, id, userID string, accountID any, dueKey string) error {
	t.Helper()
	_, err := db.Raw.Exec(db.Rebind(`INSERT INTO notifications (id, user_id, kind, state, account_id, due_at_key, first_seen_at, activated_at, updated_at, expires_at) VALUES (?, ?, 'daily_reminder', 'active', ?, ?, ?, ?, ?, ?)`),
		id, userID, accountID, dueKey, reminderTS, reminderTS, reminderTS, reminderTS)
	return err
}

func checkReminderUpgrade(t *testing.T, db *dbtest.DB) {
	t.Helper()
	b := fixture.New(t, db)
	userID := b.User(fixture.User{})
	accountID := b.Account(fixture.Account{UserID: userID})
	nid, paymentID, destID := fixture.NewID(), fixture.NewID(), fixture.NewID()
	db.Exec(t, db.Rebind(`INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at)
		VALUES (?, ?, 'low_balance', 'resolved', ?, 'recurring', ?, '2026-12-17', '2026-12-17 00:00:00', 120.5, 20.25, '2026-12-10 08:00:00', '2026-12-10 08:05:00', '2026-12-11 09:00:00', '2026-12-11 09:30:00')`),
		nid, userID, accountID, paymentID)
	db.Exec(t, db.Rebind(`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, next_attempt_at) VALUES (?, ?, 'telegram', 'pending', ?)`), nid, destID, reminderTS)
	const readRow = `SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, CAST(payment_date AS TEXT), CAST(amount AS TEXT), CAST(needed AS TEXT),
		CAST(first_seen_at AS TEXT), CAST(activated_at AS TEXT), CAST(resolved_at AS TEXT), CAST(updated_at AS TEXT) FROM notifications WHERE id = ?`
	snapshot := func() []sql.NullString {
		cols := make([]sql.NullString, 15)
		dest := make([]any, len(cols))
		for i := range cols {
			dest[i] = &cols[i]
		}
		if err := db.Raw.QueryRow(db.Rebind(readRow), nid).Scan(dest...); err != nil {
			t.Fatal(err)
		}
		return cols
	}
	before := snapshot()

	db.MigrateAll(t)

	if after := snapshot(); !reflect.DeepEqual(before, after) {
		t.Fatalf("row changed by the migration:\nbefore %v\nafter  %v", before, after)
	}
	var deliveries int
	if err := db.Raw.QueryRow(db.Rebind(`SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ? AND status = 'pending'`), nid).Scan(&deliveries); err != nil {
		t.Fatal(err)
	}
	if deliveries != 1 {
		t.Fatalf("deliveries after upgrade = %d, want 1", deliveries)
	}
	if db.Engine == "sqlite" {
		rows, err := db.Raw.Query(`PRAGMA foreign_key_check`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		if rows.Next() {
			t.Fatal("foreign_key_check reports a violation")
		}
	}
	if got := reminderIndexes(t, db); !reflect.DeepEqual(got, wantReminderIndexes) {
		t.Fatalf("indexes = %v, want %v", got, wantReminderIndexes)
	}
}

// The two databases are opened in subtests: an in-memory test database is
// named after its test, so one test cannot hold both.
func checkReminderFresh(t *testing.T, upgradedAt func(testing.TB, string) *dbtest.DB, fresh func(testing.TB) *dbtest.DB) {
	t.Helper()
	var upgraded, installed []string
	t.Run("upgraded", func(t *testing.T) {
		db := upgradedAt(t, reminderMigrationPrev)
		db.MigrateAll(t)
		upgraded = reminderIndexes(t, db)
	})
	t.Run("fresh", func(t *testing.T) {
		installed = reminderIndexes(t, fresh(t))
	})
	if !reflect.DeepEqual(upgraded, installed) || !reflect.DeepEqual(installed, wantReminderIndexes) {
		t.Fatalf("upgraded indexes %v, fresh %v, want %v", upgraded, installed, wantReminderIndexes)
	}
}

func checkReminderShape(t *testing.T, db *dbtest.DB) {
	t.Helper()
	b := fixture.New(t, db)
	userID := b.User(fixture.User{})
	accountID := b.Account(fixture.Account{UserID: userID})

	nullPayment := func() error {
		_, err := db.Raw.Exec(db.Rebind(`INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, first_seen_at, updated_at) VALUES (?, ?, 'low_balance', 'active', ?, 'transaction', NULL, '', ?, ?)`),
			fixture.NewID(), userID, accountID, reminderTS, reminderTS)
		return err
	}
	if nullPayment() == nil {
		t.Fatal("a low-balance row with a NULL payment_id was accepted")
	}
	if insertReminder(db, t, fixture.NewID(), userID, accountID, "2026-12-15") == nil {
		t.Fatal("a reminder row with an account_id was accepted")
	}
	if err := insertReminder(db, t, fixture.NewID(), userID, nil, "2026-12-15"); err != nil {
		t.Fatalf("a valid reminder was rejected: %v", err)
	}
	if insertReminder(db, t, fixture.NewID(), userID, nil, "2026-12-15") == nil {
		t.Fatal("a second reminder for the same (user, due_at_key) was accepted")
	}
	if err := insertLowBalance(db, t, fixture.NewID(), userID, accountID, fixture.NewID(), "2026-12-15"); err != nil {
		t.Fatalf("a low-balance row sharing the reminder's due_at_key was rejected: %v", err)
	}
}
