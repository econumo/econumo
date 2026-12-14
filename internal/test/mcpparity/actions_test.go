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

// toolActions pins every MCP tool's activity action. A tool added, removed or
// reclassified changes this table on purpose.
var toolActions = map[string]activity.Action{
	"add_budget_account":       {Subject: activity.SubjectBudgetAccount, Verb: activity.VerbAdded, Kind: activity.KindWrite},
	"archive_budget":           {Subject: activity.SubjectBudget, Verb: activity.VerbArchived, Kind: activity.KindWrite},
	"bulk_update_transactions": {Subject: activity.SubjectTransaction, Verb: activity.VerbChanged, Kind: activity.KindWrite},
	"clone_budget":             {Subject: activity.SubjectBudget, Verb: activity.VerbCopied, Kind: activity.KindWrite},
	"create_account":           {Subject: activity.SubjectAccount, Verb: activity.VerbAdded, Kind: activity.KindWrite},
	"create_budget":            {Subject: activity.SubjectBudget, Verb: activity.VerbAdded, Kind: activity.KindWrite},
	"create_budget_comment":    {Subject: activity.SubjectComment, Verb: activity.VerbAdded, Kind: activity.KindWrite},
	"create_category":          {Subject: activity.SubjectCategory, Verb: activity.VerbAdded, Kind: activity.KindWrite},
	"create_envelope":          {Subject: activity.SubjectEnvelope, Verb: activity.VerbAdded, Kind: activity.KindWrite},
	"create_folder":            {Subject: activity.SubjectBudgetFolder, Verb: activity.VerbAdded, Kind: activity.KindWrite},
	"create_label":             {Subject: activity.SubjectLabel, Verb: activity.VerbAdded, Kind: activity.KindWrite},
	"create_payee":             {Subject: activity.SubjectPayee, Verb: activity.VerbAdded, Kind: activity.KindWrite},
	"create_tag":               {Subject: activity.SubjectTag, Verb: activity.VerbAdded, Kind: activity.KindWrite},
	"create_transaction":       {Subject: activity.SubjectTransaction, Verb: activity.VerbAdded, Kind: activity.KindWrite},
	"delete_budget_comment":    {Subject: activity.SubjectComment, Verb: activity.VerbDeleted, Kind: activity.KindWrite},
	"delete_transaction":       {Subject: activity.SubjectTransaction, Verb: activity.VerbDeleted, Kind: activity.KindWrite},
	"get_budget":               {Subject: activity.SubjectBudget, Verb: activity.VerbRead, Kind: activity.KindRead},
	"get_budget_plan":          {Subject: activity.SubjectPlan, Verb: activity.VerbRead, Kind: activity.KindRead},
	"get_user":                 {Subject: activity.SubjectProfile, Verb: activity.VerbRead, Kind: activity.KindRead},
	"list_accounts":            {Subject: activity.SubjectAccount, Verb: activity.VerbRead, Kind: activity.KindRead},
	"list_budget_comments":     {Subject: activity.SubjectComment, Verb: activity.VerbRead, Kind: activity.KindRead},
	"list_budgets":             {Subject: activity.SubjectBudget, Verb: activity.VerbRead, Kind: activity.KindRead},
	"list_categories":          {Subject: activity.SubjectCategory, Verb: activity.VerbRead, Kind: activity.KindRead},
	"list_connections":         {Subject: activity.SubjectConnection, Verb: activity.VerbRead, Kind: activity.KindRead},
	"list_currencies":          {Subject: activity.SubjectCurrency, Verb: activity.VerbRead, Kind: activity.KindRead},
	"list_labels":              {Subject: activity.SubjectLabel, Verb: activity.VerbRead, Kind: activity.KindRead},
	"list_payees":              {Subject: activity.SubjectPayee, Verb: activity.VerbRead, Kind: activity.KindRead},
	"list_tags":                {Subject: activity.SubjectTag, Verb: activity.VerbRead, Kind: activity.KindRead},
	"list_transactions":        {Subject: activity.SubjectTransaction, Verb: activity.VerbRead, Kind: activity.KindRead},
	"merge_category":           {Subject: activity.SubjectCategory, Verb: activity.VerbMerged, Kind: activity.KindWrite},
	"merge_label":              {Subject: activity.SubjectLabel, Verb: activity.VerbMerged, Kind: activity.KindWrite},
	"merge_payee":              {Subject: activity.SubjectPayee, Verb: activity.VerbMerged, Kind: activity.KindWrite},
	"merge_tag":                {Subject: activity.SubjectTag, Verb: activity.VerbMerged, Kind: activity.KindWrite},
	"move_element":             {Subject: activity.SubjectBudgetElement, Verb: activity.VerbMoved, Kind: activity.KindWrite},
	"remove_budget_account":    {Subject: activity.SubjectBudgetAccount, Verb: activity.VerbRemoved, Kind: activity.KindWrite},
	"set_category_archived":    {Subject: activity.SubjectCategory, Verb: activity.VerbArchived, Kind: activity.KindWrite},
	"set_label_archived":       {Subject: activity.SubjectLabel, Verb: activity.VerbArchived, Kind: activity.KindWrite},
	"set_limit":                {Subject: activity.SubjectPlan, Verb: activity.VerbChanged, Kind: activity.KindWrite},
	"set_payee_archived":       {Subject: activity.SubjectPayee, Verb: activity.VerbArchived, Kind: activity.KindWrite},
	"set_tag_archived":         {Subject: activity.SubjectTag, Verb: activity.VerbArchived, Kind: activity.KindWrite},
	"unarchive_budget":         {Subject: activity.SubjectBudget, Verb: activity.VerbUnarchived, Kind: activity.KindWrite},
	"update_budget":            {Subject: activity.SubjectBudget, Verb: activity.VerbChanged, Kind: activity.KindWrite},
	"update_budget_comment":    {Subject: activity.SubjectComment, Verb: activity.VerbChanged, Kind: activity.KindWrite},
	"update_category":          {Subject: activity.SubjectCategory, Verb: activity.VerbChanged, Kind: activity.KindWrite},
	"update_envelope":          {Subject: activity.SubjectEnvelope, Verb: activity.VerbChanged, Kind: activity.KindWrite},
	"update_folder":            {Subject: activity.SubjectBudgetFolder, Verb: activity.VerbChanged, Kind: activity.KindWrite},
	"update_label":             {Subject: activity.SubjectLabel, Verb: activity.VerbChanged, Kind: activity.KindWrite},
	"update_payee":             {Subject: activity.SubjectPayee, Verb: activity.VerbChanged, Kind: activity.KindWrite},
	"update_tag":               {Subject: activity.SubjectTag, Verb: activity.VerbChanged, Kind: activity.KindWrite},
	"update_transaction":       {Subject: activity.SubjectTransaction, Verb: activity.VerbChanged, Kind: activity.KindWrite},
}

func TestEveryToolHasItsActivityAction(t *testing.T) {
	listed := map[string]bool{}
	for _, tl := range listTools(t) {
		listed[tl.Name] = true
		want, pinned := toolActions[tl.Name]
		if !pinned {
			t.Errorf("%s: not in toolActions; add it with its subject, verb and kind", tl.Name)
		}
		a, ok := webmcp.ToolActionFor(tl.Name)
		if !ok {
			t.Errorf("%s: no activity action; register it with webmcp.AddTool", tl.Name)
			continue
		}
		if pinned && a != want {
			t.Errorf("%s: action = %+v, want %+v", tl.Name, a, want)
		}
		readOnly := tl.Annotations != nil && tl.Annotations.ReadOnlyHint
		if readOnly != (a.Kind == activity.KindRead) {
			t.Errorf("%s: readOnlyHint = %v but activity kind = %q", tl.Name, readOnly, a.Kind)
		}
	}
	for name := range toolActions {
		if !listed[name] {
			t.Errorf("%s: in toolActions but tools/list does not offer it", name)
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
	for _, a := range []activity.Action{
		middleware.TokenRouteAction("POST", middleware.IngestPathPrefix+"apple-wallet-event"),
		middleware.TokenRouteAction("GET", "/api/v1/user/get-session-list"),
		middleware.TokenRouteAction("POST", "/api/v1/user/update-password"),
	} {
		subjects[a.Subject] = true
		verbs[a.Verb] = true
	}
	for _, tl := range listTools(t) {
		if a, ok := webmcp.ToolActionFor(tl.Name); ok {
			subjects[a.Subject] = true
			verbs[a.Verb] = true
		}
	}
	for _, s := range activity.Subjects() {
		if !subjects[s] {
			t.Errorf("subject %q is used by no app route, no personal-token route and no MCP tool", s)
		}
	}
	for _, v := range activity.Verbs() {
		if !verbs[v] {
			t.Errorf("verb %q is used by no app route, no personal-token route and no MCP tool", v)
		}
	}
}
