package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

const (
	createTransactionPath = "/api/v1/transaction/create-transaction"
	operationLocked       = "Operation is locked"
)

type idempotencyHarness struct {
	t  *testing.T
	db *dbtest.DB
	f  *fixture.Builder
	ts *httptest.Server
}

func newIdempotencyHarness(t *testing.T, opts ...func(*server.Seams)) idempotencyHarness {
	t.Helper()
	db := dbtest.New(t)
	cfg := config.Config{
		DatabaseDriver:  db.Engine,
		CurrencyBase:    "USD",
		RateLimitWindow: 15 * time.Minute,
	}
	seams := server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)}
	for _, opt := range opts {
		opt(&seams)
	}
	ts := httptest.NewServer(server.BuildAPI(cfg, db.Raw, seams))
	t.Cleanup(ts.Close)
	return idempotencyHarness{t: t, db: db, f: fixture.New(t, db), ts: ts}
}

// seedUser creates a user owning one account and returns its bearer token and
// account id.
func (h idempotencyHarness) seedUser() (token, userID, accountID string) {
	h.t.Helper()
	// Random, not a UUIDv7: the fixture derives emails and option ids from the
	// id's first eight characters, which two v7 ids minted together share.
	userID = h.f.User(fixture.User{ID: uuid.NewString()})
	h.f.DefaultOptions(userID)
	accountID = h.f.Account(fixture.Account{UserID: userID})
	token = "eco_ses_" + uuid.NewString()
	exp := time.Now().UTC().Add(24 * time.Hour)
	h.f.AccessToken(fixture.AccessToken{
		UserID:    userID,
		Kind:      "session",
		TokenHash: appuser.HashAccessToken(token),
		UserAgent: "idempotency-test",
		ExpiresAt: &exp,
	})
	return token, userID, accountID
}

func (h idempotencyHarness) do(method, path, token, key, body string) (int, map[string]any) {
	h.t.Helper()
	req, err := http.NewRequest(method, h.ts.URL+path, strings.NewReader(body))
	if err != nil {
		h.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		h.t.Fatalf("%s %s: response is not JSON: %q", method, path, raw)
	}
	return resp.StatusCode, parsed
}

func (h idempotencyHarness) count(query string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.db.Raw.QueryRow(h.db.Rebind(query), args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

func createBody(accountID string) string {
	return fmt.Sprintf(`{"id":%q,"type":"expense","amount":"10","accountId":%q,"date":"2026-01-02 10:00:00"}`, uuid.NewString(), accountID)
}

func newKey(t *testing.T) string {
	t.Helper()
	k, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	return k.String()
}

func wantStatus(t *testing.T, got int, body map[string]any, want int) {
	t.Helper()
	if got != want {
		t.Fatalf("status = %d, want %d; body: %v", got, want, body)
	}
}

func wantReplay(t *testing.T, status int, body map[string]any) {
	t.Helper()
	wantStatus(t, status, body, http.StatusConflict)
	if body["success"] != false || body["message"] != operationLocked || body["code"] != float64(http.StatusConflict) {
		t.Fatalf("replay envelope = %v", body)
	}
	if errors, ok := body["errors"].(map[string]any); !ok || len(errors) != 0 {
		t.Fatalf("replay errors = %v, want {}", body["errors"])
	}
}

func TestReplayedCreateIsRefusedAndCreatesOneRow(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, _, accountID := h.seedUser()
	key, body := newKey(t), createBody(accountID)

	status, resp := h.do(http.MethodPost, createTransactionPath, token, key, body)
	wantStatus(t, status, resp, http.StatusOK)

	status, resp = h.do(http.MethodPost, createTransactionPath, token, key, body)
	wantReplay(t, status, resp)

	if n := h.count("SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID); n != 1 {
		t.Fatalf("transactions = %d, want 1", n)
	}
}

func TestReplayWithANewBodyIdIsStillRefused(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, _, accountID := h.seedUser()
	key := newKey(t)

	status, resp := h.do(http.MethodPost, createTransactionPath, token, key, createBody(accountID))
	wantStatus(t, status, resp, http.StatusOK)

	status, resp = h.do(http.MethodPost, createTransactionPath, token, key, createBody(accountID))
	wantReplay(t, status, resp)

	if n := h.count("SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID); n != 1 {
		t.Fatalf("transactions = %d, want 1", n)
	}
}

func TestFailedWriteReleasesTheKey(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, accountID := h.seedUser()
	key := newKey(t)

	status, resp := h.do(http.MethodPost, createTransactionPath, token, key, createBody("not-an-account-id"))
	wantStatus(t, status, resp, http.StatusBadRequest)
	if n := h.count("SELECT COUNT(*) FROM idempotency_keys WHERE user_id = ?", userID); n != 0 {
		t.Fatalf("keys after a failed write = %d, want 0", n)
	}

	status, resp = h.do(http.MethodPost, createTransactionPath, token, key, createBody(accountID))
	wantStatus(t, status, resp, http.StatusOK)
}

func TestReplayedDeleteIsRefusedNotNotFound(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, accountID := h.seedUser()
	txID := h.f.Transaction(fixture.Transaction{UserID: userID, AccountID: accountID, Amount: "5.00000000"})
	key, body := newKey(t), fmt.Sprintf(`{"id":%q}`, txID)

	status, resp := h.do(http.MethodPost, "/api/v1/transaction/delete-transaction", token, key, body)
	wantStatus(t, status, resp, http.StatusOK)

	status, resp = h.do(http.MethodPost, "/api/v1/transaction/delete-transaction", token, key, body)
	wantReplay(t, status, resp)
}

func TestReplayedSetLimitIsRefused(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, _ := h.seedUser()
	categoryID := h.f.Category(fixture.Category{UserID: userID})
	budgetID := h.f.Budget(fixture.Budget{UserID: userID, StartedAt: "2024-01-01 00:00:00"})
	h.f.BudgetElement(fixture.BudgetElement{BudgetID: budgetID, ExternalID: categoryID, Type: 1})
	key := newKey(t)
	body := fmt.Sprintf(`{"budgetId":%q,"elementId":%q,"period":"2024-02-01","amount":"100"}`, budgetID, categoryID)

	status, resp := h.do(http.MethodPost, "/api/v1/budget/set-limit", token, key, body)
	wantStatus(t, status, resp, http.StatusOK)

	status, resp = h.do(http.MethodPost, "/api/v1/budget/set-limit", token, key, body)
	wantReplay(t, status, resp)
}

func TestKeyIsPerUser(t *testing.T) {
	h := newIdempotencyHarness(t)
	tokenA, _, accountA := h.seedUser()
	tokenB, _, accountB := h.seedUser()
	key := newKey(t)

	status, resp := h.do(http.MethodPost, createTransactionPath, tokenA, key, createBody(accountA))
	wantStatus(t, status, resp, http.StatusOK)

	status, resp = h.do(http.MethodPost, createTransactionPath, tokenB, key, createBody(accountB))
	wantStatus(t, status, resp, http.StatusOK)
}

func TestNoKeyAndMalformedKeyAreUnguarded(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, accountID := h.seedUser()

	for _, key := range []string{"", "not-a-uuid"} {
		for range 2 {
			status, resp := h.do(http.MethodPost, createTransactionPath, token, key, createBody(accountID))
			wantStatus(t, status, resp, http.StatusOK)
		}
	}
	if n := h.count("SELECT COUNT(*) FROM idempotency_keys WHERE user_id = ?", userID); n != 0 {
		t.Fatalf("keys = %d, want 0", n)
	}
}

func TestReadsArePassedThrough(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, _ := h.seedUser()
	key := newKey(t)

	for range 2 {
		status, resp := h.do(http.MethodGet, "/api/v1/user/get-user-data", token, key, "")
		wantStatus(t, status, resp, http.StatusOK)
	}
	if n := h.count("SELECT COUNT(*) FROM idempotency_keys WHERE user_id = ?", userID); n != 0 {
		t.Fatalf("keys = %d, want 0", n)
	}
}

// update-language is a single UPDATE, with no WithTx anywhere on its path.
func TestHandlerWithoutTransactionRecordsAfterSuccess(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, _ := h.seedUser()
	key := newKey(t)

	status, resp := h.do(http.MethodPost, "/api/v1/user/update-language", token, key, `{"language":"en"}`)
	wantStatus(t, status, resp, http.StatusOK)
	if n := h.count("SELECT COUNT(*) FROM idempotency_keys WHERE user_id = ?", userID); n != 1 {
		t.Fatalf("keys = %d, want 1", n)
	}

	status, resp = h.do(http.MethodPost, "/api/v1/user/update-language", token, key, `{"language":"en"}`)
	wantReplay(t, status, resp)
}

func bodyWithoutId(accountID string) string {
	return fmt.Sprintf(`{"type":"expense","amount":"10","accountId":%q,"date":"2026-01-02 10:00:00"}`, accountID)
}

func itemID(t *testing.T, body map[string]any) string {
	t.Helper()
	data, _ := body["data"].(map[string]any)
	item, _ := data["item"].(map[string]any)
	id, _ := item["id"].(string)
	if id == "" {
		t.Fatalf("no item.id in %v", body)
	}
	return id
}

func TestCreateWithoutIdMintsAnId(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, _, accountID := h.seedUser()
	status, resp := h.do(http.MethodPost, createTransactionPath, token, "", bodyWithoutId(accountID))
	wantStatus(t, status, resp, http.StatusOK)
	itemID(t, resp)
}

func TestReplayReturnsResourceIdForCreateWithoutBodyId(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, _, accountID := h.seedUser()
	key, body := newKey(t), bodyWithoutId(accountID)
	status, first := h.do(http.MethodPost, createTransactionPath, token, key, body)
	wantStatus(t, status, first, http.StatusOK)
	status, resp := h.do(http.MethodPost, createTransactionPath, token, key, body)
	wantReplay(t, status, resp)
	if resp["resourceId"] != itemID(t, first) {
		t.Fatalf("resourceId = %v, want %s", resp["resourceId"], itemID(t, first))
	}
	if n := h.count("SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID); n != 1 {
		t.Fatalf("transactions = %d, want 1", n)
	}
}

func TestUpdateWithBlankIdKeepsItsFieldError(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, _, accountID := h.seedUser()
	body := fmt.Sprintf(`{"id":"","type":"expense","amount":"10","accountId":%q,"date":"2026-01-02 10:00:00"}`, accountID)
	status, resp := h.do(http.MethodPost, "/api/v1/transaction/update-transaction", token, "", body)
	wantStatus(t, status, resp, http.StatusBadRequest)
	errors, _ := resp["errors"].(map[string]any)
	if _, ok := errors["id"]; !ok {
		t.Fatalf("errors = %v, want a field error on id", resp["errors"])
	}
}

// breakAccountList makes the account list embedded in a transaction response
// fail while the write itself still works: a stand-in for anything that fails
// between COMMIT and the response, a client hanging up included.
func (h idempotencyHarness) breakAccountList() {
	h.t.Helper()
	if _, err := h.db.Raw.Exec("DROP TABLE accounts_options"); err != nil {
		h.t.Fatal(err)
	}
}

func TestCreateThatCommittedKeepsItsKeyWhenTheResponseFails(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, accountID := h.seedUser()
	key, body := newKey(t), bodyWithoutId(accountID)
	h.breakAccountList()

	status, resp := h.do(http.MethodPost, createTransactionPath, token, key, body)
	wantStatus(t, status, resp, http.StatusInternalServerError)
	if n := h.count("SELECT COUNT(*) FROM idempotency_keys WHERE user_id = ?", userID); n != 1 {
		t.Fatalf("keys = %d, want the committed write's", n)
	}

	status, resp = h.do(http.MethodPost, createTransactionPath, token, key, body)
	wantReplay(t, status, resp)
	var id string
	if err := h.db.Raw.QueryRow(h.db.Rebind("SELECT id FROM transactions WHERE account_id = ?"), accountID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if resp["resourceId"] != id {
		t.Fatalf("resourceId = %v, want %s", resp["resourceId"], id)
	}
	if n := h.count("SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID); n != 1 {
		t.Fatalf("transactions = %d, want 1", n)
	}
}

func TestUpdateThatCommittedKeepsItsKeyWhenTheResponseFails(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, accountID := h.seedUser()
	txID := h.f.Transaction(fixture.Transaction{UserID: userID, AccountID: accountID, Amount: "5.00000000"})
	key := newKey(t)
	body := fmt.Sprintf(`{"id":%q,"type":"expense","amount":"7","accountId":%q,"date":"2026-01-02 10:00:00"}`, txID, accountID)
	h.breakAccountList()

	status, resp := h.do(http.MethodPost, "/api/v1/transaction/update-transaction", token, key, body)
	wantStatus(t, status, resp, http.StatusInternalServerError)

	status, resp = h.do(http.MethodPost, "/api/v1/transaction/update-transaction", token, key, body)
	wantReplay(t, status, resp)
}

func TestDeleteThatCommittedKeepsItsKeyWhenTheResponseFails(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, accountID := h.seedUser()
	txID := h.f.Transaction(fixture.Transaction{UserID: userID, AccountID: accountID, Amount: "5.00000000"})
	key, body := newKey(t), fmt.Sprintf(`{"id":%q}`, txID)
	h.breakAccountList()

	status, resp := h.do(http.MethodPost, "/api/v1/transaction/delete-transaction", token, key, body)
	wantStatus(t, status, resp, http.StatusInternalServerError)
	if n := h.count("SELECT COUNT(*) FROM transactions WHERE id = ?", txID); n != 0 {
		t.Fatalf("transactions = %d, want the delete committed", n)
	}

	status, resp = h.do(http.MethodPost, "/api/v1/transaction/delete-transaction", token, key, body)
	wantReplay(t, status, resp)
}

// The category check runs inside create-transaction's database transaction.
func TestFailureInsideTheTransactionReleasesTheKey(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, accountID := h.seedUser()
	key := newKey(t)
	bad := fmt.Sprintf(`{"type":"expense","amount":"10","accountId":%q,"categoryId":%q,"date":"2026-01-02 10:00:00"}`, accountID, uuid.NewString())

	status, resp := h.do(http.MethodPost, createTransactionPath, token, key, bad)
	if status < 400 {
		t.Fatalf("status = %d, want a refusal; body: %v", status, resp)
	}
	if n := h.count("SELECT COUNT(*) FROM idempotency_keys WHERE user_id = ?", userID); n != 0 {
		t.Fatalf("keys = %d, want 0", n)
	}

	status, resp = h.do(http.MethodPost, createTransactionPath, token, key, bodyWithoutId(accountID))
	wantStatus(t, status, resp, http.StatusOK)
	if n := h.count("SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID); n != 1 {
		t.Fatalf("transactions = %d, want 1", n)
	}
}

// The CSV import resends a create-account whose response was lost with the same
// key; the replay must name the account the first attempt made.
func TestCreateAccountReplayReturnsTheAccountId(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, _ := h.seedUser()
	key := newKey(t)
	body := fmt.Sprintf(`{"id":%q,"name":"Imported","currencyId":%q,"balance":"0","icon":"wallet","folderId":null}`, uuid.NewString(), fixture.USD)

	status, first := h.do(http.MethodPost, "/api/v1/account/create-account", token, key, body)
	wantStatus(t, status, first, http.StatusOK)
	status, resp := h.do(http.MethodPost, "/api/v1/account/create-account", token, key, body)
	wantReplay(t, status, resp)
	if resp["resourceId"] != itemID(t, first) {
		t.Fatalf("resourceId = %v, want %s", resp["resourceId"], itemID(t, first))
	}
	if n := h.count("SELECT COUNT(*) FROM accounts WHERE user_id = ? AND name = ?", userID, "Imported"); n != 1 {
		t.Fatalf("accounts = %d, want 1", n)
	}
}

// The CSV import resends a chunk whose response was lost with the same key; the
// replay must refuse it rather than import its rows a second time.
func (h idempotencyHarness) sendCSV(token, key, accountID, csv, mapping string) (int, map[string]any) {
	h.t.Helper()
	var buf strings.Builder
	form := multipart.NewWriter(&buf)
	part, err := form.CreateFormFile("file", "chunk_0.csv")
	if err != nil {
		h.t.Fatal(err)
	}
	_, _ = io.WriteString(part, csv)
	_ = form.WriteField("mapping", mapping)
	_ = form.WriteField("accountId", accountID)
	if err := form.Close(); err != nil {
		h.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, h.ts.URL+"/api/v1/transaction/import-transaction-list", strings.NewReader(buf.String()))
	if err != nil {
		h.t.Fatal(err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	var parsed map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		h.t.Fatal(err)
	}
	return resp.StatusCode, parsed
}

// The CSV import resends a chunk whose response was lost with the same key; the
// replay must refuse it rather than import its rows a second time, and names no
// resource: a chunk is not one entity.
func TestImportTransactionListReplayImportsOnce(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, _, accountID := h.seedUser()
	key := newKey(t)
	send := func() (int, map[string]any) {
		return h.sendCSV(token, key, accountID, "date,amount\n2026-01-02,-10\n2026-01-03,-20\n", `{"date":"date","amount":"amount"}`)
	}

	status, first := send()
	wantStatus(t, status, first, http.StatusOK)
	status, resp := send()
	wantReplay(t, status, resp)
	if _, ok := resp["resourceId"]; ok {
		t.Fatalf("chunk replay resourceId = %v, want none", resp["resourceId"])
	}
	if n := h.count("SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID); n != 2 {
		t.Fatalf("transactions = %d, want 2", n)
	}
}

type createRoute struct {
	name, path, table string
	// body builds a valid request; n tells two bodies of one test apart (names,
	// currency codes) and bodyID, when set, rides along as an ignored "id".
	body func(fx createFixture, n int, bodyID string) string
}

type createFixture struct{ accountID, folderID string }

func (h idempotencyHarness) seedCreateFixture() (token, userID string, fx createFixture) {
	h.t.Helper()
	token, userID, fx.accountID = h.seedUser()
	fx.folderID = h.f.Folder(fixture.Folder{UserID: userID})
	return token, userID, fx
}

func withBodyID(fields, bodyID string) string {
	if bodyID == "" {
		return "{" + fields + "}"
	}
	return fmt.Sprintf(`{"id":%q,%s}`, bodyID, fields)
}

var createRoutes = []createRoute{
	{"account", "/api/v1/account/create-account", "accounts", func(fx createFixture, n int, id string) string {
		return withBodyID(fmt.Sprintf(`"name":"Account %d","currencyId":%q,"balance":"0","icon":"wallet","folderId":%q`, n, fixture.USD, fx.folderID), id)
	}},
	{"category", "/api/v1/category/create-category", "categories", func(_ createFixture, n int, id string) string {
		return withBodyID(fmt.Sprintf(`"name":"Category %d","type":"expense","icon":"food"`, n), id)
	}},
	{"label", "/api/v1/label/create-label", "labels", func(_ createFixture, n int, id string) string {
		return withBodyID(fmt.Sprintf(`"name":"Label %d"`, n), id)
	}},
	{"payee", "/api/v1/payee/create-payee", "payees", func(_ createFixture, n int, id string) string {
		return withBodyID(fmt.Sprintf(`"name":"Payee %d"`, n), id)
	}},
	{"tag", "/api/v1/tag/create-tag", "tags", func(_ createFixture, n int, id string) string {
		return withBodyID(fmt.Sprintf(`"name":"Tag %d"`, n), id)
	}},
	{"currency", "/api/v1/currency/create-currency", "currencies", func(_ createFixture, n int, id string) string {
		return withBodyID(fmt.Sprintf(`"code":"PT%c","name":"Points %d","rate":"1"`, 'A'+n, n), id)
	}},
	{"recurring", "/api/v1/recurring/create-recurring-transaction", "recurring_transactions", func(fx createFixture, n int, id string) string {
		return withBodyID(fmt.Sprintf(`"type":"expense","amount":"10","accountId":%q,"schedule":"monthly","nextPaymentAt":"2026-08-31 00:00:00","description":"Rent %d"`, fx.accountID, n), id)
	}},
	{"transaction", createTransactionPath, "transactions", func(fx createFixture, n int, id string) string {
		return withBodyID(fmt.Sprintf(`"type":"expense","amount":"10","accountId":%q,"date":"2026-01-02 10:00:00","description":"Coffee %d"`, fx.accountID, n), id)
	}},
}

func (h idempotencyHarness) rowExists(table, id string) bool {
	h.t.Helper()
	return h.count("SELECT COUNT(*) FROM "+table+" WHERE id = ?", id) == 1
}

func TestCreateReplayNamesTheCreatedEntity(t *testing.T) {
	h := newIdempotencyHarness(t)
	for _, r := range createRoutes {
		t.Run(r.name, func(t *testing.T) {
			token, userID, fx := h.seedCreateFixture()
			before := h.count("SELECT COUNT(*) FROM "+r.table+" WHERE user_id = ?", userID)
			key, body := newKey(t), r.body(fx, 0, "")

			status, first := h.do(http.MethodPost, r.path, token, key, body)
			wantStatus(t, status, first, http.StatusOK)
			status, resp := h.do(http.MethodPost, r.path, token, key, body)
			wantReplay(t, status, resp)
			if resp["resourceId"] != itemID(t, first) {
				t.Fatalf("resourceId = %v, want %s", resp["resourceId"], itemID(t, first))
			}
			if n := h.count("SELECT COUNT(*) FROM "+r.table+" WHERE user_id = ?", userID); n != before+1 {
				t.Fatalf("%s rows = %d, want %d", r.table, n, before+1)
			}
		})
	}
}

// #443: a client-supplied id never becomes an entity id, and it no longer
// guards anything either.
func TestCreateIgnoresTheBodyId(t *testing.T) {
	h := newIdempotencyHarness(t)
	for _, r := range createRoutes {
		t.Run(r.name, func(t *testing.T) {
			token, _, fx := h.seedCreateFixture()
			bodyID := uuid.NewString()

			status, first := h.do(http.MethodPost, r.path, token, newKey(t), r.body(fx, 1, bodyID))
			wantStatus(t, status, first, http.StatusOK)
			status, second := h.do(http.MethodPost, r.path, token, newKey(t), r.body(fx, 2, bodyID))
			wantStatus(t, status, second, http.StatusOK)

			a, b := itemID(t, first), itemID(t, second)
			if a == b || a == bodyID || b == bodyID {
				t.Fatalf("ids = %s, %s; want two fresh ids, neither the body id %s", a, b, bodyID)
			}
			if !h.rowExists(r.table, a) || !h.rowExists(r.table, b) || h.rowExists(r.table, bodyID) {
				t.Fatalf("%s rows: want %s and %s stored, nothing under %s", r.table, a, b, bodyID)
			}
		})
	}
}

const recurringPath = "/api/v1/recurring/post-recurring-transaction"

// createTemplate makes a monthly template due 2026-08-31 carrying labelID;
// endsAt, when set, makes that payment its last.
func (h idempotencyHarness) createTemplate(token, accountID, labelID, endsAt string) string {
	h.t.Helper()
	ends := "null"
	if endsAt != "" {
		ends = fmt.Sprintf("%q", endsAt)
	}
	body := fmt.Sprintf(`{"type":"expense","amount":"10","accountId":%q,"schedule":"monthly","nextPaymentAt":"2026-08-31 00:00:00","endsAt":%s,"labelIds":[%q]}`, accountID, ends, labelID)
	status, resp := h.do(http.MethodPost, "/api/v1/recurring/create-recurring-transaction", token, newKey(h.t), body)
	wantStatus(h.t, status, resp, http.StatusOK)
	return itemID(h.t, resp)
}

func postBody(rtID, accountID, expected string) string {
	exp := ""
	if expected != "" {
		exp = fmt.Sprintf(`,"expectedNextPaymentAt":%q`, expected)
	}
	return fmt.Sprintf(`{"recurringId":%q,"type":"expense","amount":"10","accountId":%q,"date":"2026-08-31 00:00:00"%s}`, rtID, accountID, exp)
}

func TestPostRecurringReplayNamesThePostedTransaction(t *testing.T) {
	for _, final := range []bool{false, true} {
		t.Run(fmt.Sprintf("final=%v", final), func(t *testing.T) {
			h := newIdempotencyHarness(t)
			token, userID, accountID := h.seedUser()
			labelID := h.f.Label(fixture.Label{UserID: userID, Name: "Home"})
			endsAt := ""
			if final {
				endsAt = "2026-08-31 00:00:00"
			}
			rtID := h.createTemplate(token, accountID, labelID, endsAt)
			key, body := newKey(t), postBody(rtID, accountID, "2026-08-31 00:00:00")

			status, first := h.do(http.MethodPost, recurringPath, token, key, body)
			wantStatus(t, status, first, http.StatusOK)
			txID := itemID(t, first)
			status, resp := h.do(http.MethodPost, recurringPath, token, key, body)
			wantReplay(t, status, resp)
			if resp["resourceId"] != txID {
				t.Fatalf("resourceId = %v, want %s", resp["resourceId"], txID)
			}
			if n := h.count("SELECT COUNT(*) FROM transactions WHERE recurring_id = ?", rtID); n != 1 {
				t.Fatalf("posted transactions = %d, want 1", n)
			}
			if n := h.count("SELECT COUNT(*) FROM transactions_labels WHERE transaction_id = ?", txID); n != 1 {
				t.Fatalf("label rows = %d, want 1", n)
			}
		})
	}
}

// A fresh key on a series whose final payment landed reads as that payment
// already done to a caller showing the old occurrence, as the ended series
// otherwise; either way nothing more is posted.
func TestPostRecurringAfterTheFinalPayment(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, accountID := h.seedUser()
	labelID := h.f.Label(fixture.Label{UserID: userID, Name: "Home"})
	rtID := h.createTemplate(token, accountID, labelID, "2026-08-31 00:00:00")
	status, resp := h.do(http.MethodPost, recurringPath, token, newKey(t), postBody(rtID, accountID, "2026-08-31 00:00:00"))
	wantStatus(t, status, resp, http.StatusOK)

	status, resp = h.do(http.MethodPost, recurringPath, token, newKey(t), postBody(rtID, accountID, "2026-08-31 00:00:00"))
	wantStatus(t, status, resp, http.StatusBadRequest)
	fields, _ := resp["errors"].(map[string]any)
	if msgs, _ := fields["expectedNextPaymentAt"].([]any); len(msgs) != 1 || msgs[0] != "This payment was already posted or skipped." {
		t.Fatalf("stale occurrence errors = %v, want the occurrence_moved message on expectedNextPaymentAt", resp["errors"])
	}
	for _, expected := range []string{"2026-09-30 00:00:00", ""} {
		status, resp = h.do(http.MethodPost, recurringPath, token, newKey(t), postBody(rtID, accountID, expected))
		wantStatus(t, status, resp, http.StatusBadRequest)
		if resp["message"] != "This recurring transaction has ended." {
			t.Fatalf("expected %q: message = %v, want the ended series", expected, resp["message"])
		}
	}
	if n := h.count("SELECT COUNT(*) FROM transactions WHERE recurring_id = ?", rtID); n != 1 {
		t.Fatalf("posted transactions = %d, want 1", n)
	}
}

// A fraction in nextPaymentAt is dropped before storing: PostgreSQL would
// round it up while the response drops it, and the returned value sent back as
// the occurrence would then read as moved.
func TestRecurringNextPaymentFractionIsDropped(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, _, accountID := h.seedUser()
	body := fmt.Sprintf(`{"type":"expense","amount":"10","accountId":%q,"schedule":"monthly","nextPaymentAt":"2026-08-31 12:00:00.900","endsAt":null,"labelIds":[]}`, accountID)
	status, resp := h.do(http.MethodPost, "/api/v1/recurring/create-recurring-transaction", token, newKey(t), body)
	wantStatus(t, status, resp, http.StatusOK)
	item, _ := resp["data"].(map[string]any)["item"].(map[string]any)
	if item["nextPaymentAt"] != "2026-08-31 12:00:00" {
		t.Fatalf("nextPaymentAt = %v, want 2026-08-31 12:00:00", item["nextPaymentAt"])
	}
	skip := fmt.Sprintf(`{"id":%q,"expectedNextPaymentAt":"2026-08-31 12:00:00"}`, item["id"])
	status, resp = h.do(http.MethodPost, "/api/v1/recurring/skip-recurring-transaction", token, newKey(t), skip)
	wantStatus(t, status, resp, http.StatusOK)
}

func TestCreateCategoryThatCommittedKeepsItsKeyWhenTheResponseFails(t *testing.T) {
	var broken atomic.Bool
	broken.Store(true)
	h := newIdempotencyHarness(t, func(s *server.Seams) {
		s.CategoryLists = func(read server.CategoryListRead) server.CategoryListRead {
			return func(ctx context.Context, userID string) ([]model.CategoryViewRow, error) {
				if broken.Load() {
					return nil, errors.New("category list unavailable")
				}
				return read(ctx, userID)
			}
		}
	})
	token, userID, _ := h.seedUser()
	key, body := newKey(t), `{"name":"Groceries","type":"expense","icon":"food"}`

	status, resp := h.do(http.MethodPost, "/api/v1/category/create-category", token, key, body)
	wantStatus(t, status, resp, http.StatusInternalServerError)
	broken.Store(false)

	status, resp = h.do(http.MethodPost, "/api/v1/category/create-category", token, key, body)
	wantReplay(t, status, resp)
	var id string
	if err := h.db.Raw.QueryRow(h.db.Rebind("SELECT id FROM categories WHERE user_id = ? AND name = ?"), userID, "Groceries").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if resp["resourceId"] != id {
		t.Fatalf("resourceId = %v, want %s", resp["resourceId"], id)
	}
	if n := h.count("SELECT COUNT(*) FROM categories WHERE user_id = ? AND name = ?", userID, "Groceries"); n != 1 {
		t.Fatalf("categories = %d, want 1", n)
	}
}

// failTransactionInserts makes every INSERT into transactions fail until the
// returned func is called.
func (h idempotencyHarness) failTransactionInserts() (restore func()) {
	h.t.Helper()
	stmts, undo := []string{
		`CREATE TRIGGER fail_tx_insert BEFORE INSERT ON transactions BEGIN SELECT RAISE(ABORT, 'injected'); END`,
	}, []string{`DROP TRIGGER fail_tx_insert`}
	if h.db.Engine == "postgresql" {
		stmts = []string{
			`CREATE FUNCTION fail_tx_insert() RETURNS trigger AS 'BEGIN RAISE EXCEPTION ''injected''; END' LANGUAGE plpgsql`,
			`CREATE TRIGGER fail_tx_insert BEFORE INSERT ON transactions FOR EACH ROW EXECUTE FUNCTION fail_tx_insert()`,
		}
		undo = []string{`DROP TRIGGER fail_tx_insert ON transactions`, `DROP FUNCTION fail_tx_insert()`}
	}
	for _, s := range stmts {
		if _, err := h.db.Raw.Exec(s); err != nil {
			h.t.Fatal(err)
		}
	}
	var once sync.Once
	restore = func() {
		once.Do(func() {
			for _, s := range undo {
				if _, err := h.db.Raw.Exec(s); err != nil {
					h.t.Error(err)
				}
			}
		})
	}
	h.t.Cleanup(restore)
	return restore
}

// A row's category create pins the key inside the chunk's transaction; when a
// later write fails, the rollback takes the key with it and the same key runs
// again.
func TestImportTransactionListFailureRollsBackItsNestedCreates(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, accountID := h.seedUser()
	key := newKey(t)
	send := func() (int, map[string]any) {
		return h.sendCSV(token, key, accountID, "date,amount,category\n2026-01-02,-10,Imported Food\n", `{"date":"date","amount":"amount","category":"category"}`)
	}
	categories := func() int {
		return h.count("SELECT COUNT(*) FROM categories WHERE user_id = ? AND name = ?", userID, "Imported Food")
	}

	restore := h.failTransactionInserts()
	status, resp := send()
	if status < 400 {
		t.Fatalf("status = %d, want a failure; body: %v", status, resp)
	}
	if categories() != 0 || h.count("SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID) != 0 {
		t.Fatal("the failed chunk left rows behind")
	}
	if n := h.count("SELECT COUNT(*) FROM idempotency_keys WHERE user_id = ?", userID); n != 0 {
		t.Fatalf("keys = %d, want 0", n)
	}
	restore()

	status, resp = send()
	wantStatus(t, status, resp, http.StatusOK)
	if data, _ := resp["data"].(map[string]any); data["imported"] != float64(1) {
		t.Fatalf("data = %v, want one imported row", resp["data"])
	}
	status, resp = send()
	wantReplay(t, status, resp)
	if _, ok := resp["resourceId"]; ok {
		t.Fatalf("chunk replay resourceId = %v, want none", resp["resourceId"])
	}
	if categories() != 1 || h.count("SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID) != 1 {
		t.Fatal("want one category and one transaction")
	}
}

const createCommentPath = "/api/v1/budget/create-comment"

func (h idempotencyHarness) seedBudgetElement(userID string) (budgetID, element string) {
	h.t.Helper()
	started := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	budgetID = h.f.Budget(fixture.Budget{UserID: userID, StartedAt: &started})
	element = uuid.NewString()
	h.f.BudgetElement(fixture.BudgetElement{BudgetID: budgetID, ExternalID: element, Type: int(model.ElementCategory)})
	return budgetID, element
}

func commentBody(bodyID, budgetID, element, text string) string {
	return fmt.Sprintf(`{"id":%q,"budgetId":%q,"elementId":%q,"period":"2026-05-01","comment":%q}`, bodyID, budgetID, element, text)
}

func TestCreateCommentReplayNamesTheComment(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, _ := h.seedUser()
	budgetID, element := h.seedBudgetElement(userID)
	bodyID := uuid.NewString()
	body := commentBody(bodyID, budgetID, element, "note")
	key := newKey(t)

	status, first := h.do(http.MethodPost, createCommentPath, token, key, body)
	wantStatus(t, status, first, http.StatusOK)
	if itemID(t, first) == bodyID {
		t.Fatalf("comment id = the body id %s", bodyID)
	}
	status, resp := h.do(http.MethodPost, createCommentPath, token, key, body)
	wantReplay(t, status, resp)
	if resp["resourceId"] != itemID(t, first) {
		t.Fatalf("resourceId = %v, want %s", resp["resourceId"], itemID(t, first))
	}
	if n := h.count("SELECT COUNT(*) FROM budgets_elements_comments WHERE user_id = ?", userID); n != 1 {
		t.Fatalf("comment rows = %d, want 1", n)
	}
}

// #443: a body id never becomes the comment id, even when it names another
// author's comment, whose row stays as it was.
func TestCreateCommentIgnoresTheBodyId(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, _ := h.seedUser()
	budgetID, element := h.seedBudgetElement(userID)

	status, own := h.do(http.MethodPost, createCommentPath, token, newKey(t), commentBody(uuid.NewString(), budgetID, element, "owner's"))
	wantStatus(t, status, own, http.StatusOK)
	ownerComment := itemID(t, own)

	for _, bodyID := range []string{uuid.NewString(), ownerComment} {
		status, resp := h.do(http.MethodPost, createCommentPath, token, newKey(t), commentBody(bodyID, budgetID, element, "second"))
		wantStatus(t, status, resp, http.StatusOK)
		if id := itemID(t, resp); id == bodyID || id == ownerComment {
			t.Fatalf("comment id = %s, want a fresh id (body id %s)", id, bodyID)
		}
	}
	if n := h.count("SELECT COUNT(*) FROM budgets_elements_comments WHERE user_id = ?", userID); n != 3 {
		t.Fatalf("comment rows = %d, want 3", n)
	}
	if n := h.count("SELECT COUNT(*) FROM budgets_elements_comments WHERE id = ? AND comment = ?", ownerComment, "owner's"); n != 1 {
		t.Fatalf("the first comment changed")
	}
}

func (h pushServer) sessionUser() (token, userID string) {
	h.t.Helper()
	userID = h.f.User(fixture.User{ID: uuid.NewString()})
	h.f.DefaultOptions(userID)
	token = "eco_ses_" + uuid.NewString()
	exp := time.Now().UTC().Add(24 * time.Hour)
	h.f.AccessToken(fixture.AccessToken{UserID: userID, Kind: "session", TokenHash: appuser.HashAccessToken(token), UserAgent: "idempotency-test", ExpiresAt: &exp})
	return token, userID
}

func (h pushServer) count(query string, args ...any) int {
	h.t.Helper()
	var n int
	if err := h.db.Raw.QueryRow(h.db.Rebind(query), args...).Scan(&n); err != nil {
		h.t.Fatal(err)
	}
	return n
}

// An add whose answer was lost and is sent again with the same key is
// refused, and the refusal names the device: new and kept ids alike.
func TestAddChannelDeviceReplayReturnsTheDeviceId(t *testing.T) {
	h := newPushServer(t, nil)
	token, _ := h.sessionUser()
	body := h.addBody(newPushSub(t, "https://fcm.googleapis.com/fcm/send/replay"), "iPhone")
	key := newKey(t)
	status, out, raw := h.do("POST", addDevicePath, token, key, body)
	if status != http.StatusOK {
		t.Fatalf("add: %d %s", status, raw)
	}
	id := addedDeviceID(t, out)
	status, out, _ = h.do("POST", addDevicePath, token, key, body)
	wantReplay(t, status, out)
	if out["resourceId"] != id {
		t.Fatalf("resourceId = %v, want %s", out["resourceId"], id)
	}

	kept := newKey(t)
	status, out, raw = h.do("POST", addDevicePath, token, kept, body)
	if status != http.StatusOK || addedDeviceID(t, out) != id {
		t.Fatalf("same subscription again: %d %s, want ok with %s", status, raw, id)
	}
	status, out, _ = h.do("POST", addDevicePath, token, kept, body)
	wantReplay(t, status, out)
	if out["resourceId"] != id {
		t.Fatalf("kept resourceId = %v, want %s", out["resourceId"], id)
	}
}

func TestAddChannelDeviceTakenReplayNamesNoResource(t *testing.T) {
	h := newPushServer(t, nil)
	owner, _ := h.sessionUser()
	other, _ := h.sessionUser()
	sub := newPushSub(t, "https://fcm.googleapis.com/fcm/send/taken")
	if status, _, raw := h.do("POST", addDevicePath, owner, newKey(t), h.addBody(sub, "Owner")); status != http.StatusOK {
		t.Fatalf("owner add: %d %s", status, raw)
	}
	key := newKey(t)
	status, out, raw := h.do("POST", addDevicePath, other, key, h.addBody(sub, "Other"))
	data, _ := out["data"].(map[string]any)
	if status != http.StatusOK || data["result"] != model.AddDeviceTaken {
		t.Fatalf("other add: %d %s, want taken", status, raw)
	}
	status, out, _ = h.do("POST", addDevicePath, other, key, h.addBody(sub, "Other"))
	wantReplay(t, status, out)
	if _, ok := out["resourceId"]; ok {
		t.Fatalf("taken replay names a resource: %v", out)
	}
}

// failCommit fails the request's transaction right before COMMIT, after the
// device row and the idempotency key were written inside it.
type failCommit struct {
	appnotification.DestinationRepository
	t      *testing.T
	tx     *backend.TxManager
	userID string
	armed  bool
}

var errForcedCommit = errors.New("forced commit failure")

func (r *failCommit) InsertDestinationIfAbsent(ctx context.Context, d model.Destination) (bool, error) {
	inserted, err := r.DestinationRepository.InsertDestinationIfAbsent(ctx, d)
	if err != nil || !r.armed {
		return inserted, err
	}
	r.armed = false
	r.tx.BeforeCommit(ctx, "failCommit", func(ctx context.Context) error {
		var devices, keys int
		q := r.tx.Querier(ctx)
		if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM notification_destinations WHERE id = '"+d.ID.String()+"'").Scan(&devices); err != nil {
			return err
		}
		if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM idempotency_keys WHERE user_id = '"+r.userID+"'").Scan(&keys); err != nil {
			return err
		}
		if devices != 1 || keys != 1 {
			r.t.Errorf("inside the transaction: devices %d, keys %d, want both written", devices, keys)
		}
		return errForcedCommit
	})
	return inserted, nil
}

func TestAddChannelDeviceFailedCommitLeavesNothing(t *testing.T) {
	var hook *failCommit
	h := newPushServer(t, func(r appnotification.DestinationRepository) appnotification.DestinationRepository {
		hook = &failCommit{DestinationRepository: r, t: t}
		return hook
	})
	token, userID := h.sessionUser()
	hook.tx, hook.userID, hook.armed = backend.NewTxManager(h.db.Raw), userID, true
	body := h.addBody(newPushSub(t, "https://fcm.googleapis.com/fcm/send/commit"), "iPhone")
	key := newKey(t)
	status, _, raw := h.do("POST", addDevicePath, token, key, body)
	if status != http.StatusInternalServerError {
		t.Fatalf("status = %d: %s", status, raw)
	}
	if n := h.count("SELECT COUNT(*) FROM notification_destinations WHERE user_id = ?", userID); n != 0 {
		t.Fatalf("devices = %d, want the rollback to remove it", n)
	}
	if n := h.count("SELECT COUNT(*) FROM idempotency_keys WHERE user_id = ?", userID); n != 0 {
		t.Fatalf("keys = %d, want none", n)
	}
	status, out, raw := h.do("POST", addDevicePath, token, key, body)
	if status != http.StatusOK {
		t.Fatalf("retry: %d %s", status, raw)
	}
	addedDeviceID(t, out)
}

const sendTestPath = "/api/v1/notification/send-test-notification"

// pushTestDevice enrolls a push device of a new session user and answers the
// token and the device id.
func (h pushServer) pushTestDevice(name string) (token, deviceID string) {
	h.t.Helper()
	token, _ = h.sessionUser()
	status, out, raw := h.do("POST", addDevicePath, token, newKey(h.t), h.addBody(newPushSub(h.t, "https://fcm.googleapis.com/fcm/send/"+name), name))
	if status != http.StatusOK {
		h.t.Fatalf("add: %d %s", status, raw)
	}
	return token, addedDeviceID(h.t, out)
}

// A test send writes no data, so its key is recorded after the answer: the
// replay is refused and the provider is called once.
func TestSendTestNotificationReplayIsRefused(t *testing.T) {
	h := newPushServer(t, nil)
	token, device := h.pushTestDevice("replay")
	body := map[string]any{"provider": model.ProviderWebPush, "deviceId": device}
	key := newKey(t)
	status, out, raw := h.do("POST", sendTestPath, token, key, body)
	if data, _ := out["data"].(map[string]any); status != http.StatusOK || data["result"] != model.TestSent {
		t.Fatalf("send: %d %s", status, raw)
	}
	status, out, _ = h.do("POST", sendTestPath, token, key, body)
	wantReplay(t, status, out)
	if n := len(h.push.Messages()); n != 1 {
		t.Fatalf("pushes = %d, want 1", n)
	}
}

// A second test while one is in flight is refused with the frozen 429 and a
// Retry-After header, whatever its key.
func TestSendTestNotificationWhileOneIsInFlight(t *testing.T) {
	h := newPushServer(t, nil)
	token, device := h.pushTestDevice("in-flight")
	started, release := make(chan struct{}), make(chan struct{})
	var startOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	h.push.Result = func(webpush.Message) error {
		startOnce.Do(func() { close(started) })
		<-release
		return nil
	}
	body := map[string]any{"provider": model.ProviderWebPush, "deviceId": device}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	send := func(key string) (*http.Response, error) {
		req, err := http.NewRequest("POST", h.ts.URL+sendTestPath, strings.NewReader(string(raw)))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", key)
		return http.DefaultClient.Do(req)
	}
	firstKey := newKey(t)
	first := make(chan int, 1)
	go func() {
		resp, err := send(firstKey)
		if err != nil {
			first <- 0
			return
		}
		resp.Body.Close()
		first <- resp.StatusCode
	}()
	select {
	case <-started:
	case status := <-first:
		t.Fatalf("first test never reached the push client: %d", status)
	}

	resp, err := send(newKey(t))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	unblock()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "5" ||
		out["message"] != "Too many attempts. Try again later." || out["code"] != float64(http.StatusTooManyRequests) {
		t.Fatalf("second: %d Retry-After %q %v", resp.StatusCode, resp.Header.Get("Retry-After"), out)
	}
	if status := <-first; status != http.StatusOK {
		t.Fatalf("first: %d", status)
	}
	if n := len(h.push.Messages()); n != 1 {
		t.Fatalf("pushes = %d, want 1", n)
	}
}
