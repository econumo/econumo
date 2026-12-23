package server_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A subscriptions/listen stream lives until the client hangs up: it outlasts
// the token that opened it and holds up the server's shutdown. The request
// asks for every kind of notification, so a later resource or list-changed
// capability cannot reopen the stream unnoticed.
func TestMCP_ListenEndsAtOnce(t *testing.T) {
	const notifications = `"notifications":{"toolsListChanged":true,"promptsListChanged":true,` +
		`"resourcesListChanged":true,"resourceSubscriptions":["econumo://accounts"]}`
	const meta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientInfo":{"name":"t","version":"1"},` +
		`"io.modelcontextprotocol/clientCapabilities":{}}`
	listen := func(params string) string {
		return `{"jsonrpc":"2.0","id":1,"method":"subscriptions/listen","params":{` + params + `}}`
	}
	cases := []struct {
		name, version, body, want string
	}{
		{"current protocol", "2026-07-28", listen(meta + "," + notifications), `"io.modelcontextprotocol/subscriptionId":1`},
		{"no version header", "", listen(notifications), ""},
		{"inside a batch", "", "[" + listen(notifications) + "]", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler, rawToken := buildTestAPIWithToken(t)
			ts := httptest.NewServer(handler)

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/mcp", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("Authorization", "Bearer "+rawToken)
			if tc.version != "" {
				req.Header.Set("Mcp-Protocol-Version", tc.version)
				req.Header.Set("Mcp-Method", "subscriptions/listen")
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("no answer: %v", err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("the stream stayed open: %v, got %s", err, body)
			}
			if !strings.Contains(string(body), tc.want) {
				t.Fatalf("want %s in the answer, got %d %s", tc.want, resp.StatusCode, body)
			}
			// Not deferred: after a failure above it would wait for the open stream.
			ts.Close()
		})
	}
}
