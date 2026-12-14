package apiparity

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/test/dbtest"
)

func appPost(t *testing.T, h *Harness, token, path string, body any) (int, string) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, h.URL()+path, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out bytes.Buffer
	if _, err := out.ReadFrom(res.Body); err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, out.String()
}

func dumpRows(t *testing.T, db *dbtest.DB, query string) string {
	t.Helper()
	rows, err := db.Raw.Query(query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for i, col := range cols {
			fmt.Fprintf(&b, "%s=%v ", col, vals[i])
		}
		b.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// update-budget's accountIds and clone-budget both share data with other
// budget members, so an app's write token reaches neither and changes nothing.
func TestAppWriteTokenCannotShareBudgets(t *testing.T) {
	db := dbtest.New(t)
	h := NewHarness(t, db)
	SeedAppWriteTokens(t, h)
	queries := []string{
		"SELECT * FROM budgets ORDER BY id",
		"SELECT * FROM budgets_accounts ORDER BY budget_id, account_id",
		"SELECT * FROM budgets_access ORDER BY budget_id, user_id",
	}
	before := make([]string, len(queries))
	for i, q := range queries {
		before[i] = dumpRows(t, db, q)
	}
	if !strings.Contains(before[1], Budget) || strings.Contains(before[1], AppOwnerPrivateAccount) {
		t.Fatalf("unexpected seed membership:\n%s", before[1])
	}

	for _, c := range []struct {
		path string
		body map[string]any
	}{
		{"/api/v1/budget/update-budget", map[string]any{"id": Budget, "name": "Budget", "currencyId": USD,
			"accountIds": []string{OwnerAccount, AppOwnerPrivateAccount}}},
		{"/api/v1/budget/clone-budget", map[string]any{"id": Budget, "newId": "b0000000-0000-0000-0000-0000000000fe",
			"name": "Copy", "startDate": "2024-04-01"}},
	} {
		status, body := appPost(t, h, AppWriteToken, c.path, c.body)
		if status != http.StatusUnauthorized || !strings.Contains(body, `"Invalid access token"`) {
			t.Errorf("%s = %d %s", c.path, status, body)
		}
	}

	for i, q := range queries {
		if after := dumpRows(t, db, q); after != before[i] {
			t.Errorf("%s changed:\nbefore: %s\nafter:  %s", q, before[i], after)
		}
	}
}

// A lapsed user's app keeps its launcher text current, while its writes get
// the 402 like the user's own.
func TestReadonlyUsersAppTokenSetsLauncher(t *testing.T) {
	db := dbtest.New(t)
	h := NewHarness(t, db)
	SeedAppWriteTokens(t, h)

	if status, body := appPost(t, h, AppReadonlyWriteToken, "/api/v1/apps/set-app-launcher",
		map[string]any{"text": "3 due"}); status != http.StatusOK {
		t.Fatalf("set-app-launcher = %d %s", status, body)
	}
	got := dumpRows(t, db, db.Rebind("SELECT launcher_text FROM oauth_app_installs WHERE user_id = '"+ReadonlyID+"'"))
	if got != "launcher_text=3 due \n" {
		t.Fatalf("stored %q", got)
	}
	if status, body := appPost(t, h, AppReadonlyWriteToken, "/api/v1/budget/create-comment",
		map[string]any{"budgetId": Budget, "elementId": CatFood, "period": "2024-05-01", "comment": "Blocked"}); status != http.StatusPaymentRequired {
		t.Fatalf("create-comment = %d %s", status, body)
	}
}
