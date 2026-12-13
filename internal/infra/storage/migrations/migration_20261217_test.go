package migrations_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"
)

var appActivityIndexes = []string{
	"idx_app_activity_occurred",
	"idx_app_activity_user_client",
	"idx_app_activity_user_id",
	"idx_app_activity_user_occurred",
	"uniq_app_activity_fold_key",
}

func TestMigration20261217_AppActivityTable(t *testing.T) {
	db := runUpTo(t, "app_activity_schema", "20261217000000")
	runAll(t, db)
	got := indexNames(t, db, `SELECT lower(name) FROM sqlite_master WHERE type = 'index' AND tbl_name = 'app_activity' AND sql IS NOT NULL ORDER BY 1`)
	if !slices.Equal(got, appActivityIndexes) {
		t.Fatalf("indexes = %v, want %v", got, appActivityIndexes)
	}
	checkAppActivityConstraints(t, db, func(q string) string { return q })
}

func indexNames(t *testing.T, db *sql.DB, q string) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func checkAppActivityConstraints(t *testing.T, db *sql.DB, rebind func(string) string) {
	t.Helper()
	ctx := context.Background()
	const (
		ts   = "'2026-12-09 10:00:00'"
		user = "00000000-0000-4000-8000-000000000001"
	)
	if _, err := db.ExecContext(ctx, rebind(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
		VALUES (?, ?, 'u@x.test', 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`), user, user); err != nil {
		t.Fatal(err)
	}
	const (
		client = "00000000-0000-4000-8000-000000000002"
		grant  = "00000000-0000-4000-8000-000000000003"
		res    = "00000000-0000-4000-8000-000000000004"
	)
	type row struct {
		source, client, grant, kind, outcome string
		count                                int
		resType, resID, foldKey              any
	}
	n := 0x10
	put := func(r row) error {
		n++
		id := fmt.Sprintf("00000000-0000-4000-8000-%012x", n)
		_, err := db.ExecContext(ctx, rebind(`INSERT INTO app_activity (id, user_id, client_id, grant_id, app_name, source, subject, verb, kind, outcome, count,
			resource_type, resource_id, fold_key, occurred_at)
			VALUES (?, ?, ?, ?, 'Notes', ?, 'transaction', 'added', ?, ?, ?, ?, ?, ?, `+ts+`)`),
			id, user, r.client, r.grant, r.source, r.kind, r.outcome, r.count, r.resType, r.resID, r.foldKey)
		return err
	}
	valid := func() row {
		return row{source: "app", client: client, grant: grant, kind: "write", outcome: "ok", count: 1}
	}
	with := func(f func(*row)) row { r := valid(); f(&r); return r }
	for name, r := range map[string]row{
		"a valid row":              valid(),
		"a token row":              with(func(r *row) { r.source, r.grant = "token", client }),
		"a resource row":           with(func(r *row) { r.resType, r.resID = "account", res }),
		"a folded row":             with(func(r *row) { r.count, r.foldKey = 3, "k1" }),
		"a read row folded by key": with(func(r *row) { r.kind, r.foldKey = "read", "k2" }),
	} {
		if err := put(r); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for name, r := range map[string]row{
		"kind 'x'":                       with(func(r *row) { r.kind = "x" }),
		"outcome 'maybe'":                with(func(r *row) { r.outcome = "maybe" }),
		"count 0":                        with(func(r *row) { r.count = 0 }),
		"source 'user'":                  with(func(r *row) { r.source = "user" }),
		"a token row with its own grant": with(func(r *row) { r.source = "token" }),
		"a resource type without an id":  with(func(r *row) { r.resType = "account" }),
		"a resource id without a type":   with(func(r *row) { r.resID = res }),
		"a resource row counted twice":   with(func(r *row) { r.resType, r.resID, r.count = "account", res, 2 }),
		"a resource row with a fold key": with(func(r *row) { r.resType, r.resID, r.foldKey = "account", res, "k3" }),
	} {
		if err := put(r); err == nil {
			t.Fatalf("%s passed the CHECKs", name)
		}
	}
}
