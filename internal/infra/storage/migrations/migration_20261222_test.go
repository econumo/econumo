package migrations_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
	"github.com/econumo/econumo/internal/model"
)

const appPermissionsVersion = "20261222000000"

const (
	apUser1     = "00000000-0000-4000-8000-0000000002a1"
	apUser2     = "00000000-0000-4000-8000-0000000002a2"
	apNotes     = "00000000-0000-4000-8000-0000000002b1"
	apReader    = "00000000-0000-4000-8000-0000000002b2"
	apPlain     = "00000000-0000-4000-8000-0000000002b3"
	apApproval  = "00000000-0000-4000-8000-0000000002c1"
	apGrant     = "00000000-0000-4000-8000-0000000002d1"
	apPlainGr   = "00000000-0000-4000-8000-0000000002d2"
	apToken     = "00000000-0000-4000-8000-0000000002e1"
	apPlainTok  = "00000000-0000-4000-8000-0000000002e2"
	apNotice    = "00000000-0000-4000-8000-0000000002f1"
	apDest      = "00000000-0000-4000-8000-0000000002f2"
	apApproval2 = "00000000-0000-4000-8000-0000000002c2"
	apAppMcpGr  = "00000000-0000-4000-8000-0000000002d3"
	apAppMcpTok = "00000000-0000-4000-8000-0000000002e3"
)

func TestMigration20261222_ResetsApprovalsAndRewritesManifests(t *testing.T) {
	ctx := context.Background()
	// Opened like production (foreign keys ON): the composite foreign key to
	// the rebuilt install table is checked, and a migration that left rows
	// behind would fail its foreign_key_check.
	db, err := sqlite.New().Open(ctx, "file:app_permissions?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var before []migrate.Migration
	for _, f := range migrations.SQLite() {
		if f.Version < appPermissionsVersion {
			before = append(before, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
		}
	}
	if err := migrate.Run(ctx, db, before, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatal(err)
	}
	checkAppPermissions(t, db, func(q string) string { return q }, func() { runThrough(t, db, appPermissionsVersion) })

	var fk int
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys after the migration = %d, err %v", fk, err)
	}
	var leftovers int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE name LIKE '%_new' OR sql LIKE '%_new %'`).Scan(&leftovers); err != nil || leftovers != 0 {
		t.Fatalf("a rebuild table left in the schema: %d, err %v", leftovers, err)
	}
	got := indexDefinitions(t, db, `SELECT sql FROM sqlite_master
		WHERE type = 'index' AND tbl_name IN ('oauth_app_installs', 'oauth_apps') AND sql IS NOT NULL ORDER BY name`)
	want := []string{"CREATE INDEX IDX_oauth_app_installs_client_state_user ON oauth_app_installs (client_id, state, user_id)"}
	if !slices.Equal(got, want) {
		t.Fatalf("indexes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// checkAppPermissions is shared with the PostgreSQL twin (enginecompare tag):
// it seeds the 20261218 schema, migrates, and checks the reset, the rewritten
// manifests, the revocations and the new constraints.
func checkAppPermissions(t *testing.T, db *sql.DB, rebind func(string) string, migrate func()) {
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

	const ts = "'2026-12-01 10:00:00'"
	for _, u := range []string{apUser1, apUser2} {
		mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
			VALUES (?, ?, ?, 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, u, u, u+"@x.test")
	}
	client := func(id string, origin any) {
		mustExec(`INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global, app_origin)
			VALUES (?, 'C', '["https://c.test/cb"]', NULL, `+ts+`, NULL, NULL, TRUE, ?)`, id, origin)
	}
	client(apNotes, "https://notes.test")
	client(apReader, "https://read.test")
	client(apPlain, nil)
	mustExec(`INSERT INTO oauth_apps (client_id, name, manifest, fetched_at, preinstall_origin, preinstall_access,
		preinstall_notifications_requested, preinstall_notifications_granted, preinstalled_at)
		VALUES (?, 'N', '{"version":1,"name":"N","access":"write","page":"/","notifications":true}', `+ts+`, 'https://notes.test', 'write', TRUE, TRUE, `+ts+`)`, apNotes)
	mustExec(`INSERT INTO oauth_apps (client_id, name, manifest, fetched_at)
		VALUES (?, 'R', '{"version":1,"name":"R","access":"read","page":"/"}', `+ts+`)`, apReader)
	mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, approved_access, approved_notifications,
		approval_id, approved_at, launcher_text, created_at, updated_at, notify_send, notify_dot, notify_send_since)
		VALUES (?, ?, 'approved', 'https://notes.test', 'write', TRUE, ?, `+ts+`, '3 new', `+ts+`, `+ts+`, FALSE, FALSE, `+ts+`)`,
		apUser1, apNotes, apApproval)
	// Kept marks with switches off and a bound: the migration leaves them as they were.
	mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, created_at, updated_at, notify_send, notify_dot, notify_send_since)
		VALUES (?, ?, 'uninstalled', `+ts+`, `+ts+`, FALSE, FALSE, `+ts+`)`, apUser2, apNotes)
	mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, created_at, updated_at, notify_send, notify_dot, notify_send_since)
		VALUES (?, ?, 'consent_required', `+ts+`, `+ts+`, FALSE, TRUE, `+ts+`)`, apUser2, apReader)
	grant := func(id, clientID, scope string) {
		mustExec(`INSERT INTO oauth_grants (id, user_id, client_id, refresh_token_hash, created_at, last_used_at, expires_at, scope)
			VALUES (?, ?, ?, ?, `+ts+`, `+ts+`, '2099-01-01 00:00:00', ?)`, id, apUser1, clientID, "refresh-"+id, scope)
	}
	grant(apGrant, apNotes, "write")
	grant(apPlainGr, apPlain, "mcp")
	// An MCP connection through the redirect flow of a client that also has an app URL.
	grant(apAppMcpGr, apNotes, "mcp")
	token := func(id, grantID, scope string) {
		mustExec(`INSERT INTO access_tokens (id, user_id, kind, token_hash, scope, created_at, last_used_at, expires_at, grant_id)
			VALUES (?, ?, 'oauth', ?, ?, `+ts+`, `+ts+`, '2099-01-01 00:00:00', ?)`, id, apUser1, "hash-"+id, scope, grantID)
	}
	token(apToken, apGrant, "write")
	token(apPlainTok, apPlainGr, "mcp")
	token(apAppMcpTok, apAppMcpGr, "mcp")
	mustExec(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource,
		credentials_generation, created_at, expires_at, scope, approval_id)
		VALUES ('app-code', ?, ?, 'https://notes.test', 'c', 'https://x.test/mcp', 1, `+ts+`, '2099-01-01 00:00:00', 'write', ?)`,
		apNotes, apUser1, apApproval)
	mustExec(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource,
		credentials_generation, created_at, expires_at, scope)
		VALUES ('plain-code', ?, ?, 'https://c.test/cb', 'c', 'https://x.test/mcp', 1, `+ts+`, '2099-01-01 00:00:00', 'mcp')`,
		apPlain, apUser1)
	mustExec(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource,
		credentials_generation, created_at, expires_at, scope)
		VALUES ('app-mcp-code', ?, ?, 'https://c.test/cb', 'c', 'https://x.test/mcp', 1, `+ts+`, '2099-01-01 00:00:00', 'mcp')`,
		apNotes, apUser1)
	notice := func(id, approval string) {
		mustExec(`INSERT INTO notifications (id, user_id, kind, state, first_seen_at, activated_at, updated_at, expires_at,
			client_id, approval_id, app_notification_id, app_text)
			VALUES (?, ?, 'app', 'active', `+ts+`, `+ts+`, `+ts+`, '2099-01-01 00:00:00', ?, ?, 'n1', 'Rent is due')`,
			id, apUser1, apNotes, approval)
	}
	notice(apNotice, apApproval)
	mustExec(`INSERT INTO notification_destinations (id, user_id, provider, address, connected_at)
		VALUES (?, ?, 'telegram', '1001', `+ts+`)`, apDest, apUser1)
	mustExec(`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, next_attempt_at)
		VALUES (?, ?, 'telegram', 'pending', `+ts+`)`, apNotice, apDest)

	migrate()

	if n := count(`SELECT COUNT(*) FROM oauth_app_installs WHERE user_id = ? AND client_id = ? AND state = 'consent_required'
		AND approved_origin IS NULL AND requested_permissions IS NULL AND granted_permissions IS NULL AND approval_id IS NULL
		AND approved_at IS NULL AND launcher_text = '' AND notify_send = TRUE AND notify_dot = TRUE AND notify_send_since IS NULL
		AND approved_by_operator = FALSE`, apUser1, apNotes); n != 1 {
		t.Fatal("the approved install was not reset to consent_required")
	}
	if n := count(`SELECT COUNT(*) FROM oauth_app_installs WHERE user_id = ? AND client_id = ? AND state = 'uninstalled'
		AND updated_at = `+ts+` AND notify_send = FALSE AND notify_dot = FALSE AND notify_send_since = `+ts, apUser2, apNotes); n != 1 {
		t.Fatal("the uninstalled mark changed")
	}
	if n := count(`SELECT COUNT(*) FROM oauth_app_installs WHERE user_id = ? AND client_id = ? AND state = 'consent_required'
		AND updated_at = `+ts+` AND notify_send = FALSE AND notify_dot = TRUE AND notify_send_since = `+ts, apUser2, apReader); n != 1 {
		t.Fatal("the mark needing consent changed")
	}
	if n := count(`SELECT COUNT(*) FROM oauth_apps WHERE preinstall_origin IS NULL AND preinstall_requested IS NULL
		AND preinstall_granted IS NULL AND preinstalled_at IS NULL`); n != 2 {
		t.Fatalf("apps without a preinstall: %d, want 2", n)
	}
	// The order is read from the stored JSON itself: ParseAppManifest reorders.
	manifest := func(id string) (model.AppManifest, []string) {
		t.Helper()
		var raw string
		if err := db.QueryRowContext(ctx, rebind(`SELECT manifest FROM oauth_apps WHERE client_id = ?`), id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, `"access"`) || strings.Contains(raw, `"notifications":`) || strings.Contains(raw, `"notifications": `) {
			t.Fatalf("old fields left in %s", raw)
		}
		var stored struct {
			Permissions []string `json:"permissions"`
		}
		if err := json.Unmarshal([]byte(raw), &stored); err != nil {
			t.Fatalf("stored manifest %s: %v", raw, err)
		}
		m, err := model.ParseAppManifest([]byte(raw))
		if err != nil {
			t.Fatalf("stored manifest %s: %v", raw, err)
		}
		return m, stored.Permissions
	}
	if m, raw := manifest(apNotes); !slices.Equal(raw, []string{"read", "write", "import", "notifications"}) || m.Name != "N" {
		t.Fatalf("access write with notifications became %v (%+v)", raw, m)
	}
	if _, raw := manifest(apReader); !slices.Equal(raw, []string{"read"}) {
		t.Fatalf("access read became %v", raw)
	}
	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM oauth_grants WHERE id = '` + apGrant + `' AND revoked_at IS NOT NULL`:  1,
		`SELECT COUNT(*) FROM access_tokens WHERE id = '` + apToken + `' AND revoked_at IS NOT NULL`: 1,
		`SELECT COUNT(*) FROM oauth_authorization_codes WHERE code_hash = 'app-code'`:                0,
		`SELECT COUNT(*) FROM oauth_grants WHERE id = '` + apPlainGr + `' AND revoked_at IS NULL`:    1,
		`SELECT COUNT(*) FROM access_tokens WHERE id = '` + apPlainTok + `' AND revoked_at IS NULL`:  1,
		`SELECT COUNT(*) FROM oauth_authorization_codes WHERE code_hash = 'plain-code'`:              1,
		`SELECT COUNT(*) FROM oauth_grants WHERE id = '` + apAppMcpGr + `' AND revoked_at IS NULL`:   1,
		`SELECT COUNT(*) FROM access_tokens WHERE id = '` + apAppMcpTok + `' AND revoked_at IS NULL`: 1,
		`SELECT COUNT(*) FROM oauth_authorization_codes WHERE code_hash = 'app-mcp-code'`:            1,
		`SELECT COUNT(*) FROM notifications WHERE kind = 'app'`:                                      0,
		`SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = '` + apNotice + `'`:    0,
		`SELECT COUNT(*) FROM notification_destinations WHERE id = '` + apDest + `'`:                 1,
	} {
		if n := count(q); n != want {
			t.Errorf("%s = %d, want %d", q, n, want)
		}
	}

	type install struct {
		state                            string
		origin, requested, granted, appr any
		at, since                        any
		launcher                         string
		byOperator                       bool
	}
	put := func(in install) error {
		err := exec(`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, requested_permissions, granted_permissions,
			approval_id, approved_at, launcher_text, created_at, updated_at, notify_send_since, approved_by_operator)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, `+ts+`, `+ts+`, ?, ?)`,
			apUser1, apReader, in.state, in.origin, in.requested, in.granted, in.appr, in.at, in.launcher, in.since, in.byOperator)
		if err == nil {
			mustExec(`DELETE FROM oauth_app_installs WHERE user_id = ? AND client_id = ?`, apUser1, apReader)
		}
		return err
	}
	const at = "2026-12-01 10:00:00"
	approved := func() install {
		return install{state: "approved", origin: "https://read.test", requested: "notifications read", granted: "read",
			appr: apApproval2, at: at}
	}
	with := func(f func(*install)) install { in := approved(); f(&in); return in }
	for name, in := range map[string]install{
		"an approval withholding notifications": approved(),
		"a notifying approval with a bound":     with(func(in *install) { in.granted, in.since = "notifications read", at }),
		"an operator approval":                  with(func(in *install) { in.byOperator = true }),
		"an uninstalled mark":                   {state: "uninstalled"},
		"a mark needing consent":                {state: "consent_required"},
	} {
		if err := put(in); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for name, in := range map[string]install{
		"an approval with no requested set":           with(func(in *install) { in.requested = nil }),
		"an approval with an empty requested set":     with(func(in *install) { in.requested = "" }),
		"an approval with no granted set":             with(func(in *install) { in.granted = nil }),
		"an approval with an empty granted set":       with(func(in *install) { in.granted = "" }),
		"an approval with no origin":                  with(func(in *install) { in.origin = nil }),
		"an approval with no approval id":             with(func(in *install) { in.appr = nil }),
		"an approval with no time":                    with(func(in *install) { in.at = nil }),
		"a notifying approval with no bound":          with(func(in *install) { in.granted = "notifications read" }),
		"a mark needing consent with a requested set": {state: "consent_required", requested: "read"},
		"a mark needing consent with a granted set":   {state: "consent_required", granted: "read"},
		"an uninstalled mark with an approval":        {state: "uninstalled", appr: apApproval2},
		"an uninstalled mark by the operator":         {state: "uninstalled", byOperator: true},
		"a mark needing consent with a text":          {state: "consent_required", launcher: "3 new"},
	} {
		if err := put(in); err == nil {
			t.Fatalf("%s was stored", name)
		}
	}

	preinstall := func(origin, requested, granted, at any) error {
		err := exec(`UPDATE oauth_apps SET preinstall_origin = ?, preinstall_requested = ?, preinstall_granted = ?, preinstalled_at = ?
			WHERE client_id = ?`, origin, requested, granted, at, apReader)
		if err == nil {
			mustExec(`UPDATE oauth_apps SET preinstall_origin = NULL, preinstall_requested = NULL, preinstall_granted = NULL,
				preinstalled_at = NULL WHERE client_id = ?`, apReader)
		}
		return err
	}
	if err := preinstall("https://read.test", "notifications read", "read", at); err != nil {
		t.Fatalf("a preinstall: %v", err)
	}
	for name, args := range map[string][4]any{
		"no granted set":      {"https://read.test", "read", nil, at},
		"an empty granted":    {"https://read.test", "read", "", at},
		"no requested set":    {"https://read.test", nil, "read", at},
		"no time":             {"https://read.test", "read", "read", nil},
		"sets with no origin": {nil, "read", "read", nil},
	} {
		if err := preinstall(args[0], args[1], args[2], args[3]); err == nil {
			t.Fatalf("preinstall with %s was stored", name)
		}
	}

	// The composite foreign key from app notifications to their install still
	// holds after the rebuild: removing the install removes its notifications.
	mustExec(`UPDATE oauth_app_installs SET state = 'approved', approved_origin = 'https://notes.test', requested_permissions = 'notifications read',
		granted_permissions = 'notifications read', approval_id = ?, approved_at = `+ts+`, notify_send_since = `+ts+`
		WHERE user_id = ? AND client_id = ?`, apApproval2, apUser1, apNotes)
	notice(apNotice, apApproval2)
	if err := exec(`INSERT INTO notifications (id, user_id, kind, state, first_seen_at, activated_at, updated_at, expires_at,
		client_id, approval_id, app_notification_id, app_text)
		VALUES ('00000000-0000-4000-8000-0000000002f9', ?, 'app', 'active', `+ts+`, `+ts+`, `+ts+`, '2099-01-01 00:00:00', ?, ?, 'n2', 'x')`,
		apUser1, apReader, apApproval2); err == nil {
		t.Fatal("an app notification without an install was stored")
	}
	mustExec(`DELETE FROM oauth_app_installs WHERE user_id = ? AND client_id = ?`, apUser1, apNotes)
	if n := count(`SELECT COUNT(*) FROM notifications WHERE id = ?`, apNotice); n != 0 {
		t.Fatal("deleting the install left its notification")
	}
}
