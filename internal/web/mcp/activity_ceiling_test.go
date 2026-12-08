package mcp_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/errs"
	webmcp "github.com/econumo/econumo/internal/web/mcp"
)

func TestToolActivity_CeilingHoldsWithoutSink(t *testing.T) {
	var runs, reserves atomic.Int32
	register := func(s *sdk.Server) {
		webmcp.AddTool(s, webmcp.WriteTool("ceiling_count", "Ceiling count", "test tool"),
			webmcp.ToolAction{Subject: activity.SubjectCategory, Verb: activity.VerbArchived},
			func(context.Context, *sdk.CallToolRequest, actIn) (*sdk.CallToolResult, actOut, error) {
				runs.Add(1)
				return nil, actOut{Ok: true}, nil
			})
	}
	ts := httptest.NewServer(attributed(webmcp.NewHandler(webmcp.Compose(register), nil), func() error {
		reserves.Add(1)
		return errs.NewTooManyRequestsRetryAfter("Too many attempts. Try again later.", 60)
	}))
	t.Cleanup(ts.Close)

	batch := `[` + callTool("ceiling_count", `{"mode":"ok"}`) + `,` +
		strings.Replace(callTool("ceiling_count", `{"mode":"ok"}`), `"id":7`, `"id":8`, 1) + `]`
	_, raw := rpcRaw(t, ts.URL, batch)
	if !strings.Contains(raw, `Too many attempts. Try again later.`) || !strings.Contains(raw, `"isError":true`) {
		t.Fatalf("the call over the ceiling answers the frozen 429 text without a sink, got %s", raw)
	}
	if runs.Load() != 1 || reserves.Load() != 1 {
		t.Fatalf("one call runs and only the second reserves: runs %d, reserves %d", runs.Load(), reserves.Load())
	}
}
