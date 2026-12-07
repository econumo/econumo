package api_test

import (
	"net/http"
	"testing"
)

const (
	completeRoute   = "/api/v1/recurring/complete-recurring-transaction"
	uncompleteRoute = "/api/v1/recurring/uncomplete-recurring-transaction"
	postRoute       = "/api/v1/recurring/post-recurring-transaction"
	updateRoute     = "/api/v1/recurring/update-recurring-transaction"
	completedMsg    = "This recurring transaction has ended."
)

func createEndingTemplate(t *testing.T, h *harness, tok, opID string, endsAt any) recurringItem {
	t.Helper()
	req := createRecurringReq(opID, "expense", "42.50")
	req["endsAt"] = endsAt
	status, env := h.do(t, http.MethodPost, "/api/v1/recurring/create-recurring-transaction", tok, req)
	if status != http.StatusOK {
		t.Fatalf("create failed: status=%d body=%s", status, env.raw)
	}
	return mustUnmarshal[struct {
		Item recurringItem `json:"item"`
	}](t, env.Data).Item
}

func (h *harness) listedTemplate(t *testing.T, tok, id string) recurringItem {
	t.Helper()
	_, env := h.do(t, http.MethodGet, "/api/v1/recurring/get-recurring-transaction-list", tok, nil)
	for _, it := range mustUnmarshal[recurringList](t, env.Data).Items {
		if it.ID == id {
			return it
		}
	}
	t.Fatalf("template %s not listed", id)
	return recurringItem{}
}

func (h *harness) postItem(t *testing.T, path, tok string, body any) recurringItem {
	t.Helper()
	status, env := h.do(t, http.MethodPost, path, tok, body)
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, env.raw)
	}
	return mustUnmarshal[struct {
		Item recurringItem `json:"item"`
	}](t, env.Data).Item
}

func postFinal(rtID, opID string) map[string]any {
	return map[string]any{
		"recurringId": rtID, "id": opID, "type": "expense", "amount": "42.50",
		"accountId": accountID, "categoryId": catID, "date": "2026-08-31 00:00:00",
	}
}

func updateBody(id string) map[string]any {
	return map[string]any{
		"id": id, "type": "expense", "amount": "99",
		"accountId": accountID, "schedule": "monthly",
		"nextPaymentAt": "2026-08-31 00:00:00", "description": "updated",
	}
}

func strOrNil(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func TestCreate_EndsBeforeFirstPaymentRefused(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	req := createRecurringReq("0197c400-0000-7000-8000-000000000001", "expense", "10")
	req["endsAt"] = "2026-08-30 00:00:00"
	status, env := h.do(t, http.MethodPost, "/api/v1/recurring/create-recurring-transaction", tok, req)
	msgs := env.errorsMap()["endsAt"]
	if status != http.StatusBadRequest || len(msgs) == 0 || msgs[0] != "The end date must be on or after the next payment." {
		t.Fatalf("status=%d body=%s", status, env.raw)
	}
	_, listEnv := h.do(t, http.MethodGet, "/api/v1/recurring/get-recurring-transaction-list", tok, nil)
	if n := len(mustUnmarshal[recurringList](t, listEnv.Data).Items); n != 0 {
		t.Fatalf("refused create stored %d templates", n)
	}
}

func TestCreate_EndsOnFirstPaymentDayAccepted(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createEndingTemplate(t, h, tok, "0197c400-0000-7000-8000-000000000002", "2026-08-31 00:00:00")
	if strOrNil(item.EndsAt) != "2026-08-31 00:00:00" || item.CompletedAt != nil {
		t.Fatalf("unexpected item: endsAt=%s completedAt=%s", strOrNil(item.EndsAt), strOrNil(item.CompletedAt))
	}
}

func TestPost_LastPaymentCompletes(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createEndingTemplate(t, h, tok, "0197c400-0000-7000-8000-000000000003", "2026-08-31 00:00:00")
	status, env := h.do(t, http.MethodPost, postRoute, tok, postFinal(item.ID, "0197c401-0000-7000-8000-000000000003"))
	if status != http.StatusOK {
		t.Fatalf("post status=%d body=%s", status, env.raw)
	}
	if got := h.listedTemplate(t, tok, item.ID); got.CompletedAt == nil {
		t.Fatalf("completedAt is null after posting the last payment: %+v", got)
	}
}

func TestPost_CompletedSeriesRefused(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createEndingTemplate(t, h, tok, "0197c400-0000-7000-8000-000000000004", "2026-08-31 00:00:00")
	const lastOp = "0197c401-0000-7000-8000-000000000004"
	if status, env := h.do(t, http.MethodPost, postRoute, tok, postFinal(item.ID, lastOp)); status != http.StatusOK {
		t.Fatalf("post status=%d body=%s", status, env.raw)
	}

	// A replay of the final post still answers the operation lock, not "ended".
	status, env := h.do(t, http.MethodPost, postRoute, tok, postFinal(item.ID, lastOp))
	assertValidationDenied(t, status, env, "Operation is locked")

	status, env = h.do(t, http.MethodPost, postRoute, tok, postFinal(item.ID, "0197c401-0000-7000-8000-000000000014"))
	assertValidationDenied(t, status, env, completedMsg)

	// The refused post left no claim behind: the id is still usable.
	status, env = h.do(t, http.MethodPost, "/api/v1/transaction/create-transaction", tok, map[string]any{
		"id": "0197c401-0000-7000-8000-000000000014", "type": "expense", "amount": "1",
		"accountId": accountID, "categoryId": catID, "date": "2026-08-31 00:00:00",
	})
	if status != http.StatusOK {
		t.Fatalf("operation id was claimed by the refused post: status=%d body=%s", status, env.raw)
	}
}

func TestSkip_CompletedSeriesRefused(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createTemplate(t, h, tok)
	h.postItem(t, completeRoute, tok, map[string]any{"id": item.ID})
	status, env := h.do(t, http.MethodPost, "/api/v1/recurring/skip-recurring-transaction", tok, map[string]any{"id": item.ID})
	assertValidationDenied(t, status, env, completedMsg)
	if got := h.listedTemplate(t, tok, item.ID); got.NextPaymentAt != "2026-08-31 00:00:00" {
		t.Fatalf("refused skip advanced the schedule: %s", got.NextPaymentAt)
	}
}

func TestComplete_CompletesAndIsIdempotent(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createTemplate(t, h, tok)
	first := h.postItem(t, completeRoute, tok, map[string]any{"id": item.ID})
	if first.CompletedAt == nil {
		t.Fatalf("complete left completedAt null")
	}
	if first.NextPaymentAt != item.NextPaymentAt {
		t.Fatalf("complete moved nextPaymentAt: %s", first.NextPaymentAt)
	}
	const backdated = "2026-01-02 03:04:05"
	if _, err := h.db.Exec(h.tdb.Rebind(`UPDATE recurring_transactions SET completed_at = ? WHERE id = ?`), backdated, item.ID); err != nil {
		t.Fatalf("backdate: %v", err)
	}
	second := h.postItem(t, completeRoute, tok, map[string]any{"id": item.ID})
	if strOrNil(second.CompletedAt) != backdated {
		t.Fatalf("second complete changed completedAt to %s", strOrNil(second.CompletedAt))
	}
	if got := h.listedTemplate(t, tok, item.ID); strOrNil(got.CompletedAt) != backdated {
		t.Fatalf("listed completedAt = %s", strOrNil(got.CompletedAt))
	}
}

func TestComplete_GuestDenied(t *testing.T) {
	h := newHarness(t)
	h.shareAccount(t, recRoleGuest, true)
	item := ownerCreatesTemplate(t, h, "0197c400-0000-7000-8000-000000000005")
	for _, route := range []string{completeRoute, uncompleteRoute} {
		status, env := h.do(t, http.MethodPost, route, h.token(t), map[string]any{"id": item.ID})
		assertValidationDenied(t, status, env, "This account is not available for this operation.")
	}
}

func TestUpdate_AbsentEndsAtKeepsStored(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createEndingTemplate(t, h, tok, "0197c400-0000-7000-8000-000000000006", "2027-03-15 00:00:00")
	got := h.postItem(t, updateRoute, tok, updateBody(item.ID))
	if strOrNil(got.EndsAt) != "2027-03-15 00:00:00" {
		t.Fatalf("endsAt = %s after an update without the field", strOrNil(got.EndsAt))
	}
	if listed := h.listedTemplate(t, tok, item.ID); strOrNil(listed.EndsAt) != "2027-03-15 00:00:00" {
		t.Fatalf("stored endsAt = %s", strOrNil(listed.EndsAt))
	}
}

func TestUpdate_NullEndsAtClears(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	for i, clear := range []any{nil, ""} {
		item := createEndingTemplate(t, h, tok, []string{"0197c400-0000-7000-8000-000000000007", "0197c400-0000-7000-8000-000000000017"}[i], "2027-03-15 00:00:00")
		body := updateBody(item.ID)
		body["endsAt"] = clear
		got := h.postItem(t, updateRoute, tok, body)
		if got.EndsAt != nil {
			t.Fatalf("endsAt %q: still %s", clear, *got.EndsAt)
		}
	}
}

func TestUpdate_SetsEndsAt(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createTemplate(t, h, tok)
	body := updateBody(item.ID)
	body["endsAt"] = "2027-03-15 00:00:00"
	got := h.postItem(t, updateRoute, tok, body)
	if strOrNil(got.EndsAt) != "2027-03-15 00:00:00" || got.CompletedAt != nil {
		t.Fatalf("endsAt=%s completedAt=%s", strOrNil(got.EndsAt), strOrNil(got.CompletedAt))
	}
}

func TestUpdate_CompletedStaysCompleted(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createTemplate(t, h, tok)
	done := h.postItem(t, completeRoute, tok, map[string]any{"id": item.ID})
	body := updateBody(item.ID)
	body["endsAt"] = "2027-03-15 00:00:00"
	got := h.postItem(t, updateRoute, tok, body)
	if strOrNil(got.CompletedAt) != strOrNil(done.CompletedAt) || got.Amount != "99" {
		t.Fatalf("update of a completed series: completedAt=%s amount=%s", strOrNil(got.CompletedAt), got.Amount)
	}
}

func TestUncomplete_Reactivates(t *testing.T) {
	t.Run("stopped early keeps its end date", func(t *testing.T) {
		h := newHarness(t)
		tok := h.token(t)
		item := createEndingTemplate(t, h, tok, "0197c400-0000-7000-8000-000000000008", "2027-03-15 00:00:00")
		h.postItem(t, completeRoute, tok, map[string]any{"id": item.ID})
		h.postItem(t, uncompleteRoute, tok, map[string]any{"id": item.ID})
		got := h.listedTemplate(t, tok, item.ID)
		if got.CompletedAt != nil || strOrNil(got.EndsAt) != "2027-03-15 00:00:00" {
			t.Fatalf("completedAt=%s endsAt=%s", strOrNil(got.CompletedAt), strOrNil(got.EndsAt))
		}
	})
	t.Run("natural end drops the end date", func(t *testing.T) {
		h := newHarness(t)
		tok := h.token(t)
		item := createEndingTemplate(t, h, tok, "0197c400-0000-7000-8000-000000000009", "2026-08-31 00:00:00")
		if status, env := h.do(t, http.MethodPost, postRoute, tok, postFinal(item.ID, "0197c401-0000-7000-8000-000000000009")); status != http.StatusOK {
			t.Fatalf("post status=%d body=%s", status, env.raw)
		}
		h.postItem(t, uncompleteRoute, tok, map[string]any{"id": item.ID})
		got := h.listedTemplate(t, tok, item.ID)
		if got.CompletedAt != nil || got.EndsAt != nil {
			t.Fatalf("completedAt=%s endsAt=%s", strOrNil(got.CompletedAt), strOrNil(got.EndsAt))
		}
		// the resumed series posts again
		if status, env := h.do(t, http.MethodPost, "/api/v1/recurring/skip-recurring-transaction", tok, map[string]any{"id": item.ID}); status != http.StatusOK {
			t.Fatalf("skip after uncomplete: status=%d body=%s", status, env.raw)
		}
	})
}

func TestUncomplete_ActiveIsNoop(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createEndingTemplate(t, h, tok, "0197c400-0000-7000-8000-000000000010", "2027-03-15 00:00:00")
	got := h.postItem(t, uncompleteRoute, tok, map[string]any{"id": item.ID})
	if got.CompletedAt != nil || strOrNil(got.EndsAt) != "2027-03-15 00:00:00" || got.NextPaymentAt != item.NextPaymentAt {
		t.Fatalf("uncomplete of an active series changed it: %+v", got)
	}
}

func (h *harness) postedCount(t *testing.T, rtID string) int {
	t.Helper()
	var n int
	if err := h.db.QueryRow(`SELECT COUNT(*) FROM transactions WHERE recurring_id = ?`, rtID).Scan(&n); err != nil {
		t.Fatalf("count posted: %v", err)
	}
	return n
}

func TestPost_CompletedSeriesLeavesNoTransaction(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createEndingTemplate(t, h, tok, "0197c400-0000-7000-8000-000000000005", "2026-08-31 00:00:00")
	if status, env := h.do(t, http.MethodPost, postRoute, tok, postFinal(item.ID, "0197c401-0000-7000-8000-000000000005")); status != http.StatusOK {
		t.Fatalf("post status=%d body=%s", status, env.raw)
	}
	status, env := h.do(t, http.MethodPost, postRoute, tok, postFinal(item.ID, "0197c401-0000-7000-8000-000000000015"))
	assertValidationDenied(t, status, env, completedMsg)
	if n := h.postedCount(t, item.ID); n != 1 {
		t.Fatalf("posted transactions = %d, want only the final one", n)
	}
}

// A Complete that commits between the post's insert and its template lock:
// the trigger completes the series as the posted row lands, so the re-read
// under the lock sees it and the whole post rolls back.
func TestPost_CompletedWhilePostingRollsBack(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createEndingTemplate(t, h, tok, "0197c400-0000-7000-8000-000000000006", nil)
	if _, err := h.db.Exec(`CREATE TRIGGER complete_mid_post AFTER INSERT ON transactions
		WHEN NEW.recurring_id = '` + item.ID + `'
		BEGIN UPDATE recurring_transactions SET completed_at = '2026-08-01 00:00:00' WHERE id = NEW.recurring_id; END`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	status, env := h.do(t, http.MethodPost, postRoute, tok, postFinal(item.ID, "0197c401-0000-7000-8000-000000000006"))
	assertValidationDenied(t, status, env, completedMsg)
	if n := h.postedCount(t, item.ID); n != 0 {
		t.Fatalf("posted transactions = %d, want 0 after the rollback", n)
	}
	if got := h.listedTemplate(t, tok, item.ID); got.CompletedAt != nil || got.NextPaymentAt != "2026-08-31 00:00:00" {
		t.Fatalf("template changed by the refused post: completedAt=%s next=%s", strOrNil(got.CompletedAt), got.NextPaymentAt)
	}
}

// Another post or skip that commits between this post's insert and its
// template lock: the re-read under the lock sees the occurrence moved, and the
// refusal rolls back everything, the trigger's own update included.
func TestPost_OccurrenceMovedWhilePostingRollsBack(t *testing.T) {
	variants := []struct{ name, set, opID string }{
		{"moved", `next_payment_at = '2026-09-30 00:00:00'`, "0197c401-0000-7000-8000-000000000007"},
		{"moved and completed", `next_payment_at = '2026-09-30 00:00:00', completed_at = '2026-08-01 00:00:00'`, "0197c401-0000-7000-8000-000000000017"},
	}
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			h := newHarness(t)
			tok := h.token(t)
			item := createEndingTemplate(t, h, tok, "0197c400-0000-7000-8000-000000000007", nil)
			if _, err := h.db.Exec(`CREATE TRIGGER move_mid_post AFTER INSERT ON transactions
				WHEN NEW.recurring_id = '` + item.ID + `'
				BEGIN UPDATE recurring_transactions SET ` + v.set + ` WHERE id = NEW.recurring_id; END`); err != nil {
				t.Fatalf("create trigger: %v", err)
			}
			body := postFinal(item.ID, v.opID)
			body["expectedNextPaymentAt"] = "2026-08-31 00:00:00"
			status, env := h.do(t, http.MethodPost, postRoute, tok, body)
			msgs := env.errorsMap()["expectedNextPaymentAt"]
			if status != http.StatusBadRequest || len(msgs) == 0 || msgs[0] != "This payment was already posted or skipped." {
				t.Fatalf("status=%d body=%s", status, env.raw)
			}
			if n := h.postedCount(t, item.ID); n != 0 {
				t.Fatalf("posted transactions = %d, want 0 after the rollback", n)
			}
			if got := h.listedTemplate(t, tok, item.ID); got.CompletedAt != nil || got.NextPaymentAt != "2026-08-31 00:00:00" {
				t.Fatalf("template changed by the refused post: completedAt=%s next=%s", strOrNil(got.CompletedAt), got.NextPaymentAt)
			}
		})
	}
}
