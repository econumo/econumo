package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const txID1 = "bbbb1111-0000-7000-8000-000000000001"

type txItem struct {
	ID                 string                            `json:"id"`
	Author             struct{ ID, Avatar, Name string } `json:"author"`
	Type               string                            `json:"type"`
	AccountID          string                            `json:"accountId"`
	AccountRecipientID *string                           `json:"accountRecipientId"`
	Amount             string                            `json:"amount"`
	AmountRecipient    *string                           `json:"amountRecipient"`
	CategoryID         *string                           `json:"categoryId"`
	Description        string                            `json:"description"`
	PayeeID            *string                           `json:"payeeId"`
	TagID              *string                           `json:"tagId"`
	Date               string                            `json:"date"`
	LabelIds           []string                          `json:"labelIds"`
}

type writeResult struct {
	Item     txItem `json:"item"`
	Accounts []struct {
		ID      string `json:"id"`
		Balance string `json:"balance"`
	} `json:"accounts"`
}
type listResult struct {
	Items []txItem `json:"items"`
}

func createReq(id, typ, amount string) map[string]any {
	cat := catID
	if typ == "income" {
		cat = incomeCatID
	}
	return map[string]any{"id": id, "type": typ, "amount": amount, "accountId": accountID, "categoryId": cat, "date": "2024-03-01 10:00:00", "description": "groceries"}
}

func TestCreateTransaction_Success_EmbedsAuthorAndAccounts(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	status, env := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, createReq(txID1, "expense", "42.50"))
	if status != http.StatusOK {
		t.Fatalf("status=%d want 200; body: %s", status, env.raw)
	}
	res := mustUnmarshal[writeResult](t, env.Data)
	it := res.Item
	// The entity id is server-minted (NOT the request/operation id txID1); assert
	// it is present and differs from the operation id.
	if it.ID == "" || it.ID == txID1 || it.Type != "expense" || it.Amount != "42.5" {
		t.Fatalf("item = %+v, want fresh id != %s, expense/42.5", it, txID1)
	}
	if it.Author.ID != seedUserID || it.Author.Name != seedName {
		t.Fatalf("author = %+v, want seed user", it.Author)
	}
	if it.CategoryID == nil || *it.CategoryID != catID {
		t.Fatalf("categoryId = %v, want %s", it.CategoryID, catID)
	}
	// amountRecipient falls back to amount.
	if it.AmountRecipient == nil || *it.AmountRecipient != "42.5" {
		t.Fatalf("amountRecipient = %v, want 42.5 (fallback)", it.AmountRecipient)
	}
	// embedded account list reflects the new balance (expense -> -42.5).
	if len(res.Accounts) != 1 || res.Accounts[0].Balance != "-42.5" {
		t.Fatalf("accounts = %+v, want one balance -42.5", res.Accounts)
	}
}

// Existing web clients send amount/amountRecipient as JSON numbers (they do
// Number(...) before posting), while the API contract treats them as decimal
// strings. Both must be accepted. Regression for
// "json: cannot unmarshal number into Go struct field ...amount of type string".
func TestCreateTransaction_NumericAmount_Accepted(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	// amount as a JSON number with a fraction; amountRecipient also numeric (an
	// expense ignores it, so it falls back to amount — the point is that decoding
	// a number no longer 500s).
	body := map[string]any{
		"id": txID1, "type": "expense", "amount": 123.45, "amountRecipient": 99,
		"accountId": accountID, "categoryId": catID, "date": "2024-03-01 10:00:00", "description": "",
	}
	status, env := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, body)
	if status != http.StatusOK {
		t.Fatalf("status=%d want 200; body: %s", status, env.raw)
	}
	res := mustUnmarshal[writeResult](t, env.Data)
	if res.Item.Amount != "123.45" {
		t.Fatalf("amount = %q, want \"123.45\"", res.Item.Amount)
	}
	// expense -> recipient falls back to amount.
	if res.Item.AmountRecipient == nil || *res.Item.AmountRecipient != "123.45" {
		t.Fatalf("amountRecipient = %v, want \"123.45\" (fallback)", res.Item.AmountRecipient)
	}
}

func TestCreateTransaction_BodyIdIgnored(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	created := func(env envelope) string {
		return mustUnmarshal[struct {
			Item struct {
				Id string `json:"id"`
			} `json:"item"`
		}](t, env.Data).Item.Id
	}
	st, first := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, createReq(txID1, "income", "10"))
	if st != http.StatusOK {
		t.Fatalf("first create = %d; body: %s", st, first.raw)
	}
	st, second := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, createReq(txID1, "income", "99"))
	if st != http.StatusOK {
		t.Fatalf("second create with the same body id = %d, want 200; body: %s", st, second.raw)
	}
	a, b := created(first), created(second)
	if a == b || a == txID1 || b == txID1 {
		t.Fatalf("ids = %s, %s; want two fresh ids, neither the body id %s", a, b, txID1)
	}
}

func TestGetTransactionList_ByAccount(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	_, cEnv := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, createReq(txID1, "expense", "42.50"))
	created := mustUnmarshal[writeResult](t, cEnv.Data)
	_, env := h.do(t, http.MethodGet, "/api/v1/transaction/get-transaction-list?accountId="+accountID, tok, nil)
	list := mustUnmarshal[listResult](t, env.Data)
	// The listed tx carries the server-minted id returned by create, not txID1.
	if len(list.Items) != 1 || list.Items[0].ID != created.Item.ID {
		t.Fatalf("list = %+v, want one tx with id %s", list.Items, created.Item.ID)
	}
}

func TestUpdateTransaction_ChangesAmount(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	_, cEnv := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, createReq(txID1, "expense", "42.50"))
	created := mustUnmarshal[writeResult](t, cEnv.Data)
	// update targets the server-minted entity id, not the create operation id.
	status, env := h.do(t, http.MethodPost, "/api/v1/transaction/update-transaction", tok, map[string]any{
		"id": created.Item.ID, "type": "income", "amount": "100", "accountId": accountID, "categoryId": incomeCatID,
		"date": "2024-03-02 10:00:00", "description": "refund",
	})
	if status != http.StatusOK {
		t.Fatalf("update=%d want 200; body: %s", status, env.raw)
	}
	res := mustUnmarshal[writeResult](t, env.Data)
	if res.Item.Type != "income" || res.Item.Amount != "100" || res.Item.Description != "refund" {
		t.Fatalf("item = %+v, want income/100/refund", res.Item)
	}
	// income 100 -> balance +100.
	if res.Accounts[0].Balance != "100" {
		t.Fatalf("balance = %q, want 100", res.Accounts[0].Balance)
	}
}

func TestDeleteTransaction_RemovesAndRefreshes(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	_, cEnv := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, createReq(txID1, "expense", "42.50"))
	created := mustUnmarshal[writeResult](t, cEnv.Data)
	status, env := h.do(t, http.MethodPost, "/api/v1/transaction/delete-transaction", tok, map[string]any{"id": created.Item.ID})
	if status != http.StatusOK {
		t.Fatalf("delete=%d want 200; body: %s", status, env.raw)
	}
	res := mustUnmarshal[writeResult](t, env.Data)
	// deleted item returned (the server-minted id); balance back to 0.
	if res.Item.ID != created.Item.ID || res.Accounts[0].Balance != "0" {
		t.Fatalf("res = %+v, want deleted item %s + balance 0", res, created.Item.ID)
	}
	_, listEnv := h.do(t, http.MethodGet, "/api/v1/transaction/get-transaction-list?accountId="+accountID, tok, nil)
	if l := mustUnmarshal[listResult](t, listEnv.Data); len(l.Items) != 0 {
		t.Fatalf("list after delete = %+v, want empty", l.Items)
	}
}

func TestCreateTransaction_NoToken_401(t *testing.T) {
	h := newHarness(t)
	status, _ := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", "", createReq(txID1, "expense", "10"))
	if status != http.StatusUnauthorized {
		t.Fatalf("status=%d want 401", status)
	}
}

// A non-transfer no longer requires a category: the DB column is nullable, the
// entity holds *vo.Id, and transfers have always worked without one.
func TestCreateTransaction_NoCategory(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	status, env := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, map[string]any{
		"id": txID1, "type": "expense", "amount": "42.50", "accountId": accountID,
		"date": "2024-03-01 10:00:00", "description": "groceries",
	})
	if status != http.StatusOK {
		t.Fatalf("status=%d want 200; body: %s", status, env.raw)
	}
	res := mustUnmarshal[writeResult](t, env.Data)
	if res.Item.CategoryID != nil {
		t.Fatalf("categoryId = %v, want nil", res.Item.CategoryID)
	}
	// Read the persisted row back through the list endpoint, not just the
	// create response.
	_, listEnv := h.do(t, http.MethodGet, "/api/v1/transaction/get-transaction-list?accountId="+accountID, tok, nil)
	list := mustUnmarshal[listResult](t, listEnv.Data)
	if len(list.Items) != 1 || list.Items[0].CategoryID != nil {
		t.Fatalf("persisted list = %+v, want one item with nil categoryId", list.Items)
	}
}

// An empty string is not a category id. Before this change the blank guard
// rejected it, so it never reached the reference lookup; it must normalize to
// absent rather than becoming a "category not found" error.
func TestCreateTransaction_EmptyCategoryIdIsAbsent(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	status, env := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, map[string]any{
		"id": txID1, "type": "expense", "amount": "42.50", "accountId": accountID, "categoryId": "",
		"date": "2024-03-01 10:00:00", "description": "groceries",
	})
	if status != http.StatusOK {
		t.Fatalf("status=%d want 200; body: %s", status, env.raw)
	}
	res := mustUnmarshal[writeResult](t, env.Data)
	if res.Item.CategoryID != nil {
		t.Fatalf("categoryId = %v, want nil", res.Item.CategoryID)
	}
	_, listEnv := h.do(t, http.MethodGet, "/api/v1/transaction/get-transaction-list?accountId="+accountID, tok, nil)
	list := mustUnmarshal[listResult](t, listEnv.Data)
	if len(list.Items) != 1 || list.Items[0].CategoryID != nil {
		t.Fatalf("persisted list = %+v, want one item with nil categoryId", list.Items)
	}
}

// Clearing a category on an existing transaction must work: buildState does a
// full-state replace, so a nil categoryId means "no category".
func TestUpdateTransaction_ClearsCategory(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	_, cEnv := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, createReq(txID1, "expense", "42.50"))
	created := mustUnmarshal[writeResult](t, cEnv.Data)
	if created.Item.CategoryID == nil || *created.Item.CategoryID != catID {
		t.Fatalf("categoryId = %v, want %s before clearing", created.Item.CategoryID, catID)
	}
	status, env := h.do(t, http.MethodPost, "/api/v1/transaction/update-transaction", tok, map[string]any{
		"id": created.Item.ID, "type": "expense", "amount": "42.50", "accountId": accountID,
		"date": "2024-03-01 10:00:00", "description": "groceries",
	})
	if status != http.StatusOK {
		t.Fatalf("update=%d want 200; body: %s", status, env.raw)
	}
	res := mustUnmarshal[writeResult](t, env.Data)
	if res.Item.CategoryID != nil {
		t.Fatalf("categoryId = %v, want nil after clearing", res.Item.CategoryID)
	}
	_, listEnv := h.do(t, http.MethodGet, "/api/v1/transaction/get-transaction-list?accountId="+accountID, tok, nil)
	list := mustUnmarshal[listResult](t, listEnv.Data)
	if len(list.Items) != 1 || list.Items[0].CategoryID != nil {
		t.Fatalf("persisted list = %+v, want one item with nil categoryId", list.Items)
	}
}

// The reference check must not have been weakened along with the blank guard:
// a well-formed but non-existent category id is still rejected.
func TestCreateTransaction_UnknownCategoryStillRejected(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	status, env := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, map[string]any{
		"id": txID1, "type": "expense", "amount": "42.50", "accountId": accountID,
		"categoryId": "cccc2222-0000-0000-0000-0000000000c9",
		"date":       "2024-03-01 10:00:00", "description": "groceries",
	})
	assertValidationDenied(t, status, env, "This transaction is not available for this operation.")
}

func categoryError(env envelope) string {
	var fields map[string][]string
	_ = json.Unmarshal(env.Errors, &fields)
	if len(fields["categoryId"]) == 0 {
		return ""
	}
	return fields["categoryId"][0]
}

const categoryTypeMismatch = "The category type must match the transaction type."

func TestCreateTransaction_CategoryOfTheOtherKind_400(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	expenseWithIncomeCat := createReq(txID1, "expense", "5")
	expenseWithIncomeCat["categoryId"] = incomeCatID
	st, env := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, expenseWithIncomeCat)
	if st != http.StatusBadRequest || categoryError(env) != categoryTypeMismatch {
		t.Fatalf("expense with an income category: %d %s", st, env.raw)
	}
	incomeWithExpenseCat := createReq(txID1, "income", "5")
	incomeWithExpenseCat["categoryId"] = catID
	st, env = h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, incomeWithExpenseCat)
	if st != http.StatusBadRequest || categoryError(env) != categoryTypeMismatch {
		t.Fatalf("income with an expense category: %d %s", st, env.raw)
	}
}

func TestUpdateTransaction_TypeSwitchKeepingTheCategory_400(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	_, cEnv := h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, createReq(txID1, "expense", "42.50"))
	created := mustUnmarshal[writeResult](t, cEnv.Data)
	st, env := h.do(t, http.MethodPost, "/api/v1/transaction/update-transaction", tok, map[string]any{
		"id": created.Item.ID, "type": "income", "amount": "42.50", "accountId": accountID, "categoryId": catID,
		"date": "2024-03-01 10:00:00", "description": "groceries",
	})
	if st != http.StatusBadRequest || categoryError(env) != categoryTypeMismatch {
		t.Fatalf("switching to income with the expense category: %d %s", st, env.raw)
	}
}

// A row stored with a category of the other kind before the check existed
// stays editable as long as the edit keeps that category and type.
func TestUpdateTransaction_KeepsAnExistingMismatch(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	f := fixture.New(t, &dbtest.DB{Raw: h.db, Engine: "sqlite", TX: backend.NewTxManager(h.db)}).WithCrypto(testDataSalt)
	legacy := f.Transaction(fixture.Transaction{UserID: seedUserID, AccountID: accountID, CategoryID: catID, Type: 1, Amount: "10", Description: "old"})
	st, env := h.do(t, http.MethodPost, "/api/v1/transaction/update-transaction", tok, map[string]any{
		"id": legacy, "type": "income", "amount": "10", "accountId": accountID, "categoryId": catID,
		"date": "2024-03-01 10:00:00", "description": "notes fixed",
	})
	if st != http.StatusOK {
		t.Fatalf("a notes edit on a legacy row must pass: %d %s", st, env.raw)
	}
}
