//go:build unix || windows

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

const notRunningReply = `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"Econumo is not running. Open the Econumo app and try again."}}`

func countingMCPServer(t *testing.T, hits *atomic.Int32) string {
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
	return port
}

func writeDataFile(t *testing.T, dir, name, port string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(port+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func relayThroughAppEndpoint(t *testing.T, dir string) string {
	t.Helper()
	var out bytes.Buffer
	endpoint := func() (string, error) { return appEndpoint(dir) }
	in := `{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n" + `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"
	if err := relayDynamic(context.Background(), strings.NewReader(in), &out, endpoint, "tok", &http.Client{Timeout: 10 * time.Second}); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out.String())
}

func holdLock(t *testing.T, dir string) {
	t.Helper()
	release, err := acquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
}

func TestAppEndpoint_SendsNothingWhenTheAppIsNotRunning(t *testing.T) {
	dir := t.TempDir()
	var hits atomic.Int32
	port := countingMCPServer(t, &hits)
	writeDataFile(t, dir, "port", port)
	writeDataFile(t, dir, "listening", port)
	if got := relayThroughAppEndpoint(t, dir); got != notRunningReply {
		t.Fatalf("got %s", got)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the process on the stale port got %d requests", n)
	}
}

func TestAppEndpoint_SendsNothingWhileTheAppIsStarting(t *testing.T) {
	dir := t.TempDir()
	holdLock(t, dir)
	var squatter atomic.Int32
	writeDataFile(t, dir, "port", countingMCPServer(t, &squatter))
	if got := relayThroughAppEndpoint(t, dir); got != notRunningReply {
		t.Fatalf("got %s", got)
	}
	if n := squatter.Load(); n != 0 {
		t.Fatalf("the process on the saved port got %d requests", n)
	}
}

func TestAppEndpoint_RelaysToTheListeningPortNotTheSavedOne(t *testing.T) {
	dir := t.TempDir()
	holdLock(t, dir)
	var squatter, app atomic.Int32
	writeDataFile(t, dir, "port", countingMCPServer(t, &squatter))
	writeDataFile(t, dir, "listening", countingMCPServer(t, &app))
	if got := relayThroughAppEndpoint(t, dir); got != `{"jsonrpc":"2.0","id":1,"result":{}}` {
		t.Fatalf("got %s", got)
	}
	if n := app.Load(); n != 2 {
		t.Fatalf("app hits %d", n)
	}
	if n := squatter.Load(); n != 0 {
		t.Fatalf("the process on the saved port got %d requests", n)
	}
}

func TestAppEndpoint_NamesCloudModeWhenTheAppRunsInCloud(t *testing.T) {
	dir := t.TempDir()
	holdLock(t, dir)
	var squatter atomic.Int32
	writeDataFile(t, dir, "port", countingMCPServer(t, &squatter))
	if err := saveLocation(dir, locationCloud); err != nil {
		t.Fatal(err)
	}
	want := `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"Econumo is not running on this computer. Choose On this computer to connect AI apps to local data."}}`
	if got := relayThroughAppEndpoint(t, dir); got != want {
		t.Fatalf("got %s", got)
	}
	if n := squatter.Load(); n != 0 {
		t.Fatalf("the process on the saved port got %d requests", n)
	}

	if err := saveLocation(dir, locationLocal); err != nil {
		t.Fatal(err)
	}
	if got := relayThroughAppEndpoint(t, dir); got != notRunningReply {
		t.Fatalf("local location: got %s", got)
	}
}

func TestAppEndpoint_CloudLocationWithoutTheAppIsNotRunning(t *testing.T) {
	dir := t.TempDir()
	if err := saveLocation(dir, locationCloud); err != nil {
		t.Fatal(err)
	}
	if got := relayThroughAppEndpoint(t, dir); got != notRunningReply {
		t.Fatalf("got %s", got)
	}
}
