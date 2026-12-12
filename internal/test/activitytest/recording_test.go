package activitytest

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/apiparity"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.DiscardHandler))
	os.Exit(m.Run())
}

type row struct {
	UserID, ClientID, GrantID, AppName string
	Source                             string
	Subject, Verb, Kind, Outcome       string
	Count                              int
	ResourceType, ResourceID, FoldKey  sql.NullString
}

func (r row) action() string { return r.Subject + "/" + r.Verb + "/" + r.Kind + "/" + r.Outcome }

func newHarness(t *testing.T) (*apiparity.Harness, *dbtest.DB) {
	t.Helper()
	db := dbtest.New(t)
	return apiparity.NewHarness(t, db, apiparity.WithActivity()), db
}

// rows flushes the recorder and returns every app_activity row in id order:
// no filter, so a second record of the same request cannot hide.
func rows(t *testing.T, h *apiparity.Harness, db *dbtest.DB) []row {
	t.Helper()
	h.FlushActivity(t)
	q := db.Rebind(`SELECT user_id, client_id, grant_id, app_name, source, subject, verb, kind, outcome, count,
		resource_type, resource_id, fold_key FROM app_activity ORDER BY id`)
	rs, err := db.Raw.Query(q)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []row
	for rs.Next() {
		var r row
		if err := rs.Scan(&r.UserID, &r.ClientID, &r.GrantID, &r.AppName, &r.Source, &r.Subject, &r.Verb, &r.Kind, &r.Outcome,
			&r.Count, &r.ResourceType, &r.ResourceID, &r.FoldKey); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rs.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func post(t *testing.T, h *apiparity.Harness, token, path string, body any) (int, []byte) {
	t.Helper()
	return h.Call(t, http.MethodPost, path, token, body)
}

func postMCP(t *testing.T, h *apiparity.Harness, token, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, h.URL()+"/mcp", strings.NewReader(body))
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
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(raw)
}

func toolCall(name, args string) string {
	return `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
}

func itemID(t *testing.T, body []byte) string {
	t.Helper()
	var out struct {
		Data struct {
			Item struct {
				ID string `json:"id"`
			} `json:"item"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Data.Item.ID == "" {
		t.Fatalf("no data.item.id in %s (%v)", body, err)
	}
	return out.Data.Item.ID
}

func expense(accountID, description string) map[string]any {
	return map[string]any{"id": vo.NewId().String(), "type": "expense", "amount": "5.00", "accountId": accountID,
		"categoryId": apiparity.CatFood, "date": "2024-04-04 10:00:00", "description": description}
}

func wantStatus(t *testing.T, label string, got, want int, body []byte) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: status %d, want %d: %s", label, got, want, body)
	}
}

func TestActivityRecording_RESTWriteToken(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedAppWriteTokens(t, h)

	status, body := post(t, h, apiparity.AppWriteToken, "/api/v1/transaction/create-transaction", expense(apiparity.OwnerAccount, "coffee"))
	wantStatus(t, "create-transaction", status, 200, body)
	txID := itemID(t, body)

	got := rows(t, h, db)
	if len(got) != 1 {
		t.Fatalf("want exactly one row, got %+v", got)
	}
	r := got[0]
	if r.UserID != apiparity.OwnerID || r.ClientID != apiparity.AppGlobalClientID || r.GrantID != apiparity.AppWriteGrantID ||
		r.AppName != "Notes" || r.action() != "transaction/added/write/ok" || r.Count != 1 ||
		r.ResourceType.String != "transaction" || r.ResourceID.String != txID || r.FoldKey.Valid {
		t.Fatalf("unexpected row %+v (transaction %s)", r, txID)
	}
}

// Apps may not create accounts; a full personal token may, and its entry keeps
// the account wording and resource.
func TestActivityRecording_RESTCreateAccountResource(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedFullPAT(t, h)

	status, body := post(t, h, apiparity.FullPATToken, "/api/v1/account/create-account", map[string]any{
		"id": vo.NewId().String(), "name": "Travel", "icon": "bank", "currencyId": apiparity.USD, "folderId": apiparity.OwnerFolder})
	wantStatus(t, "create-account", status, 200, body)
	accountID := itemID(t, body)

	got := rows(t, h, db)
	if len(got) != 1 || got[0].action() != "account/added/write/ok" ||
		got[0].ResourceType.String != "account" || got[0].ResourceID.String != accountID {
		t.Fatalf("want one account/added row naming %s, got %+v", accountID, got)
	}
}

func TestActivityRecording_SessionNotRecorded(t *testing.T) {
	h, db := newHarness(t)

	status, body := post(t, h, apiparity.OwnerToken, "/api/v1/transaction/create-transaction", expense(apiparity.OwnerAccount, "lunch"))
	wantStatus(t, "session create-transaction", status, 200, body)
	h.Call(t, http.MethodGet, "/api/v1/account/get-account-list", apiparity.OwnerToken, nil)

	if got := rows(t, h, db); len(got) != 0 {
		t.Fatalf("a session is not app activity, got %+v", got)
	}
}

func TestActivityRecording_MCPToolCalls(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedMCPToken(t, h)

	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
	} {
		if status, out := postMCP(t, h, apiparity.MCPToken, body); status != 200 {
			t.Fatalf("protocol request: %d %s", status, out)
		}
	}
	if status, out := postMCP(t, h, apiparity.MCPToken, toolCall("list_accounts", `{}`)); status != 200 || strings.Contains(out, `"isError":true`) {
		t.Fatalf("list_accounts: %d %s", status, out)
	}
	if status, out := postMCP(t, h, apiparity.MCPToken, toolCall("create_category", `{"name":"MCP Category","type":"expense","icon":"coffee"}`)); status != 200 || strings.Contains(out, `"isError":true`) {
		t.Fatalf("create_category: %d %s", status, out)
	}
	_, unarchive := postMCP(t, h, apiparity.MCPToken, toolCall("set_category_archived", `{"id":"`+apiparity.CatFood+`","archived":false}`))
	unarchiveOutcome := "ok"
	if strings.Contains(unarchive, `"isError":true`) {
		unarchiveOutcome = "refused"
	}

	got := rows(t, h, db)
	want := []string{"account/read/read/ok", "category/added/write/ok", "category/unarchived/write/" + unarchiveOutcome}
	if len(got) != len(want) {
		t.Fatalf("want exactly %d rows (protocol traffic and the HTTP level record nothing), got %+v", len(want), got)
	}
	for i, r := range got {
		if r.action() != want[i] || r.ClientID != apiparity.OAuthClientID || r.GrantID != apiparity.OAuthGrantID ||
			r.AppName != "Claude" || r.UserID != apiparity.OwnerID {
			t.Fatalf("row %d: got %+v, want %s", i, r, want[i])
		}
	}
}

func TestActivityRecording_MCPWriteTokenRefused(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedAppWriteTokens(t, h)

	if status, out := postMCP(t, h, apiparity.AppWriteToken, toolCall("list_accounts", `{}`)); status != 401 {
		t.Fatalf("a write token on /mcp: %d %s", status, out)
	}
	got := rows(t, h, db)
	if len(got) != 1 || got[0].action() != "request/denied/write/refused" || got[0].ResourceType.Valid || got[0].ResourceID.Valid {
		t.Fatalf("want one generic refused row without a resource, got %+v", got)
	}
}

func TestActivityRecording_SharedAccountIsolation(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedAppWriteTokens(t, h)

	// The owner's categories are not the shared account's: no category.
	shared := expense(apiparity.SharedAccount, "shared")
	delete(shared, "categoryId")
	status, body := post(t, h, apiparity.AppWriteToken, "/api/v1/transaction/create-transaction", shared)
	wantStatus(t, "create on the shared account", status, 200, body)

	got := rows(t, h, db)
	if len(got) != 1 || got[0].UserID != apiparity.OwnerID || got[0].action() != "transaction/added/write/ok" {
		t.Fatalf("the row belongs to the token's user, got %+v", got)
	}
	for _, r := range got {
		if r.UserID == apiparity.GuestID {
			t.Fatalf("the account owner must not get the app's row: %+v", r)
		}
	}
}

// bulk_update_transactions writes through the repository, not a reporting use
// case: this proves a bulk write reports nothing. Two distinct reports in one
// request are covered by TestActivityRecording_TwoReportsInOneRequestNameNothing.
func TestActivityRecording_BulkWriteReportsNothing(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedMCPToken(t, h)

	args := fmt.Sprintf(`{"ids":["%s","%s"],"tag_id":"%s"}`, apiparity.Txn1, apiparity.Txn2, apiparity.TagWork)
	if status, out := postMCP(t, h, apiparity.MCPToken, toolCall("bulk_update_transactions", args)); status != 200 || strings.Contains(out, `"isError":true`) {
		t.Fatalf("bulk_update_transactions: %d %s", status, out)
	}
	got := rows(t, h, db)
	if len(got) != 1 || got[0].Subject != "transaction" || got[0].Outcome != "ok" || got[0].ResourceType.Valid || got[0].ResourceID.Valid {
		t.Fatalf("a bulk write names no single resource, got %+v", got)
	}
}

func TestActivityRecording_NoOpMoveReportsNothing(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedFullPAT(t, h)
	guestPrivate := fixture.New(t, db).Account(fixture.Account{UserID: apiparity.GuestID, CurrencyID: apiparity.USD, Name: "Guest only"})

	for _, id := range []string{vo.NewId().String(), guestPrivate} {
		status, body := post(t, h, apiparity.FullPATToken, "/api/v1/account/move-account",
			map[string]any{"id": id, "afterId": nil, "folderId": apiparity.OwnerFolder})
		wantStatus(t, "move-account "+id, status, 200, body)
	}
	status, body := post(t, h, apiparity.FullPATToken, "/api/v1/account/move-account",
		map[string]any{"id": apiparity.OwnerAccount, "afterId": nil, "folderId": apiparity.OwnerFolder})
	wantStatus(t, "move-account own", status, 200, body)

	// The two moves naming nothing are repeats within the minute: one row.
	got := rows(t, h, db)
	if len(got) != 2 {
		t.Fatalf("want two rows, got %+v", got)
	}
	if r := got[0]; r.action() != "account/moved/write/ok" || r.Count != 2 || r.ResourceType.Valid || r.ResourceID.Valid {
		t.Fatalf("a move of an account the caller cannot see names nothing, got %+v", r)
	}
	if got[1].ResourceType.String != "account" || got[1].ResourceID.String != apiparity.OwnerAccount || got[1].Count != 1 {
		t.Fatalf("a real move names its account, got %+v", got[1])
	}
}

func TestActivityRecording_RefusedGuessedIDHasNoResource(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedAppWriteTokens(t, h)
	apiparity.SeedFullPAT(t, h)
	guestPrivate := fixture.New(t, db).Account(fixture.Account{UserID: apiparity.GuestID, CurrencyID: apiparity.USD, Name: "Guest only"})

	update := expense(apiparity.OwnerAccount, "x")
	update["id"] = vo.NewId().String()
	status, body := post(t, h, apiparity.AppWriteToken, "/api/v1/transaction/update-transaction", update)
	if status == 200 {
		t.Fatalf("update of a guessed transaction id must be refused: %s", body)
	}
	status, body = post(t, h, apiparity.FullPATToken, "/api/v1/account/delete-account", map[string]any{"id": guestPrivate})
	if status == 200 {
		t.Fatalf("delete of another user's private account must be refused: %s", body)
	}
	status, body = post(t, h, apiparity.AppWriteToken, "/api/v1/transaction/delete-transaction", map[string]any{"id": vo.NewId().String()})
	if status == 200 {
		t.Fatalf("delete of a guessed transaction id must be refused: %s", body)
	}

	got := rows(t, h, db)
	if len(got) != 3 {
		t.Fatalf("want three rows, got %+v", got)
	}
	for i, r := range got {
		if r.Outcome != "refused" || r.ResourceType.Valid || r.ResourceID.Valid {
			t.Fatalf("row %d: a refused write names nothing, got %+v", i, r)
		}
	}
}

func TestActivityRecording_DeleteAccountVerbs(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedAppWriteTokens(t, h)
	apiparity.SeedFullPAT(t, h)

	status, body := post(t, h, apiparity.FullPATToken, "/api/v1/account/delete-account", map[string]any{"id": apiparity.SharedAccount})
	wantStatus(t, "delete the shared account", status, 200, body)
	status, body = post(t, h, apiparity.FullPATToken, "/api/v1/account/delete-account", map[string]any{"id": apiparity.AppOwnerPrivateAccount})
	wantStatus(t, "delete an own account", status, 200, body)

	got := rows(t, h, db)
	if len(got) != 2 {
		t.Fatalf("want two rows, got %+v", got)
	}
	if got[0].action() != "account/removed/write/ok" || got[0].ResourceID.String != apiparity.SharedAccount || got[0].ResourceType.String != "account" {
		t.Fatalf("a member's delete removes their access, got %+v", got[0])
	}
	if got[1].action() != "account/deleted/write/ok" || got[1].ResourceID.String != apiparity.AppOwnerPrivateAccount || got[1].ResourceType.String != "account" {
		t.Fatalf("the owner's delete deletes, got %+v", got[1])
	}
}

func TestActivityRecording_NoContentReachesRows(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedAppWriteTokens(t, h)
	apiparity.SeedMCPToken(t, h)
	const marker = "SECRET-MARKER"

	post(t, h, apiparity.AppWriteToken, "/api/v1/transaction/create-transaction", expense(apiparity.OwnerAccount, marker+" 12.34"))
	post(t, h, apiparity.AppWriteToken, "/api/v1/category/create-category",
		map[string]any{"id": vo.NewId().String(), "name": marker + " cat", "type": "expense", "icon": "bank"})
	post(t, h, apiparity.AppWriteToken, "/api/v1/import/create-source?note="+marker, map[string]any{"name": marker})
	invalid := expense(apiparity.OwnerAccount, marker)
	invalid["type"] = marker
	post(t, h, apiparity.AppWriteToken, "/api/v1/transaction/create-transaction", invalid)
	postMCP(t, h, apiparity.MCPToken, toolCall("create_category", `{"name":"`+marker+` tool","type":"expense","icon":"coffee"}`))

	got := rows(t, h, db)
	if len(got) != 4 {
		t.Fatalf("want four rows, got %+v", got)
	}
	for i, r := range got {
		text := strings.Join([]string{r.UserID, r.ClientID, r.GrantID, r.AppName, r.Subject, r.Verb, r.Kind, r.Outcome,
			r.ResourceType.String, r.ResourceID.String, r.FoldKey.String}, "|")
		if strings.Contains(text, marker) {
			t.Fatalf("row %d carries request content: %s", i, text)
		}
		if r.Outcome != "ok" && (r.ResourceType.Valid || r.ResourceID.Valid) {
			t.Fatalf("row %d: a denied or refused row names nothing, got %+v", i, r)
		}
	}
	// The two denied writes in the same minute share one row.
	want := []string{"transaction/added/write/ok", "request/denied/write/refused",
		"transaction/added/write/refused", "category/added/write/ok"}
	for i, r := range got {
		if r.action() != want[i] {
			t.Fatalf("row %d: got %s, want %s (%+v)", i, r.action(), want[i], r)
		}
	}
	if got[0].ResourceType.String != "transaction" || !got[0].ResourceID.Valid || got[1].ResourceType.Valid || got[3].ResourceType.Valid {
		t.Fatalf("only the created transaction is named, got %+v", got)
	}
}

func TestActivityRecording_ReconcileReplaceIsChanged(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedFullPAT(t, h)
	day := func(offset int) string { return apiparity.ClockTime.AddDate(0, 0, offset).Format("2006-01-02") }

	status, body := post(t, h, apiparity.OwnerToken, "/api/v1/debt/create-debt",
		map[string]any{"budgetId": apiparity.Budget, "elementId": apiparity.CatFood, "payment": "105", "schedule": "weekly"})
	wantStatus(t, "create-debt", status, 200, body)
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.Data.ID == "" {
		t.Fatalf("no debt id in %s", body)
	}
	status, body = post(t, h, apiparity.OwnerToken, "/api/v1/debt/update-debt", map[string]any{"id": created.Data.ID,
		"amountBorrowed": "300", "startDate": day(-14), "lastPaymentDate": day(7)})
	wantStatus(t, "set up the debt", status, 200, body)

	for _, balance := range []string{"200", "190"} {
		status, body = post(t, h, apiparity.FullPATToken, "/api/v1/debt/reconcile-debt",
			map[string]any{"id": created.Data.ID, "balance": balance, "balanceDate": day(-3)})
		wantStatus(t, "reconcile "+balance, status, 200, body)
	}

	got := rows(t, h, db)
	if len(got) != 2 || got[0].action() != "debt_statement/added/write/ok" || got[1].action() != "debt_statement/changed/write/ok" {
		t.Fatalf("want added then changed, got %+v", got)
	}
	if got[0].ResourceType.Valid || got[1].ResourceType.Valid {
		t.Fatalf("a statement names no resource, got %+v", got)
	}
}

func TestActivityRecording_NestedPostReportsAfterTheOuterCommit(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedFullPAT(t, h)
	future := apiparity.ClockTime.AddDate(0, 1, 0).Format("2006-01-02 15:04:05")

	status, body := post(t, h, apiparity.OwnerToken, "/api/v1/recurring/create-recurring-transaction", map[string]any{
		"id": vo.NewId().String(), "type": "expense", "amount": "50.00", "accountId": apiparity.OwnerAccount,
		"categoryId": apiparity.CatFood, "schedule": "monthly", "nextPaymentAt": future, "description": "rent"})
	wantStatus(t, "create-recurring-transaction", status, 200, body)
	rtID := itemID(t, body)
	status, body = post(t, h, apiparity.FullPATToken, "/api/v1/recurring/post-recurring-transaction", map[string]any{
		"recurringId": rtID, "id": vo.NewId().String(), "type": "expense", "amount": "50.00",
		"accountId": apiparity.OwnerAccount, "categoryId": apiparity.CatFood, "date": future, "description": "rent"})
	wantStatus(t, "post-recurring-transaction", status, 200, body)

	got := rows(t, h, db)
	if len(got) != 1 || got[0].action() != "recurring/posted/write/ok" || got[0].ResourceType.String != "transaction" {
		t.Fatalf("want one recurring/posted row naming the posted transaction, got %+v", got)
	}
	var posted string
	if err := db.Raw.QueryRow(db.Rebind(`SELECT id FROM transactions WHERE recurring_id = ?`), rtID).Scan(&posted); err != nil {
		t.Fatal(err)
	}
	if got[0].ResourceID.String != posted {
		t.Fatalf("the resource is the committed transaction %s, got %+v", posted, got[0])
	}
}

func TestActivityRecording_CSVImportCreatingAnAccountNamesNothing(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedAppWriteTokens(t, h)

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", "import.csv")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte("Date,Amount,Account,Category\n2026-01-15,12.34,Imported wallet,Food\n2026-01-16,5.00,Imported wallet,Food\n")); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteField("mapping", `{"date":"Date","amount":"Amount","account":"Account","category":"Category"}`); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, h.URL()+"/api/v1/transaction/import-transaction-list", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+apiparity.AppWriteToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	wantStatus(t, "import-transaction-list", resp.StatusCode, 200, body)

	var accounts int
	if err := db.Raw.QueryRow(db.Rebind(`SELECT COUNT(*) FROM accounts WHERE name = ?`), "Imported wallet").Scan(&accounts); err != nil {
		t.Fatal(err)
	}
	if accounts != 1 {
		t.Fatalf("the import must create the account, found %d: %s", accounts, body)
	}
	got := rows(t, h, db)
	if len(got) != 1 || got[0].action() != "transaction/imported/write/ok" || got[0].ResourceType.Valid || got[0].ResourceID.Valid {
		t.Fatalf("an import that created an account and rows names nothing, got %+v", got)
	}
}

// ApplyRule runs AutomatedUpdateTransaction once per matching row, each inside
// its own per-row transaction, and every call reports its transaction after
// that commit (transaction/update.go, ReportCommitted after its WithTx). A rule
// matching one row names that transaction, the control; a rule matching two
// rows makes two distinct reports in one request and names nothing. The
// response's "updated" count and the rows' tags prove the use case ran for
// each row.
func TestActivityRecording_TwoReportsInOneRequestNameNothing(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedFullPAT(t, h)
	f := fixture.New(t, db)
	second := f.Transaction(fixture.Transaction{UserID: apiparity.OwnerID, AccountID: apiparity.OwnerAccount,
		CategoryID: apiparity.CatFood, Type: 0, Amount: "4.00000000", Description: "second"})
	for i, l := range []struct{ tx, payee string }{{apiparity.Txn1, "Activity Cafe A"}, {second, "Activity Cafe B"}} {
		f.ImportTransactionLink(fixture.ImportTransactionLink{SourceID: apiparity.ImportSourcePhone,
			ExternalAccountID: "wallet", ExternalTransactionID: fmt.Sprintf("activity-%d", i), TransactionID: l.tx,
			ExternalPayee: l.payee, ExternalAmount: "4.00000000", ExternalPostedAt: apiparity.ClockTime})
	}
	apply := func(match string, target map[string]any, wantUpdated int) {
		t.Helper()
		ruleID := vo.NewId().String()
		rule := map[string]any{"id": ruleID, "action": "classify", "matchField": "external_payee", "matchType": "contains",
			"matchValue": match, "priority": 1}
		for k, v := range target {
			rule[k] = v
		}
		status, body := post(t, h, apiparity.OwnerToken, "/api/v1/import/create-rule", rule)
		wantStatus(t, "create-rule "+match, status, 200, body)
		status, body = post(t, h, apiparity.FullPATToken, "/api/v1/import/apply-rule",
			map[string]any{"ruleId": ruleID, "scope": "all", "includeEdited": true})
		wantStatus(t, "apply-rule "+match, status, 200, body)
		var applied struct {
			Data struct {
				Updated int `json:"updated"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &applied); err != nil || applied.Data.Updated != wantUpdated {
			t.Fatalf("%s: want %d rows updated, got %s (%v)", match, wantUpdated, body, err)
		}
	}
	apply("Activity Cafe A", map[string]any{"labelIds": []string{apiparity.LabelPersonal}}, 1)
	apply("Activity Cafe", map[string]any{"tagId": apiparity.TagWork}, 2)

	var tagged int
	if err := db.Raw.QueryRow(db.Rebind(`SELECT COUNT(*) FROM transactions WHERE tag_id = ? AND id IN (?, ?)`),
		apiparity.TagWork, apiparity.Txn1, second).Scan(&tagged); err != nil {
		t.Fatal(err)
	}
	if tagged != 2 {
		t.Fatalf("both transactions must carry the tag, %d do", tagged)
	}

	got := rows(t, h, db)
	if len(got) != 2 || got[0].action() != "import_rule/applied/write/ok" || got[1].action() != "import_rule/applied/write/ok" {
		t.Fatalf("want two import_rule/applied rows, got %+v", got)
	}
	if got[0].ResourceType.String != "transaction" || got[0].ResourceID.String != apiparity.Txn1 {
		t.Fatalf("one updated row names its transaction, got %+v", got[0])
	}
	if got[1].ResourceType.Valid || got[1].ResourceID.Valid {
		t.Fatalf("two distinct reports in one request name nothing, got %+v", got[1])
	}
}

func TestActivityRecording_MCPCreateTransactionNamesIt(t *testing.T) {
	h, db := newHarness(t)
	apiparity.SeedMCPToken(t, h)

	status, out := postMCP(t, h, apiparity.MCPToken, toolCall("create_transaction",
		`{"type":"expense","amount":"12.50","account_id":"`+apiparity.OwnerAccount+`","date":"2024-04-02","category_id":"`+apiparity.CatFood+`"}`))
	if status != 200 || strings.Contains(out, `"isError":true`) {
		t.Fatalf("create_transaction: %d %s", status, out)
	}
	var res struct {
		Result struct {
			StructuredContent struct {
				Item struct {
					ID string `json:"id"`
				} `json:"item"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || res.Result.StructuredContent.Item.ID == "" {
		t.Fatalf("no created id in %s (%v)", out, err)
	}

	got := rows(t, h, db)
	if len(got) != 1 || got[0].action() != "transaction/added/write/ok" || got[0].ResourceType.String != "transaction" ||
		got[0].ResourceID.String != res.Result.StructuredContent.Item.ID {
		t.Fatalf("want one transaction/added row naming %s, got %+v", res.Result.StructuredContent.Item.ID, got)
	}
}
