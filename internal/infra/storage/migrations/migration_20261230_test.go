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

const appMCPVersion = "20261230000000"

const (
	amUser      = "00000000-0000-4000-8000-0000000007a1"
	amAssistant = "00000000-0000-4000-8000-0000000007b1"
	amApp       = "00000000-0000-4000-8000-0000000007b2"
	amApproval  = "00000000-0000-4000-8000-0000000007c1"
	amLive      = "00000000-0000-4000-8000-0000000007d1"
	amRevoked   = "00000000-0000-4000-8000-0000000007d2"
	amAppGrant  = "00000000-0000-4000-8000-0000000007d3"
	amProbe     = "00000000-0000-4000-8000-0000000007d4"
)

func TestMigration20261230_StoresTheAppAGrantIsFor(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.New().Open(ctx, "file:app_mcp?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var before []migrate.Migration
	for _, f := range migrations.SQLite() {
		if f.Version < appMCPVersion {
			before = append(before, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
		}
	}
	if err := migrate.Run(ctx, db, before, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatal(err)
	}
	checkAppMCPGrants(t, db, func(q string) string { return q }, func() {
		runThrough(t, db, appMCPVersion)
		checkRebuiltOAuthTables(t, db)
	})
}

// checkRebuiltOAuthTables checks what only a SQLite rebuild can lose.
func checkRebuiltOAuthTables(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	var fk int
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys after the migration = %d, err %v", fk, err)
	}
	for q, what := range map[string]string{
		`SELECT COUNT(*) FROM pragma_foreign_key_check`:                                    "dangling foreign keys",
		`SELECT COUNT(*) FROM sqlite_master WHERE name LIKE '%_new' OR sql LIKE '%_new %'`: "rebuild tables left in the schema",
	} {
		var n int
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d, err %v", what, n, err)
		}
	}
	for table, want := range map[string][]string{
		"oauth_authorization_codes":  {"client_id -> oauth_clients.id CASCADE", "resource_client_id -> oauth_clients.id CASCADE", "user_id -> users.id CASCADE"},
		"oauth_grants":               {"client_id -> oauth_clients.id CASCADE", "resource_client_id -> oauth_clients.id CASCADE", "user_id -> users.id CASCADE"},
		"oauth_refresh_tokens_spent": {"grant_id -> oauth_grants.id CASCADE"},
	} {
		got := indexNames(t, db, `SELECT "from" || ' -> ' || "table" || '.' || "to" || ' ' || on_delete
			FROM pragma_foreign_key_list('`+table+`') ORDER BY "from"`)
		if !slices.Equal(got, want) {
			t.Errorf("foreign keys of %s: %v, want %v", table, got, want)
		}
	}
	got := indexDefinitions(t, db, `SELECT sql FROM sqlite_master
		WHERE type = 'index' AND tbl_name IN ('oauth_authorization_codes', 'oauth_grants') AND sql IS NOT NULL ORDER BY name`)
	want := []string{
		"CREATE INDEX IDX_oauth_codes_client_user ON oauth_authorization_codes (client_id, user_id)",
		"CREATE INDEX IDX_oauth_codes_expires_at ON oauth_authorization_codes (expires_at)",
		"CREATE INDEX IDX_oauth_codes_resource_client ON oauth_authorization_codes (resource_client_id, user_id)",
		"CREATE INDEX IDX_oauth_codes_user_id ON oauth_authorization_codes (user_id)",
		"CREATE INDEX IDX_oauth_grants_client ON oauth_grants (client_id, revoked_at, created_at, id)",
		"CREATE INDEX IDX_oauth_grants_resource_client ON oauth_grants (resource_client_id, revoked_at)",
		"CREATE INDEX IDX_oauth_grants_user_id ON oauth_grants (user_id)",
		"CREATE UNIQUE INDEX UNIQ_oauth_grants_refresh ON oauth_grants (refresh_token_hash)",
	}
	if !slices.Equal(got, want) {
		t.Errorf("indexes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// checkAppMCPGrants is shared with the PostgreSQL twin (enginecompare tag): it
// seeds the 20261229 schema, migrates, and checks that every stored value
// survived, the new constraints and the cascades.
func checkAppMCPGrants(t *testing.T, db *sql.DB, rebind func(string) string, migrate func()) {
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
	// Every column the tables had before the migration.
	dump := func() string {
		t.Helper()
		var out strings.Builder
		for _, q := range []string{
			`SELECT id, user_id, client_id, refresh_token_hash, prev_refresh_token_hash, rotated_at, created_at, last_used_at, expires_at, revoked_at, scope, approval_id FROM oauth_grants ORDER BY id`,
			`SELECT code_hash, client_id, user_id, redirect_uri, code_challenge, resource, credentials_generation, created_at, expires_at, scope, approval_id FROM oauth_authorization_codes ORDER BY code_hash`,
			`SELECT token_hash, grant_id, spent_at FROM oauth_refresh_tokens_spent ORDER BY token_hash`,
		} {
			rows, err := db.QueryContext(ctx, q)
			if err != nil {
				t.Fatalf("%s: %v", q, err)
			}
			cols, err := rows.Columns()
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				vals := make([]sql.NullString, len(cols))
				ptrs := make([]any, len(cols))
				for i := range vals {
					ptrs[i] = &vals[i]
				}
				if err := rows.Scan(ptrs...); err != nil {
					t.Fatal(err)
				}
				for i, v := range vals {
					fmt.Fprintf(&out, "%s=%q/%v ", cols[i], v.String, v.Valid)
				}
				out.WriteString("\n")
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			rows.Close()
		}
		return out.String()
	}

	const ts = "'2026-12-20 10:00:00'"
	mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
		VALUES (?, ?, 'am@x.test', 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, amUser, amUser)
	client := func(id string, origin any) {
		mustExec(`INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global, app_origin)
			VALUES (?, 'C', '["https://c.test/cb"]', NULL, `+ts+`, NULL, NULL, TRUE, ?)`, id, origin)
	}
	client(amAssistant, nil)
	client(amApp, "https://checklists.test")
	grant := func(id, clientID, scope string, revoked, approval any) {
		mustExec(`INSERT INTO oauth_grants (id, user_id, client_id, refresh_token_hash, prev_refresh_token_hash, rotated_at, created_at,
			last_used_at, expires_at, revoked_at, scope, approval_id)
			VALUES (?, ?, ?, ?, ?, '2026-12-21 11:00:00', `+ts+`, '2026-12-21 12:00:00', '2027-03-20 10:00:00', ?, ?, ?)`,
			id, amUser, clientID, "refresh-"+id, "prev-"+id, revoked, scope, approval)
	}
	grant(amLive, amAssistant, "mcp", nil, nil)
	grant(amRevoked, amAssistant, "read", "2026-12-21 13:00:00", nil)
	grant(amAppGrant, amApp, "app", nil, amApproval)
	for _, hash := range []string{"spent-1", "spent-2"} {
		mustExec(`INSERT INTO oauth_refresh_tokens_spent (token_hash, grant_id, spent_at) VALUES (?, ?, `+ts+`)`, hash, amLive)
	}
	oldCode := func(hash, clientID, scope string, approval any) {
		mustExec(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource,
			credentials_generation, created_at, expires_at, scope, approval_id)
			VALUES (?, ?, ?, 'https://c.test/cb', 'challenge', 'https://x.test/mcp', 7, `+ts+`, '2099-01-01 00:00:00', ?, ?)`,
			hash, clientID, amUser, scope, approval)
	}
	oldCode("mcp-code", amAssistant, "mcp", nil)
	oldCode("app-code", amApp, "app", amApproval)
	before := dump()

	migrate()

	if after := dump(); after != before {
		t.Errorf("rows changed by the migration:\n%s\nwant:\n%s", after, before)
	}
	if n := count(`SELECT COUNT(*) FROM oauth_grants WHERE resource = '' AND resource_client_id IS NULL AND resource_approval_id IS NULL`); n != 3 {
		t.Errorf("%d grants are for Econumo's own /mcp, want 3", n)
	}
	if n := count(`SELECT COUNT(*) FROM oauth_authorization_codes WHERE resource_client_id IS NULL AND resource_approval_id IS NULL`); n != 2 {
		t.Errorf("%d codes name no app, want 2", n)
	}

	const appMCP = "https://checklists.test/mcp"
	insertCode := func(scope string, approval any, resource string, resourceClient, resourceApproval any) error {
		return exec(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource,
			credentials_generation, created_at, expires_at, scope, approval_id, resource_client_id, resource_approval_id)
			VALUES ('probe', ?, ?, 'https://c.test/cb', 'c', ?, 1, `+ts+`, '2099-01-01 00:00:00', ?, ?, ?, ?)`,
			amAssistant, amUser, resource, scope, approval, resourceClient, resourceApproval)
	}
	insertGrant := func(scope string, approval any, resource string, resourceClient, resourceApproval any) error {
		return exec(`INSERT INTO oauth_grants (id, user_id, client_id, refresh_token_hash, created_at, last_used_at, expires_at, scope,
			approval_id, resource, resource_client_id, resource_approval_id)
			VALUES (?, ?, ?, 'probe', `+ts+`, `+ts+`, '2099-01-01 00:00:00', ?, ?, ?, ?, ?)`,
			amProbe, amUser, amAssistant, scope, approval, resource, resourceClient, resourceApproval)
	}
	dropProbes := func() {
		mustExec(`DELETE FROM oauth_authorization_codes WHERE code_hash = 'probe'`)
		mustExec(`DELETE FROM oauth_grants WHERE id = ?`, amProbe)
	}
	for _, c := range []struct {
		name                             string
		scope                            string
		approval                         any
		resource                         string
		resourceClient, resourceApproval any
		ok                               bool
	}{
		{"mcp", "mcp", nil, "", nil, nil, true},
		{"read with a resource", "read", nil, "https://x.test/mcp", nil, nil, true},
		{"app", "app", amApproval, "", nil, nil, true},
		{"app_mcp", "app_mcp", nil, appMCP, amApp, amApproval, true},
		{"mcp with an approval", "mcp", amApproval, "", nil, nil, false},
		{"mcp with a resource client", "mcp", nil, appMCP, amApp, nil, false},
		{"read with a resource approval", "read", nil, appMCP, nil, amApproval, false},
		{"app without an approval", "app", nil, "", nil, nil, false},
		{"app with a resource client", "app", amApproval, appMCP, amApp, nil, false},
		{"app with a resource approval", "app", amApproval, appMCP, nil, amApproval, false},
		{"app_mcp with an approval", "app_mcp", amApproval, appMCP, amApp, amApproval, false},
		{"app_mcp without a resource", "app_mcp", nil, "", amApp, amApproval, false},
		{"app_mcp without a resource client", "app_mcp", nil, appMCP, nil, amApproval, false},
		{"app_mcp without a resource approval", "app_mcp", nil, appMCP, amApp, nil, false},
		{"another scope", "write", nil, "", nil, nil, false},
	} {
		for kind, insert := range map[string]func(string, any, string, any, any) error{"code": insertCode, "grant": insertGrant} {
			err := insert(c.scope, c.approval, c.resource, c.resourceClient, c.resourceApproval)
			if (err == nil) != c.ok {
				t.Errorf("%s %s: stored = %v, want %v (%v)", c.name, kind, err == nil, c.ok, err)
			}
			dropProbes()
		}
	}

	for kind, insert := range map[string]func(string, any, string, any, any) error{"code": insertCode, "grant": insertGrant} {
		if err := insert("app_mcp", nil, appMCP, amApp, amApproval); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
	}
	mustExec(`DELETE FROM oauth_clients WHERE id = ?`, amApp)
	if n := count(`SELECT COUNT(*) FROM oauth_authorization_codes WHERE code_hash = 'probe'`) + count(`SELECT COUNT(*) FROM oauth_grants WHERE id = ?`, amProbe); n != 0 {
		t.Errorf("%d of the assistant's code and grant outlived the app", n)
	}
	if n := count(`SELECT COUNT(*) FROM oauth_refresh_tokens_spent WHERE grant_id = ?`, amLive); n != 2 {
		t.Errorf("%d spent hashes of the assistant's own grant, want 2", n)
	}
	mustExec(`DELETE FROM oauth_clients WHERE id = ?`, amAssistant)
	if n := count(`SELECT COUNT(*) FROM oauth_grants`) + count(`SELECT COUNT(*) FROM oauth_refresh_tokens_spent`); n != 0 {
		t.Errorf("%d grants and spent hashes outlived their client", n)
	}
}
