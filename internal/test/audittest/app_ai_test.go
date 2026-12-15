package audittest

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/test/apiparity"
	"github.com/econumo/econumo/internal/test/dbtest"
)

// An app's AI calls are recorded with the app, the grant and the outcome,
// and none of what it asked or was answered.
func TestActivityRecording_AppAI(t *testing.T) {
	db := dbtest.New(t)
	h := apiparity.NewHarness(t, db, apiparity.WithAudit(), apiparity.WithAppAI())
	apiparity.SeedApprovedAIApp(t, h)

	status, body := post(t, h, apiparity.AppAIToken, "/api/v1/apps/ask-ai", map[string]any{"system": "SYSTEMMARKER", "prompt": "PROMPTMARKER"})
	wantStatus(t, "ask-ai", status, 200, body)
	status, body = post(t, h, apiparity.AppAIToken, "/api/v1/apps/make-ai-decision", map[string]any{
		"state": map[string]any{"STATEMARKER": 1},
		"questions": map[string]any{"q": map[string]any{"type": "yesno", "instructions": "INSTRMARKER",
			"criteria": map[string]string{"true": "CRITMARKER", "false": "no"}}}})
	wantStatus(t, "make-ai-decision", status, 200, body)
	status, body = post(t, h, apiparity.OwnerToken, "/api/v1/user/update-ai", map[string]any{"enabled": false})
	wantStatus(t, "update-ai", status, 200, body)
	status, body = post(t, h, apiparity.AppAIToken, "/api/v1/apps/ask-ai", map[string]any{"prompt": "PROMPTMARKER"})
	wantStatus(t, "ask-ai with AI off", status, 400, body)

	got := rows(t, h, db)
	want := []string{"ai/asked/write/ok", "ai/decided/write/ok", "ai/asked/write/refused"}
	if len(got) != len(want) {
		t.Fatalf("want %d rows, got %+v", len(want), got)
	}
	for i, r := range got {
		if r.action() != want[i] || r.UserID != apiparity.OwnerID || r.ClientID != apiparity.AppAIClientID ||
			r.GrantID != apiparity.AppAIGrantID || r.AppName != "Assistant" || r.Source != "app" || r.Count != 1 ||
			r.ResourceType.Valid || r.ResourceID.Valid {
			t.Fatalf("row %d: %+v, want %s", i, r, want[i])
		}
	}

	dump := tableText(t, db)
	for _, m := range []string{"SYSTEMMARKER", "PROMPTMARKER", "STATEMARKER", "INSTRMARKER", "CRITMARKER"} {
		if strings.Contains(dump, m) {
			t.Fatalf("audit_events holds %s", m)
		}
	}
}

// tableText is every column of every audit_events row as text.
func tableText(t *testing.T, db *dbtest.DB) string {
	t.Helper()
	rs, err := db.Raw.Query("SELECT * FROM audit_events")
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	cols, err := rs.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for rs.Next() {
		vals := make([]sql.NullString, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rs.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for _, v := range vals {
			b.WriteString(v.String + "\n")
		}
	}
	if err := rs.Err(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}
