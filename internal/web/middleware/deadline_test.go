package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/shared/vo"
)

type noopIdemStore struct{}

func (noopIdemStore) Find(context.Context, vo.Id, string) (string, bool, error) {
	return "", false, nil
}
func (noopIdemStore) Insert(context.Context, vo.Id, string, string) error { return nil }
func (noopIdemStore) Delete(context.Context, vo.Id, string) error         { return nil }
func (noopIdemStore) MaybePurge(context.Context)                          {}

func idempotent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveIdempotent(w, r, next, noopIdemStore{}, vo.NewId(), "key")
	})
}

// The statement handler sets its own read and write deadlines; they reach the
// connection only if every wrapper in the chain unwraps.
func TestDeadlinesThroughMiddleware(t *testing.T) {
	var readErr, writeErr error
	h := Chain(RequestID, AccessLog, Recover, Compress, idempotent)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		readErr = rc.SetReadDeadline(time.Now().Add(time.Minute))
		writeErr = rc.SetWriteDeadline(time.Now().Add(time.Minute))
	}))
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if readErr != nil || writeErr != nil {
		t.Fatalf("SetReadDeadline = %v, SetWriteDeadline = %v", readErr, writeErr)
	}
}
