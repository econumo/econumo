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

func newIdempotencyHarness(t *testing.T) idempotencyHarness {
	t.Helper()
	db := dbtest.New(t)
	cfg := config.Config{
		DatabaseDriver:  db.Engine,
		CurrencyBase:    "USD",
		RateLimitWindow: 15 * time.Minute,
	}
	ts := httptest.NewServer(server.BuildAPI(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)}))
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

func TestNewKeyWithARepeatedBodyIdKeepsItsLockedError(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, userID, accountID := h.seedUser()
	body := createBody(accountID)

	status, resp := h.do(http.MethodPost, createTransactionPath, token, newKey(t), body)
	wantStatus(t, status, resp, http.StatusOK)

	status, resp = h.do(http.MethodPost, createTransactionPath, token, newKey(t), body)
	wantStatus(t, status, resp, http.StatusBadRequest)
	if resp["message"] != operationLocked {
		t.Fatalf("message = %v, want %q", resp["message"], operationLocked)
	}
	if n := h.count("SELECT COUNT(*) FROM idempotency_keys WHERE user_id = ?", userID); n != 1 {
		t.Fatalf("keys = %d, want only the successful request's", n)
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

func TestCreateWithIdKeepsItsLockedReplay(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, _, accountID := h.seedUser()
	body := createBody(accountID)
	status, resp := h.do(http.MethodPost, createTransactionPath, token, "", body)
	wantStatus(t, status, resp, http.StatusOK)
	status, resp = h.do(http.MethodPost, createTransactionPath, token, "", body)
	wantStatus(t, status, resp, http.StatusBadRequest)
	if resp["message"] != operationLocked {
		t.Fatalf("message = %v", resp["message"])
	}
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
// key and request id; the replay must name the account the first attempt made.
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
func TestImportTransactionListReplayImportsOnce(t *testing.T) {
	h := newIdempotencyHarness(t)
	token, _, accountID := h.seedUser()
	key := newKey(t)
	send := func() (int, map[string]any) {
		var buf strings.Builder
		form := multipart.NewWriter(&buf)
		part, err := form.CreateFormFile("file", "chunk_0.csv")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(part, "date,amount\n2026-01-02,-10\n2026-01-03,-20\n")
		_ = form.WriteField("mapping", `{"date":"date","amount":"amount"}`)
		_ = form.WriteField("accountId", accountID)
		if err := form.Close(); err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, h.ts.URL+"/api/v1/transaction/import-transaction-list", strings.NewReader(buf.String()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Idempotency-Key", key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var parsed map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, parsed
	}

	status, first := send()
	wantStatus(t, status, first, http.StatusOK)
	status, resp := send()
	wantReplay(t, status, resp)
	if n := h.count("SELECT COUNT(*) FROM transactions WHERE account_id = ?", accountID); n != 2 {
		t.Fatalf("transactions = %d, want 2", n)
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
