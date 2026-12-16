package migrations_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
)

const notifyBothOffVersion = "20261224000000"

const (
	nbUser    = "00000000-0000-4000-8000-0000000004a1"
	nbBothOff = "00000000-0000-4000-8000-0000000004b1"
	nbWithAI  = "00000000-0000-4000-8000-0000000004b2"
	nbDotOnly = "00000000-0000-4000-8000-0000000004b3"
	nbNoPerm  = "00000000-0000-4000-8000-0000000004b4"
)

func TestMigration20261224_WithdrawsNotificationsWithBothSwitchesOff(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.New().Open(ctx, "file:notify_both_off?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var before []migrate.Migration
	for _, f := range migrations.SQLite() {
		if f.Version < notifyBothOffVersion {
			before = append(before, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
		}
	}
	if err := migrate.Run(ctx, db, before, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatal(err)
	}
	checkNotifyBothOff(t, db, func(q string) string { return q }, func() { runThrough(t, db, notifyBothOffVersion) })
}

// checkNotifyBothOff is shared with the PostgreSQL twin (enginecompare tag).
func checkNotifyBothOff(t *testing.T, db *sql.DB, rebind func(string) string, migrate func()) {
	t.Helper()
	ctx := context.Background()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, rebind(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const ts = "'2026-12-01 10:00:00'"
	mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
		VALUES (?, ?, ?, 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, nbUser, nbUser, "nb@x.test")
	install := func(client, requested, granted string, send, dot bool) {
		mustExec(`INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global, app_origin)
			VALUES (?, 'C', '["https://c.test/cb"]', NULL, `+ts+`, NULL, NULL, TRUE, ?)`, client, "https://"+client[len(client)-3:]+".test")
		mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, approval_id, approved_at, created_at, updated_at,
			notify_send, notify_dot, notify_send_since, requested_permissions, granted_permissions)
			VALUES (?, ?, 'approved', 'https://c.test', ?, `+ts+`, `+ts+`, `+ts+`, ?, ?, `+ts+`, ?, ?)`,
			nbUser, client, client, send, dot, requested, granted)
	}
	install(nbBothOff, "notifications read", "notifications read", false, false)
	install(nbWithAI, "ai notifications read", "ai notifications read", false, false)
	install(nbDotOnly, "notifications read", "notifications read", false, true)
	install(nbNoPerm, "notifications read", "read", false, false)

	migrate()

	want := map[string]string{nbBothOff: "read", nbWithAI: "ai read", nbDotOnly: "notifications read", nbNoPerm: "read"}
	for client, granted := range want {
		var got string
		if err := db.QueryRowContext(ctx, rebind(`SELECT granted_permissions FROM oauth_app_installs WHERE user_id = ? AND client_id = ?`),
			nbUser, client).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != granted {
			t.Errorf("%s: granted %q, want %q", client, got, granted)
		}
	}
}
