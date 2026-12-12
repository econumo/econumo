package activitytest

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/apiparity"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

func requireTokenRows(t *testing.T, got []row, tokenID, name string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("want %d rows %v, got %+v", len(want), want, got)
	}
	for i, r := range got {
		if r.action() != want[i] || r.Source != "token" || r.ClientID != tokenID || r.GrantID != tokenID ||
			r.AppName != name || r.UserID != apiparity.OwnerID || r.FoldKey.Valid == r.ResourceID.Valid {
			t.Fatalf("row %d: got %+v, want %s by token %s %q", i, r, want[i], tokenID, name)
		}
	}
}

func TestActivityRecording_FullPersonalToken(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedFullPAT(t, h)

	status, body := post(t, h, apiparity.FullPATToken, "/api/v1/transaction/create-transaction", expense(apiparity.OwnerAccount, "coffee"))
	wantStatus(t, "create-transaction", status, 200, body)
	txID := itemID(t, body)
	status, body = h.Call(t, http.MethodGet, "/api/v1/account/get-account-list", apiparity.FullPATToken, nil)
	wantStatus(t, "get-account-list", status, 200, body)
	// App-denied, but named in the app table: the entry keeps its wording.
	status, body = post(t, h, apiparity.FullPATToken, "/api/v1/tag/create-tag", map[string]any{"id": vo.NewId().String(), "name": "Trip"})
	wantStatus(t, "create-tag", status, 200, body)
	// Routes no app may call: the viewer itself (session only, so refused) and
	// a password change with an empty body (refused by validation).
	status, body = h.Call(t, http.MethodGet, "/api/v1/apps/get-app-activity-list", apiparity.FullPATToken, nil)
	wantStatus(t, "get-app-activity-list", status, 401, body)
	status, body = post(t, h, apiparity.FullPATToken, "/api/v1/user/update-password", map[string]any{})
	wantStatus(t, "update-password", status, 400, body)

	got := rows(t, h, db)
	requireTokenRows(t, got, apiparity.FullPATTokenID, "Full",
		"transaction/added/write/ok", "account/read/read/ok", "tag/added/write/ok", "request/read/read/refused", "request/sent/write/refused")
	if got[0].ResourceType.String != "transaction" || got[0].ResourceID.String != txID {
		t.Fatalf("the write names its transaction, got %+v", got[0])
	}
	for _, r := range append([]row{got[1]}, got[3:]...) {
		if r.ResourceType.Valid || r.ResourceID.Valid {
			t.Fatalf("only the writes name a resource, got %+v", r)
		}
	}
}

func TestActivityRecording_IngestPersonalToken(t *testing.T) {
	h, db := newHarness(t)

	status, body := h.Call(t, http.MethodPost, "/api/v1/import/ingest-apple-wallet-event", apiparity.IngestToken, map[string]any{})
	ingestOutcome := "ok"
	if status >= 400 {
		ingestOutcome = "refused"
	}
	if status >= 500 {
		t.Fatalf("ingest: %d %s", status, body)
	}
	status, body = h.Call(t, http.MethodGet, "/api/v1/account/get-account-list", apiparity.IngestToken, nil)
	wantStatus(t, "ingest token outside ingest", status, 401, body)

	requireTokenRows(t, rows(t, h, db), apiparity.IngestTokenID, "Phone shortcut",
		"import_event/received/write/"+ingestOutcome, "request/denied/read/refused")
}

func TestActivityRecording_DeadPersonalTokenNotRecorded(t *testing.T) {
	h, db := newHarness(t)
	expired := apiparity.ClockTime.Add(-time.Hour)
	const raw = "eco_pat_owner-expired-pat-00000000000000000000000000"
	fixture.New(t, db).AccessToken(fixture.AccessToken{UserID: apiparity.OwnerID, Kind: model.TokenKindPersonal,
		TokenHash: appuser.HashAccessToken(raw), Name: "Old", ExpiresAt: &expired})

	status, body := h.Call(t, http.MethodGet, "/api/v1/account/get-account-list", raw, nil)
	wantStatus(t, "expired token", status, 401, body)
	if got := rows(t, h, db); len(got) != 0 {
		t.Fatalf("a dead token belongs to no one, got %+v", got)
	}
}

func TestActivityRecording_PersonalTokenOnMCP(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedFullPAT(t, h)

	if status, out := postMCP(t, h, apiparity.FullPATToken, toolCall("list_accounts", `{}`)); status != 200 || strings.Contains(out, `"isError":true`) {
		t.Fatalf("list_accounts: %d %s", status, out)
	}
	requireTokenRows(t, rows(t, h, db), apiparity.FullPATTokenID, "Full", "account/read/read/ok")
}

func TestActivityList_PersonalTokenRowsOutliveTheToken(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedFullPAT(t, h)
	h.Call(t, http.MethodGet, "/api/v1/account/get-account-list", apiparity.FullPATToken, nil)
	h.FlushActivity(t)
	db.Exec(t, db.Rebind(`DELETE FROM access_tokens WHERE id = ?`), apiparity.FullPATTokenID)

	type list struct {
		Data struct {
			Items []struct {
				ClientID, AppName, Source, Subject string
			} `json:"items"`
			Apps []struct{ ID, Name, Source string } `json:"apps"`
		} `json:"data"`
	}
	read := func(query string) list {
		t.Helper()
		status, body := h.Call(t, http.MethodGet, "/api/v1/apps/get-app-activity-list"+query, apiparity.OwnerToken, nil)
		wantStatus(t, "get-app-activity-list", status, 200, body)
		var out list
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, q := range []string{"", "?appId=" + apiparity.FullPATTokenID} {
		got := read(q)
		if len(got.Data.Apps) != 1 || got.Data.Apps[0].ID != apiparity.FullPATTokenID || got.Data.Apps[0].Name != "Full" || got.Data.Apps[0].Source != "token" {
			t.Fatalf("%q: apps %+v", q, got.Data.Apps)
		}
		if len(got.Data.Items) != 1 || got.Data.Items[0].ClientID != apiparity.FullPATTokenID || got.Data.Items[0].Source != "token" ||
			got.Data.Items[0].AppName != "Full" || got.Data.Items[0].Subject != "account" {
			t.Fatalf("%q: items %+v", q, got.Data.Items)
		}
	}
}
