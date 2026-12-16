package migrations_test

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
)

const appGrantsVersion = "20261223000000"

const (
	agUser      = "00000000-0000-4000-8000-0000000003a1"
	agNotes     = "00000000-0000-4000-8000-0000000003b1"
	agPlain     = "00000000-0000-4000-8000-0000000003b2"
	agApproval  = "00000000-0000-4000-8000-0000000003c1"
	agMCP       = "00000000-0000-4000-8000-0000000003d1"
	agRead      = "00000000-0000-4000-8000-0000000003d2"
	agWrite     = "00000000-0000-4000-8000-0000000003d3"
	agDeadWrite = "00000000-0000-4000-8000-0000000003d4"
	agAppRead   = "00000000-0000-4000-8000-0000000003d5"
	agNew       = "00000000-0000-4000-8000-0000000003d6"
	agMCPTok    = "00000000-0000-4000-8000-0000000003e1"
	agReadTok   = "00000000-0000-4000-8000-0000000003e2"
	agWriteTok  = "00000000-0000-4000-8000-0000000003e3"
	agAppTok    = "00000000-0000-4000-8000-0000000003e5"
	agOdd       = "00000000-0000-4000-8000-0000000003d7"
	agOddApp    = "00000000-0000-4000-8000-0000000003d8"
	agOddTok    = "00000000-0000-4000-8000-0000000003e7"
	agProbeCli  = "00000000-0000-4000-8000-0000000003b3"
	agProbeUser = "00000000-0000-4000-8000-0000000003a2"
	agAppMCP    = "00000000-0000-4000-8000-0000000003d9"
	agAppMCPTok = "00000000-0000-4000-8000-0000000003e9"
)

func TestMigration20261223_BindsGrantsToApprovals(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.New().Open(ctx, "file:app_grants?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var before []migrate.Migration
	for _, f := range migrations.SQLite() {
		if f.Version < appGrantsVersion {
			before = append(before, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
		}
	}
	if err := migrate.Run(ctx, db, before, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatal(err)
	}
	checkAppGrants(t, db, func(q string) string { return q }, func() { runThrough(t, db, appGrantsVersion) })

	var fk int
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys after the migration = %d, err %v", fk, err)
	}
	var leftovers int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE name LIKE '%_new' OR sql LIKE '%_new %'`).Scan(&leftovers); err != nil || leftovers != 0 {
		t.Fatalf("a rebuild table left in the schema: %d, err %v", leftovers, err)
	}
	var fks []string
	rows, err := db.QueryContext(ctx, `SELECT "table", "from", "to", on_delete FROM pragma_foreign_key_list('oauth_authorization_codes') ORDER BY "from"`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var table, from, to, onDelete string
		if err := rows.Scan(&table, &from, &to, &onDelete); err != nil {
			t.Fatal(err)
		}
		fks = append(fks, from+" -> "+table+"."+to+" "+onDelete)
	}
	rows.Close()
	if want := []string{"client_id -> oauth_clients.id CASCADE", "user_id -> users.id CASCADE"}; !slices.Equal(fks, want) {
		t.Fatalf("foreign keys of oauth_authorization_codes: %v, want %v", fks, want)
	}
	got := indexDefinitions(t, db, `SELECT sql FROM sqlite_master
		WHERE type = 'index' AND tbl_name = 'oauth_authorization_codes' AND sql IS NOT NULL ORDER BY name`)
	want := []string{
		"CREATE INDEX IDX_oauth_codes_client_user ON oauth_authorization_codes (client_id, user_id)",
		"CREATE INDEX IDX_oauth_codes_expires_at ON oauth_authorization_codes (expires_at)",
		"CREATE INDEX IDX_oauth_codes_user_id ON oauth_authorization_codes (user_id)",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("indexes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// checkAppGrants is shared with the PostgreSQL twin (enginecompare tag): it
// seeds the 20261222 schema, migrates, and checks the fence, the rewritten
// write grants and the new constraints.
func checkAppGrants(t *testing.T, db *sql.DB, rebind func(string) string, migrate func()) {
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
	mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
		VALUES (?, ?, ?, 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, agUser, agUser, "ag@x.test")
	client := func(id string, origin any) {
		mustExec(`INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global, app_origin)
			VALUES (?, 'C', '["https://c.test/cb"]', NULL, `+ts+`, NULL, NULL, TRUE, ?)`, id, origin)
	}
	client(agNotes, "https://notes.test")
	client(agPlain, nil)
	grant := func(id, clientID, scope string, revoked any) {
		mustExec(`INSERT INTO oauth_grants (id, user_id, client_id, refresh_token_hash, created_at, last_used_at, expires_at, revoked_at, scope)
			VALUES (?, ?, ?, ?, `+ts+`, `+ts+`, '2099-01-01 00:00:00', ?, ?)`, id, agUser, clientID, "refresh-"+id, revoked, scope)
	}
	grant(agMCP, agPlain, "mcp", nil)
	grant(agRead, agPlain, "read", nil)
	grant(agWrite, agNotes, "write", nil)
	grant(agDeadWrite, agNotes, "write", "2026-12-02 10:00:00")
	grant(agAppRead, agNotes, "read", nil)
	// 20261222 keeps the redirect-flow MCP connections of a client with an app URL.
	grant(agAppMCP, agNotes, "mcp", nil)
	// Hand-edited rows: a scope nothing mints, and app before grants had an approval.
	grant(agOdd, agPlain, "admin", nil)
	grant(agOddApp, agNotes, "app", nil)
	token := func(id, grantID, scope string) {
		mustExec(`INSERT INTO access_tokens (id, user_id, kind, token_hash, scope, created_at, last_used_at, expires_at, grant_id)
			VALUES (?, ?, 'oauth', ?, ?, `+ts+`, `+ts+`, '2099-01-01 00:00:00', ?)`, id, agUser, "hash-"+id, scope, grantID)
	}
	token(agMCPTok, agMCP, "mcp")
	token(agReadTok, agRead, "read")
	token(agWriteTok, agWrite, "write")
	token(agAppTok, agAppRead, "read")
	token(agOddTok, agOdd, "mcp")
	token(agAppMCPTok, agAppMCP, "mcp")
	code := func(hash, clientID, scope string, approval any) {
		mustExec(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource,
			credentials_generation, created_at, expires_at, scope, approval_id)
			VALUES (?, ?, ?, 'https://c.test/cb', 'c', 'https://x.test/mcp', 1, `+ts+`, '2099-01-01 00:00:00', ?, ?)`,
			hash, clientID, agUser, scope, approval)
	}
	code("app-code", agNotes, "write", agApproval)
	code("plain-code", agPlain, "read", nil)
	code("app-mcp-code", agNotes, "mcp", nil)

	migrate()

	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM oauth_grants WHERE id = '` + agMCP + `' AND revoked_at IS NULL AND scope = 'mcp' AND approval_id IS NULL`:    1,
		`SELECT COUNT(*) FROM oauth_grants WHERE id = '` + agRead + `' AND revoked_at IS NULL AND scope = 'read' AND approval_id IS NULL`:  1,
		`SELECT COUNT(*) FROM oauth_grants WHERE id = '` + agWrite + `' AND revoked_at IS NOT NULL AND scope = 'read'`:                     1,
		`SELECT COUNT(*) FROM oauth_grants WHERE id = '` + agDeadWrite + `' AND revoked_at = '2026-12-02 10:00:00' AND scope = 'read'`:     1,
		`SELECT COUNT(*) FROM oauth_grants WHERE id = '` + agAppRead + `' AND revoked_at IS NOT NULL AND scope = 'read'`:                   1,
		`SELECT COUNT(*) FROM oauth_grants WHERE scope NOT IN ('mcp', 'read') OR approval_id IS NOT NULL`:                                  0,
		`SELECT COUNT(*) FROM access_tokens WHERE id = '` + agMCPTok + `' AND revoked_at IS NULL`:                                          1,
		`SELECT COUNT(*) FROM access_tokens WHERE id = '` + agReadTok + `' AND revoked_at IS NULL`:                                         1,
		`SELECT COUNT(*) FROM access_tokens WHERE id = '` + agWriteTok + `' AND revoked_at IS NOT NULL`:                                    1,
		`SELECT COUNT(*) FROM access_tokens WHERE id = '` + agAppTok + `' AND revoked_at IS NOT NULL`:                                      1,
		`SELECT COUNT(*) FROM oauth_grants WHERE id = '` + agOdd + `' AND revoked_at IS NOT NULL AND scope = 'mcp'`:                        1,
		`SELECT COUNT(*) FROM oauth_grants WHERE id = '` + agOddApp + `' AND revoked_at IS NOT NULL AND scope = 'mcp'`:                     1,
		`SELECT COUNT(*) FROM access_tokens WHERE id = '` + agOddTok + `' AND revoked_at IS NOT NULL`:                                      1,
		`SELECT COUNT(*) FROM oauth_authorization_codes WHERE code_hash = 'app-code'`:                                                      0,
		`SELECT COUNT(*) FROM oauth_authorization_codes WHERE code_hash = 'plain-code' AND scope = 'read' AND approval_id IS NULL`:         1,
		`SELECT COUNT(*) FROM oauth_grants WHERE id = '` + agAppMCP + `' AND revoked_at IS NULL AND scope = 'mcp' AND approval_id IS NULL`: 1,
		`SELECT COUNT(*) FROM access_tokens WHERE id = '` + agAppMCPTok + `' AND revoked_at IS NULL`:                                       1,
		`SELECT COUNT(*) FROM oauth_authorization_codes WHERE code_hash = 'app-mcp-code' AND scope = 'mcp' AND approval_id IS NULL`:        1,
	} {
		if n := count(q); n != want {
			t.Errorf("%s = %d, want %d", q, n, want)
		}
	}

	// The rebuilt codes table kept both foreign keys: a code goes with its
	// client and with its user.
	client(agProbeCli, nil)
	mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
		VALUES (?, ?, ?, 'P', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, agProbeUser, agProbeUser, "probe@x.test")
	probeCode := func(hash, clientID, userID string) {
		mustExec(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource,
			credentials_generation, created_at, expires_at, scope, approval_id)
			VALUES (?, ?, ?, 'https://c.test/cb', 'c', 'https://x.test/mcp', 1, `+ts+`, '2099-01-01 00:00:00', 'mcp', NULL)`,
			hash, clientID, userID)
	}
	probeCode("cascade-client", agProbeCli, agUser)
	probeCode("cascade-user", agPlain, agProbeUser)
	mustExec(`DELETE FROM oauth_clients WHERE id = ?`, agProbeCli)
	mustExec(`DELETE FROM users WHERE id = ?`, agProbeUser)
	if n := count(`SELECT COUNT(*) FROM oauth_authorization_codes WHERE code_hash IN ('cascade-client', 'cascade-user')`); n != 0 {
		t.Errorf("%d codes outlived their client or user", n)
	}

	codeErr := func(scope string, approval any) error {
		err := exec(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource,
			credentials_generation, created_at, expires_at, scope, approval_id)
			VALUES ('probe', ?, ?, 'https://c.test/cb', 'c', 'https://x.test/mcp', 1, `+ts+`, '2099-01-01 00:00:00', ?, ?)`,
			agNotes, agUser, scope, approval)
		if err == nil {
			mustExec(`DELETE FROM oauth_authorization_codes WHERE code_hash = 'probe'`)
		}
		return err
	}
	grantErr := func(scope string, approval any) error {
		err := exec(`INSERT INTO oauth_grants (id, user_id, client_id, refresh_token_hash, created_at, last_used_at, expires_at, scope, approval_id)
			VALUES (?, ?, ?, 'probe', `+ts+`, `+ts+`, '2099-01-01 00:00:00', ?, ?)`, agNew, agUser, agNotes, scope, approval)
		if err == nil {
			mustExec(`DELETE FROM oauth_grants WHERE id = ?`, agNew)
		}
		return err
	}
	for name, probe := range map[string]func(string, any) error{"code": codeErr, "grant": grantErr} {
		for _, ok := range []struct {
			scope    string
			approval any
		}{{"app", agApproval}, {"mcp", nil}, {"read", nil}} {
			if err := probe(ok.scope, ok.approval); err != nil {
				t.Errorf("a %s with scope %s and approval %v: %v", name, ok.scope, ok.approval, err)
			}
		}
		for _, bad := range []struct {
			scope    string
			approval any
		}{{"read", agApproval}, {"write", agApproval}, {"mcp", agApproval}, {"app", nil}, {"write", nil}} {
			if err := probe(bad.scope, bad.approval); err == nil {
				t.Errorf("a %s with scope %s and approval %v was stored", name, bad.scope, bad.approval)
			}
		}
	}
}
