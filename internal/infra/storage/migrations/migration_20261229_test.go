package migrations_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
)

const appDataDeletionVersion = "20261229000000"

const (
	ddUser       = "00000000-0000-4000-8000-0000000006a1"
	ddConnected  = "00000000-0000-4000-8000-0000000006b1"
	ddRedirect   = "00000000-0000-4000-8000-0000000006b2"
	ddNoGrant    = "00000000-0000-4000-8000-0000000006b3"
	ddConsent    = "00000000-0000-4000-8000-0000000006b4"
	ddRevoked    = "00000000-0000-4000-8000-0000000006b5"
	ddConsentNo  = "00000000-0000-4000-8000-0000000006b6"
	ddConsentOff = "00000000-0000-4000-8000-0000000006b7"
	ddOldGrant   = "00000000-0000-4000-8000-0000000006b8"
	ddOtherGrant = "00000000-0000-4000-8000-0000000006a2"
)

func TestMigration20261229_BackfillsConnectedOrigin(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.New().Open(ctx, "file:app_data_deletion?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var before []migrate.Migration
	for _, f := range migrations.SQLite() {
		if f.Version < appDataDeletionVersion {
			before = append(before, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
		}
	}
	if err := migrate.Run(ctx, db, before, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatal(err)
	}
	checkConnectedOriginBackfill(t, db, func(q string) string { return q }, func() { runThrough(t, db, appDataDeletionVersion) })
}

// checkConnectedOriginBackfill is shared with the PostgreSQL twin (enginecompare tag).
func checkConnectedOriginBackfill(t *testing.T, db *sql.DB, rebind func(string) string, migrate func()) {
	t.Helper()
	ctx := context.Background()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, rebind(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const ts = "'2026-12-01 10:00:00'"
	for i, u := range []string{ddUser, ddOtherGrant} {
		mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
			VALUES (?, ?, ?, 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, u, u, []string{"dd-a@x.test", "dd-b@x.test"}[i])
	}
	for _, c := range []string{ddConnected, ddRedirect, ddNoGrant, ddConsent, ddRevoked, ddConsentNo, ddConsentOff, ddOldGrant} {
		owner, global := any(nil), true
		if c == ddConsent || c == ddConsentNo {
			owner, global = ddUser, false
		}
		mustExec(`INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global, app_origin)
			VALUES (?, 'C', '["https://c.test/cb"]', NULL, `+ts+`, NULL, ?, ?, ?)`, c, owner, global, "https://"+c[len(c)-2:]+".test")
		mustExec(`INSERT INTO oauth_apps (client_id, name, manifest, fetched_at) VALUES (?, 'C', '{}', `+ts+`)`, c)
	}
	approvalOf := func(client string) string { return "00000000-0000-4000-9000-00000000" + client[len(client)-4:] }
	approve := func(user, client string) {
		mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, requested_permissions, granted_permissions,
			approval_id, approved_at, launcher_text, created_at, updated_at)
			VALUES (?, ?, 'approved', ?, 'read', 'read', ?, `+ts+`, '', `+ts+`, `+ts+`)`,
			user, client, "https://"+client[len(client)-2:]+".test", approvalOf(client))
	}
	n := 0
	grantOf := func(user, client string, approval any, revoked bool) {
		n++
		id := "00000000-0000-4000-8000-0000000006c" + string(rune('0'+n))
		scope := "mcp"
		if approval != nil {
			scope = "app"
		}
		rev := "NULL"
		if revoked {
			rev = ts
		}
		mustExec(`INSERT INTO oauth_grants (id, user_id, client_id, refresh_token_hash, created_at, last_used_at, expires_at, revoked_at, scope, approval_id)
			VALUES (?, ?, ?, ?, `+ts+`, `+ts+`, '2027-03-01 10:00:00', `+rev+`, ?, ?)`, id, user, client, "r-"+id, scope, approval)
	}
	grant := func(user, client string, app, revoked bool) {
		var approval any
		if app {
			approval = approvalOf(client)
		}
		grantOf(user, client, approval, revoked)
	}
	approve(ddUser, ddConnected)
	grant(ddUser, ddConnected, true, false)
	// only a redirect-flow grant: the app never learned who the user is
	approve(ddUser, ddRedirect)
	grant(ddUser, ddRedirect, false, false)
	approve(ddUser, ddNoGrant)
	// another user's app grant does not connect this user
	grant(ddOtherGrant, ddNoGrant, true, false)
	// a connected user who must approve a user app again keeps no approved
	// origin: the app's own one is backfilled
	consentRequired := func(client string) {
		mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, launcher_text, created_at, updated_at)
			VALUES (?, ?, 'consent_required', '', `+ts+`, `+ts+`)`, ddUser, client)
	}
	consentRequired(ddConsent)
	grant(ddUser, ddConsent, true, true)
	// consent_required with only a redirect-flow grant: never connected
	consentRequired(ddConsentNo)
	grant(ddUser, ddConsentNo, false, false)
	// an official app may have moved: its current origin never met the user
	consentRequired(ddConsentOff)
	grant(ddUser, ddConsentOff, true, false)
	// a revoked app grant still means the app learned who the user is
	approve(ddUser, ddRevoked)
	grant(ddUser, ddRevoked, true, true)
	// an official app's only app grant is of an older approval, revoked by a
	// move: the current origin never met the user
	approve(ddUser, ddOldGrant)
	grantOf(ddUser, ddOldGrant, "00000000-0000-4000-8000-0000000006d1", true)

	migrate()

	origin := func(client string) any {
		t.Helper()
		var s sql.NullString
		if err := db.QueryRowContext(ctx, rebind(`SELECT connected_origin FROM oauth_app_installs WHERE user_id = ? AND client_id = ?`), ddUser, client).Scan(&s); err != nil {
			t.Fatal(err)
		}
		if !s.Valid {
			return nil
		}
		return s.String
	}
	want := map[string]any{
		ddConnected:  "https://b1.test",
		ddRedirect:   nil,
		ddNoGrant:    nil,
		ddConsent:    "https://b4.test",
		ddRevoked:    "https://b5.test",
		ddConsentNo:  nil,
		ddConsentOff: nil,
		ddOldGrant:   nil,
	}
	for c, w := range want {
		if got := origin(c); got != w {
			t.Errorf("client %s: connected_origin %v, want %v", c, got, w)
		}
	}
}
