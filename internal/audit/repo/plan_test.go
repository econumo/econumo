package repo_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/test/dbtest"
)

// The filter options are read on every page, so they must cost one seek per
// client, never a pass over the user's rows: every step that reads
// audit_events has to be a search on the client index inside a scalar subquery.
func TestClientsQueryIsALooseIndexScan(t *testing.T) {
	src, err := os.ReadFile("../../infra/storage/sqlc/query/sqlite/audit.sql")
	if err != nil {
		t.Fatal(err)
	}
	db := dbtest.NewSQLite(t)
	query := strings.ReplaceAll(sqlcQuery(t, string(src), "ListAuditEventClients"), "sqlc.arg(user_id)", "?1")
	rows, err := db.Raw.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+query, "11111111-1111-1111-1111-111111111111")
	if err != nil {
		t.Fatal(err)
	}
	details := map[int]string{}
	parents := map[int]int{}
	var order []int
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		details[id], parents[id] = detail, parent
		order = append(order, id)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	reads := 0
	for _, id := range order {
		d := details[id]
		if !strings.HasPrefix(d, "SCAN ") && !strings.HasPrefix(d, "SEARCH ") || d == "SCAN c" || d == "SCAN CONSTANT ROW" {
			continue
		}
		reads++
		if !strings.HasPrefix(d, "SEARCH ") || !strings.Contains(d, "IDX_audit_events_user_client") {
			t.Errorf("step %q is not a search on the client index", d)
		}
		if !strings.Contains(details[parents[id]], "SCALAR SUBQUERY") {
			t.Errorf("step %q is not inside a scalar subquery", d)
		}
	}
	if reads == 0 {
		t.Fatalf("no step reads audit_events; plan %v", details)
	}
}

func sqlcQuery(t *testing.T, src, name string) string {
	t.Helper()
	_, rest, ok := strings.Cut(src, "-- name: "+name+" ")
	if !ok {
		t.Fatalf("query %s not found", name)
	}
	_, body, _ := strings.Cut(rest, "\n")
	body, _, _ = strings.Cut(body, ";")
	return body
}
