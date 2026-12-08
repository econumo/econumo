// Package mcp is the payee feature's MCP edge.
package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/econumo/econumo/internal/model"
	apppayee "github.com/econumo/econumo/internal/payee"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	webmcp "github.com/econumo/econumo/internal/web/mcp"
)

type emptyInput struct{}

type createPayeeInput struct {
	Name string `json:"name" jsonschema:"payee name, 3-64 characters"`
}

type updatePayeeInput struct {
	ID   string `json:"id" jsonschema:"payee id (UUID), from list_payees"`
	Name string `json:"name" jsonschema:"payee name, 3-64 characters"`
}

type mergePayeeInput struct {
	SourceID string `json:"sourceId" jsonschema:"id (UUID) of the payee to absorb and DELETE, from list_payees"`
	TargetID string `json:"targetId" jsonschema:"id (UUID) of the payee to keep, from list_payees"`
}

type setArchivedInput struct {
	ID       string `json:"id" jsonschema:"payee id (UUID), from list_payees"`
	Archived bool   `json:"archived" jsonschema:"true to archive, false to unarchive"`
}

// archivedResult is a small handler-built confirmation (not a REST DTO): both
// ArchivePayee and UnarchivePayee return empty result structs, and a typed
// MCP handler needs a single Out type.
type archivedResult struct {
	ID       string `json:"id"`
	Archived bool   `json:"archived"`
}

func Register(read *apppayee.ReadService, write *apppayee.Service) webmcp.Register {
	return func(s *sdk.Server) {
		webmcp.AddTool(s, webmcp.ReadOnlyTool("list_payees", "List payees",
			"The user's payees: id, name, isArchived (0/1)."),
			webmcp.ToolAction{Subject: activity.SubjectPayee, Verb: activity.VerbRead},
			func(ctx context.Context, req *sdk.CallToolRequest, in emptyInput) (*sdk.CallToolResult, model.GetPayeeListResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "list_payees")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.GetPayeeListResult{}, err
				}
				res, err := read.GetPayeeList(ctx, userID)
				if err != nil {
					return nil, model.GetPayeeListResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("create_payee", "Create payee",
			"Create a new payee owned by the caller. See list_payees for existing ids."),
			webmcp.ToolAction{Subject: activity.SubjectPayee, Verb: activity.VerbAdded},
			func(ctx context.Context, req *sdk.CallToolRequest, in createPayeeInput) (*sdk.CallToolResult, model.CreatePayeeResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "create_payee")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.CreatePayeeResult{}, err
				}
				res, err := write.CreatePayee(ctx, userID, model.CreatePayeeRequest{
					Id:   vo.NewId().String(), // operation id, minted server-side for MCP
					Name: in.Name,
				})
				if err != nil {
					return nil, model.CreatePayeeResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.DestructiveTool("merge_payee", "Merge payees",
			"Merge one payee into another: moves every transaction and recurring template from sourceId to targetId, then DELETES sourceId. Cannot be undone; confirm with the user before calling."),
			webmcp.ToolAction{Subject: activity.SubjectPayee, Verb: activity.VerbMerged},
			func(ctx context.Context, req *sdk.CallToolRequest, in mergePayeeInput) (*sdk.CallToolResult, model.MergePayeeResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "merge_payee")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.MergePayeeResult{}, err
				}
				res, err := write.MergePayee(ctx, userID, model.MergePayeeRequest{
					SourceId: in.SourceID,
					TargetId: in.TargetID,
				})
				if err != nil {
					return nil, model.MergePayeeResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("update_payee", "Rename payee",
			"Rename a payee; use list_payees to find its id."),
			webmcp.ToolAction{Subject: activity.SubjectPayee, Verb: activity.VerbChanged},
			func(ctx context.Context, req *sdk.CallToolRequest, in updatePayeeInput) (*sdk.CallToolResult, model.UpdatePayeeResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "update_payee")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.UpdatePayeeResult{}, err
				}
				res, err := write.UpdatePayee(ctx, userID, model.UpdatePayeeRequest{
					Id:   in.ID,
					Name: in.Name,
				})
				if err != nil {
					return nil, model.UpdatePayeeResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("set_payee_archived", "Archive or restore payee",
			"Hide an unused payee (archive) or restore it (unarchive); MCP has no delete (the app does). Use list_payees to find its id."),
			webmcp.ToolAction{Subject: activity.SubjectPayee, Verb: activity.VerbArchived},
			func(ctx context.Context, req *sdk.CallToolRequest, in setArchivedInput) (*sdk.CallToolResult, archivedResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "set_payee_archived")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, archivedResult{}, err
				}
				if in.Archived {
					if _, err := write.ArchivePayee(ctx, userID, model.ArchivePayeeRequest{Id: in.ID}); err != nil {
						return nil, archivedResult{}, webmcp.MapErr(ctx, err)
					}
				} else {
					activity.SetVerb(ctx, activity.VerbUnarchived)
					if _, err := write.UnarchivePayee(ctx, userID, model.UnarchivePayeeRequest{Id: in.ID}); err != nil {
						return nil, archivedResult{}, webmcp.MapErr(ctx, err)
					}
				}
				return nil, archivedResult{ID: in.ID, Archived: in.Archived}, nil
			})
	}
}
