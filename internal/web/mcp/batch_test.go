package mcp_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/econumo/econumo/internal/shared/activity"
	webmcp "github.com/econumo/econumo/internal/web/mcp"
)

func TestBatchLimit(t *testing.T) {
	var runs atomic.Int32
	register := func(s *sdk.Server) {
		webmcp.AddTool(s, webmcp.WriteTool("batch_count", "Batch count", "test tool"),
			webmcp.ToolAction{Subject: activity.SubjectCategory, Verb: activity.VerbArchived},
			func(context.Context, *sdk.CallToolRequest, actIn) (*sdk.CallToolResult, actOut, error) {
				runs.Add(1)
				return nil, actOut{Ok: true}, nil
			})
	}
	ts := httptest.NewServer(webmcp.NewHandler(webmcp.Compose(register), nil))
	t.Cleanup(ts.Close)

	batch := func(n int) string {
		calls := make([]string, n)
		for i := range calls {
			calls[i] = strings.Replace(callTool("batch_count", `{"mode":"ok"}`), `"id":7`, fmt.Sprintf(`"id":%d`, i+1), 1)
		}
		return "[" + strings.Join(calls, ",") + "]"
	}
	over := "JSON-RPC batch exceeds 50 messages"
	cases := []struct {
		name, body string
		status     int
		runs       int32
		want       string
	}{
		{"single message", " \n" + callTool("batch_count", `{"mode":"ok"}`), 200, 1, `"ok":true`},
		{"full batch", batch(50), 200, 50, `"id":50`},
		{"one over", batch(51), 400, 0, over},
		{"one over after a space", "\r\n\t " + batch(51), 400, 0, over},
		{"malformed batch", `[{"jsonrpc":"2.0"`, 400, 0, "malformed payload"},
		{"not a message", `"x"`, 400, 0, "malformed payload"},
		{"too large", "[" + strings.Repeat(" ", sdk.DefaultMaxRequestBodyBytes) + "]", 413, 0, "request body exceeds"},
		{"too large single", `{"a":"` + strings.Repeat("x", sdk.DefaultMaxRequestBodyBytes) + `"}`, 413, 0, "request body exceeds"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runs.Store(0)
			status, raw := rpcRaw(t, ts.URL, tc.body)
			if status != tc.status || !strings.Contains(raw, tc.want) || runs.Load() != tc.runs {
				t.Fatalf("want %d %q and %d calls, got %d %.300s and %d", tc.status, tc.want, tc.runs, status, raw, runs.Load())
			}
		})
	}
}
