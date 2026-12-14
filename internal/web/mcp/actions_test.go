package mcp_test

import (
	"context"
	"net/http/httptest"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/econumo/econumo/internal/shared/activity"
	webmcp "github.com/econumo/econumo/internal/web/mcp"
)

func pingHandler(ctx context.Context, req *sdk.CallToolRequest, in pingIn) (*sdk.CallToolResult, pingOut, error) {
	return nil, pingOut{Echo: in.Msg}, nil
}

func TestAddTool_RecordsActionWithKindFromAnnotation(t *testing.T) {
	s := sdk.NewServer(&sdk.Implementation{Name: "t", Version: "1"}, nil)
	webmcp.AddTool(s, webmcp.ReadOnlyTool("t_list", "List", "list"),
		webmcp.ToolAction{Subject: activity.SubjectCategory, Verb: activity.VerbRead}, pingHandler)
	webmcp.AddTool(s, webmcp.WriteTool("t_add", "Add", "add"),
		webmcp.ToolAction{Subject: activity.SubjectCategory, Verb: activity.VerbAdded}, pingHandler)
	webmcp.AddTool(s, webmcp.DestructiveTool("t_merge", "Merge", "merge"),
		webmcp.ToolAction{Subject: activity.SubjectCategory, Verb: activity.VerbMerged}, pingHandler)

	cases := map[string]activity.Action{
		"t_list":  {Subject: activity.SubjectCategory, Verb: activity.VerbRead, Kind: activity.KindRead},
		"t_add":   {Subject: activity.SubjectCategory, Verb: activity.VerbAdded, Kind: activity.KindWrite},
		"t_merge": {Subject: activity.SubjectCategory, Verb: activity.VerbMerged, Kind: activity.KindWrite},
	}
	for name, want := range cases {
		got, ok := webmcp.ToolActionFor(name)
		if !ok || got != want {
			t.Errorf("ToolActionFor(%q) = %+v %v, want %+v", name, got, ok, want)
		}
	}
	if _, ok := webmcp.ToolActionFor("t_unknown"); ok {
		t.Error("an unregistered tool must have no action")
	}

	webmcp.AddTool(s, webmcp.ReadOnlyTool("t_list", "List", "list"),
		webmcp.ToolAction{Subject: activity.SubjectCategory, Verb: activity.VerbRead}, pingHandler)
}

func TestAddTool_PanicsOnMismatch(t *testing.T) {
	cases := map[string]func(s *sdk.Server){
		"read-only tool with a write verb": func(s *sdk.Server) {
			webmcp.AddTool(s, webmcp.ReadOnlyTool("t_bad_read", "x", "x"),
				webmcp.ToolAction{Subject: activity.SubjectTag, Verb: activity.VerbAdded}, pingHandler)
		},
		"write tool with the read verb": func(s *sdk.Server) {
			webmcp.AddTool(s, webmcp.WriteTool("t_bad_write", "x", "x"),
				webmcp.ToolAction{Subject: activity.SubjectTag, Verb: activity.VerbRead}, pingHandler)
		},
		"unknown subject": func(s *sdk.Server) {
			webmcp.AddTool(s, webmcp.WriteTool("t_bad_subject", "x", "x"),
				webmcp.ToolAction{Subject: activity.Subject("x"), Verb: activity.VerbAdded}, pingHandler)
		},
		"unknown verb": func(s *sdk.Server) {
			webmcp.AddTool(s, webmcp.WriteTool("t_bad_verb", "x", "x"),
				webmcp.ToolAction{Subject: activity.SubjectTag, Verb: activity.Verb("x")}, pingHandler)
		},
		"the generic action": func(s *sdk.Server) {
			webmcp.AddTool(s, webmcp.WriteTool("t_generic", "x", "x"),
				webmcp.ToolAction{Subject: activity.SubjectRequest, Verb: activity.VerbDenied}, pingHandler)
		},
		"a name re-added with another action": func(s *sdk.Server) {
			webmcp.AddTool(s, webmcp.WriteTool("t_twice", "x", "x"),
				webmcp.ToolAction{Subject: activity.SubjectTag, Verb: activity.VerbAdded}, pingHandler)
			webmcp.AddTool(s, webmcp.WriteTool("t_twice", "x", "x"),
				webmcp.ToolAction{Subject: activity.SubjectTag, Verb: activity.VerbChanged}, pingHandler)
		},
	}
	for name, register := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("AddTool must panic")
				}
			}()
			register(sdk.NewServer(&sdk.Implementation{Name: "t", Version: "1"}, nil))
		})
	}
	if _, ok := webmcp.ToolActionFor("t_bad_read"); ok {
		t.Error("a refused registration must not be recorded")
	}
}

func TestAddTool_ToolsListUnchanged(t *testing.T) {
	list := func(register webmcp.Register) string {
		ts := httptest.NewServer(webmcp.NewHandler(webmcp.Compose(register), nil))
		defer ts.Close()
		_, out := rpc(t, ts.URL, `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
		return string(mustJSON(t, out))
	}
	plain := list(func(s *sdk.Server) {
		sdk.AddTool(s, webmcp.WriteTool("t_same", "Same", "same tool"), pingHandler)
	})
	withAction := list(func(s *sdk.Server) {
		webmcp.AddTool(s, webmcp.WriteTool("t_same", "Same", "same tool"),
			webmcp.ToolAction{Subject: activity.SubjectTag, Verb: activity.VerbChanged}, pingHandler)
	})
	if plain != withAction {
		t.Fatalf("tools/list differs:\nsdk.AddTool:    %s\nwebmcp.AddTool: %s", plain, withAction)
	}
}
