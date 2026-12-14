//go:build enginecompare

package sqliteimport_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/sqliteimport"
	"github.com/econumo/econumo/internal/test/dbtest"
)

// seedSource inserts one user, one currency, one account and one transaction into
// a migrated SQLite DB, covering a boolean (is_deleted), a NUMERIC amount, a
// timestamp, and a NULL FK (category_id). Returns the user id.
func seedSource(t *testing.T, src *dbtest.DB) string {
	t.Helper()
	const uid = "0190a0aa-0000-7000-8000-000000000001"
	const cid = "0190a0aa-0000-7000-8000-0000000000c1"
	const aid = "0190a0aa-0000-7000-8000-0000000000a1"
	const tid = "0190a0aa-0000-7000-8000-0000000000d1"
	ts := "2026-07-23 10:00:00"
	src.Exec(t, `INSERT INTO currencies (id, code, symbol, created_at) VALUES (?,?,?,?)`,
		cid, "EUR", "€", ts)
	src.Exec(t, `INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, language, is_active, email_verified, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		uid, uid, "a@b.test", "A", "diamond:sky", "x", "", "argon2id", "en", 1, 1, ts, ts)
	src.Exec(t, `INSERT INTO accounts (id, currency_id, user_id, name, type, icon, is_deleted, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		aid, cid, uid, "Cash", 0, "wallet", 1, ts, ts)
	src.Exec(t, `INSERT INTO transactions (id, user_id, account_id, type, amount, description, created_at, updated_at, spent_at)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		tid, uid, aid, 1, "42.50", "lunch", ts, ts, ts)
	return uid
}

func TestImport_CopiesAllTablesWithTypes(t *testing.T) {
	ctx := context.Background()
	src := dbtest.NewSQLite(t)
	dst := dbtest.NewPostgres(t) // migrated; seeds the default USD currency

	seedSource(t, src)

	report, err := sqliteimport.Import(ctx, src.Raw, dst.Raw, false)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.Total == 0 {
		t.Fatal("expected rows copied, got 0")
	}

	// Row counts: TRUNCATE ... CASCADE removed the target's seeded USD row, then
	// the copy inserted the source's rows (its own migration-seeded USD plus the
	// inserted EUR).
	var accounts, currencies, txns int
	dst.Raw.QueryRowContext(ctx, `SELECT count(*) FROM accounts`).Scan(&accounts)
	dst.Raw.QueryRowContext(ctx, `SELECT count(*) FROM currencies`).Scan(&currencies)
	dst.Raw.QueryRowContext(ctx, `SELECT count(*) FROM transactions`).Scan(&txns)
	if accounts != 1 || txns != 1 {
		t.Fatalf("expected 1 account and 1 transaction, got %d / %d", accounts, txns)
	}
	// Both engines' migrations seed a default USD currency, so the source itself
	// carries that seed plus the inserted EUR; the target's own seed row is
	// truncated and replaced entirely by the source's two rows.
	if currencies != 2 {
		t.Fatalf("expected 2 currencies from the source (migration seed + inserted EUR), got %d", currencies)
	}

	// Boolean round-trip: is_deleted was 1 in SQLite -> true in Postgres.
	var isDeleted bool
	if err := dst.Raw.QueryRowContext(ctx, `SELECT is_deleted FROM accounts`).Scan(&isDeleted); err != nil {
		t.Fatalf("scan is_deleted: %v", err)
	}
	if !isDeleted {
		t.Fatal("expected is_deleted = true")
	}

	// NUMERIC round-trip: 42.50, rendered at the column's NUMERIC(19,8) scale.
	var amount string
	if err := dst.Raw.QueryRowContext(ctx, `SELECT amount::text FROM transactions`).Scan(&amount); err != nil {
		t.Fatalf("scan amount: %v", err)
	}
	if amount != "42.50000000" {
		t.Fatalf("expected amount 42.50000000, got %q", amount)
	}

	// NULL FK preserved.
	var categoryNull bool
	dst.Raw.QueryRowContext(ctx, `SELECT category_id IS NULL FROM transactions`).Scan(&categoryNull)
	if !categoryNull {
		t.Fatal("expected category_id to be NULL")
	}
}

func TestImport_AbortsWhenTargetHasUsersWithoutForce(t *testing.T) {
	ctx := context.Background()
	src := dbtest.NewSQLite(t)
	dst := dbtest.NewPostgres(t)
	seedSource(t, src)

	// Put a user into the target so the guard trips.
	dst.Exec(t, dst.Rebind(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, language, is_active, email_verified, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`),
		"0190a0aa-0000-7000-8000-0000000000e1", "0190a0aa-0000-7000-8000-0000000000e1", "x@y.test", "X", "diamond:sky", "x", "",
		"argon2id", "en", true, true, "2026-07-23 10:00:00", "2026-07-23 10:00:00")

	if _, err := sqliteimport.Import(ctx, src.Raw, dst.Raw, false); !errors.Is(err, sqliteimport.ErrTargetNotEmpty) {
		t.Fatalf("expected ErrTargetNotEmpty, got %v", err)
	}

	// With force it replaces cleanly.
	if _, err := sqliteimport.Import(ctx, src.Raw, dst.Raw, true); err != nil {
		t.Fatalf("Import(force): %v", err)
	}
	var users int
	dst.Raw.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&users)
	if users != 1 {
		t.Fatalf("expected 1 user after forced replace, got %d", users)
	}
}

// The import truncates every table, so a target holding only audit rows (lifetime
// entitlements, deletions billing has not polled yet) is not empty.
func TestImport_AbortsWhenTargetHasOnlyAuditRowsWithoutForce(t *testing.T) {
	ctx := context.Background()
	src := dbtest.NewSQLite(t)
	dst := dbtest.NewPostgres(t)
	seedSource(t, src)

	dst.Exec(t, dst.Rebind(`INSERT INTO users_audit (id, user_id, event, email_hash, created_at) VALUES (?,?,?,?,?)`),
		"0190a0aa-0000-7000-8000-0000000000f1", "0190a0aa-0000-7000-8000-0000000000f2", "deleted",
		"0000000000000000000000000000000000000000000000000000000000000000", "2026-07-23 10:00:00")

	if _, err := sqliteimport.Import(ctx, src.Raw, dst.Raw, false); !errors.Is(err, sqliteimport.ErrTargetNotEmpty) {
		t.Fatalf("expected ErrTargetNotEmpty, got %v", err)
	}
}

func TestImport_AbortsOnSchemaVersionMismatch(t *testing.T) {
	ctx := context.Background()
	src := dbtest.NewSQLite(t)
	dst := dbtest.NewPostgres(t)
	seedSource(t, src)

	// Simulate a source at an older schema by dropping one recorded migration
	// version from its bookkeeping table. force=true proves the schema check
	// runs regardless of the overwrite guard.
	src.Exec(t, `DELETE FROM schema_migrations WHERE version = (SELECT max(version) FROM schema_migrations)`)

	if _, err := sqliteimport.Import(ctx, src.Raw, dst.Raw, true); !errors.Is(err, sqliteimport.ErrSchemaMismatch) {
		t.Fatalf("expected ErrSchemaMismatch, got %v", err)
	}
}

func TestImport_CopiesAppLogoBytesAndInstalls(t *testing.T) {
	ctx := context.Background()
	src := dbtest.NewSQLite(t)
	dst := dbtest.NewPostgres(t)
	uid := seedSource(t, src)
	const client = "0190a0aa-0000-7000-8000-0000000000f1"
	const approval = "0190a0aa-0000-7000-8000-0000000000f2"
	ts := "2026-12-08 10:00:00"
	logo := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0xff, 0x00}
	src.Exec(t, `INSERT INTO oauth_clients (id, name, redirect_uris, created_at, is_global, app_origin)
		VALUES (?, 'Reports', '["https://reports.test"]', ?, 1, 'https://reports.test')`, client, ts)
	src.Exec(t, `INSERT INTO oauth_apps (client_id, name, manifest, logo_type, fetched_at, logo)
		VALUES (?, 'Reports', '{}', 'image/png', ?, ?)`, client, ts, logo)
	src.Exec(t, `INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, requested_permissions, granted_permissions, approval_id, approved_at, launcher_text, created_at, updated_at, notify_send_since)
		VALUES (?, ?, 'approved', 'https://reports.test', 'notifications read', 'notifications read', ?, ?, '2 new', ?, ?, ?)`, uid, client, approval, ts, ts, ts, ts)
	src.Exec(t, `INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource, credentials_generation, created_at, expires_at, scope, approval_id)
		VALUES ('code', ?, ?, 'https://reports.test', 'c', 'r', 0, ?, ?, 'app', ?)`, client, uid, ts, ts, approval)
	const grant = "0190a0aa-0000-7000-8000-0000000000f3"
	src.Exec(t, `INSERT INTO oauth_grants (id, user_id, client_id, refresh_token_hash, created_at, last_used_at, expires_at, scope, approval_id)
		VALUES (?, ?, ?, 'refresh', ?, ?, ?, 'app', ?)`, grant, uid, client, ts, ts, ts, approval)

	if _, err := sqliteimport.Import(ctx, src.Raw, dst.Raw, false); err != nil {
		t.Fatalf("Import: %v", err)
	}
	var got []byte
	if err := dst.Raw.QueryRowContext(ctx, `SELECT logo FROM oauth_apps WHERE client_id = $1`, client).Scan(&got); err != nil {
		t.Fatalf("scan logo: %v", err)
	}
	if !bytes.Equal(got, logo) {
		t.Fatalf("logo = %x, want %x", got, logo)
	}
	var state, launcher, granted string
	if err := dst.Raw.QueryRowContext(ctx, `SELECT state, launcher_text, granted_permissions FROM oauth_app_installs WHERE client_id = $1 AND approval_id = $2`,
		client, approval).Scan(&state, &launcher, &granted); err != nil || state != "approved" || launcher != "2 new" || granted != "notifications read" {
		t.Fatalf("install = %q %q %q, err %v", state, launcher, granted, err)
	}
	var codeApproval string
	if err := dst.Raw.QueryRowContext(ctx, `SELECT approval_id FROM oauth_authorization_codes WHERE code_hash = 'code'`).Scan(&codeApproval); err != nil || codeApproval != approval {
		t.Fatalf("code approval_id = %q, err %v", codeApproval, err)
	}
	var grantApproval, grantScope string
	if err := dst.Raw.QueryRowContext(ctx, `SELECT approval_id, scope FROM oauth_grants WHERE id = $1`, grant).Scan(&grantApproval, &grantScope); err != nil ||
		grantApproval != approval || grantScope != "app" {
		t.Fatalf("grant approval_id = %q scope %q, err %v", grantApproval, grantScope, err)
	}
}

func TestImport_CopiesAuditEvents(t *testing.T) {
	ctx := context.Background()
	src := dbtest.NewSQLite(t)
	dst := dbtest.NewPostgres(t)
	uid := seedSource(t, src)
	const id = "0190a0aa-0000-7000-8000-0000000000e1"
	const client = "0190a0aa-0000-7000-8000-0000000000e2"
	const grant = "0190a0aa-0000-7000-8000-0000000000e3"
	const fold = grant + "@2026-12-09 10:00"
	src.Exec(t, `INSERT INTO audit_events (id, user_id, client_id, grant_id, app_name, source, subject, verb, kind, outcome, count, resource_type, resource_id, fold_key, occurred_at)
		VALUES (?, ?, ?, ?, 'Notes', 'app', 'request', 'denied', 'read', 'refused', 7, NULL, NULL, ?, '2026-12-09 10:00:00')`, id, uid, client, grant, fold)

	if _, err := sqliteimport.Import(ctx, src.Raw, dst.Raw, false); err != nil {
		t.Fatalf("Import: %v", err)
	}
	var user, gotClient, gotGrant, name, subject, verb, kind, outcome, gotFold, at string
	var count int
	var resType, resID *string
	if err := dst.Raw.QueryRowContext(ctx, `SELECT user_id, client_id, grant_id, app_name, subject, verb, kind, outcome, count, resource_type, resource_id, fold_key,
		to_char(occurred_at, 'YYYY-MM-DD HH24:MI:SS') FROM audit_events WHERE id = $1`, id).
		Scan(&user, &gotClient, &gotGrant, &name, &subject, &verb, &kind, &outcome, &count, &resType, &resID, &gotFold, &at); err != nil {
		t.Fatalf("scan audit_events: %v", err)
	}
	if user != uid || gotClient != client || gotGrant != grant || name != "Notes" || subject != "request" || verb != "denied" ||
		kind != "read" || outcome != "refused" || count != 7 || resType != nil || resID != nil || gotFold != fold || at != "2026-12-09 10:00:00" {
		t.Fatalf("copied row = %s %s %s %q %s %s %s %s %d %v %v %q %s", user, gotClient, gotGrant, name, subject, verb, kind, outcome, count, resType, resID, gotFold, at)
	}
}

func TestImport_CopiesNotifications(t *testing.T) {
	ctx := context.Background()
	src := dbtest.NewSQLite(t)
	dst := dbtest.NewPostgres(t)
	uid := seedSource(t, src)
	const aid = "0190a0aa-0000-7000-8000-0000000000a1"
	const nid = "0190a0aa-0000-7000-8000-0000000000b1"
	const payment = "0190a0aa-0000-7000-8000-0000000000b2"
	const dest = "0190a0aa-0000-7000-8000-0000000000b3"
	src.Exec(t, `INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at)
		VALUES (?, ?, 'low_balance', 'active', ?, 'recurring', ?, '2026-12-04', '2026-12-04 00:00:00', 120.5, 69.99999999, '2026-12-01 09:00:00', '2026-12-01 09:05:00', NULL, '2026-12-01 10:00:00')`,
		nid, uid, aid, payment)
	src.Exec(t, `INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, attempts, next_attempt_at, claim_id, claim_until, error_kind, sent_at)
		VALUES (?, ?, 'telegram', 'sent', 1, '2026-12-01 09:05:00', 'claim-1', NULL, '', '2026-12-01 09:05:07')`, nid, dest)

	if _, err := sqliteimport.Import(ctx, src.Raw, dst.Raw, false); err != nil {
		t.Fatalf("Import: %v", err)
	}
	const stamp = "'YYYY-MM-DD HH24:MI:SS'"
	var user, kind, state, account, paymentKind, paymentID, dueAtKey, paymentDate, amount, needed, firstSeen, activated, updated string
	var resolved *string
	var appColumns int
	if err := dst.Raw.QueryRowContext(ctx, `SELECT user_id, kind, state, account_id, payment_kind, payment_id, due_at_key,
		to_char(payment_date, `+stamp+`), amount::text, needed::text, to_char(first_seen_at, `+stamp+`), to_char(activated_at, `+stamp+`),
		to_char(resolved_at, `+stamp+`), to_char(updated_at, `+stamp+`),
		num_nonnulls(client_id, approval_id, app_notification_id, app_text, app_path, expires_at)
		FROM notifications WHERE id = $1`, nid).
		Scan(&user, &kind, &state, &account, &paymentKind, &paymentID, &dueAtKey, &paymentDate, &amount, &needed, &firstSeen, &activated, &resolved, &updated, &appColumns); err != nil {
		t.Fatalf("scan notification: %v", err)
	}
	if user != uid || kind != "low_balance" || state != "active" || account != aid || paymentKind != "recurring" || paymentID != payment ||
		dueAtKey != "2026-12-04" || paymentDate != "2026-12-04 00:00:00" || amount != "120.50000000" || needed != "69.99999999" ||
		firstSeen != "2026-12-01 09:00:00" || activated != "2026-12-01 09:05:00" || resolved != nil || updated != "2026-12-01 10:00:00" || appColumns != 0 {
		t.Fatalf("copied notification = %s %s %s %s %s %s %q %s %s %s %s %s %v %s, app columns set %d",
			user, kind, state, account, paymentKind, paymentID, dueAtKey, paymentDate, amount, needed, firstSeen, activated, resolved, updated, appColumns)
	}
	var destination, provider, status, claimID, errorKind, next, sentAt string
	var attempts int
	var claimUntil *string
	if err := dst.Raw.QueryRowContext(ctx, `SELECT destination_id, provider, status, attempts, to_char(next_attempt_at, `+stamp+`), claim_id,
		to_char(claim_until, `+stamp+`), error_kind, to_char(sent_at, `+stamp+`) FROM notification_deliveries WHERE notification_id = $1`, nid).
		Scan(&destination, &provider, &status, &attempts, &next, &claimID, &claimUntil, &errorKind, &sentAt); err != nil {
		t.Fatalf("scan delivery: %v", err)
	}
	if destination != dest || provider != "telegram" || status != "sent" || attempts != 1 || next != "2026-12-01 09:05:00" ||
		claimID != "claim-1" || claimUntil != nil || errorKind != "" || sentAt != "2026-12-01 09:05:07" {
		t.Fatalf("copied delivery = %s %s %s %d %s %q %v %q %s", destination, provider, status, attempts, next, claimID, claimUntil, errorKind, sentAt)
	}
}
