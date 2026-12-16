package migrations_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
)

const universalNotificationsVersion = "20261218000000"

// pinnedAfterUniversalNotifications stops these tests at their own migration:
// a later one changes the tables they seed.
const pinnedAfterUniversalNotifications = "20261219000000"

// Opened like production (foreign keys ON): with them off, dropping the old
// table could not cascade and a migration without its PRAGMA lines would pass.
func TestMigration20261218_KeepsNotificationsAndDeliveries(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.New().Open(ctx, "file:universal_notifications?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	run := func(before string) {
		t.Helper()
		var ms []migrate.Migration
		for _, f := range migrations.SQLite() {
			if before == "" || f.Version < before {
				ms = append(ms, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
			}
		}
		if err := migrate.Run(ctx, db, ms, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
			t.Fatalf("migrations before %q: %v", before, err)
		}
	}
	run(universalNotificationsVersion)
	exact := func(col string) string { return "typeof(" + col + ") || ':' || quote(" + col + ")" }
	checkUniversalNotifications(t, db, func(q string) string { return q }, exact, func() { run(pinnedAfterUniversalNotifications) })

	var fk int
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys after the migration = %d, err %v", fk, err)
	}
	got := indexDefinitions(t, db, `SELECT sql FROM sqlite_master
		WHERE type = 'index' AND tbl_name = 'notifications' AND sql IS NOT NULL ORDER BY name`)
	if !slices.Equal(got, notificationIndexes) {
		t.Fatalf("indexes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(notificationIndexes, "\n"))
	}
	var leftovers int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE name = 'notifications_new' OR sql LIKE '%notifications_new%'`).Scan(&leftovers); err != nil || leftovers != 0 {
		t.Fatalf("notifications_new left in the schema: %d, err %v", leftovers, err)
	}
}

// A database that already holds a dangling foreign key anywhere fails the
// rebuild's foreign_key_check: the whole migration rolls back and the old
// table keeps its rows and deliveries.
func TestMigration20261218_RollsBackWholeOnAForeignKeyViolation(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.New().Open(ctx, "file:universal_notifications_rollback?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	set := func(before string) []migrate.Migration {
		var ms []migrate.Migration
		for _, f := range migrations.SQLite() {
			if before == "" || f.Version < before {
				ms = append(ms, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
			}
		}
		return ms
	}
	if err := migrate.Run(ctx, db, set(universalNotificationsVersion), migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
			VALUES ('` + unUser1 + `', '` + unUser1 + `', 'u@x.test', 'U', 'face:sky', 'x', 's', 'argon2id', '2026-12-01 10:00:00', '2026-12-01 10:00:00', TRUE)`,
		`INSERT INTO currencies (id, code, symbol, created_at) VALUES ('` + unCur + `', 'UNT', 'U', '2026-12-01 10:00:00')`,
		`INSERT INTO accounts (id, currency_id, user_id, name, type, icon, created_at, updated_at)
			VALUES ('` + unAcc1 + `', '` + unCur + `', '` + unUser1 + `', 'Checking', 0, 'wallet', '2026-12-01 10:00:00', '2026-12-01 10:00:00')`,
		`INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, first_seen_at, updated_at)
			VALUES ('` + unActive + `', '` + unUser1 + `', 'low_balance', 'active', '` + unAcc1 + `', 'transaction', '` + unTx1 + `', '2026-12-01 10:00:00', '2026-12-01 10:00:00')`,
		`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, next_attempt_at)
			VALUES ('` + unActive + `', '` + unTg1 + `', 'telegram', 'sent', '2026-12-01 10:00:00')`,
		`PRAGMA foreign_keys = OFF`,
		`INSERT INTO notification_destinations (id, user_id, provider, address, connected_at)
			VALUES ('` + unTg1 + `', '` + unUser2 + `', 'telegram', '1001', '2026-12-01 10:00:00')`,
		`PRAGMA foreign_keys = ON`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	err = migrate.Run(ctx, db, set(pinnedAfterUniversalNotifications), migrate.WithCommandRunner(migrate.NoCommands))
	if err == nil || !strings.Contains(err.Error(), "foreign_key_check") {
		t.Fatalf("migration over a dangling foreign key: %v", err)
	}
	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM notifications`:                                                             1,
		`SELECT COUNT(*) FROM notification_deliveries`:                                                   1,
		`SELECT COUNT(*) FROM sqlite_master WHERE name = 'notifications_new'`:                            0,
		`SELECT COUNT(*) FROM pragma_table_info('notifications') WHERE name = 'client_id'`:               0,
		`SELECT COUNT(*) FROM schema_migrations WHERE version = '` + universalNotificationsVersion + `'`: 0,
		`SELECT foreign_keys FROM pragma_foreign_keys`:                                                   1,
	} {
		var n int
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil || n != want {
			t.Errorf("%s = %d, want %d (err %v)", q, n, want, err)
		}
	}
}

var notificationIndexes = []string{
	"CREATE INDEX notifications_app_client_idx ON notifications (client_id, user_id, expires_at) WHERE client_id IS NOT NULL",
	"CREATE INDEX notifications_app_expiry_idx ON notifications (expires_at, id) WHERE kind = 'app'",
	"CREATE UNIQUE INDEX notifications_app_identity_uniq ON notifications (user_id, client_id, app_notification_id) WHERE kind = 'app'",
	"CREATE INDEX notifications_app_oldest_idx ON notifications (user_id, client_id, first_seen_at, id) WHERE kind = 'app' AND state = 'active'",
	"CREATE UNIQUE INDEX notifications_identity_uniq ON notifications (user_id, payment_kind, payment_id, due_at_key) WHERE kind = 'low_balance'",
	"CREATE INDEX notifications_payment_idx ON notifications (payment_kind, payment_id)",
	"CREATE UNIQUE INDEX notifications_reminder_uniq ON notifications (user_id, due_at_key) WHERE kind = 'daily_reminder'",
	"CREATE INDEX notifications_user_state_idx ON notifications (user_id, state)",
}

// indexDefinitions reads one definition per row with its whitespace collapsed.
func indexDefinitions(t *testing.T, db *sql.DB, q string) []string {
	t.Helper()
	defs := indexNames(t, db, q)
	for i, d := range defs {
		defs[i] = strings.Join(strings.Fields(d), " ")
	}
	return defs
}

// notificationDumps lists every column the tables had before the migration.
var notificationDumps = []struct {
	table, order string
	cols         []string
}{
	{"notifications", "id", []string{"id", "user_id", "kind", "state", "account_id", "payment_kind", "payment_id", "due_at_key", "payment_date", "amount", "needed", "first_seen_at", "activated_at", "resolved_at", "updated_at", "expires_at"}},
	{"notification_deliveries", "notification_id, destination_id", []string{"notification_id", "destination_id", "provider", "status", "attempts", "next_attempt_at", "claim_id", "claim_until", "error_kind", "sent_at"}},
	{"notification_destinations", "id", []string{"id", "user_id", "provider", "address", "sender_instance_id", "display_name", "data", "connected_at"}},
	{"notification_verifications", "id", []string{"id", "user_id", "provider", "stage", "secret_hash", "address", "sender_instance_id", "display_name", "attempts", "credentials_generation", "expires_at"}},
	{"notification_cursors", "provider, sender_instance_id", []string{"provider", "sender_instance_id", "update_offset", "offset_updated_at"}},
	{"notification_worker_lease", "id", []string{"id", "owner", "generation", "expires_at"}},
}

const (
	unUser1   = "0c000000-0000-7000-8000-000000000001"
	unUser2   = "0c000000-0000-7000-8000-000000000002"
	unCur     = "0c000000-0000-7000-8000-000000000010"
	unAcc1    = "0c000000-0000-7000-8000-000000000011"
	unAcc2    = "0c000000-0000-7000-8000-000000000012"
	unTx1     = "0c000000-0000-7000-8000-000000000021"
	unTx2     = "0c000000-0000-7000-8000-000000000022"
	unTx3     = "0c000000-0000-7000-8000-000000000023"
	unTpl1    = "0c000000-0000-7000-8000-000000000031"
	unTpl2    = "0c000000-0000-7000-8000-000000000032"
	unTg1     = "0c000000-0000-7000-8000-000000000041"
	unPush1   = "0c000000-0000-7000-8000-000000000042"
	unPush2   = "0c000000-0000-7000-8000-000000000043"
	unTg2     = "0c000000-0000-7000-8000-000000000044"
	unGone    = "0c000000-0000-7000-8000-000000000049"
	unCand    = "0c000000-0000-7000-8000-000000000051"
	unActive  = "0c000000-0000-7000-8000-000000000052"
	unActive2 = "0c000000-0000-7000-8000-000000000053"
	unRes     = "0c000000-0000-7000-8000-000000000054"
	unDis     = "0c000000-0000-7000-8000-000000000055"
	unKept    = "0c000000-0000-7000-8000-000000000056"
	unVerif   = "0c000000-0000-7000-8000-000000000061"
	unClient  = "0c000000-0000-7000-8000-000000000071"
	unApprove = "0c000000-0000-7000-8000-000000000072"
	unAppRow  = "0c000000-0000-7000-8000-000000000081"
	unRemind  = "0c000000-0000-7000-8000-000000000057"
)

// checkUniversalNotifications is shared with the PostgreSQL twin
// (enginecompare tag). exact renders one column so that a change of value or
// of storage type shows.
func checkUniversalNotifications(t *testing.T, db *sql.DB, rebind func(string) string, exact func(col string) string, migrate func()) {
	t.Helper()
	ctx := context.Background()
	exec := func(q string, args ...any) error {
		_, err := db.ExecContext(ctx, rebind(q), args...)
		return err
	}
	mustExec := func(q string, args ...any) {
		t.Helper()
		if err := exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, rebind(q), args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	dump := func() []string {
		t.Helper()
		var out []string
		for _, d := range notificationDumps {
			parts := make([]string, len(d.cols))
			for i, c := range d.cols {
				parts[i] = "'" + c + "=' || coalesce(" + exact(c) + ", 'NULL')"
			}
			rows, err := db.QueryContext(ctx, "SELECT "+strings.Join(parts, " || ' ' || ")+" FROM "+d.table+" ORDER BY "+d.order)
			if err != nil {
				t.Fatalf("dump %s: %v", d.table, err)
			}
			n := 0
			for rows.Next() {
				var line string
				if err := rows.Scan(&line); err != nil {
					t.Fatal(err)
				}
				out = append(out, d.table+": "+line)
				n++
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			rows.Close()
			if n == 0 {
				t.Fatalf("no seeded rows in %s", d.table)
			}
		}
		return out
	}

	const ts = "'2026-12-01 10:00:00'"
	for i, u := range []string{unUser1, unUser2} {
		mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
			VALUES (?, ?, ?, 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, u, u, fmt.Sprintf("u%d@x.test", i))
	}
	mustExec(`INSERT INTO currencies (id, code, symbol, created_at) VALUES (?, 'UNT', 'U', `+ts+`)`, unCur)
	for _, a := range []string{unAcc1, unAcc2} {
		mustExec(`INSERT INTO accounts (id, currency_id, user_id, name, type, icon, created_at, updated_at)
			VALUES (?, ?, ?, 'Checking', 0, 'wallet', `+ts+`, `+ts+`)`, a, unCur, unUser1)
	}
	dest := func(id, user, provider, address, instance, data string) {
		mustExec(`INSERT INTO notification_destinations (id, user_id, provider, address, sender_instance_id, display_name, data, connected_at)
			VALUES (?, ?, ?, ?, ?, 'Phone', ?, `+ts+`)`, id, user, provider, address, instance, data)
	}
	dest(unTg1, unUser1, "telegram", "1001", "42", "{}")
	// Odd spacing and key order: the stored text takes part in compare-and-set.
	dest(unPush1, unUser1, "webpush", "https://push.example/a", "key1", `{"auth": "YQ",  "p256dh":"cA","sessionId":"0c000000-0000-7000-8000-0000000000aa"}`)
	dest(unPush2, unUser1, "webpush", "https://push.example/b", "key1", `{"p256dh":"cA","auth":"YQ","failures":2,"expired":true}`)
	dest(unTg2, unUser2, "telegram", "1002", "42", "{}")

	note := func(id, user, state, account, paymentKind, paymentID, dueAtKey, facts, activated, resolved string) {
		mustExec(`INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at)
			VALUES (?, ?, 'low_balance', ?, ?, ?, ?, ?, `+facts+`, '2026-12-01 09:00:00', `+activated+`, `+resolved+`, `+ts+`)`,
			id, user, state, account, paymentKind, paymentID, dueAtKey)
	}
	note(unCand, unUser1, "candidate", unAcc1, "transaction", unTx1, "", "'2026-12-03 00:00:00', 120, 70", "NULL", "NULL")
	note(unActive, unUser1, "active", unAcc1, "recurring", unTpl1, "2026-12-04", "'2026-12-04 00:00:00', 120.5, 69.99999999", "'2026-12-01 09:05:00'", "NULL")
	// The same payment warns a second recipient.
	note(unActive2, unUser2, "active", unAcc1, "recurring", unTpl1, "2026-12-04", "'2026-12-04 00:00:00', 120.5, 69.99999999", "'2026-12-01 09:06:00'", "NULL")
	note(unRes, unUser1, "resolved", unAcc2, "transaction", unTx2, "", "'2026-12-02 00:00:00', 0.001, 0.00000001", "'2026-12-01 09:05:00'", "'2026-12-01 09:30:00'")
	note(unDis, unUser1, "dismissed", unAcc2, "transaction", unTx3, "", "'2026-12-03 00:00:00', 15, 5", "'2026-12-01 09:05:00'", "NULL")
	// Retention cleared the facts and kept the identity.
	note(unKept, unUser1, "resolved", unAcc1, "recurring", unTpl2, "2026-08-01", "NULL, NULL, NULL", "'2026-08-01 09:05:00'", "'2026-08-01 10:00:00'")

	// The daily reminder, main's second kind, is kept as written.
	mustExec(`INSERT INTO notifications (id, user_id, kind, state, due_at_key, first_seen_at, activated_at, updated_at, expires_at)
		VALUES (?, ?, 'daily_reminder', 'active', '2026-12-01', '2026-12-01 09:00:00', '2026-12-01 09:00:00', `+ts+`, '2026-12-02 06:00:00')`, unRemind, unUser2)

	delivery := func(notification, destination, provider, status string, attempts int, next, claimID, claimUntil, errorKind, sentAt string) {
		mustExec(`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, attempts, next_attempt_at, claim_id, claim_until, error_kind, sent_at)
			VALUES (?, ?, ?, ?, ?, `+next+`, ?, `+claimUntil+`, ?, `+sentAt+`)`, notification, destination, provider, status, attempts, claimID, errorKind)
	}
	delivery(unActive, unTg1, "telegram", "sent", 1, "'2026-12-01 09:05:00'", "claim-1", "NULL", "", "'2026-12-01 09:05:07'")
	delivery(unActive, unPush1, "webpush", "pending", 2, "'2026-12-01 10:20:00'", "claim-2", "NULL", "temporary", "NULL")
	delivery(unActive, unPush2, "webpush", "sending", 0, "'2026-12-01 09:05:00'", "claim-3", "'2026-12-01 10:02:00'", "", "NULL")
	// History of a destination that was removed: there is no destination foreign key.
	delivery(unActive, unGone, "telegram", "skipped", 0, "'2026-12-01 09:05:00'", "", "NULL", "", "NULL")
	delivery(unActive2, unTg2, "telegram", "unknown", 1, "'2026-12-01 09:06:00'", "claim-4", "NULL", "claim_expired", "NULL")
	delivery(unRes, unTg1, "telegram", "failed", 1, "'2026-12-01 09:05:00'", "claim-5", "NULL", "permanent", "NULL")
	delivery(unDis, unPush1, "webpush", "skipped", 0, "'2026-12-01 09:05:00'", "claim-6", "NULL", "dismissed", "NULL")

	mustExec(`INSERT INTO notification_verifications (id, user_id, provider, stage, secret_hash, address, sender_instance_id, display_name, attempts, credentials_generation, expires_at)
		VALUES (?, ?, 'telegram', 'challenge', 'hash', '1003', '42', 'Chat', 2, 3, '2026-12-01 10:10:00')`, unVerif, unUser2)
	mustExec(`INSERT INTO notification_cursors (provider, sender_instance_id, update_offset, offset_updated_at) VALUES ('telegram', '42', 123456789012, ` + ts + `)`)
	// Held far in the future: nothing may move the fixture.
	mustExec(`UPDATE notification_worker_lease SET owner = 'another-process', generation = 7, expires_at = '2099-01-01 00:00:00' WHERE id = 1`)

	before := dump()
	migrate()
	if after := dump(); !slices.Equal(before, after) {
		t.Fatalf("rows changed by the migration:\nbefore %s\nafter  %s", strings.Join(before, "\n       "), strings.Join(after, "\n       "))
	}
	// A second boot applies nothing.
	migrate()
	if after := dump(); !slices.Equal(before, after) {
		t.Fatalf("rows changed by a second run:\nbefore %s\nafter  %s", strings.Join(before, "\n       "), strings.Join(after, "\n       "))
	}
	if n := count(`SELECT COUNT(*) FROM notifications WHERE client_id IS NULL AND approval_id IS NULL AND app_notification_id IS NULL
		AND app_text IS NULL AND app_path IS NULL AND expires_at IS NULL`); n != 6 {
		t.Fatalf("rows with empty app columns: %d, want 6", n)
	}

	// The shape per kind. No Go code writes an app row in this pull request.
	mustExec(`INSERT INTO oauth_clients (id, name, redirect_uris, created_at, owner_user_id, is_global) VALUES (?, 'App', '[]', `+ts+`, ?, FALSE)`, unClient, unUser1)
	mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, approved_access, approved_notifications, approval_id, approved_at, created_at, updated_at, notify_send_since)
		VALUES (?, ?, 'approved', 'https://app.example', 'read', TRUE, ?, `+ts+`, `+ts+`, `+ts+`, `+ts+`)`, unUser1, unClient, unApprove)
	app := func(id, user, state, key, text, path, expires, activated string, account any) error {
		return exec(`INSERT INTO notifications (id, user_id, kind, state, account_id, client_id, approval_id, app_notification_id, app_text, app_path, expires_at, first_seen_at, activated_at, updated_at)
			VALUES (?, ?, 'app', ?, ?, ?, ?, ?, ?, `+path+`, `+expires+`, `+ts+`, `+activated+`, `+ts+`)`, id, user, state, account, unClient, unApprove, key, text)
	}
	const exp = "'2026-12-08 10:00:00'"
	refused := map[string]error{
		"a candidate app row":   app(unAppRow, unUser1, "candidate", "k", "Hi", "NULL", exp, ts, nil),
		"an app row on account": app(unAppRow, unUser1, "active", "k", "Hi", "NULL", exp, ts, unAcc1),
		"an empty text":         app(unAppRow, unUser1, "active", "k", "", "NULL", exp, ts, nil),
		"a text of 201":         app(unAppRow, unUser1, "active", "k", strings.Repeat("é", 201), "NULL", exp, ts, nil),
		"an empty app key":      app(unAppRow, unUser1, "active", "", "Hi", "NULL", exp, ts, nil),
		"an app key of 201":     app(unAppRow, unUser1, "active", strings.Repeat("é", 201), "Hi", "NULL", exp, ts, nil),
		"a relative path":       app(unAppRow, unUser1, "active", "k", "Hi", "'inbox'", exp, ts, nil),
		// 101 characters but 201 bytes: the limit is in bytes, as in Go.
		"a path of 201 bytes":      app(unAppRow, unUser1, "active", "k", "Hi", "'/"+strings.Repeat("é", 100)+"'", exp, ts, nil),
		"a protocol-relative path": app(unAppRow, unUser1, "active", "k", "Hi", "'//evil.test/x'", exp, ts, nil),
		"no expiry":                app(unAppRow, unUser1, "active", "k", "Hi", "NULL", "NULL", ts, nil),
		"never activated":          app(unAppRow, unUser1, "active", "k", "Hi", "NULL", exp, "NULL", nil),
		"a user with no install":   app(unAppRow, unUser2, "active", "k", "Hi", "NULL", exp, ts, nil),
		"a low balance row with an app text": exec(`INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, app_text, first_seen_at, updated_at)
			VALUES (?, ?, 'low_balance', 'candidate', ?, 'transaction', ?, 'Hi', `+ts+`, `+ts+`)`, unAppRow, unUser1, unAcc1, unAppRow),
		"a reminder row with an app text": exec(`INSERT INTO notifications (id, user_id, kind, state, due_at_key, app_text, first_seen_at, activated_at, updated_at, expires_at)
			VALUES (?, ?, 'daily_reminder', 'active', '2026-12-02', 'Hi', `+ts+`, `+ts+`, `+ts+`, `+ts+`)`, unAppRow, unUser1),
		"a low balance row with no account": exec(`INSERT INTO notifications (id, user_id, kind, state, payment_kind, payment_id, first_seen_at, updated_at)
			VALUES (?, ?, 'low_balance', 'candidate', 'transaction', ?, `+ts+`, `+ts+`)`, unAppRow, unUser1, unAppRow),
		"an unknown kind": exec(`INSERT INTO notifications (id, user_id, kind, state, first_seen_at, updated_at)
			VALUES (?, ?, 'other', 'active', `+ts+`, `+ts+`)`, unAppRow, unUser1),
		"a second low balance row of one identity": exec(`INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, first_seen_at, updated_at)
			VALUES (?, ?, 'low_balance', 'candidate', ?, 'transaction', ?, `+ts+`, `+ts+`)`, unAppRow, unUser1, unAcc1, unTx1),
	}
	for what, err := range refused {
		if err == nil {
			t.Errorf("%s was stored", what)
		}
	}
	longKey := strings.Repeat("é", 200)
	if err := app(unAppRow, unUser1, "active", longKey, strings.Repeat("é", 200), "'/inbox'", exp, ts, nil); err != nil {
		t.Fatalf("a valid app row: %v", err)
	}
	if err := app(unApprove, unUser1, "dismissed", longKey, "Hi", "NULL", exp, ts, nil); err == nil {
		t.Error("a second row of one app key was stored")
	}
	mustExec(`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, next_attempt_at) VALUES (?, ?, 'telegram', 'pending', `+ts+`)`, unAppRow, unTg1)
	lowBalance := count(`SELECT COUNT(*) FROM notifications WHERE kind = 'low_balance'`)
	mustExec(`DELETE FROM oauth_app_installs WHERE user_id = ? AND client_id = ?`, unUser1, unClient)
	if n := count(`SELECT COUNT(*) FROM notifications WHERE kind = 'app'`); n != 0 {
		t.Fatalf("app rows after their install went: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?`, unAppRow); n != 0 {
		t.Fatalf("deliveries of a removed app row: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM notifications WHERE kind = 'low_balance'`); n != lowBalance {
		t.Fatalf("low balance rows after an install went: %d, want %d", n, lowBalance)
	}
	// Deliveries still hang off their notification after the rebuild.
	mustExec(`DELETE FROM accounts WHERE id = ?`, unAcc2)
	if n := count(`SELECT COUNT(*) FROM notification_deliveries WHERE notification_id IN (?, ?)`, unRes, unDis); n != 0 {
		t.Fatalf("deliveries of a deleted account's warnings: %d", n)
	}
}
