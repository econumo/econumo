package activitytest

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/test/apiparity"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

const (
	accountList     = "/api/v1/account/get-account-list"
	tooManyAttempts = "Too many attempts. Try again later."
	foldedAction    = "request/denied/read/refused"
)

func ceilingHarness(t *testing.T, opts ...apiparity.HarnessOption) (*apiparity.Harness, *dbtest.DB) {
	t.Helper()
	db := dbtest.New(t)
	return apiparity.NewHarness(t, db, append([]apiparity.HarnessOption{apiparity.WithActivity()}, opts...)...), db
}

// foldKey is the folded row's key for the harness's fixed clock, which never
// leaves its minute.
func foldKey(grantID string) string {
	return grantID + "@" + apiparity.ClockTime.UTC().Truncate(time.Minute).Format("2006-01-02 15:04")
}

type rawResponse struct {
	status int
	header http.Header
	body   string
}

func send(t *testing.T, h *apiparity.Harness, method, path, token, body string, header map[string]string) rawResponse {
	t.Helper()
	req, err := http.NewRequest(method, h.URL()+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if path == "/mcp" {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return rawResponse{status: resp.StatusCode, header: resp.Header, body: string(raw)}
}

func getAccounts(t *testing.T, h *apiparity.Harness, token string) rawResponse {
	t.Helper()
	return send(t, h, http.MethodGet, accountList, token, "", nil)
}

func require429(t *testing.T, label string, r rawResponse) {
	t.Helper()
	if r.status != http.StatusTooManyRequests || !strings.Contains(r.body, `"message":"`+tooManyAttempts+`"`) {
		t.Fatalf("%s: %d %s, want the frozen 429", label, r.status, r.body)
	}
	if r.header.Get("Retry-After") != "60" {
		t.Fatalf("%s: Retry-After %q, want 60 (the window's whole minute on the fixed clock)", label, r.header.Get("Retry-After"))
	}
	if r.header.Get("WWW-Authenticate") != "" {
		t.Fatalf("%s: a 429 carries no challenge", label)
	}
}

// splitRows separates the ceiling's folded row of a grant from its other rows
// (repeats naming no resource fold under their own "r|" keys).
func splitRows(t *testing.T, got []row, grantID string) (folded *row, others []row) {
	t.Helper()
	for i := range got {
		r := got[i]
		if r.GrantID != grantID {
			continue
		}
		if r.FoldKey.Valid && !strings.HasPrefix(r.FoldKey.String, "r|") {
			if folded != nil {
				t.Fatalf("grant %s has more than one folded row: %+v", grantID, got)
			}
			folded = &r
			continue
		}
		others = append(others, r)
	}
	return folded, others
}

func requireFolded(t *testing.T, folded *row, grantID string, count int) {
	t.Helper()
	if folded == nil {
		t.Fatalf("grant %s: no folded row", grantID)
	}
	if folded.FoldKey.String != foldKey(grantID) || folded.Count != count || folded.action() != foldedAction ||
		folded.ResourceType.Valid || folded.ResourceID.Valid {
		t.Fatalf("grant %s: folded row %+v, want key %s count %d %s", grantID, *folded, foldKey(grantID), count, foldedAction)
	}
}

// requireActions wants n requests of one action; naming no resource, those of
// one minute share a row.
func requireActions(t *testing.T, label string, rs []row, action string, n int) {
	t.Helper()
	if len(rs) != 1 {
		t.Fatalf("%s: %d rows, want one: %+v", label, len(rs), rs)
	}
	if r := rs[0]; r.action() != action || r.Count != n || r.ResourceID.Valid {
		t.Fatalf("%s: row %+v, want %s count %d", label, r, action, n)
	}
}

func TestCeiling_RESTFoldsOverflowIntoOneRow(t *testing.T) {
	h, db := ceilingHarness(t, apiparity.WithAppCeiling(3))
	apiparity.SeedAppWriteTokens(t, h)

	for i := range 3 {
		if r := getAccounts(t, h, apiparity.AppWriteToken); r.status != 200 {
			t.Fatalf("request %d: %d %s", i+1, r.status, r.body)
		}
	}
	for i := range 5 {
		require429(t, "over the ceiling #"+strconv.Itoa(i+1), getAccounts(t, h, apiparity.AppWriteToken))
	}

	got := rows(t, h, db)
	folded, others := splitRows(t, got, apiparity.AppWriteGrantID)
	requireActions(t, "admitted reads", others, "account/read/read/ok", 3)
	requireFolded(t, folded, apiparity.AppWriteGrantID, 5)
	if len(got) != 2 {
		t.Fatalf("want 2 rows, got %+v", got)
	}
}

func TestCeiling_SurvivesTokenRefresh(t *testing.T) {
	h, db := ceilingHarness(t, apiparity.WithAppCeiling(3))
	apiparity.SeedAppWriteTokens(t, h)
	const refreshed = "eco_oat_owner-app-write-token-refreshed-00000000000"
	exp := apiparity.ClockTime.AddDate(1, 0, 0)
	fixture.New(t, db).AccessToken(fixture.AccessToken{UserID: apiparity.OwnerID, Kind: model.TokenKindOAuth,
		TokenHash: appuser.HashAccessToken(refreshed), Name: "Notes", Scope: string(model.TokenScopeWrite),
		ExpiresAt: &exp, GrantID: apiparity.AppWriteGrantID})

	for i, token := range []string{apiparity.AppWriteToken, apiparity.AppWriteToken, refreshed} {
		if r := getAccounts(t, h, token); r.status != 200 {
			t.Fatalf("request %d: %d %s", i+1, r.status, r.body)
		}
	}
	require429(t, "refreshed token", getAccounts(t, h, refreshed))
	require429(t, "first token", getAccounts(t, h, apiparity.AppWriteToken))

	folded, others := splitRows(t, rows(t, h, db), apiparity.AppWriteGrantID)
	requireActions(t, "admitted reads", others, "account/read/read/ok", 3)
	requireFolded(t, folded, apiparity.AppWriteGrantID, 2)
}

func TestCeiling_MCPProtocolCounts(t *testing.T) {
	h, db := ceilingHarness(t, apiparity.WithAppCeiling(3))
	apiparity.SeedMCPToken(t, h)

	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		toolCall("list_accounts", `{}`),
	} {
		if r := send(t, h, http.MethodPost, "/mcp", apiparity.MCPToken, body, nil); r.status != 200 || strings.Contains(r.body, `"isError":true`) {
			t.Fatalf("%s: %d %s", body, r.status, r.body)
		}
	}
	require429(t, "fourth POST", send(t, h, http.MethodPost, "/mcp", apiparity.MCPToken, toolCall("list_accounts", `{}`), nil))

	got := rows(t, h, db)
	folded, others := splitRows(t, got, apiparity.OAuthGrantID)
	requireActions(t, "tool calls", others, "account/read/read/ok", 1)
	requireFolded(t, folded, apiparity.OAuthGrantID, 1)
	if len(got) != 2 {
		t.Fatalf("want 2 rows, got %+v", got)
	}
}

func TestCeiling_OffWhenZero(t *testing.T) {
	h, _ := ceilingHarness(t)
	apiparity.SeedAppWriteTokens(t, h)
	for i := range 20 {
		if r := getAccounts(t, h, apiparity.AppWriteToken); r.status != 200 {
			t.Fatalf("request %d: %d %s", i+1, r.status, r.body)
		}
	}
}

func TestCeiling_LegacyBatchCrossesCeiling(t *testing.T) {
	h, db := ceilingHarness(t, apiparity.WithAppCeiling(3))
	apiparity.SeedMCPToken(t, h)

	calls := make([]string, 5)
	for i := range calls {
		calls[i] = strings.Replace(toolCall("list_accounts", `{}`), `"id":1`, `"id":`+strconv.Itoa(i+1), 1)
	}
	r := send(t, h, http.MethodPost, "/mcp", apiparity.MCPToken, "["+strings.Join(calls, ",")+"]",
		map[string]string{"Mcp-Protocol-Version": "2025-03-26"})
	if r.status != 200 {
		t.Fatalf("batch: %d %s", r.status, r.body)
	}
	if n := strings.Count(r.body, `"jsonrpc"`); n != 5 {
		t.Fatalf("want 5 responses, got %d: %s", n, r.body)
	}
	if n := strings.Count(r.body, `"isError":true`); n != 2 {
		t.Fatalf("want 2 calls over the ceiling, got %d: %s", n, r.body)
	}
	if n := strings.Count(r.body, tooManyAttempts); n != 2 {
		t.Fatalf("the refused calls carry the frozen 429 text, got %d: %s", n, r.body)
	}

	folded, others := splitRows(t, rows(t, h, db), apiparity.OAuthGrantID)
	requireActions(t, "admitted calls", others, "account/read/read/ok", 3)
	requireFolded(t, folded, apiparity.OAuthGrantID, 2)

	// A refusal at the HTTP level in the same minute lands in the same row.
	require429(t, "after the batch", send(t, h, http.MethodPost, "/mcp", apiparity.MCPToken, toolCall("list_accounts", `{}`), nil))
	got := rows(t, h, db)
	folded, _ = splitRows(t, got, apiparity.OAuthGrantID)
	requireFolded(t, folded, apiparity.OAuthGrantID, 3)
	if len(got) != 2 {
		t.Fatalf("want 2 rows, got %+v", got)
	}
}

func TestCeiling_FloodingGrantBesideOthers(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	h, db := ceilingHarness(t, apiparity.WithAppCeiling(3))
	apiparity.SeedAppWriteTokens(t, h)
	apiparity.SeedMCPToken(t, h)

	refused := 0
	for range 200 {
		if getAccounts(t, h, apiparity.AppWriteToken).status == http.StatusTooManyRequests {
			refused++
		}
	}
	if refused != 197 {
		t.Fatalf("refused %d, want 197", refused)
	}
	for i := range 3 {
		if r := send(t, h, http.MethodPost, "/mcp", apiparity.MCPToken, toolCall("list_accounts", `{}`), nil); r.status != 200 {
			t.Fatalf("mcp call %d beside the flood: %d %s", i+1, r.status, r.body)
		}
	}

	got := rows(t, h, db)
	folded, others := splitRows(t, got, apiparity.AppWriteGrantID)
	requireActions(t, "flooding grant", others, "account/read/read/ok", 3)
	requireFolded(t, folded, apiparity.AppWriteGrantID, 197)
	mcpFolded, mcpRows := splitRows(t, got, apiparity.OAuthGrantID)
	requireActions(t, "mcp grant", mcpRows, "account/read/read/ok", 3)
	if mcpFolded != nil {
		t.Fatalf("the other grant was never over its ceiling: %+v", *mcpFolded)
	}
	if len(got) != 3 {
		t.Fatalf("want 3 rows, got %d: %+v", len(got), got)
	}
	if strings.Contains(logs.String(), "app activity dropped") {
		t.Fatalf("nothing may be dropped: %s", logs.String())
	}
}

func TestCeiling_DisabledServerRecordsNothingForMCP(t *testing.T) {
	h, db := ceilingHarness(t, apiparity.WithAppCeiling(1), apiparity.WithOAuthServerOff())
	apiparity.SeedMCPToken(t, h)

	for i := range 2 {
		r := send(t, h, http.MethodPost, "/mcp", apiparity.MCPToken, toolCall("list_accounts", `{}`), nil)
		if r.status != http.StatusUnauthorized || !strings.Contains(r.body, `"message":"Invalid access token"`) {
			t.Fatalf("request %d: %d %s, want the frozen 401 (never the 429: nothing reserved)", i+1, r.status, r.body)
		}
	}
	if got := rows(t, h, db); len(got) != 0 {
		t.Fatalf("a token that never resolves is not recorded, got %+v", got)
	}
}
