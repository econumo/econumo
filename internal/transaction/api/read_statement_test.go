package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/authstub"
	apptransaction "github.com/econumo/econumo/internal/transaction"
	handlertransaction "github.com/econumo/econumo/internal/transaction/api"
	"github.com/econumo/econumo/internal/web/middleware"
)

type refusingBody struct{ t *testing.T }

func (b refusingBody) Read([]byte) (int, error) {
	b.t.Error("the upload body was read for a refused caller")
	return 0, http.ErrBodyReadAfterClose
}

type neverCompleter struct{ t *testing.T }

func (c neverCompleter) CompleteParts(context.Context, string, string, []ai.Part, *ai.Schema, ai.CallOptions) (ai.Reply, error) {
	c.t.Error("the AI was called")
	return ai.Reply{}, nil
}

type fixedFacts struct{ info apptransaction.AIFactsInfo }

func (f fixedFacts) AIFacts(context.Context, vo.Id) (apptransaction.AIFactsInfo, error) {
	return f.info, nil
}

type denyingLimiter struct{}

func (denyingLimiter) Allow(context.Context, string, string) error {
	return errs.NewTooManyRequests("x")
}
func (denyingLimiter) Reserve(string, string) error { return nil }

func TestReadStatement_RefusedCallerNeverCostsATransfer(t *testing.T) {
	for name, tc := range map[string]struct {
		info    apptransaction.AIFactsInfo
		limiter apptransaction.AttemptLimiter
		status  int
	}{
		"opted_out":    {info: apptransaction.AIFactsInfo{AIOff: true}, status: http.StatusBadRequest},
		"rate_limited": {limiter: denyingLimiter{}, status: http.StatusTooManyRequests},
	} {
		t.Run(name, func(t *testing.T) {
			svc := apptransaction.NewService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			svc.SetStatementReader(neverCompleter{t}, fixedFacts{tc.info}, tc.limiter)
			h := handlertransaction.NewHandlers(svc)
			handler := middleware.Auth(authstub.Authenticator{})(http.HandlerFunc(h.ReadStatement))

			req := httptest.NewRequest(http.MethodPost, "/api/v1/transaction/read-statement", refusingBody{t})
			req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
			req.Header.Set("Authorization", "Bearer "+seedUserID)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body)
			}
		})
	}
}
