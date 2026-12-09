package middleware

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// slowThroughEveryWrapper serves a handler that outlasts the server's write
// timeout behind every response-writer wrapper the API stack installs.
func slowThroughEveryWrapper(t *testing.T, extend bool) (string, error) {
	t.Helper()
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if extend {
			ExtendWriteDeadline(w, 5*time.Second)
		}
		time.Sleep(400 * time.Millisecond)
		_, _ = io.WriteString(w, "wiped")
	})
	idem := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slow.ServeHTTP(&idempotencyStatusWriter{ResponseWriter: w, status: http.StatusOK}, r)
	})
	h := Compress(Chain(RequestID, AccessLog, Recover)(idem))

	ts := httptest.NewUnstartedServer(h)
	ts.Config.WriteTimeout = 100 * time.Millisecond
	ts.Start()
	t.Cleanup(ts.Close)

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/user/schedule-user-deletion", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := (&http.Client{Transport: &http.Transport{DisableCompression: true}}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var body io.Reader = resp.Body
	if resp.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(resp.Body)
		if err != nil {
			return "", err
		}
		body = zr
	}
	out, err := io.ReadAll(body)
	return string(out), err
}

func TestExtendWriteDeadline_ThroughEveryWrapper(t *testing.T) {
	got, err := slowThroughEveryWrapper(t, true)
	if err != nil || got != "wiped" {
		t.Fatalf("with the extended deadline: body %q, err %v; want the response", got, err)
	}
}

func TestExtendWriteDeadline_WithoutItTheResponseIsLost(t *testing.T) {
	got, err := slowThroughEveryWrapper(t, false)
	if err == nil && got == "wiped" {
		t.Fatal("the slow response arrived without an extended deadline; the test proves nothing")
	}
}
