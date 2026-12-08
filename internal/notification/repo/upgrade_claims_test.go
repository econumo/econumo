package repo_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
)

const universalNotificationsVersion = "20261212000000"

func upgradeMigrations(files []migrations.File, before string) []migrate.Migration {
	var ms []migrate.Migration
	for _, f := range files {
		if before == "" || f.Version < before {
			ms = append(ms, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
		}
	}
	return ms
}

func TestRepo_ClaimSeededBeforeTheUpgradeExpiresToUnknown(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.New().Open(ctx, "file:upgrade_claims?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	run := func(before string) {
		t.Helper()
		if err := migrate.Run(ctx, db, upgradeMigrations(migrations.SQLite(), before), migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
			t.Fatalf("migrations before %q: %v", before, err)
		}
	}
	run(universalNotificationsVersion)
	checkClaimSurvivesTheUpgrade(t, db, "sqlite", func(q string) string { return q }, func() { run("") })
}

// checkClaimSurvivesTheUpgrade is shared with the PostgreSQL twin
// (enginecompare tag): a delivery claimed by the old binary while the
// migration ran must expire to unknown, never return to pending.
func checkClaimSurvivesTheUpgrade(t *testing.T, db *sql.DB, driver string, rebind func(string) string, migrate func()) {
	t.Helper()
	ctx := context.Background()
	const (
		user         = "0d000000-0000-7000-8000-000000000001"
		currency     = "0d000000-0000-7000-8000-000000000010"
		account      = "0d000000-0000-7000-8000-000000000011"
		payment      = "0d000000-0000-7000-8000-000000000021"
		notification = "0d000000-0000-7000-8000-000000000051"
		destA        = "0d000000-0000-7000-8000-000000000041"
		destB        = "0d000000-0000-7000-8000-000000000042"
		destC        = "0d000000-0000-7000-8000-000000000043"
		ts           = "'2026-12-01 10:00:00'"
	)
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, rebind(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
		VALUES (?, ?, 'u@x.test', 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, user, user)
	mustExec(`INSERT INTO currencies (id, code, symbol, created_at) VALUES (?, 'UNT', 'U', `+ts+`)`, currency)
	mustExec(`INSERT INTO accounts (id, currency_id, user_id, name, type, icon, created_at, updated_at)
		VALUES (?, ?, ?, 'Checking', 0, 'wallet', `+ts+`, `+ts+`)`, account, currency, user)
	mustExec(`INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at)
		VALUES (?, ?, 'low_balance', 'active', ?, 'transaction', ?, '', '2026-12-03 00:00:00', 120, 70, '2026-12-01 09:00:00', '2026-12-01 09:05:00', NULL, `+ts+`)`,
		notification, user, account, payment)
	delivery := func(destination, status string, attempts int, next, claimID, claimUntil string) {
		mustExec(`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, attempts, next_attempt_at, claim_id, claim_until, error_kind, sent_at)
			VALUES (?, ?, 'telegram', ?, ?, `+next+`, ?, `+claimUntil+`, '', NULL)`, notification, destination, status, attempts, claimID)
	}
	delivery(destA, "sending", 1, "'2026-12-01 09:05:00'", "claim-a", "'2026-12-01 10:02:00'")
	delivery(destB, "sending", 0, "'2026-12-01 09:05:00'", "claim-b", "'2026-12-01 10:30:00'")
	delivery(destC, "pending", 2, "'2026-12-01 10:20:00'", "", "NULL")

	migrate()
	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM schema_migrations WHERE version = '` + universalNotificationsVersion + `'`: 1,
		`SELECT COUNT(app_path) FROM notifications`:                                                      0,
		`SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = '` + notification + `'`:    3,
	} {
		var n int
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil || n != want {
			t.Fatalf("after the upgrade, %s = %d, want %d (err %v)", q, n, want, err)
		}
	}

	repo := notificationrepo.NewRepo(driver, backend.NewTxManager(db))
	if err := repo.ExpireClaims(ctx, time.Date(2026, 12, 1, 10, 5, 0, 0, time.UTC)); err != nil {
		t.Fatalf("ExpireClaims: %v", err)
	}

	type row struct {
		status, claimID, errorKind string
		attempts                   int
		next                       time.Time
		claimUntil, sentAt         *time.Time
	}
	read := func(destination string) row {
		t.Helper()
		var r row
		if err := db.QueryRowContext(ctx, rebind(`SELECT status, claim_id, error_kind, attempts, next_attempt_at, claim_until, sent_at
			FROM notification_deliveries WHERE notification_id = ? AND destination_id = ?`), notification, destination).
			Scan(&r.status, &r.claimID, &r.errorKind, &r.attempts, &r.next, &r.claimUntil, &r.sentAt); err != nil {
			t.Fatalf("read delivery %s: %v", destination, err)
		}
		return r
	}
	at := func(hour, minute int) time.Time { return time.Date(2026, 12, 1, hour, minute, 0, 0, time.UTC) }

	if a := read(destA); a.status != "unknown" || a.errorKind != "claim_expired" || a.claimUntil != nil ||
		a.claimID != "claim-a" || a.attempts != 1 || a.sentAt != nil {
		t.Errorf("expired claim A = %+v, want unknown/claim_expired, claim_until NULL, claim-a, 1 attempt, never sent", a)
	}
	if b := read(destB); b.status != "sending" || b.claimID != "claim-b" || b.claimUntil == nil || !b.claimUntil.Equal(at(10, 30)) {
		t.Errorf("live claim B = %+v, want sending, claim-b until 10:30", b)
	}
	if c := read(destC); c.status != "pending" || c.attempts != 2 || !c.next.Equal(at(10, 20)) {
		t.Errorf("pending C = %+v, want pending, 2 attempts, next at 10:20", c)
	}
}
