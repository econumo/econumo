package migrations_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestMigration20261210_KeepsExistingOAuthRows(t *testing.T) {
	db := runUpTo(t, "embedded_apps_schema", "20261210000000")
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
	if n := count(`SELECT COUNT(*) FROM oauth_clients WHERE app_origin IS NULL AND app_manifest IS NULL AND app_logo IS NULL
		AND app_logo_type IS NULL AND app_manifest_fetched_at IS NULL AND app_manifest_checked_at IS NULL`); n != 1 {
		t.Fatalf("clients with no app: %d, want 1", n)
	}
	if n := count(`SELECT COUNT(*) FROM oauth_authorization_codes WHERE approval_id IS NULL`); n != 1 {
		t.Fatalf("codes with no approval: %d, want 1", n)
	}
	if n := count(`SELECT COUNT(*) FROM oauth_app_installs`); n != 0 {
		t.Fatalf("oauth_app_installs rows: %d, want 0", n)
	}
}
