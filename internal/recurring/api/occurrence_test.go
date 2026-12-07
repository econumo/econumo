package api_test

import (
	"net/http"
	"testing"
)

const (
	skipRoute         = "/api/v1/recurring/skip-recurring-transaction"
	occurrenceMovedEN = "This payment was already posted or skipped."
	invalidDatetimeEN = "This value is not a valid datetime."
	firstOccurrence   = "2026-08-31 00:00:00"
	staleOccurrence   = "2026-07-31 00:00:00"
)

func assertFieldError(t *testing.T, status int, env envelope, field, want string) {
	t.Helper()
	if status != http.StatusBadRequest {
		t.Fatalf("status=%d want 400; body=%s", status, env.raw)
	}
	msgs := env.errorsMap()[field]
	if len(msgs) == 0 || msgs[0] != want {
		t.Fatalf("errors.%s = %v, want %q; body=%s", field, msgs, want, env.raw)
	}
}

func (h *harness) assertTemplateState(t *testing.T, tok, id, next string, completed bool) {
	t.Helper()
	got := h.listedTemplate(t, tok, id)
	if got.NextPaymentAt != next || (got.CompletedAt != nil) != completed {
		t.Fatalf("template next=%s completedAt=%s, want next=%s completed=%v", got.NextPaymentAt, strOrNil(got.CompletedAt), next, completed)
	}
}

func postWithExpected(rtID, opID string, expected any) map[string]any {
	body := postFinal(rtID, opID)
	body["expectedNextPaymentAt"] = expected
	return body
}

func TestPost_OccurrenceCheck(t *testing.T) {
	t.Run("stale refused, nothing posted", func(t *testing.T) {
		h := newHarness(t)
		tok := h.token(t)
		item := createTemplate(t, h, tok)
		status, env := h.do(t, http.MethodPost, postRoute, tok, postWithExpected(item.ID, "0197c500-0000-7000-8000-000000000001", staleOccurrence))
		assertFieldError(t, status, env, "expectedNextPaymentAt", occurrenceMovedEN)
		if n := h.postedCount(t, item.ID); n != 0 {
			t.Fatalf("posted transactions = %d, want 0", n)
		}
		h.assertTemplateState(t, tok, item.ID, firstOccurrence, false)
	})
	t.Run("matching posts", func(t *testing.T) {
		h := newHarness(t)
		tok := h.token(t)
		item := createTemplate(t, h, tok)
		if status, env := h.do(t, http.MethodPost, postRoute, tok, postWithExpected(item.ID, "0197c500-0000-7000-8000-000000000002", firstOccurrence)); status != http.StatusOK {
			t.Fatalf("status=%d body=%s", status, env.raw)
		}
		if n := h.postedCount(t, item.ID); n != 1 {
			t.Fatalf("posted transactions = %d, want 1", n)
		}
		h.assertTemplateState(t, tok, item.ID, "2026-09-30 00:00:00", false)
	})
	t.Run("omitted skips the check", func(t *testing.T) {
		h := newHarness(t)
		tok := h.token(t)
		item := createTemplate(t, h, tok)
		if status, env := h.do(t, http.MethodPost, postRoute, tok, postFinal(item.ID, "0197c500-0000-7000-8000-000000000003")); status != http.StatusOK {
			t.Fatalf("status=%d body=%s", status, env.raw)
		}
		if n := h.postedCount(t, item.ID); n != 1 {
			t.Fatalf("posted transactions = %d, want 1", n)
		}
	})
	t.Run("malformed refused", func(t *testing.T) {
		h := newHarness(t)
		tok := h.token(t)
		item := createTemplate(t, h, tok)
		for i, bad := range []string{"2026-08-31", ""} {
			opID := []string{"0197c500-0000-7000-8000-000000000004", "0197c500-0000-7000-8000-000000000014"}[i]
			status, env := h.do(t, http.MethodPost, postRoute, tok, postWithExpected(item.ID, opID, bad))
			assertFieldError(t, status, env, "expectedNextPaymentAt", invalidDatetimeEN)
		}
		if n := h.postedCount(t, item.ID); n != 0 {
			t.Fatalf("posted transactions = %d, want 0", n)
		}
	})
}

// The final payment's second tap reads as "already done", not as an ended
// series; a caller showing the stored date still learns the series ended.
func TestPost_OccurrenceCheckOnCompletedSeries(t *testing.T) {
	h := newHarness(t)
	tok := h.token(t)
	item := createEndingTemplate(t, h, tok, "0197c500-0000-7000-8000-000000000010", firstOccurrence)
	if status, env := h.do(t, http.MethodPost, postRoute, tok, postWithExpected(item.ID, "0197c500-0000-7000-8000-000000000011", firstOccurrence)); status != http.StatusOK {
		t.Fatalf("final post status=%d body=%s", status, env.raw)
	}
	h.assertTemplateState(t, tok, item.ID, "2026-09-30 00:00:00", true)

	status, env := h.do(t, http.MethodPost, postRoute, tok, postWithExpected(item.ID, "0197c500-0000-7000-8000-000000000012", firstOccurrence))
	assertFieldError(t, status, env, "expectedNextPaymentAt", occurrenceMovedEN)

	status, env = h.do(t, http.MethodPost, postRoute, tok, postWithExpected(item.ID, "0197c500-0000-7000-8000-000000000013", "2026-09-30 00:00:00"))
	assertValidationDenied(t, status, env, completedMsg)

	if n := h.postedCount(t, item.ID); n != 1 {
		t.Fatalf("posted transactions = %d, want only the final one", n)
	}
}

func TestSkip_OccurrenceCheck(t *testing.T) {
	skipBody := func(id string, expected any) map[string]any {
		return map[string]any{"id": id, "expectedNextPaymentAt": expected}
	}
	t.Run("stale refused", func(t *testing.T) {
		h := newHarness(t)
		tok := h.token(t)
		item := createTemplate(t, h, tok)
		status, env := h.do(t, http.MethodPost, skipRoute, tok, skipBody(item.ID, staleOccurrence))
		assertFieldError(t, status, env, "expectedNextPaymentAt", occurrenceMovedEN)
		h.assertTemplateState(t, tok, item.ID, firstOccurrence, false)
	})
	t.Run("matching skips", func(t *testing.T) {
		h := newHarness(t)
		tok := h.token(t)
		item := createTemplate(t, h, tok)
		got := h.postItem(t, skipRoute, tok, skipBody(item.ID, firstOccurrence))
		if got.NextPaymentAt != "2026-09-30 00:00:00" {
			t.Fatalf("next=%s after skip", got.NextPaymentAt)
		}
	})
	t.Run("omitted skips the check", func(t *testing.T) {
		h := newHarness(t)
		tok := h.token(t)
		item := createTemplate(t, h, tok)
		got := h.postItem(t, skipRoute, tok, map[string]any{"id": item.ID})
		if got.NextPaymentAt != "2026-09-30 00:00:00" {
			t.Fatalf("next=%s after skip", got.NextPaymentAt)
		}
	})
	t.Run("malformed refused", func(t *testing.T) {
		h := newHarness(t)
		tok := h.token(t)
		item := createTemplate(t, h, tok)
		for _, bad := range []string{"tomorrow", ""} {
			status, env := h.do(t, http.MethodPost, skipRoute, tok, skipBody(item.ID, bad))
			assertFieldError(t, status, env, "expectedNextPaymentAt", invalidDatetimeEN)
		}
		h.assertTemplateState(t, tok, item.ID, firstOccurrence, false)
	})
	t.Run("completed series", func(t *testing.T) {
		h := newHarness(t)
		tok := h.token(t)
		item := createTemplate(t, h, tok)
		h.postItem(t, completeRoute, tok, map[string]any{"id": item.ID})
		status, env := h.do(t, http.MethodPost, skipRoute, tok, skipBody(item.ID, staleOccurrence))
		assertFieldError(t, status, env, "expectedNextPaymentAt", occurrenceMovedEN)
		status, env = h.do(t, http.MethodPost, skipRoute, tok, skipBody(item.ID, firstOccurrence))
		assertValidationDenied(t, status, env, completedMsg)
		h.assertTemplateState(t, tok, item.ID, firstOccurrence, true)
	})
}
