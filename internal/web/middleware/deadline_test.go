package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// The statement handler sets its own read and write deadlines; they reach the
// connection only if every wrapper in the chain unwraps.
func TestDeadlinesThroughMiddleware(t *testing.T) {
	var readErr, writeErr error
	h := Chain(RequestID, AccessLog, Recover, Compress)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
