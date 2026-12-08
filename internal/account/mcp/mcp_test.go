package mcp_test

import (
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	appaccount "github.com/econumo/econumo/internal/account"
	accountmcp "github.com/econumo/econumo/internal/account/mcp"
	accountrepo "github.com/econumo/econumo/internal/account/repo"
	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/infra/clock"
	operationrepo "github.com/econumo/econumo/internal/infra/operation"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	"github.com/econumo/econumo/internal/test/mcptest"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

func newAccountService(t *testing.T, db *dbtest.DB) *appaccount.Service {
	t.Helper()
	txm := db.TX
	repo := accountrepo.NewRepo(db.Engine, txm)
	folderRepo := accountrepo.NewFolderRepo(db.Engine, txm)
	curLookup := currencyrepo.New(db.Engine, txm)
	accCur := server.NewAccountCurrencyLookup(curLookup)
	accUser := server.NewUserOwnerLookup(userrepo.NewRepo(db.Engine, txm))
	accessRepo := accountrepo.NewAccessRepo(db.Engine, txm)
	opGuard := operationrepo.NewGuard(db.Engine, txm)
	return appaccount.NewService(repo, folderRepo, accessRepo, accCur, accUser, nil, txm, opGuard, clock.New())
}

func TestListAccountsTool(t *testing.T) {
	db := dbtest.NewSQLite(t)
	f := fixture.New(t, db)
	userID := f.User(fixture.User{})
	f.Account(fixture.Account{UserID: userID, Name: "Checking"})

	svc := newAccountService(t, db)

	srv := sdk.NewServer(&sdk.Implementation{Name: "t", Version: "t"}, nil)
	accountmcp.Register(svc)(srv)

	ctx := mcptest.CtxWithUser(t, userID)

	st, ct := sdk.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()

	client := sdk.NewClient(&sdk.Implementation{Name: "c", Version: "t"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	toolRes, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "list_accounts", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("list_accounts: transport error: %v", err)
	}
	if toolRes.IsError {
		t.Fatalf("list_accounts: unexpected error: %#v", toolRes.Content)
	}
	m, ok := toolRes.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("list_accounts: structuredContent is not a map: %#v", toolRes.StructuredContent)
	}
	items, ok := m["items"].([]any)
	if !ok || len(items) == 0 {
		t.Fatalf("list_accounts: missing items: %#v", m)
	}
	item, ok := items[0].(map[string]any)
	if !ok || item["name"] != "Checking" {
		t.Fatalf("list_accounts: expected Checking account, got: %#v", items)
	}
}

func TestCreateAccountTool(t *testing.T) {
	db := dbtest.NewSQLite(t)
	f := fixture.New(t, db)
	userID := f.User(fixture.User{})

	svc := newAccountService(t, db)

	srv := sdk.NewServer(&sdk.Implementation{Name: "t", Version: "t"}, nil)
	accountmcp.Register(svc)(srv)

	ctx := mcptest.CtxWithUser(t, userID)
	st, ct := sdk.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := sdk.NewClient(&sdk.Implementation{Name: "c", Version: "t"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	res, err := cs.CallTool(ctx, &sdk.CallToolParams{
		Name: "create_account",
		Arguments: map[string]any{
			"name":        "Checking",
			"currency_id": fixture.USD,
			"balance":     "100.00",
		},
	})
	if err != nil {
		t.Fatalf("create_account: transport error: %v", err)
	}
	if res.IsError {
		t.Fatalf("create_account: unexpected error: %#v", res.Content)
	}
	m, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("create_account: structuredContent is not a map: %#v", res.StructuredContent)
	}
	if m["name"] != "Checking" {
		t.Fatalf("create_account: name = %#v, want Checking", m["name"])
	}
	if m["id"] == "" || m["id"] == nil {
		t.Fatalf("create_account: empty id: %#v", m)
	}

	listRes, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "list_accounts", Arguments: map[string]any{}})
	if err != nil || listRes.IsError {
		t.Fatalf("list_accounts: %v %#v", err, listRes)
	}
	items, _ := listRes.StructuredContent.(map[string]any)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("list_accounts: want 1 account, got %#v", items)
	}
	if icon := items[0].(map[string]any)["icon"]; icon != "radio_button_unchecked" {
		t.Fatalf("list_accounts: icon = %#v, want the placeholder radio_button_unchecked", icon)
	}
}

func TestCreateAccountToolWithFolderID(t *testing.T) {
	db := dbtest.NewSQLite(t)
	f := fixture.New(t, db)
	userID := f.User(fixture.User{})
	folderID := f.Folder(fixture.Folder{UserID: userID})

	svc := newAccountService(t, db)

	srv := sdk.NewServer(&sdk.Implementation{Name: "t", Version: "t"}, nil)
	accountmcp.Register(svc)(srv)

	ctx := mcptest.CtxWithUser(t, userID)
	st, ct := sdk.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := sdk.NewClient(&sdk.Implementation{Name: "c", Version: "t"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	res, err := cs.CallTool(ctx, &sdk.CallToolParams{
		Name: "create_account",
		Arguments: map[string]any{
			"name":        "Savings",
			"currency_id": fixture.USD,
			"balance":     "50.00",
			"folder_id":   folderID,
		},
	})
	if err != nil {
		t.Fatalf("create_account: transport error: %v", err)
	}
	if res.IsError {
		t.Fatalf("create_account: unexpected error: %#v", res.Content)
	}
	m, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("create_account: structuredContent is not a map: %#v", res.StructuredContent)
	}
	if m["name"] != "Savings" {
		t.Fatalf("create_account: name = %#v, want Savings", m["name"])
	}
	if m["id"] == "" || m["id"] == nil {
		t.Fatalf("create_account: empty id: %#v", m)
	}
}

func TestCreateAccountToolKind(t *testing.T) {
	db := dbtest.NewSQLite(t)
	f := fixture.New(t, db)
	userID := f.User(fixture.User{})
	folderID := f.Folder(fixture.Folder{UserID: userID})

	srv := sdk.NewServer(&sdk.Implementation{Name: "t", Version: "t"}, nil)
	accountmcp.Register(newAccountService(t, db))(srv)

	ctx := mcptest.CtxWithUser(t, userID)
	st, ct := sdk.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "c", Version: "t"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	create := func(extra map[string]any) *sdk.CallToolResult {
		t.Helper()
		args := map[string]any{"name": "Acct", "currency_id": fixture.USD, "folder_id": folderID}
		for k, v := range extra {
			args[k] = v
		}
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "create_account", Arguments: args})
		if err != nil {
			t.Fatalf("create_account: %v", err)
		}
		return res
	}
	count := func() int {
		t.Helper()
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "list_accounts", Arguments: map[string]any{}})
		if err != nil || res.IsError {
			t.Fatalf("list_accounts: %v %#v", err, res)
		}
		return len(res.StructuredContent.(map[string]any)["items"].([]any))
	}
	errText := func(res *sdk.CallToolResult) string {
		t.Helper()
		if !res.IsError {
			t.Fatalf("want a tool error, got %#v", res.StructuredContent)
		}
		return res.Content[0].(*sdk.TextContent).Text
	}

	res := create(map[string]any{"kind": "credit_card", "negative_limit": "500"})
	if res.IsError {
		t.Fatalf("credit_card: %#v", res.Content[0].(*sdk.TextContent).Text)
	}
	m := res.StructuredContent.(map[string]any)
	if m["kind"] != "credit_card" || m["negative_limit"] != "500" {
		t.Fatalf("credit_card result = %#v", m)
	}

	res = create(nil)
	m = res.StructuredContent.(map[string]any)
	if res.IsError || m["kind"] != "none" || m["negative_limit"] != nil {
		t.Fatalf("default result = %#v", m)
	}
	if _, present := m["negative_limit"]; !present {
		t.Fatalf("negative_limit must be present as null: %#v", m)
	}

	res = create(map[string]any{"kind": "checking", "negative_limit": "0"})
	if m = res.StructuredContent.(map[string]any); res.IsError || m["negative_limit"] != "0" {
		t.Fatalf("zero limit result = %#v", res)
	}
	before := count()

	for name, extra := range map[string]map[string]any{
		"empty kind": {"kind": ""},
		"null kind":  {"kind": nil},
	} {
		if txt := errText(create(extra)); !strings.Contains(txt, "Choose an account type from the list.") {
			t.Fatalf("%s: error = %s", name, txt)
		}
	}
	if txt := errText(create(map[string]any{"kind": "checking", "negative_limit": ""})); !strings.Contains(txt, "Enter a number of zero or more, like 2000.") {
		t.Fatalf("empty limit: error = %s", txt)
	}
	if txt := errText(create(map[string]any{"kind": "savings", "negative_limit": "10"})); !strings.Contains(txt, "This account type has no overdraft or credit limit.") {
		t.Fatalf("savings limit: error = %s", txt)
	}
	if after := count(); after != before {
		t.Fatalf("rejected creates stored accounts: %d -> %d", before, after)
	}

	listRes, _ := cs.CallTool(ctx, &sdk.CallToolParams{Name: "list_accounts", Arguments: map[string]any{}})
	item := listRes.StructuredContent.(map[string]any)["items"].([]any)[0].(map[string]any)
	if _, ok := item["kind"]; !ok {
		t.Fatalf("list_accounts item lacks kind: %#v", item)
	}
	if _, ok := item["negativeLimit"]; !ok {
		t.Fatalf("list_accounts item lacks negativeLimit: %#v", item)
	}

	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name != "create_account" {
			continue
		}
		b, _ := json.Marshal(tool.InputSchema)
		for _, want := range []string{`"kind"`, `"negative_limit"`} {
			if !strings.Contains(string(b), want) {
				t.Fatalf("schema lacks %s: %s", want, b)
			}
		}
	}
}
