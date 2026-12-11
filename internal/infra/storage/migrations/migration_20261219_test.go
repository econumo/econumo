package migrations_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
)

const appNotifySwitchesVersion = "20261219000000"

func TestMigration20261219_SwitchesOnAndStoredPermissionOff(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.New().Open(ctx, "file:app_notify_switches?mode=memory&cache=shared")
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
	run(appNotifySwitchesVersion)
	checkAppNotifySwitches(t, db, func(q string) string { return q }, func() { run("") })
}

// Shared by both engines. Seeds, at the schema right before the migration, two
// users, one app, an approved install that holds the notifications permission
// with a live grant, token, code and an app notification with a delivery, an
// approved install without the permission and an uninstalled mark; then proves
// the migration turns the permission off, adds both switches on, and touches
// nothing else (the approval id, approved access, updated_at, grants, tokens,
// codes, the notification and its delivery).
func checkAppNotifySwitches(t *testing.T, db *sql.DB, rebind func(string) string, migrateUp func()) {
	t.Helper()
	ctx := context.Background()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, rebind(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	text := func(q string, args ...any) string {
		t.Helper()
		var s string
		if err := db.QueryRowContext(ctx, rebind(q), args...).Scan(&s); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return s
	}
	const (
		ts       = "'2026-12-01 10:00:00'"
		u1       = "00000000-0000-4000-8000-000000000001"
		u2       = "00000000-0000-4000-8000-000000000002"
		u3       = "00000000-0000-4000-8000-000000000003"
		client   = "00000000-0000-4000-8000-000000000010"
		grant    = "00000000-0000-4000-8000-000000000020"
		token    = "00000000-0000-4000-8000-000000000030"
		appr1    = "00000000-0000-4000-8000-000000000041"
		appr2    = "00000000-0000-4000-8000-000000000042"
		notif    = "00000000-0000-4000-8000-000000000050"
		manifest = `{"name":"App","notifications":true}`
	)
	for i, u := range []string{u1, u2, u3} {
		mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
			VALUES (?, ?, ?, 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, u, u, string(rune('a'+i))+"@x.test")
	}
	mustExec(`INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global, app_origin, app_manifest)
		VALUES (?, 'App', '["https://app.test/cb"]', NULL, `+ts+`, `+ts+`, NULL, TRUE, 'https://app.test', ?)`, client, manifest)
	mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, approved_access, approved_notifications, approval_id, approved_at, launcher_text, created_at, updated_at)
		VALUES (?, ?, 'approved', 'https://app.test', 'read', TRUE, ?, `+ts+`, 'hello', `+ts+`, `+ts+`)`, u1, client, appr1)
	mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, approved_access, approved_notifications, approval_id, approved_at, launcher_text, created_at, updated_at)
		VALUES (?, ?, 'approved', 'https://app.test', 'write', FALSE, ?, `+ts+`, '', `+ts+`, `+ts+`)`, u2, client, appr2)
	mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, launcher_text, created_at, updated_at)
		VALUES (?, ?, 'uninstalled', '', `+ts+`, `+ts+`)`, u3, client)
	mustExec(`INSERT INTO oauth_grants (id, user_id, client_id, refresh_token_hash, created_at, last_used_at, expires_at, scope)
		VALUES (?, ?, ?, 'refresh', `+ts+`, `+ts+`, '2027-03-01 10:00:00', 'read')`, grant, u1, client)
	mustExec(`INSERT INTO access_tokens (id, user_id, kind, token_hash, scope, created_at, last_used_at, expires_at, grant_id)
		VALUES (?, ?, 'oauth', 'token-hash', 'read', `+ts+`, `+ts+`, '2026-12-01 11:00:00', ?)`, token, u1, grant)
	mustExec(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource, credentials_generation, created_at, expires_at, scope, approval_id)
		VALUES ('code', ?, ?, 'https://app.test', 'challenge', 'https://x.test/mcp', 2, `+ts+`, `+ts+`, 'read', ?)`, client, u1, appr1)
	mustExec(`INSERT INTO notifications (id, user_id, kind, state, first_seen_at, activated_at, updated_at, client_id, approval_id, app_notification_id, app_text, app_path, expires_at)
		VALUES (?, ?, 'app', 'active', `+ts+`, `+ts+`, `+ts+`, ?, ?, 'k1', 'Hello', NULL, '2026-12-08 10:00:00')`, notif, u1, client, appr1)
	mustExec(`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, next_attempt_at)
		VALUES (?, '00000000-0000-4000-8000-000000000060', 'telegram', 'pending', `+ts+`)`, notif)

	migrateUp()

	want := map[string]string{
		u1: "approved|0|1|1|none|" + appr1 + "|hello|read|2026-12-01 10:00:00",
		u2: "approved|0|1|1|none|" + appr2 + "||write|2026-12-01 10:00:00",
		u3: "uninstalled|0|1|1|none|||-|2026-12-01 10:00:00",
	}
	for u, w := range want {
		got := text(`SELECT state || '|' || CAST(CASE WHEN approved_notifications THEN 1 ELSE 0 END AS TEXT) || '|' ||
			CAST(CASE WHEN notify_send THEN 1 ELSE 0 END AS TEXT) || '|' || CAST(CASE WHEN notify_dot THEN 1 ELSE 0 END AS TEXT) || '|' ||
			CASE WHEN notify_send_since IS NULL THEN 'none' ELSE 'set' END || '|' ||
			COALESCE(CAST(approval_id AS TEXT), '') || '|' || launcher_text || '|' || COALESCE(approved_access, '-') || '|' ||
			CAST(updated_at AS TEXT) FROM oauth_app_installs WHERE user_id = ?`, u)
		if got != w {
			t.Errorf("install of %s = %q, want %q", u, got, w)
		}
	}
	// The client-leading index exists: creating it again must fail.
	if _, err := db.ExecContext(ctx, `CREATE INDEX notifications_app_client_idx ON notifications (client_id, user_id) WHERE kind = 'app'`); err == nil {
		t.Error("notifications_app_client_idx was not created by the migration")
	}
	for name, q := range map[string]string{
		"grant":        `SELECT COUNT(*) FROM oauth_grants WHERE id = '` + grant + `' AND revoked_at IS NULL`,
		"token":        `SELECT COUNT(*) FROM access_tokens WHERE id = '` + token + `'`,
		"code":         `SELECT COUNT(*) FROM oauth_authorization_codes WHERE approval_id = '` + appr1 + `'`,
		"notification": `SELECT COUNT(*) FROM notifications WHERE id = '` + notif + `' AND approval_id = '` + appr1 + `'`,
		"manifest":     `SELECT COUNT(*) FROM oauth_clients WHERE app_manifest = '` + manifest + `'`,
		"delivery":     `SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = '` + notif + `' AND status = 'pending'`,
	} {
		if got := text(`SELECT CAST((` + q + `) AS TEXT)`); got != "1" {
			t.Errorf("%s rows after the migration = %s, want 1", name, got)
		}
	}
}
