package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/test/apiparity"
	"github.com/econumo/econumo/internal/test/dbtest"
)

const initMsg = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`

func runRelay(t *testing.T, endpoint, token, input string) []string {
	t.Helper()
	var out bytes.Buffer
	client := &http.Client{Timeout: 10 * time.Second}
	if err := relay(context.Background(), strings.NewReader(input), &out, endpoint, token, client); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

func TestRelay_InitializeAndListTools(t *testing.T) {
	h := apiparity.NewHarness(t, dbtest.NewSQLite(t))
	in := initMsg + "\n" + `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n"
	lines := runRelay(t, h.URL()+"/mcp", apiparity.OwnerToken, in)
	if len(lines) != 2 {
		t.Fatalf("want 2 lines, got %d: %v", len(lines), lines)
	}
	var second struct {
		Result struct {
			Tools []json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &second); err != nil || len(second.Result.Tools) == 0 {
		t.Fatalf("tools/list reply: %v %s", err, lines[1])
	}
}

func TestRelay_NotificationWritesNothing(t *testing.T) {
	h := apiparity.NewHarness(t, dbtest.NewSQLite(t))
	lines := runRelay(t, h.URL()+"/mcp", apiparity.OwnerToken, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
	if len(lines) != 0 {
		t.Fatalf("want no output, got %v", lines)
	}
}

func TestRelay_AppNotRunning(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	lines := runRelay(t, "http://"+addr+"/mcp", "x", initMsg+"\n"+`{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
	want := `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"Econumo is not running. Open the Econumo app and try again."}}`
	if len(lines) != 1 || lines[0] != want {
		t.Fatalf("got %v", lines)
	}
}

func TestRelay_RejectedToken(t *testing.T) {
	h := apiparity.NewHarness(t, dbtest.NewSQLite(t))
	lines := runRelay(t, h.URL()+"/mcp", "wrong-token", initMsg+"\n")
	want := `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"Econumo rejected the token. Create a new one in Econumo: Settings, Profile, Connect an AI app."}}`
	if len(lines) != 1 || lines[0] != want {
		t.Fatalf("got %v", lines)
	}
}

func TestRelay_ProtocolVersionHeader(t *testing.T) {
	var got []string
	srv := newEcho(t, func(r *http.Request) { got = append(got, r.Header.Get("MCP-Protocol-Version")) })
	in := `{"jsonrpc":"2.0","id":1,"method":"initialize"}` + "\n" + `{"jsonrpc":"2.0","id":2,"method":"ping"}` + "\n"
	runRelay(t, srv, "tok", in)
	if len(got) != 2 || got[0] != "" || got[1] != "2025-06-18" {
		t.Fatalf("headers %q", got)
	}
}

func newEcho(t *testing.T, seen func(*http.Request)) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen(r)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}
