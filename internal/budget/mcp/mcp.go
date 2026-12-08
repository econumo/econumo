// Package mcp is the budget feature's MCP edge.
package mcp

import (
	"context"
	"strconv"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	appbudget "github.com/econumo/econumo/internal/budget"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	webmcp "github.com/econumo/econumo/internal/web/mcp"
)

type emptyInput struct{}

type createBudgetInput struct {
	Name           string   `json:"name" jsonschema:"budget name"`
	CurrencyID     string   `json:"currency_id,omitempty" jsonschema:"currency id (UUID), from list_currencies; defaults to the user's currency"`
	StartDate      string   `json:"start_date,omitempty" jsonschema:"YYYY-MM-DD; names the budget month it falls in (the day is ignored); defaults to the current month"`
	AccountIDs     []string `json:"account_ids" jsonschema:"account ids (UUIDs) to track in the budget, at least one; from list_accounts"`
	PeriodStartDay int      `json:"period_start_day,omitempty" jsonschema:"day of the month (1-28) a budget month starts on; default 1"`
}

type updateBudgetInput struct {
	BudgetID       string  `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
	Name           string  `json:"name" jsonschema:"budget name"`
	CurrencyID     string  `json:"currency_id" jsonschema:"currency id (UUID), from list_currencies"`
	EndDate        *string `json:"end_date,omitempty" jsonschema:"end budget month YYYY-MM-DD (the day is ignored); omit to leave unchanged, empty string to clear"`
	PeriodStartDay *int    `json:"period_start_day,omitempty" jsonschema:"day of the month (1-28) a budget month starts on; omit to leave unchanged"`
}

type cloneBudgetInput struct {
	BudgetID   string `json:"budget_id" jsonschema:"budget id (UUID) to copy, from list_budgets"`
	NewID      string `json:"new_id" jsonschema:"client-supplied id (UUID) for the copy; must be a FRESH id that no budget uses yet -- never reuse budget_id or an id from list_budgets, or the call is refused"`
	Name       string `json:"name" jsonschema:"name for the copy"`
	StartDate  string `json:"start_date,omitempty" jsonschema:"first budget month YYYY-MM-DD (the day is ignored); omit for a full copy from the source's start"`
	WithLimits bool   `json:"with_limits" jsonschema:"copy the plans (limits) too"`
}

type budgetIDInput struct {
	BudgetID string `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
}

type createFolderInput struct {
	BudgetID string `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
	Name     string `json:"name" jsonschema:"folder name"`
	Side     string `json:"side" jsonschema:"expense or income: the area the folder belongs to"`
}

type updateFolderInput struct {
	BudgetID string `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
	ID       string `json:"id" jsonschema:"folder id (UUID), from get_budget"`
	Name     string `json:"name" jsonschema:"folder name"`
}

type createEnvelopeInput struct {
	BudgetID    string   `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
	Name        string   `json:"name" jsonschema:"envelope name"`
	Icon        string   `json:"icon" jsonschema:"icon name"`
	CurrencyID  string   `json:"currency_id" jsonschema:"currency id (UUID), from list_currencies"`
	FolderID    string   `json:"folder_id,omitempty" jsonschema:"folder id (UUID), from get_budget; omit to leave the envelope ungrouped"`
	CategoryIDs []string `json:"category_ids,omitempty" jsonschema:"category ids (UUID) grouped under this envelope, from list_categories"`
	Side        string   `json:"side,omitempty" jsonschema:"expense (default) or income; the categories and the folder must be of the same side"`
}

type updateEnvelopeInput struct {
	BudgetID    string   `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
	ID          string   `json:"id" jsonschema:"envelope id (UUID), from get_budget"`
	Name        string   `json:"name" jsonschema:"envelope name"`
	Icon        string   `json:"icon" jsonschema:"icon name"`
	CurrencyID  string   `json:"currency_id" jsonschema:"currency id (UUID), from list_currencies"`
	CategoryIDs []string `json:"category_ids,omitempty" jsonschema:"category ids (UUID) grouped under this envelope, from list_categories; replaces the full set"`
	Archived    bool     `json:"archived" jsonschema:"true to archive the envelope (MCP has no delete; the app does), false to unarchive"`
}

type setLimitInput struct {
	BudgetID  string `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
	ElementID string `json:"element_id" jsonschema:"envelope, category or tag id (UUID), from get_budget"`
	Month     string `json:"month" jsonschema:"YYYY-MM naming the budget month; must not be before the budget's start month"`
	Amount    string `json:"amount,omitempty" jsonschema:"decimal string, e.g. 150.00; 0 is a plan of zero; omit to clear the limit"`
}

type setLimitResult struct {
	BudgetID  string `json:"budget_id"`
	ElementID string `json:"element_id"`
	Month     string `json:"month"`
	Amount    string `json:"amount"`
}

type addBudgetAccountInput struct {
	BudgetID              string `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
	AccountID             string `json:"account_id" jsonschema:"account id (UUID) owned by you, from list_accounts"`
	IsSavings             *bool  `json:"is_savings,omitempty" jsonschema:"true makes the account a savings row in this budget, false an everyday account; omit to keep an existing member's setting (a new member is everyday)"`
	ConfirmSavingsRemoval bool   `json:"confirm_savings_removal,omitempty" jsonschema:"set true to turn savings off even though the account's savings row has planned amounts or comments in this budget, which are deleted"`
}

type removeBudgetAccountInput struct {
	BudgetID              string `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
	AccountID             string `json:"account_id" jsonschema:"account id (UUID) owned by you, from list_accounts"`
	ConfirmSavingsRemoval bool   `json:"confirm_savings_removal,omitempty" jsonschema:"set true to remove a savings account whose savings row has planned amounts or comments in this budget, which are deleted"`
}

type budgetAccountResult struct {
	BudgetID  string `json:"budget_id"`
	AccountID string `json:"account_id"`
	Member    bool   `json:"member"`
}

type moveElementInput struct {
	BudgetID       string `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
	ElementID      string `json:"element_id" jsonschema:"envelope, tag or category id (UUID), from get_budget"`
	FolderID       string `json:"folder_id,omitempty" jsonschema:"target folder id (UUID), from get_budget; omit to move to the default (ungrouped) area"`
	AfterElementID string `json:"after_element_id,omitempty" jsonschema:"place the element directly after this one within the target folder; omit to place it first"`
	EnvelopeID     string `json:"envelope_id,omitempty" jsonschema:"put the category into this envelope (UUID), from get_budget, instead; folder_id and after_element_id are then ignored"`
}

// moveElementResult echoes the element that was asked for: MoveElement silently
// skips an element_id that isn't in the budget, so reporting a count would overstate
// what actually happened. Verify the outcome with get_budget.
type moveElementResult struct {
	BudgetID   string   `json:"budget_id"`
	ElementIDs []string `json:"element_ids"`
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func flexPtr(s string) *vo.FlexString {
	if s == "" {
		return nil
	}
	f := vo.NewFlexString(s)
	return &f
}

func Register(svc *appbudget.Service) webmcp.Register {
	return func(s *sdk.Server) {
		webmcp.AddTool(s, webmcp.ReadOnlyTool("list_budgets", "List budgets",
			"The user's budgets; pass a budget id and month to the get_budget tool for monthly state."),
			webmcp.ToolAction{Subject: activity.SubjectBudget, Verb: activity.VerbRead},
			func(ctx context.Context, req *sdk.CallToolRequest, in emptyInput) (*sdk.CallToolResult, model.GetBudgetListResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "list_budgets")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.GetBudgetListResult{}, err
				}
				res, err := svc.GetBudgetList(ctx, userID)
				if err != nil {
					return nil, model.GetBudgetListResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		type getBudgetInput struct {
			BudgetID string `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
			Month    string `json:"month,omitempty" jsonschema:"YYYY-MM naming the budget month (the day is ignored); defaults to the current month"`
		}

		webmcp.AddTool(s, webmcp.ReadOnlyTool("get_budget", "Get monthly budget",
			"Full monthly budget state: folders, envelopes, categories, tags, limits, spent and available amounts. An element's available leaves out its own budgeted amount for the month: the money left in it (the Available the app shows) is available + budgeted, so available = -159.55 with budgeted = 160 means 0.45 left, not an overspend. A savings row's available is already budgeted - spent. A category or envelope tracking a loan carries a debt object (the debt in force that month); its payments stay in its spent. When the budget's period_start_day is not 1, a month runs from that day to the day before it in the following month and is named after the month it starts in; filters.periodStart/periodEnd carry the real window."),
			webmcp.ToolAction{Subject: activity.SubjectBudget, Verb: activity.VerbRead},
			func(ctx context.Context, req *sdk.CallToolRequest, in getBudgetInput) (*sdk.CallToolResult, model.GetBudgetResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "get_budget")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.GetBudgetResult{}, err
				}
				date := ""
				if in.Month != "" {
					if _, perr := time.Parse("2006-01", in.Month); perr != nil {
						return nil, model.GetBudgetResult{}, errs.NewValidation("month must be YYYY-MM")
					}
					date = in.Month + "-01"
				}
				res, err := svc.GetBudget(ctx, userID, model.GetBudgetRequest{Id: in.BudgetID, Date: date})
				if err != nil {
					return nil, model.GetBudgetResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		type getBudgetPlanInput struct {
			BudgetID  string `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
			FromMonth string `json:"from_month,omitempty" jsonschema:"YYYY-MM naming the first budget month of the window; defaults to the current month"`
			Months    int    `json:"months,omitempty" jsonschema:"window length in months, 1-24; defaults to 12"`
		}

		webmcp.AddTool(s, webmcp.ReadOnlyTool("get_budget_plan", "Get multi-month plan",
			"Multi-month plan sheet: every income and expense row with per-month actual and planned amounts, plus opening balances and per-month rates. Planned values are edited with set_limit. Months are budget months: when the budget's period_start_day is not 1 each one is shifted to start on that day."),
			webmcp.ToolAction{Subject: activity.SubjectPlan, Verb: activity.VerbRead},
			func(ctx context.Context, req *sdk.CallToolRequest, in getBudgetPlanInput) (*sdk.CallToolResult, model.GetBudgetPlanResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "get_budget_plan")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.GetBudgetPlanResult{}, err
				}
				from := ""
				if in.FromMonth != "" {
					if _, perr := time.Parse("2006-01", in.FromMonth); perr != nil {
						return nil, model.GetBudgetPlanResult{}, errs.NewValidation("from_month must be YYYY-MM")
					}
					from = in.FromMonth + "-01"
				}
				months := ""
				if in.Months != 0 {
					months = strconv.Itoa(in.Months)
				}
				res, err := svc.GetBudgetPlan(ctx, userID, model.GetBudgetPlanRequest{Id: in.BudgetID, From: from, Months: months})
				if err != nil {
					return nil, model.GetBudgetPlanResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("create_budget", "Create budget",
			"Create a new budget for the caller, seeded with their existing categories and tags. Use list_currencies for currency_id."),
			webmcp.ToolAction{Subject: activity.SubjectBudget, Verb: activity.VerbAdded},
			func(ctx context.Context, req *sdk.CallToolRequest, in createBudgetInput) (*sdk.CallToolResult, model.CreateBudgetResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "create_budget")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.CreateBudgetResult{}, err
				}
				res, err := svc.CreateBudget(ctx, userID, model.CreateBudgetRequest{
					Id:             vo.NewId().String(), // entity id, minted server-side for MCP
					Name:           in.Name,
					StartDate:      in.StartDate,
					CurrencyId:     in.CurrencyID,
					AccountIds:     in.AccountIDs,
					PeriodStartDay: in.PeriodStartDay,
				})
				if err != nil {
					return nil, model.CreateBudgetResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("update_budget", "Update budget",
			"Rename a budget, change its currency or period start day, or set/clear its end month. Member accounts are left untouched (use add_budget_account / remove_budget_account)."),
			webmcp.ToolAction{Subject: activity.SubjectBudget, Verb: activity.VerbChanged},
			func(ctx context.Context, req *sdk.CallToolRequest, in updateBudgetInput) (*sdk.CallToolResult, model.UpdateBudgetResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "update_budget")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.UpdateBudgetResult{}, err
				}
				// AccountIds left nil: membership is this tool surface's own separate
				// concern (add_budget_account / remove_budget_account), and an absent
				// list leaves the budget's member accounts untouched.
				res, err := svc.UpdateBudget(ctx, userID, model.UpdateBudgetRequest{
					Id:             in.BudgetID,
					Name:           in.Name,
					CurrencyId:     in.CurrencyID,
					EndDate:        in.EndDate,
					PeriodStartDay: in.PeriodStartDay,
				})
				if err != nil {
					return nil, model.UpdateBudgetResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("create_folder", "Create budget folder",
			"Create a folder to group budget envelopes, categories and tags. Use list_budgets for budget_id."),
			webmcp.ToolAction{Subject: activity.SubjectBudgetFolder, Verb: activity.VerbAdded},
			func(ctx context.Context, req *sdk.CallToolRequest, in createFolderInput) (*sdk.CallToolResult, model.CreateBudgetFolderResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "create_folder")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.CreateBudgetFolderResult{}, err
				}
				res, err := svc.CreateFolder(ctx, userID, model.CreateBudgetFolderRequest{
					BudgetId: in.BudgetID,
					Id:       vo.NewId().String(), // entity id, minted server-side for MCP
					Name:     in.Name,
					Side:     in.Side,
				})
				if err != nil {
					return nil, model.CreateBudgetFolderResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("update_folder", "Rename budget folder",
			"Rename a budget folder. Use get_budget to find its id."),
			webmcp.ToolAction{Subject: activity.SubjectBudgetFolder, Verb: activity.VerbChanged},
			func(ctx context.Context, req *sdk.CallToolRequest, in updateFolderInput) (*sdk.CallToolResult, model.UpdateBudgetFolderResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "update_folder")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.UpdateBudgetFolderResult{}, err
				}
				res, err := svc.UpdateFolder(ctx, userID, model.UpdateBudgetFolderRequest{
					BudgetId: in.BudgetID,
					Id:       in.ID,
					Name:     in.Name,
				})
				if err != nil {
					return nil, model.UpdateBudgetFolderResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("create_envelope", "Create envelope",
			"Create a budget envelope that groups one or more categories under a shared limit. Use list_currencies for currency_id, list_categories for category_ids, get_budget for folder_id."),
			webmcp.ToolAction{Subject: activity.SubjectEnvelope, Verb: activity.VerbAdded},
			func(ctx context.Context, req *sdk.CallToolRequest, in createEnvelopeInput) (*sdk.CallToolResult, model.CreateEnvelopeResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "create_envelope")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.CreateEnvelopeResult{}, err
				}
				res, err := svc.CreateEnvelope(ctx, userID, model.CreateEnvelopeRequest{
					BudgetId:   in.BudgetID,
					Id:         vo.NewId().String(), // entity id, minted server-side for MCP
					Name:       in.Name,
					Icon:       in.Icon,
					CurrencyId: in.CurrencyID,
					FolderId:   strPtr(in.FolderID),
					Categories: in.CategoryIDs,
					Side:       in.Side,
				})
				if err != nil {
					return nil, model.CreateEnvelopeResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.DestructiveTool("update_envelope", "Update envelope",
			"Update an envelope's name/icon/currency/categories, or archive/unarchive it (MCP has no delete; the app does). Send the full field set including category_ids, which replaces the group. Use get_budget for its id."),
			webmcp.ToolAction{Subject: activity.SubjectEnvelope, Verb: activity.VerbChanged},
			func(ctx context.Context, req *sdk.CallToolRequest, in updateEnvelopeInput) (*sdk.CallToolResult, model.UpdateEnvelopeResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "update_envelope")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.UpdateEnvelopeResult{}, err
				}
				isArchived := 0
				if in.Archived {
					isArchived = 1
				}
				res, err := svc.UpdateEnvelope(ctx, userID, model.UpdateEnvelopeRequest{
					BudgetId:   in.BudgetID,
					Id:         in.ID,
					Name:       in.Name,
					Icon:       in.Icon,
					CurrencyId: in.CurrencyID,
					IsArchived: isArchived,
					Categories: in.CategoryIDs,
				})
				if err != nil {
					return nil, model.UpdateEnvelopeResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("set_limit", "Set monthly plan amount",
			"Set or clear an envelope/category/tag's limit for one month. Use get_budget for element_id. Savings rows (structure.savings) take limits too: element_id is the savings account id."),
			webmcp.ToolAction{Subject: activity.SubjectPlan, Verb: activity.VerbChanged},
			func(ctx context.Context, req *sdk.CallToolRequest, in setLimitInput) (*sdk.CallToolResult, setLimitResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "set_limit")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, setLimitResult{}, err
				}
				if _, perr := time.Parse("2006-01", in.Month); perr != nil {
					return nil, setLimitResult{}, errs.NewValidation("month must be YYYY-MM")
				}
				_, err = svc.SetLimit(ctx, userID, model.SetLimitRequest{
					BudgetId:  in.BudgetID,
					ElementId: in.ElementID,
					Period:    in.Month + "-01",
					Amount:    flexPtr(in.Amount),
				})
				if err != nil {
					return nil, setLimitResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, setLimitResult{BudgetID: in.BudgetID, ElementID: in.ElementID, Month: in.Month, Amount: in.Amount}, nil
			})

		type listCommentsInput struct {
			BudgetID string `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
			Month    string `json:"month,omitempty" jsonschema:"YYYY-MM naming the budget month; defaults to the current month"`
			Months   int    `json:"months,omitempty" jsonschema:"window length in months, 1-24 (default 1)"`
		}

		webmcp.AddTool(s, webmcp.ReadOnlyTool("list_budget_comments", "List budget comments",
			"Comment threads on a budget's cells for a month window. Each comment names its element (the id get_budget returns) and its month."),
			webmcp.ToolAction{Subject: activity.SubjectComment, Verb: activity.VerbRead},
			func(ctx context.Context, req *sdk.CallToolRequest, in listCommentsInput) (*sdk.CallToolResult, model.GetCommentListResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "list_budget_comments")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.GetCommentListResult{}, err
				}
				from := ""
				if in.Month != "" {
					if _, perr := time.Parse("2006-01", in.Month); perr != nil {
						return nil, model.GetCommentListResult{}, errs.NewValidation("month must be YYYY-MM")
					}
					from = in.Month + "-01"
				}
				months := ""
				if in.Months != 0 {
					months = strconv.Itoa(in.Months)
				}
				res, err := svc.GetCommentList(ctx, userID, model.GetCommentListRequest{BudgetId: in.BudgetID, From: from, Months: months})
				if err != nil {
					return nil, model.GetCommentListResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		type createCommentInput struct {
			BudgetID  string `json:"budget_id" jsonschema:"budget id (UUID), from list_budgets"`
			ElementID string `json:"element_id" jsonschema:"envelope, category or tag id (UUID), from get_budget"`
			Month     string `json:"month" jsonschema:"YYYY-MM naming the budget month; must be inside the budget's months"`
			Comment   string `json:"comment" jsonschema:"plain text, 1-500 characters"`
		}

		webmcp.AddTool(s, webmcp.WriteTool("create_budget_comment", "Add budget comment",
			"Post a comment on one budget cell (element + month). Every participant may post, read-only guests included."),
			webmcp.ToolAction{Subject: activity.SubjectComment, Verb: activity.VerbAdded},
			func(ctx context.Context, req *sdk.CallToolRequest, in createCommentInput) (*sdk.CallToolResult, model.CreateCommentResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "create_budget_comment")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.CreateCommentResult{}, err
				}
				if _, perr := time.Parse("2006-01", in.Month); perr != nil {
					return nil, model.CreateCommentResult{}, errs.NewValidation("month must be YYYY-MM")
				}
				res, err := svc.CreateComment(ctx, userID, model.CreateCommentRequest{
					Id:       vo.NewId().String(), // comment id, minted server-side for MCP
					BudgetId: in.BudgetID, ElementId: in.ElementID, Period: in.Month + "-01", Comment: in.Comment,
				})
				if err != nil {
					return nil, model.CreateCommentResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		type updateCommentInput struct {
			CommentID string `json:"comment_id" jsonschema:"comment id (UUID), from list_budget_comments"`
			Comment   string `json:"comment" jsonschema:"plain text, 1-500 characters"`
		}

		webmcp.AddTool(s, webmcp.WriteTool("update_budget_comment", "Edit budget comment",
			"Edit a comment you wrote. Only the author may edit."),
			webmcp.ToolAction{Subject: activity.SubjectComment, Verb: activity.VerbChanged},
			func(ctx context.Context, req *sdk.CallToolRequest, in updateCommentInput) (*sdk.CallToolResult, model.UpdateCommentResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "update_budget_comment")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.UpdateCommentResult{}, err
				}
				res, err := svc.UpdateComment(ctx, userID, model.UpdateCommentRequest{Id: in.CommentID, Comment: in.Comment})
				if err != nil {
					return nil, model.UpdateCommentResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		type deleteCommentInput struct {
			CommentID string `json:"comment_id" jsonschema:"comment id (UUID), from list_budget_comments"`
		}

		webmcp.AddTool(s, webmcp.DestructiveTool("delete_budget_comment", "Delete budget comment",
			"Delete a comment. The author may delete their own; the budget owner or an admin may delete any."),
			webmcp.ToolAction{Subject: activity.SubjectComment, Verb: activity.VerbDeleted},
			func(ctx context.Context, req *sdk.CallToolRequest, in deleteCommentInput) (*sdk.CallToolResult, model.DeleteCommentResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "delete_budget_comment")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.DeleteCommentResult{}, err
				}
				res, err := svc.DeleteComment(ctx, userID, model.DeleteCommentRequest{Id: in.CommentID})
				if err != nil {
					return nil, model.DeleteCommentResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("move_element", "Move or reorder budget row",
			"Move one budget element (an envelope, tag or category) into a folder and/or reorder it, or put a category into an envelope (envelope_id). Use get_budget for element_id, folder_id, after_element_id and envelope_id; omit folder_id for the default ungrouped area, and omit after_element_id to place it first. A category moved to a folder or the ungrouped area leaves the envelope it was in; a category put into an envelope leaves any other envelope. A savings row (id = savings account id) reorders only among savings rows and cannot be put into a folder. A category whose debt is still active cannot be put into an envelope."),
			webmcp.ToolAction{Subject: activity.SubjectBudgetElement, Verb: activity.VerbMoved},
			func(ctx context.Context, req *sdk.CallToolRequest, in moveElementInput) (*sdk.CallToolResult, moveElementResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "move_element")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, moveElementResult{}, err
				}
				if _, err := svc.MoveElement(ctx, userID, model.MoveElementRequest{
					BudgetId:   in.BudgetID,
					Id:         in.ElementID,
					FolderId:   strPtr(in.FolderID),
					AfterId:    strPtr(in.AfterElementID),
					EnvelopeId: strPtr(in.EnvelopeID),
				}); err != nil {
					return nil, moveElementResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, moveElementResult{BudgetID: in.BudgetID, ElementIDs: []string{in.ElementID}}, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("clone_budget", "Clone budget",
			"Clone a budget you own or administer: structure, sharing and accounts are copied (the copy is yours); optionally the plans. Start from the source's start (full copy) or a later month (continuation)."),
			webmcp.ToolAction{Subject: activity.SubjectBudget, Verb: activity.VerbCopied},
			func(ctx context.Context, req *sdk.CallToolRequest, in cloneBudgetInput) (*sdk.CallToolResult, model.CloneBudgetResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "clone_budget")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.CloneBudgetResult{}, err
				}
				res, err := svc.CloneBudget(ctx, userID, model.CloneBudgetRequest{
					Id:         in.BudgetID,
					NewId:      in.NewID,
					Name:       in.Name,
					StartDate:  in.StartDate,
					WithLimits: in.WithLimits,
				})
				if err != nil {
					return nil, model.CloneBudgetResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("archive_budget", "Archive budget",
			"Archive a budget: hidden and read-only until unarchived."),
			webmcp.ToolAction{Subject: activity.SubjectBudget, Verb: activity.VerbArchived},
			func(ctx context.Context, req *sdk.CallToolRequest, in budgetIDInput) (*sdk.CallToolResult, model.ArchiveBudgetResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "archive_budget")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.ArchiveBudgetResult{}, err
				}
				res, err := svc.ArchiveBudget(ctx, userID, model.ArchiveBudgetRequest{Id: in.BudgetID})
				if err != nil {
					return nil, model.ArchiveBudgetResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("unarchive_budget", "Unarchive budget",
			"Unarchive a budget."),
			webmcp.ToolAction{Subject: activity.SubjectBudget, Verb: activity.VerbUnarchived},
			func(ctx context.Context, req *sdk.CallToolRequest, in budgetIDInput) (*sdk.CallToolResult, model.UnarchiveBudgetResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "unarchive_budget")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.UnarchiveBudgetResult{}, err
				}
				res, err := svc.UnarchiveBudget(ctx, userID, model.UnarchiveBudgetRequest{Id: in.BudgetID})
				if err != nil {
					return nil, model.UnarchiveBudgetResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.DestructiveTool("add_budget_account", "Add account to budget",
			"Add one of your accounts to a budget so its transactions and balance count, or change whether an existing member is a savings account in this budget. Use list_accounts for account_id. A savings account gets its own savings row in the budget, where you plan how much goes into it each month; every budget participant sees that row, with the account's name and amounts. Turning savings off deletes the row's planned amounts and comments, so it is refused unless confirm_savings_removal is true."),
			webmcp.ToolAction{Subject: activity.SubjectBudgetAccount, Verb: activity.VerbAdded},
			func(ctx context.Context, req *sdk.CallToolRequest, in addBudgetAccountInput) (*sdk.CallToolResult, budgetAccountResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "add_budget_account")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, budgetAccountResult{}, err
				}
				if _, err := svc.AddAccount(ctx, userID, model.AddAccountRequest{
					BudgetId: in.BudgetID, AccountId: in.AccountID, IsSavings: in.IsSavings, ConfirmSavingsRemoval: in.ConfirmSavingsRemoval,
				}); err != nil {
					return nil, budgetAccountResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, budgetAccountResult{BudgetID: in.BudgetID, AccountID: in.AccountID, Member: true}, nil
			})

		webmcp.AddTool(s, webmcp.DestructiveTool("remove_budget_account", "Remove account from budget",
			"Remove one of your accounts from a budget. Only possible while the account has no transactions in past months of the budget. Removing a savings account deletes its savings row (visible to every budget participant), and when that row has planned amounts or comments the removal is refused unless confirm_savings_removal is true."),
			webmcp.ToolAction{Subject: activity.SubjectBudgetAccount, Verb: activity.VerbRemoved},
			func(ctx context.Context, req *sdk.CallToolRequest, in removeBudgetAccountInput) (*sdk.CallToolResult, budgetAccountResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "remove_budget_account")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, budgetAccountResult{}, err
				}
				if _, err := svc.RemoveAccount(ctx, userID, model.RemoveAccountRequest{
					BudgetId: in.BudgetID, AccountId: in.AccountID, ConfirmSavingsRemoval: in.ConfirmSavingsRemoval,
				}); err != nil {
					return nil, budgetAccountResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, budgetAccountResult{BudgetID: in.BudgetID, AccountID: in.AccountID, Member: false}, nil
			})
	}
}
