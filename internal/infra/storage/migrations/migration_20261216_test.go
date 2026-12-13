package migrations_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestMigration20261216_KeepsExistingOAuthRows(t *testing.T) {
	db := runUpTo(t, "embedded_apps_schema", "20261216000000")
	checkEmbeddedAppsSchema(t, db, func(q string) string { return q }, func() { runAll(t, db) })
}

// oauthRowDumps lists the pre-migration columns of every OAuth table, so the
// same queries read the rows before and after the migration.
var oauthRowDumps = []string{
	`SELECT id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global FROM oauth_clients ORDER BY id`,
	`SELECT id, user_id, client_id, refresh_token_hash, created_at, last_used_at, expires_at, revoked_at, scope FROM oauth_grants ORDER BY id`,
	`SELECT code_hash, client_id, user_id, redirect_uri, code_challenge, resource, credentials_generation, created_at, expires_at, scope
		FROM oauth_authorization_codes ORDER BY code_hash`,
	`SELECT id, user_id, kind, token_hash, scope, created_at, expires_at, revoked_at, grant_id FROM access_tokens ORDER BY id`,
	`SELECT id, user_id, name, value, created_at, updated_at FROM users_options ORDER BY id`,
}

func checkEmbeddedAppsSchema(t *testing.T, db *sql.DB, rebind func(string) string, migrate func()) {
	t.Helper()
	ctx := context.Background()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, rebind(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	count := func(q string) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	dump := func() [][]string {
		t.Helper()
		var out [][]string
		for _, q := range oauthRowDumps {
			rows, err := db.QueryContext(ctx, q)
			if err != nil {
				t.Fatalf("%s: %v", q, err)
			}
			cols, _ := rows.Columns()
			var lines []string
			for rows.Next() {
				vals := make([]any, len(cols))
				ptrs := make([]any, len(cols))
				for i := range vals {
					ptrs[i] = &vals[i]
				}
				if err := rows.Scan(ptrs...); err != nil {
					t.Fatal(err)
				}
				parts := make([]string, len(vals))
				for i, v := range vals {
					if b, ok := v.([]byte); ok {
						v = string(b)
					}
					parts[i] = fmt.Sprint(v)
				}
				lines = append(lines, strings.Join(parts, "|"))
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			rows.Close()
			if len(lines) == 0 {
				t.Fatalf("no seeded rows for %s", q)
			}
			out = append(out, lines)
		}
		return out
	}

	const (
		ts     = "'2026-12-01 10:00:00'"
		user   = "00000000-0000-4000-8000-000000000001"
		client = "00000000-0000-4000-8000-000000000002"
		grant  = "00000000-0000-4000-8000-000000000003"
		token  = "00000000-0000-4000-8000-000000000004"
		option = "00000000-0000-4000-8000-000000000005"
	)
	mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
		VALUES (?, ?, 'u@x.test', 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, user, user)
	mustExec(`INSERT INTO users_options (id, user_id, name, value, created_at, updated_at) VALUES (?, ?, 'onboarding', 'completed', `+ts+`, `+ts+`)`, option, user)
	mustExec(`INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global)
		VALUES (?, 'Claude', '["https://claude.ai/cb"]', NULL, `+ts+`, `+ts+`, ?, FALSE)`, client, user)
	mustExec(`INSERT INTO oauth_grants (id, user_id, client_id, refresh_token_hash, created_at, last_used_at, expires_at, scope)
		VALUES (?, ?, ?, 'refresh', `+ts+`, `+ts+`, '2027-03-01 10:00:00', 'mcp')`, grant, user, client)
	mustExec(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource, credentials_generation, created_at, expires_at, scope)
		VALUES ('code', ?, ?, 'https://claude.ai/cb', 'challenge', 'https://x.test/mcp', 2, `+ts+`, `+ts+`, 'mcp')`, client, user)
	mustExec(`INSERT INTO access_tokens (id, user_id, kind, token_hash, scope, created_at, last_used_at, expires_at, grant_id)
		VALUES (?, ?, 'oauth', 'token-hash', 'mcp', `+ts+`, `+ts+`, '2026-12-01 11:00:00', ?)`, token, user, grant)

	before := dump()
	migrate()
	if after := dump(); !slices.EqualFunc(before, after, slices.Equal) {
		t.Fatalf("rows changed:\nbefore %v\nafter  %v", before, after)
	}
	if n := count(`SELECT COUNT(*) FROM oauth_clients WHERE app_origin IS NULL`); n != 1 {
		t.Fatalf("clients with no app: %d, want 1", n)
	}
	if n := count(`SELECT COUNT(*) FROM oauth_apps`); n != 0 {
		t.Fatalf("oauth_apps rows: %d, want 0", n)
	}
	if n := count(`SELECT COUNT(*) FROM oauth_authorization_codes WHERE approval_id IS NULL`); n != 1 {
		t.Fatalf("codes with no approval: %d, want 1", n)
	}
	if n := count(`SELECT COUNT(*) FROM oauth_app_installs`); n != 0 {
		t.Fatalf("oauth_app_installs rows: %d, want 0", n)
	}
	checkAppInstallAndCodeShapes(t, db, rebind, user, client)
}

// The install CHECK is two-sided (a NULL inside IN () would pass a one-sided
// one), the launcher text is capped at 40 characters (model.AppLauncherTextMax),
// a notifying approval bounds Send, and a code's approval matches its scope.
func checkAppInstallAndCodeShapes(t *testing.T, db *sql.DB, rebind func(string) string, user, client string) {
	t.Helper()
	ctx := context.Background()
	const (
		ts       = "2026-12-01 10:00:00"
		approval = "00000000-0000-4000-8000-0000000000a1"
	)
	type install struct {
		state                                  string
		origin, access, approvalID, approvedAt any
		notifications                          bool
		launcher                               string
		since                                  any
	}
	put := func(in install) error {
		_, err := db.ExecContext(ctx, rebind(`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, approved_access,
			approved_notifications, approval_id, approved_at, launcher_text, created_at, updated_at, notify_send_since)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			user, client, in.state, in.origin, in.access, in.notifications, in.approvalID, in.approvedAt, in.launcher, ts, ts, in.since)
		if err == nil {
			_, err = db.ExecContext(ctx, rebind(`DELETE FROM oauth_app_installs WHERE user_id = ?`), user)
			if err != nil {
				t.Fatal(err)
			}
			return nil
		}
		return err
	}
	approved := func() install {
		return install{state: "approved", origin: "https://app.test", access: "read", approvalID: approval, approvedAt: ts}
	}
	with := func(f func(*install)) install { in := approved(); f(&in); return in }
	for name, in := range map[string]install{
		"an approval":                       approved(),
		"a notifying approval with a bound": with(func(in *install) { in.notifications, in.since = true, ts }),
		"a launcher text of 40 characters":  with(func(in *install) { in.launcher = strings.Repeat("é", 40) }),
		"an uninstalled mark":               {state: "uninstalled"},
	} {
		if err := put(in); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for name, in := range map[string]install{
		"an approval with no access":             with(func(in *install) { in.access = nil }),
		"an approval with no time":               with(func(in *install) { in.approvedAt = nil }),
		"an approval with no origin":             with(func(in *install) { in.origin = nil }),
		"an approval with an empty origin":       with(func(in *install) { in.origin = "" }),
		"an approval with no approval id":        with(func(in *install) { in.approvalID = nil }),
		"an approval with access mcp":            with(func(in *install) { in.access = "mcp" }),
		"a notifying approval with no bound":     with(func(in *install) { in.notifications = true }),
		"a launcher text of 41 characters":       with(func(in *install) { in.launcher = strings.Repeat("é", 41) }),
		"an uninstalled mark with an origin":     {state: "uninstalled", origin: "https://app.test"},
		"an uninstalled mark with an approval":   {state: "uninstalled", approvalID: approval},
		"an uninstalled mark with notifications": {state: "uninstalled", notifications: true},
		"an uninstalled mark with a text":        {state: "uninstalled", launcher: "3 new"},
		"an unknown state":                       with(func(in *install) { in.state = "pending" }),
	} {
		if err := put(in); err == nil {
			t.Fatalf("%s was stored", name)
		}
	}

	code := func(hash, scope string, approvalID any) error {
		_, err := db.ExecContext(ctx, rebind(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource,
			credentials_generation, created_at, expires_at, scope, approval_id) VALUES (?, ?, ?, 'https://app.test', 'c', 'https://x.test/mcp', 1, ?, ?, ?, ?)`),
			hash, client, user, ts, ts, scope, approvalID)
		return err
	}
	for i, c := range []struct {
		scope    string
		approval any
		ok       bool
	}{
		{"mcp", nil, true}, {"read", nil, true}, {"write", nil, false},
		{"read", approval, true}, {"write", approval, true}, {"mcp", approval, false},
	} {
		err := code(fmt.Sprintf("shape-%d", i), c.scope, c.approval)
		if (err == nil) != c.ok {
			t.Fatalf("code scope %s approval %v: err %v, want ok=%v", c.scope, c.approval, err, c.ok)
		}
	}
}
