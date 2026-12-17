package migrations_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
)

const officialOptInVersion = "20261226000001"

const (
	oiUserA       = "00000000-0000-4000-8000-0000000005a1"
	oiUserB       = "00000000-0000-4000-8000-0000000005a2"
	oiOfficial    = "00000000-0000-4000-8000-0000000005b1"
	oiPreinstall  = "00000000-0000-4000-8000-0000000005b2"
	oiByAddress   = "00000000-0000-4000-8000-0000000005b3"
	oiNotEmbedded = "00000000-0000-4000-8000-0000000005b4"
)

func TestMigration20261226_KeepsOfficialAppsInstalled(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.New().Open(ctx, "file:official_opt_in?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var before []migrate.Migration
	for _, f := range migrations.SQLite() {
		if f.Version < officialOptInVersion {
			before = append(before, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
		}
	}
	if err := migrate.Run(ctx, db, before, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatal(err)
	}
	checkOfficialOptIn(t, db, func(q string) string { return q }, func() { runThrough(t, db, officialOptInVersion) })
}

// checkOfficialOptIn is shared with the PostgreSQL twin (enginecompare tag).
func checkOfficialOptIn(t *testing.T, db *sql.DB, rebind func(string) string, migrate func()) {
	t.Helper()
	ctx := context.Background()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, rebind(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const ts = "'2026-12-01 10:00:00'"
	for i, u := range []string{oiUserA, oiUserB} {
		mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
			VALUES (?, ?, ?, 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, u, u, []string{"oi-a@x.test", "oi-b@x.test"}[i])
	}
	client := func(id string, owner any, global bool, origin any) {
		mustExec(`INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global, app_origin)
			VALUES (?, 'C', '["https://c.test/cb"]', NULL, `+ts+`, NULL, ?, ?, ?)`, id, owner, global, origin)
	}
	app := func(id string, preinstalled bool) {
		if preinstalled {
			mustExec(`INSERT INTO oauth_apps (client_id, name, manifest, fetched_at, preinstall_origin, preinstalled_at, preinstall_requested, preinstall_granted)
				VALUES (?, 'C', '{}', `+ts+`, 'https://p.test', `+ts+`, 'read', 'read')`, id)
			return
		}
		mustExec(`INSERT INTO oauth_apps (client_id, name, manifest, fetched_at) VALUES (?, 'C', '{}', `+ts+`)`, id)
	}
	client(oiOfficial, nil, true, "https://o.test")
	app(oiOfficial, false)
	client(oiPreinstall, nil, true, "https://p.test")
	app(oiPreinstall, true)
	client(oiByAddress, oiUserA, false, "https://a.test")
	app(oiByAddress, false)
	client(oiNotEmbedded, nil, true, nil)
	// migration:materialize-app-preinstalls (20261226000000, not run here)
	// approved the preinstalled app for user A: the row stays
	mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, requested_permissions, granted_permissions,
		approval_id, approved_at, launcher_text, created_at, updated_at, approved_by_operator)
		VALUES (?, ?, 'approved', 'https://p.test', 'read', 'read', '00000000-0000-4000-8000-0000000005c1', `+ts+`, '', `+ts+`, `+ts+`, TRUE)`,
		oiUserA, oiPreinstall)
	// user B uninstalled the official app: the mark stays
	mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, launcher_text, created_at, updated_at)
		VALUES (?, ?, 'uninstalled', '', `+ts+`, `+ts+`)`, oiUserB, oiOfficial)

	migrate()

	state := func(user, client string) string {
		t.Helper()
		var s string
		err := db.QueryRowContext(ctx, rebind(`SELECT state FROM oauth_app_installs WHERE user_id = ? AND client_id = ?`), user, client).Scan(&s)
		if err == sql.ErrNoRows {
			return ""
		}
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	want := map[[2]string]string{
		{oiUserA, oiOfficial}:    "consent_required",
		{oiUserB, oiOfficial}:    "uninstalled",
		{oiUserA, oiPreinstall}:  "approved",
		{oiUserB, oiPreinstall}:  "consent_required",
		{oiUserA, oiByAddress}:   "",
		{oiUserB, oiByAddress}:   "",
		{oiUserA, oiNotEmbedded}: "",
	}
	for k, w := range want {
		if got := state(k[0], k[1]); got != w {
			t.Errorf("user %s app %s: state %q, want %q", k[0], k[1], got, w)
		}
	}
}
