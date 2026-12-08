// Package mcp is the tag feature's MCP edge.
package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	apptag "github.com/econumo/econumo/internal/tag"
	webmcp "github.com/econumo/econumo/internal/web/mcp"
)

type emptyInput struct{}

type createTagInput struct {
	Name string `json:"name" jsonschema:"tag name, 3-64 characters"`
}

type updateTagInput struct {
	ID   string `json:"id" jsonschema:"tag id (UUID), from list_tags"`
	Name string `json:"name" jsonschema:"tag name, 3-64 characters"`
}

type setArchivedInput struct {
	ID       string `json:"id" jsonschema:"tag id (UUID), from list_tags"`
	Archived bool   `json:"archived" jsonschema:"true to archive, false to unarchive"`
}

// archivedResult is a small handler-built confirmation (not a REST DTO): both
// ArchiveTag and UnarchiveTag return empty result structs, and a typed MCP
// handler needs a single Out type.
type archivedResult struct {
	ID       string `json:"id"`
	Archived bool   `json:"archived"`
}

type mergeTagInput struct {
	SourceID string `json:"sourceId" jsonschema:"id (UUID) of the tag to absorb and DELETE, from list_tags"`
	TargetID string `json:"targetId" jsonschema:"id (UUID) of the tag to keep, from list_tags"`
}

func Register(read *apptag.ReadService, write *apptag.Service) webmcp.Register {
	return func(s *sdk.Server) {
		webmcp.AddTool(s, webmcp.ReadOnlyTool("list_tags", "List tags",
			"The user's tags: a transaction carries at most one, and it is budgeted like a category (a project, event or trip). For several reporting marks per transaction use labels, see list_labels. Fields: id, name, isArchived (0/1)."),
			webmcp.ToolAction{Subject: activity.SubjectTag, Verb: activity.VerbRead},
			func(ctx context.Context, req *sdk.CallToolRequest, in emptyInput) (*sdk.CallToolResult, model.GetTagListResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "list_tags")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.GetTagListResult{}, err
				}
				res, err := read.GetTagList(ctx, userID)
				if err != nil {
					return nil, model.GetTagListResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("create_tag", "Create tag",
			"Create a new tag (one per transaction, for budgeting) owned by the caller. A tag cannot share a name with one of the caller's labels. See list_tags for existing ids."),
			webmcp.ToolAction{Subject: activity.SubjectTag, Verb: activity.VerbAdded},
			func(ctx context.Context, req *sdk.CallToolRequest, in createTagInput) (*sdk.CallToolResult, model.CreateTagResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "create_tag")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.CreateTagResult{}, err
				}
				res, err := write.CreateTag(ctx, userID, model.CreateTagRequest{
					Id:   vo.NewId().String(), // operation id, minted server-side for MCP
					Name: in.Name,
				})
				if err != nil {
					return nil, model.CreateTagResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.DestructiveTool("merge_tag", "Merge tags",
			"Merge one tag into another: moves every transaction and recurring template from sourceId to targetId, then DELETES sourceId. Cannot be undone; confirm with the user before calling."),
			webmcp.ToolAction{Subject: activity.SubjectTag, Verb: activity.VerbMerged},
			func(ctx context.Context, req *sdk.CallToolRequest, in mergeTagInput) (*sdk.CallToolResult, model.MergeTagResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "merge_tag")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.MergeTagResult{}, err
				}
				res, err := write.MergeTag(ctx, userID, model.MergeTagRequest{
					SourceId: in.SourceID,
					TargetId: in.TargetID,
				})
				if err != nil {
					return nil, model.MergeTagResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("update_tag", "Rename tag",
			"Rename a tag; use list_tags to find its id."),
			webmcp.ToolAction{Subject: activity.SubjectTag, Verb: activity.VerbChanged},
			func(ctx context.Context, req *sdk.CallToolRequest, in updateTagInput) (*sdk.CallToolResult, model.UpdateTagResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "update_tag")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.UpdateTagResult{}, err
				}
				res, err := write.UpdateTag(ctx, userID, model.UpdateTagRequest{
					Id:   in.ID,
					Name: in.Name,
				})
				if err != nil {
					return nil, model.UpdateTagResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("set_tag_archived", "Archive or restore tag",
			"Hide an unused tag (archive) or restore it (unarchive); MCP has no delete (the app does). Use list_tags to find its id."),
			webmcp.ToolAction{Subject: activity.SubjectTag, Verb: activity.VerbArchived},
			func(ctx context.Context, req *sdk.CallToolRequest, in setArchivedInput) (*sdk.CallToolResult, archivedResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "set_tag_archived")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, archivedResult{}, err
				}
				if in.Archived {
					if _, err := write.ArchiveTag(ctx, userID, model.ArchiveTagRequest{Id: in.ID}); err != nil {
						return nil, archivedResult{}, webmcp.MapErr(ctx, err)
					}
				} else {
					activity.SetVerb(ctx, activity.VerbUnarchived)
					if _, err := write.UnarchiveTag(ctx, userID, model.UnarchiveTagRequest{Id: in.ID}); err != nil {
						return nil, archivedResult{}, webmcp.MapErr(ctx, err)
					}
				}
				return nil, archivedResult{ID: in.ID, Archived: in.Archived}, nil
			})
	}
}
