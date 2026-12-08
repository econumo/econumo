package api_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

type recurringItem struct {
	ID            string   `json:"id"`
	Type          string   `json:"type"`
	AccountID     string   `json:"accountId"`
	Amount        string   `json:"amount"`
	Schedule      string   `json:"schedule"`
	NextPaymentAt string   `json:"nextPaymentAt"`
	CategoryID    *string  `json:"categoryId"`
	Description   string   `json:"description"`
	LabelIds      []string `json:"labelIds"`
	EndsAt        *string  `json:"endsAt"`
	CompletedAt   *string  `json:"completedAt"`
}

type recurringList struct {
	Items []recurringItem `json:"items"`
}

func TestGetRecurringTransactionList_EmptyByDefault(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	status, env := h.do(t, http.MethodGet, "/api/v1/recurring/get-recurring-transaction-list", tok, nil)
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, env.raw)
	}
	res := mustUnmarshal[recurringList](t, env.Data)
	if len(res.Items) != 0 {
		t.Fatalf("expected empty list, got %d", len(res.Items))
	}
}

func TestGetRecurringTransactionList_RequiresAuth(t *testing.T) {
	h := newHarness(t)
	status, _ := h.do(t, http.MethodGet, "/api/v1/recurring/get-recurring-transaction-list", "", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("status=%d want 401", status)
	}
}

func createRecurringReq(opID, typ, amount string) map[string]any {
	return map[string]any{
		"id": opID, "type": typ, "amount": amount,
		"accountId": accountID, // use the harness's seeded account id variable
		"schedule":  "monthly", "nextPaymentAt": "2026-08-31 00:00:00",
		"description": "rent",
	}
}

func TestCreateRecurringTransaction_Success(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	const opID = "0197c100-0000-7000-8000-000000000001"
	status, env := h.do(t, http.MethodPost, "/api/v1/recurring/create-recurring-transaction", tok, createRecurringReq(opID, "expense", "42.50"))
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, env.raw)
	}
	res := mustUnmarshal[struct {
		Item recurringItem `json:"item"`
	}](t, env.Data)
	if res.Item.ID == "" || res.Item.ID == opID {
		t.Fatalf("entity id must be fresh, got %q", res.Item.ID)
	}
	if res.Item.Schedule != "monthly" || res.Item.NextPaymentAt != "2026-08-31 00:00:00" || res.Item.Amount != "42.5" {
		t.Fatalf("unexpected item: %+v", res.Item)
	}

	// list now contains it
	_, listEnv := h.do(t, http.MethodGet, "/api/v1/recurring/get-recurring-transaction-list", tok, nil)
	list := mustUnmarshal[recurringList](t, listEnv.Data)
	if len(list.Items) != 1 {
		t.Fatalf("list has %d items, want 1", len(list.Items))
	}
}

func TestCreateRecurringTransaction_BodyIdIgnored(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	const bodyID = "0197c100-0000-7000-8000-000000000002"
	for range 2 {
		if status, env := h.do(t, http.MethodPost, "/api/v1/recurring/create-recurring-transaction", tok, createRecurringReq(bodyID, "expense", "10")); status != http.StatusOK {
			t.Fatalf("create status=%d body=%s", status, env.raw)
		}
	}
	_, listEnv := h.do(t, http.MethodGet, "/api/v1/recurring/get-recurring-transaction-list", tok, nil)
	list := mustUnmarshal[recurringList](t, listEnv.Data)
	if len(list.Items) != 2 || list.Items[0].ID == bodyID || list.Items[1].ID == bodyID {
		t.Fatalf("list = %+v, want two templates with fresh ids", list.Items)
	}
}

func TestCreateRecurringTransaction_TransferRequiresRecipient(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	req := createRecurringReq("0197c100-0000-7000-8000-000000000003", "transfer", "10")
	status, env := h.do(t, http.MethodPost, "/api/v1/recurring/create-recurring-transaction", tok, req)
	if status != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", status, env.raw)
	}
	if _, ok := env.errorsMap()["accountRecipientId"]; !ok {
		t.Fatalf("expected accountRecipientId field error, got %s", env.raw)
	}
}

func TestCreateRecurringTransaction_BadSchedule(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	req := createRecurringReq("0197c100-0000-7000-8000-000000000004", "expense", "10")
	req["schedule"] = "daily"
	status, env := h.do(t, http.MethodPost, "/api/v1/recurring/create-recurring-transaction", tok, req)
	if status != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", status, env.raw)
	}
}

func createTemplate(t *testing.T, h *harness, tok string) recurringItem {
	t.Helper()
	const opID = "0197c100-0000-7000-8000-000000000005"
	status, env := h.do(t, http.MethodPost, "/api/v1/recurring/create-recurring-transaction", tok, createRecurringReq(opID, "expense", "42.50"))
	if status != http.StatusOK {
		t.Fatalf("create failed: %s", env.raw)
	}
	return mustUnmarshal[struct {
		Item recurringItem `json:"item"`
	}](t, env.Data).Item
}

func TestUpdateRecurringTransaction_Success(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createTemplate(t, h, tok)
	body := map[string]any{
		"id": item.ID, "type": "expense", "amount": "99",
		"accountId": accountID, "schedule": "weekly",
		"nextPaymentAt": "2026-09-05 00:00:00", "description": "updated",
	}
	status, env := h.do(t, http.MethodPost, "/api/v1/recurring/update-recurring-transaction", tok, body)
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, env.raw)
	}
	res := mustUnmarshal[struct {
		Item recurringItem `json:"item"`
	}](t, env.Data)
	if res.Item.Schedule != "weekly" || res.Item.Amount != "99" || res.Item.NextPaymentAt != "2026-09-05 00:00:00" {
		t.Fatalf("unexpected item: %+v", res.Item)
	}
}

func TestUpdateRecurringTransaction_NotFound(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	body := map[string]any{
		"id": "0197c1aa-0000-7000-8000-000000000099", "type": "expense", "amount": "1",
		"accountId": accountID, "schedule": "weekly", "nextPaymentAt": "2026-09-05 00:00:00",
	}
	status, _ := h.do(t, http.MethodPost, "/api/v1/recurring/update-recurring-transaction", tok, body)
	if status != http.StatusBadRequest {
		t.Fatalf("status=%d want 400", status)
	}
}

func TestDeleteRecurringTransaction_Success(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createTemplate(t, h, tok)
	status, env := h.do(t, http.MethodPost, "/api/v1/recurring/delete-recurring-transaction", tok, map[string]any{"id": item.ID})
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, env.raw)
	}
	_, listEnv := h.do(t, http.MethodGet, "/api/v1/recurring/get-recurring-transaction-list", tok, nil)
	if list := mustUnmarshal[recurringList](t, listEnv.Data); len(list.Items) != 0 {
		t.Fatalf("template still listed after delete")
	}
}

func TestPostRecurringTransaction_CreatesAndAdvances(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createTemplate(t, h, tok) // nextPaymentAt 2026-08-31, monthly

	const txOpID = "0197c200-0000-7000-8000-000000000001"
	body := map[string]any{
		"recurringId": item.ID, "id": txOpID, "type": "expense", "amount": "42.50",
		"accountId": accountID, "categoryId": catID, "date": "2026-08-31 00:00:00", "description": "rent",
	}
	revBefore := h.revision(t, accountID)
	status, env := h.do(t, http.MethodPost, "/api/v1/recurring/post-recurring-transaction", tok, body)
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, env.raw)
	}
	res := mustUnmarshal[struct {
		Item     struct{ ID, Amount, Date string } `json:"item"`
		Accounts []struct {
			ID                   string `json:"id"`
			TransactionsRevision *int64 `json:"transactionsRevision"`
		} `json:"accounts"`
		NextPaymentAt string `json:"nextPaymentAt"`
	}](t, env.Data)
	if got := h.revision(t, accountID); got != revBefore+1 {
		t.Fatalf("revision = %d, want %d", got, revBefore+1)
	}
	if len(res.Accounts) == 0 {
		t.Fatalf("response carries no accounts: %s", env.raw)
	}
	for _, a := range res.Accounts {
		if a.TransactionsRevision == nil || *a.TransactionsRevision != h.revision(t, a.ID) {
			t.Errorf("account %s: response transactionsRevision = %v, DB = %d", a.ID, a.TransactionsRevision, h.revision(t, a.ID))
		}
	}
	if res.Item.ID == "" || res.Item.Amount != "42.5" {
		t.Fatalf("unexpected transaction: %+v", res.Item)
	}
	if res.NextPaymentAt != "2026-09-30 00:00:00" {
		t.Fatalf("nextPaymentAt = %q, want advanced one month (clamped Sep 30)", res.NextPaymentAt)
	}

	// the real transaction exists
	txStatus, txEnv := h.do(t, http.MethodGet, "/api/v1/transaction/get-transaction-list", tok, nil)
	if txStatus != http.StatusOK {
		t.Fatalf("tx list status=%d body=%s", txStatus, txEnv.raw)
	}
	txList := mustUnmarshal[struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}](t, txEnv.Data)
	found := false
	for _, it := range txList.Items {
		if it.ID == res.Item.ID {
			found = true
			break
		}
	}
	if !found {
		raw, _ := json.Marshal(txList)
		t.Fatalf("posted transaction id %q not found in get-transaction-list: %s", res.Item.ID, raw)
	}
}

func TestPostRecurringTransaction_BodyIdIgnored(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createTemplate(t, h, tok)
	const bodyID = "0197c200-0000-7000-8000-000000000002"
	ids := map[string]bool{}
	for _, date := range []string{"2026-08-31 00:00:00", "2026-09-30 00:00:00"} {
		status, env := h.do(t, http.MethodPost, "/api/v1/recurring/post-recurring-transaction", tok, map[string]any{
			"recurringId": item.ID, "id": bodyID, "type": "expense", "amount": "10",
			"accountId": accountID, "categoryId": catID, "date": date,
		})
		if status != http.StatusOK {
			t.Fatalf("post status=%d body=%s", status, env.raw)
		}
		res := mustUnmarshal[struct {
			Item struct {
				ID string `json:"id"`
			} `json:"item"`
		}](t, env.Data)
		ids[res.Item.ID] = true
	}
	if len(ids) != 2 || ids[bodyID] {
		t.Fatalf("posted ids = %v, want two fresh ids", ids)
	}
	_, listEnv := h.do(t, http.MethodGet, "/api/v1/recurring/get-recurring-transaction-list", tok, nil)
	list := mustUnmarshal[recurringList](t, listEnv.Data)
	if list.Items[0].NextPaymentAt != "2026-10-31 00:00:00" {
		t.Fatalf("nextPaymentAt = %q, want two advances", list.Items[0].NextPaymentAt)
	}
}

func TestSkipRecurringTransaction_AdvancesWithoutTransaction(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createTemplate(t, h, tok)
	status, env := h.do(t, http.MethodPost, "/api/v1/recurring/skip-recurring-transaction", tok, map[string]any{"id": item.ID})
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, env.raw)
	}
	res := mustUnmarshal[struct {
		Item recurringItem `json:"item"`
	}](t, env.Data)
	if res.Item.NextPaymentAt != "2026-09-30 00:00:00" {
		t.Fatalf("nextPaymentAt = %q, want 2026-09-30 00:00:00", res.Item.NextPaymentAt)
	}
}

// A template is held to the posted transaction's rule when it is saved: an
// income template cannot carry the expense category, nor the reverse.
func TestCreateRecurringTransaction_CategoryOfTheOtherKind_400(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	req := createRecurringReq("0197c100-0000-7000-8000-0000000000c9", "income", "100")
	req["categoryId"] = catID // Food is an expense category
	status, env := h.do(t, http.MethodPost, "/api/v1/recurring/create-recurring-transaction", tok, req)
	var fields map[string][]string
	_ = json.Unmarshal(env.Errors, &fields)
	if status != http.StatusBadRequest || len(fields["categoryId"]) == 0 || fields["categoryId"][0] != "The category type must match the transaction type." {
		t.Fatalf("status=%d body=%s", status, env.raw)
	}
	req["type"] = "expense"
	if status, env := h.do(t, http.MethodPost, "/api/v1/recurring/create-recurring-transaction", tok, req); status != http.StatusOK {
		t.Fatalf("an expense template takes the expense category: %d %s", status, env.raw)
	}
}
