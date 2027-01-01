// Package mcp is the account feature's MCP edge.
package mcp

import (
	"context"
	"encoding/json"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	appaccount "github.com/econumo/econumo/internal/account"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	webmcp "github.com/econumo/econumo/internal/web/mcp"
)

type emptyInput struct{}

type listAccountsResult struct {
	Items []model.ToolAccountResult `json:"items"`
}

type createAccountInput struct {
	Name          string  `json:"name" jsonschema:"account name"`
	CurrencyID    string  `json:"currency_id" jsonschema:"currency id (UUID), from list_currencies"`
	Balance       string  `json:"balance,omitempty" jsonschema:"opening balance as a decimal string, e.g. 100.00; defaults to 0"`
	Icon          string  `json:"icon,omitempty" jsonschema:"optional icon name; defaults to 'radio_button_unchecked' (an empty ring)"`
	FolderID      string  `json:"folder_id,omitempty" jsonschema:"account folder id (UUID), from an existing account's folderId in list_accounts; may be omitted only if you have no folders yet, or no account yet while a folder holds an app"`
	Kind          *string `json:"kind,omitempty" jsonschema:"account type: none, checking, savings or credit_card; defaults to none"`
	NegativeLimit *string `json:"negative_limit,omitempty" jsonschema:"overdraft (checking) or credit limit (credit_card) as a decimal string, e.g. 2000.00; only for those types"`
}

type createAccountResult struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	CurrencyID    string  `json:"currency_id"`
	Balance       string  `json:"balance"`
	Kind          string  `json:"kind"`
	NegativeLimit *string `json:"negative_limit"`
}

// requestKind reads kind from the raw arguments: the typed input cannot tell an
// explicit null from an absent key, and null must be refused like on REST.
func requestKind(req *sdk.CallToolRequest, in createAccountInput) model.OptionalKind {
	var raw map[string]json.RawMessage
	if req != nil && req.Params != nil && json.Unmarshal(req.Params.Arguments, &raw) == nil {
		if v, ok := raw["kind"]; ok {
			var k model.OptionalKind
			_ = k.UnmarshalJSON(v)
			return k
		}
	}
	if in.Kind != nil {
		return model.OptionalKind{Set: true, Value: *in.Kind}
	}
	return model.OptionalKind{}
}

func requestLimit(in createAccountInput) model.OptionalDecimal {
	if in.NegativeLimit == nil {
		return model.OptionalDecimal{}
	}
	return model.OptionalDecimal{Set: true, Value: in.NegativeLimit}
}

func Register(svc *appaccount.Service) webmcp.Register {
	return func(s *sdk.Server) {
		webmcp.AddTool(s, webmcp.ReadOnlyTool("list_accounts", "List accounts",
			"The user's accounts with current balances."),
			webmcp.ToolAction{Subject: activity.SubjectAccount, Verb: activity.VerbRead},
			func(ctx context.Context, req *sdk.CallToolRequest, in emptyInput) (*sdk.CallToolResult, listAccountsResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "list_accounts")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, listAccountsResult{}, err
				}
				items, err := svc.AccountListForUser(ctx, userID)
				if err != nil {
					return nil, listAccountsResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, listAccountsResult{Items: model.NewToolAccountResults(items)}, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("create_account", "Create account",
			"Create an account for the caller. currency_id is required (use list_currencies). Optional opening balance, icon, kind (none, checking, savings, credit_card) and negative_limit (overdraft or credit limit; checking and credit_card only). folder_id may be omitted only by a user with no folders yet, or with no account yet while one of their folders holds an embedded app or was made for apps (a folder is then picked or created automatically); otherwise it is required."),
			webmcp.ToolAction{Subject: activity.SubjectAccount, Verb: activity.VerbAdded},
			func(ctx context.Context, req *sdk.CallToolRequest, in createAccountInput) (*sdk.CallToolResult, createAccountResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "create_account")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, createAccountResult{}, err
				}
				icon := in.Icon
				if icon == "" {
					icon = model.PlaceholderIcon
				}
				balance := in.Balance
				if balance == "" {
					balance = "0"
				}
				res, err := svc.CreateAccount(ctx, userID, model.CreateAccountRequest{
					Name:          in.Name,
					CurrencyId:    in.CurrencyID,
					Balance:       vo.NewFlexString(balance),
					Icon:          icon,
					FolderId:      in.FolderID,
					Kind:          requestKind(req, in),
					NegativeLimit: requestLimit(in),
					// A blank folder is refused once the user has folders (resolveAccountFolder).
				})
				if err != nil {
					return nil, createAccountResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, createAccountResult{
					ID:            res.Item.Id,
					Name:          res.Item.Name,
					CurrencyID:    res.Item.Currency.Id,
					Balance:       res.Item.Balance,
					Kind:          res.Item.Kind,
					NegativeLimit: res.Item.NegativeLimit,
				}, nil
			})
	}
}
