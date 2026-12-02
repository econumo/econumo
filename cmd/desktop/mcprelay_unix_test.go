//go:build unix

package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func relayToSavedPort(t *testing.T, dir string, hits *atomic.Int32) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if body, _ := io.ReadAll(r.Body); !strings.Contains(string(body), `"id"`) {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	t.Cleanup(srv.Close)
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "port"), []byte(port+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	endpoint := func() (string, error) { return appEndpoint(dir) }
	in := `{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n" + `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"
	if err := relayDynamic(context.Background(), strings.NewReader(in), &out, endpoint, "tok", &http.Client{Timeout: 10 * time.Second}); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out.String())
}

func TestAppEndpoint_SendsNothingWhenTheAppIsNotRunning(t *testing.T) {
	dir := t.TempDir()
	var hits atomic.Int32
	got := relayToSavedPort(t, dir, &hits)
	want := `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"Econumo is not running. Open the Econumo app and try again."}}`
	if got != want {
		t.Fatalf("got %s", got)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the process on the saved port got %d requests", n)
	}
}

func TestAppEndpoint_RelaysWhileTheAppHoldsItsLock(t *testing.T) {
	dir := t.TempDir()
	release, err := acquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var hits atomic.Int32
	if got := relayToSavedPort(t, dir, &hits); got != `{"jsonrpc":"2.0","id":1,"result":{}}` {
		t.Fatalf("got %s", got)
	}
	if n := hits.Load(); n != 2 {
		t.Fatalf("hits %d", n)
	}
}
