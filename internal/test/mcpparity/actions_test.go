package mcpparity_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/test/apiparity"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
	webmcp "github.com/econumo/econumo/internal/web/mcp"
	"github.com/econumo/econumo/internal/web/middleware"
)

type listedTool struct {
	Name        string `json:"name"`
	Annotations *struct {
		ReadOnlyHint bool `json:"readOnlyHint"`
	} `json:"annotations"`
}

func listTools(t *testing.T) []listedTool {
	t.Helper()
	db := dbtest.NewSQLite(t)
	h := apiparity.NewHarness(t, db)
	f := fixture.New(t, db)

	userID := f.User(fixture.User{Email: "actions-mcp@example.test"})
	token := "eco_ses_u" + userID + "000000"
	exp := apiparity.ClockTime.Add(appuser.SessionTTL)
	f.AccessToken(fixture.AccessToken{
		UserID: userID, Kind: model.TokenKindSession,
		TokenHash: appuser.HashAccessToken(token), UserAgent: "actions-mcp", ExpiresAt: &exp,
	})

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	req, err := http.NewRequest(http.MethodPost, h.URL()+"/mcp", bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", resp.StatusCode, raw)
	}
	var env struct {
		Result struct {
			Tools []listedTool `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode tools/list: %v; body = %s", err, raw)
	}
	return env.Result.Tools
}

func TestEveryToolHasAnActivityAction(t *testing.T) {
	tools := listTools(t)
	if len(tools) != 50 {
		t.Fatalf("tools/list returned %d tools, want 50", len(tools))
	}
	for _, tl := range tools {
		a, ok := webmcp.ToolActionFor(tl.Name)
		if !ok {
			t.Errorf("%s: no activity action; register it with webmcp.AddTool", tl.Name)
			continue
		}
		readOnly := tl.Annotations != nil && tl.Annotations.ReadOnlyHint
		if readOnly != (a.Kind == activity.KindRead) {
			t.Errorf("%s: readOnlyHint = %v but activity kind = %q", tl.Name, readOnly, a.Kind)
		}
	}
}

func TestActivityCodesAreAllUsed(t *testing.T) {
	subjects := map[activity.Subject]bool{activity.SubjectRequest: true}
	verbs := map[activity.Verb]bool{activity.VerbDenied: true}
	for _, r := range middleware.AppAccessRoutes {
		subjects[r.Subject] = true
		verbs[r.Verb] = true
	}
	for _, tl := range listTools(t) {
		if a, ok := webmcp.ToolActionFor(tl.Name); ok {
			subjects[a.Subject] = true
			verbs[a.Verb] = true
		}
	}
	for _, s := range activity.Subjects() {
		if !subjects[s] {
			t.Errorf("subject %q is used by no app route and no MCP tool", s)
		}
	}
	for _, v := range activity.Verbs() {
		if !verbs[v] {
			t.Errorf("verb %q is used by no app route and no MCP tool", v)
		}
	}
}
