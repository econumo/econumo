package api_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

type postedCall struct {
	template vo.Id
	dueAt    time.Time
	tx       vo.Id
}

type recordingListener struct {
	calls []postedCall
	err   error
}

func (l *recordingListener) RecurringPosted(_ context.Context, template vo.Id, dueAt time.Time, tx vo.Id) error {
	l.calls = append(l.calls, postedCall{template, dueAt, tx})
	return l.err
}

func postedBody(templateID, opID string) map[string]any {
	return map[string]any{
		"recurringId": templateID, "id": opID, "type": "expense", "amount": "77",
		"accountId": accountID, "categoryId": catID, "date": "2026-08-20 00:00:00", "description": "edited",
	}
}

func TestPost_NotifiesListenerWithScheduledDate(t *testing.T) {
	h := newHarness(t)
	l := &recordingListener{}
	h.svc.SetPostedListener(l)
	tok := h.token(t)
	item := createTemplate(t, h, tok) // next payment 2026-08-31

	status, env := h.do(t, http.MethodPost, "/api/v1/recurring/post-recurring-transaction", tok, postedBody(item.ID, "0197c200-0000-7000-8000-0000000000a1"))
	if status != http.StatusOK {
		t.Fatalf("status=%d body=%s", status, env.raw)
	}
	res := mustUnmarshal[struct {
		Item struct{ ID string } `json:"item"`
	}](t, env.Data)
	if len(l.calls) != 1 {
		t.Fatalf("listener calls = %d, want 1", len(l.calls))
	}
	c := l.calls[0]
	if c.template.String() != item.ID || c.tx.String() != res.Item.ID || c.dueAt.Format(time.DateOnly) != "2026-08-31" {
		t.Fatalf("listener got %+v, want template %s, tx %s, due 2026-08-31", c, item.ID, res.Item.ID)
	}
}

func TestPost_ListenerErrorRollsBackThePost(t *testing.T) {
	h := newHarness(t)
	h.svc.SetPostedListener(&recordingListener{err: errors.New("boom")})
	tok := h.token(t)
	item := createTemplate(t, h, tok)

	status, _ := h.do(t, http.MethodPost, "/api/v1/recurring/post-recurring-transaction", tok, postedBody(item.ID, "0197c200-0000-7000-8000-0000000000a2"))
	if status == http.StatusOK {
		t.Fatal("post succeeded despite the listener error")
	}
	if n := h.postedCount(t, item.ID); n != 0 {
		t.Fatalf("posted transactions = %d, want 0", n)
	}
	if got := h.listedTemplate(t, tok, item.ID); got.NextPaymentAt != "2026-08-31 00:00:00" {
		t.Fatalf("schedule advanced despite rollback: %s", got.NextPaymentAt)
	}
}
