// Package mcp is the transaction feature's MCP edge: the write tools plus
// the filtered list read.
package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	apptransaction "github.com/econumo/econumo/internal/transaction"
	webmcp "github.com/econumo/econumo/internal/web/mcp"
)

type listInput struct {
	AccountID     string `json:"account_id,omitempty" jsonschema:"filter by account id (UUID); may be combined with a full period window"`
	PeriodStart   string `json:"period_start,omitempty" jsonschema:"inclusive start, YYYY-MM-DD or 'YYYY-MM-DD HH:MM:SS'; must be paired with period_end; may be combined with account_id"`
	PeriodEnd     string `json:"period_end,omitempty" jsonschema:"inclusive end, YYYY-MM-DD or 'YYYY-MM-DD HH:MM:SS'; must be paired with period_start; may be combined with account_id"`
	Uncategorized bool   `json:"uncategorized,omitempty" jsonschema:"only transactions with no category set; mutually exclusive with category_id"`
	CategoryID    string `json:"category_id,omitempty" jsonschema:"only transactions with this category id (UUID)"`
	PayeeID       string `json:"payee_id,omitempty" jsonschema:"only transactions with this payee id (UUID)"`
	TagID         string `json:"tag_id,omitempty" jsonschema:"only transactions with this tag id (UUID)"`
}

type bulkUpdateInput struct {
	IDs           []string `json:"ids" jsonschema:"transaction ids to reclassify, from list_transactions; at most 100"`
	CategoryID    string   `json:"category_id,omitempty" jsonschema:"set this category (UUID) on every listed non-transfer transaction"`
	PayeeID       string   `json:"payee_id,omitempty" jsonschema:"set this payee (UUID)"`
	TagID         string   `json:"tag_id,omitempty" jsonschema:"set this tag (UUID), the one budgeting tag of the transaction"`
	ClearCategory bool     `json:"clear_category,omitempty" jsonschema:"clear the category instead of setting it; cannot be combined with category_id"`
	ClearPayee    bool     `json:"clear_payee,omitempty" jsonschema:"clear the payee instead of setting it; cannot be combined with payee_id"`
	ClearTag      bool     `json:"clear_tag,omitempty" jsonschema:"clear the tag instead of setting it; cannot be combined with tag_id"`
}

type txFields struct {
	Type               string `json:"type" jsonschema:"expense, income or transfer"`
	Amount             string `json:"amount" jsonschema:"decimal string, e.g. 12.50"`
	AccountID          string `json:"account_id" jsonschema:"source account id (UUID)"`
	Date               string `json:"date" jsonschema:"YYYY-MM-DD or 'YYYY-MM-DD HH:MM:SS'"`
	CategoryID         string `json:"category_id,omitempty" jsonschema:"category id (UUID); optional, including for non-transfers, since a transaction may have no category. update_transaction sends the full new state, so omitting this field on an update CLEARS any category the transaction currently has"`
	AccountRecipientID string `json:"account_recipient_id,omitempty" jsonschema:"transfer target account id (UUID)"`
	AmountRecipient    string `json:"amount_recipient,omitempty" jsonschema:"received amount for cross-currency transfers"`
	Description        string `json:"description,omitempty"`
	PayeeID            string `json:"payee_id,omitempty" jsonschema:"payee id (UUID)"`
	TagID              string `json:"tag_id,omitempty" jsonschema:"tag id (UUID) from list_tags: the one budgeting tag of the transaction"`
}

// LabelIDs is a pointer so each handler can tell "omitted" apart from an
// explicitly empty list; the two input types below give it a tailored
// jsonschema description per tool rather than sharing one that only fits one
// of them. An explicit JSON null decodes to the same nil pointer as omitting
// the field entirely, so the two are indistinguishable to the handler and
// documented as equivalent in both descriptions below.
type createInput struct {
	txFields
	LabelIDs *[]string `json:"label_ids,omitempty" jsonschema:"label ids (UUID) from list_labels to attach; ignored for a transfer. Omitting this field, or sending it explicitly as null, creates the transaction with no labels -- the same as sending an empty list."`
}

type updateInput struct {
	ID string `json:"id" jsonschema:"transaction id (UUID)"`
	txFields
	LabelIDs *[]string `json:"label_ids,omitempty" jsonschema:"label ids (UUID) from list_labels, replacing the full set; ignored for a transfer. Omitting this field, or sending it explicitly as null, leaves the transaction's existing labels untouched (both mean no change here, unlike create_transaction where null/omitted means no labels); send an empty list to clear them all."`
}

type deleteInput struct {
	ID string `json:"id" jsonschema:"transaction id (UUID)"`
}

// expand widens a date-only value to the wire datetime; end=true lands on the
// last second of the day so date-only ranges are inclusive.
func expand(s string, end bool) string {
	if len(s) == len(datetime.DateLayout) {
		if end {
			return s + " 23:59:59"
		}
		return s + " 00:00:00"
	}
	return s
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

func (f txFields) toRequestFields() (typ string, amount vo.FlexString, accountID, date string,
	categoryID, accountRecipientID *string, amountRecipient *vo.FlexString, description, payeeID, tagID *string) {
	return f.Type, vo.NewFlexString(f.Amount), f.AccountID, expand(f.Date, false),
		strPtr(f.CategoryID), strPtr(f.AccountRecipientID), flexPtr(f.AmountRecipient),
		strPtr(f.Description), strPtr(f.PayeeID), strPtr(f.TagID)
}

// transactionWriteResult is what the REST writes answer, {item, accounts}, with
// the accounts as tools show them.
type transactionWriteResult struct {
	Item     model.TransactionResult   `json:"item"`
	Accounts []model.ToolAccountResult `json:"accounts"`
}

func newTransactionWriteResult(item model.TransactionResult, accounts []model.AccountResult) transactionWriteResult {
	return transactionWriteResult{Item: item, Accounts: model.NewToolAccountResults(accounts)}
}

func Register(svc *apptransaction.Service) webmcp.Register {
	return func(s *sdk.Server) {
		webmcp.AddTool(s, webmcp.ReadOnlyTool("list_transactions", "List transactions",
			"List the user's transactions, optionally filtered by account_id and/or a full period (period_start and period_end together); the filters compose."),
			webmcp.ToolAction{Subject: activity.SubjectTransaction, Verb: activity.VerbRead},
			func(ctx context.Context, req *sdk.CallToolRequest, in listInput) (*sdk.CallToolResult, model.GetTransactionListResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "list_transactions")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.GetTransactionListResult{}, err
				}
				if (in.PeriodStart != "") != (in.PeriodEnd != "") {
					return nil, model.GetTransactionListResult{}, errs.NewValidation("period_start and period_end must be provided together")
				}
				res, err := svc.GetTransactionList(ctx, userID, model.TransactionListRequest{
					AccountId:     in.AccountID,
					PeriodStart:   expand(in.PeriodStart, false),
					PeriodEnd:     expand(in.PeriodEnd, true),
					Uncategorized: in.Uncategorized,
					CategoryId:    in.CategoryID,
					PayeeId:       in.PayeeID,
					TagId:         in.TagID,
				})
				if err != nil {
					return nil, model.GetTransactionListResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})

		webmcp.AddTool(s, webmcp.WriteTool("create_transaction", "Record transaction",
			"Record a new expense, income or transfer in the user's own ledger. Bookkeeping only: this moves no real "+
				"money, and a transfer is an entry between two of the user's own accounts. Look up account/category/payee/tag "+
				"ids with list_accounts/list_categories/list_payees/list_tags first."),
			webmcp.ToolAction{Subject: activity.SubjectTransaction, Verb: activity.VerbAdded},
			func(ctx context.Context, req *sdk.CallToolRequest, in createInput) (*sdk.CallToolResult, transactionWriteResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "create_transaction")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, transactionWriteResult{}, err
				}
				typ, amount, accountID, date, categoryID, accountRecipientID, amountRecipient, description, payeeID, tagID := in.toRequestFields()
				var labelIDs []string
				if in.LabelIDs != nil {
					labelIDs = *in.LabelIDs
				}
				res, err := svc.CreateTransaction(ctx, userID, model.CreateTransactionRequest{
					Type:               typ,
					Amount:             amount,
					AccountId:          accountID,
					AccountRecipientId: accountRecipientID,
					AmountRecipient:    amountRecipient,
					CategoryId:         categoryID,
					Date:               date,
					Description:        description,
					PayeeId:            payeeID,
					TagId:              tagID,
					LabelIds:           labelIDs,
				})
				if err != nil {
					return nil, transactionWriteResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, newTransactionWriteResult(res.Item, res.Accounts), nil
			})

		webmcp.AddTool(s, webmcp.DestructiveTool("update_transaction", "Update transaction",
			"Update an existing transaction; send the full new field set (type, amount, account_id, date, ...). Omitting label_ids leaves the transaction's existing labels untouched; sending a list (including an empty one) replaces the full label set. Switching type to transfer always clears labels, since a transfer cannot carry them."),
			webmcp.ToolAction{Subject: activity.SubjectTransaction, Verb: activity.VerbChanged},
			func(ctx context.Context, req *sdk.CallToolRequest, in updateInput) (*sdk.CallToolResult, transactionWriteResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "update_transaction")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, transactionWriteResult{}, err
				}
				typ, amount, accountID, date, categoryID, accountRecipientID, amountRecipient, description, payeeID, tagID := in.toRequestFields()
				updateReq := model.UpdateTransactionRequest{
					Id:                 in.ID,
					Type:               typ,
					Amount:             amount,
					AccountId:          accountID,
					AccountRecipientId: accountRecipientID,
					AmountRecipient:    amountRecipient,
					CategoryId:         categoryID,
					Date:               date,
					Description:        description,
					PayeeId:            payeeID,
					TagId:              tagID,
				}
				var res *model.UpdateTransactionResult
				if in.LabelIDs == nil {
					// label_ids omitted: preserve the transaction's existing labels
					// rather than reading the zero value as "clear every label" (the
					// bug this argument exists to prevent).
					res, err = svc.UpdateTransactionPreservingLabels(ctx, userID, updateReq)
				} else {
					updateReq.LabelIds = *in.LabelIDs
					res, err = svc.UpdateTransaction(ctx, userID, updateReq)
				}
				if err != nil {
					return nil, transactionWriteResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, newTransactionWriteResult(res.Item, res.Accounts), nil
			})

		webmcp.AddTool(s, webmcp.DestructiveTool("delete_transaction", "Delete transaction",
			"Delete a transaction by id."),
			webmcp.ToolAction{Subject: activity.SubjectTransaction, Verb: activity.VerbDeleted},
			func(ctx context.Context, req *sdk.CallToolRequest, in deleteInput) (*sdk.CallToolResult, transactionWriteResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "delete_transaction")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, transactionWriteResult{}, err
				}
				res, err := svc.DeleteTransaction(ctx, userID, model.DeleteTransactionRequest{Id: in.ID})
				if err != nil {
					return nil, transactionWriteResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, newTransactionWriteResult(res.Item, res.Accounts), nil
			})

		webmcp.AddTool(s, webmcp.DestructiveTool("bulk_update_transactions", "Re-classify many transactions",
			"Re-classify many transactions at once (set or clear category/payee/tag on an explicit list of transaction ids from list_transactions); amounts/dates/accounts are never changed; max 100 per call."),
			webmcp.ToolAction{Subject: activity.SubjectTransaction, Verb: activity.VerbChanged},
			func(ctx context.Context, req *sdk.CallToolRequest, in bulkUpdateInput) (*sdk.CallToolResult, model.BulkUpdateTransactionsResult, error) {
				reqctx.AddLogAttr(ctx, "tool", "bulk_update_transactions")
				userID, err := webmcp.UserID(ctx)
				if err != nil {
					return nil, model.BulkUpdateTransactionsResult{}, err
				}
				res, err := svc.BulkUpdateTransactions(ctx, userID, model.BulkUpdateTransactionsRequest{
					Ids:           in.IDs,
					CategoryId:    strPtr(in.CategoryID),
					PayeeId:       strPtr(in.PayeeID),
					TagId:         strPtr(in.TagID),
					ClearCategory: in.ClearCategory,
					ClearPayee:    in.ClearPayee,
					ClearTag:      in.ClearTag,
				})
				if err != nil {
					return nil, model.BulkUpdateTransactionsResult{}, webmcp.MapErr(ctx, err)
				}
				return nil, *res, nil
			})
	}
}
