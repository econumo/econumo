package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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
	byID := map[string]string{}
	for _, l := range lines {
		var m struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("reply %s: %v", l, err)
		}
		byID[string(m.ID)] = l
	}
	var list struct {
		Result struct {
			Tools []json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(byID["2"]), &list); err != nil || len(list.Result.Tools) == 0 {
		t.Fatalf("tools/list reply: %v %s", err, byID["2"])
	}
	if !strings.Contains(byID["1"], `"protocolVersion"`) {
		t.Fatalf("initialize reply: %s", byID["1"])
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestRelay_ReturnsAWriteErrorThatFollowsEOF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	t.Cleanup(srv.Close)
	err := relay(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"), failingWriter{}, srv.URL, "tok", &http.Client{Timeout: 10 * time.Second})
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("got %v", err)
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
	var mu sync.Mutex
	var got []string
	srv := newEcho(t, func(r *http.Request) {
		mu.Lock()
		got = append(got, r.Header.Get("MCP-Protocol-Version"))
		mu.Unlock()
	})
	pr, pw := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- relay(context.Background(), pr, outW, srv, "tok", &http.Client{Timeout: 10 * time.Second})
		outW.Close()
	}()
	sc := bufio.NewScanner(outR)
	io.WriteString(pw, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`+"\n")
	if !sc.Scan() {
		t.Fatal("no initialize reply")
	}
	io.WriteString(pw, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n")
	if !sc.Scan() {
		t.Fatal("no ping reply")
	}
	pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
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

func TestRelay_EmptyReplyAnswersWithError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(srv.Close)
	lines := runRelay(t, srv.URL, "tok", `{"jsonrpc":"2.0","id":7,"method":"tools/list"}`+"\n"+`{"jsonrpc":"2.0","method":"ping"}`+"\n")
	want := `{"jsonrpc":"2.0","id":7,"error":{"code":-32000,"message":"Econumo answered HTTP 200 with no reply."}}`
	if len(lines) != 1 || lines[0] != want {
		t.Fatalf("got %v", lines)
	}
}

func TestRelay_SlowRequestDoesNotBlockOthers(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		json.NewDecoder(r.Body).Decode(&m)
		if m.Method == "slow" {
			<-release
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{}}`, m.ID)
	}))
	t.Cleanup(srv.Close)

	pr, pw := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- relay(context.Background(), pr, outW, srv.URL, "tok", &http.Client{Timeout: 10 * time.Second})
		outW.Close()
	}()
	io.WriteString(pw, `{"jsonrpc":"2.0","id":1,"method":"slow"}`+"\n"+`{"jsonrpc":"2.0","id":2,"method":"ping"}`+"\n")
	sc := bufio.NewScanner(outR)
	first := make(chan string, 1)
	go func() {
		if sc.Scan() {
			first <- sc.Text()
		}
	}()
	select {
	case l := <-first:
		if !strings.Contains(l, `"id":2`) {
			t.Fatalf("first reply %s", l)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ping blocked behind the slow request")
	}
	close(release)
	if !sc.Scan() || !strings.Contains(sc.Text(), `"id":1`) {
		t.Fatalf("missing slow reply: %v", sc.Err())
	}
	pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestRelay_TimeoutMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(500 * time.Millisecond) }))
	t.Cleanup(srv.Close)
	var out bytes.Buffer
	c := &http.Client{Timeout: 50 * time.Millisecond}
	if err := relay(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"x"}`+"\n"), &out, srv.URL, "t", c); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Econumo did not answer in time.") {
		t.Fatalf("got %s", out.String())
	}
}

func TestRelay_RereadsEndpointPerMessage(t *testing.T) {
	var hitsA, hitsB int
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsA++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	t.Cleanup(a.Close)
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hitsB++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{}}`))
	}))
	t.Cleanup(b.Close)

	var mu sync.Mutex
	current := a.URL
	endpoint := func() (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if current == "" {
			return "", io.ErrUnexpectedEOF
		}
		return current, nil
	}
	pr, pw := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- relayDynamic(context.Background(), pr, outW, endpoint, "tok", &http.Client{Timeout: 10 * time.Second})
		outW.Close()
	}()
	sc := bufio.NewScanner(outR)
	send := func(msg string) string {
		if _, err := io.WriteString(pw, msg+"\n"); err != nil {
			t.Fatal(err)
		}
		if !sc.Scan() {
			t.Fatal("no reply")
		}
		return sc.Text()
	}
	send(`{"jsonrpc":"2.0","id":1,"method":"x"}`)
	mu.Lock()
	current = b.URL
	mu.Unlock()
	send(`{"jsonrpc":"2.0","id":2,"method":"x"}`)
	mu.Lock()
	current = ""
	mu.Unlock()
	if got := send(`{"jsonrpc":"2.0","id":3,"method":"x"}`); !strings.Contains(got, "Econumo is not running") {
		t.Fatalf("got %s", got)
	}
	pw.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if hitsA != 1 || hitsB != 1 {
		t.Fatalf("hits A=%d B=%d", hitsA, hitsB)
	}
}
