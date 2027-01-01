// The account as MCP tools answer it.
package model

// ToolAccountResult is AccountResult without its sortKey: an assistant has no
// second list to merge the accounts into, and position carries their order.
type ToolAccountResult struct {
	Id                   string         `json:"id"`
	Owner                UserResult     `json:"owner"`
	FolderId             *string        `json:"folderId"`
	Name                 string         `json:"name"`
	Position             int            `json:"position"`
	Currency             CurrencyResult `json:"currency"`
	Balance              string         `json:"balance"`
	Type                 int            `json:"type"`
	Kind                 string         `json:"kind"`
	NegativeLimit        *string        `json:"negativeLimit"`
	Icon                 string         `json:"icon"`
	SharedAccess         []SharedAccess `json:"sharedAccess"`
	TransactionsRevision int64          `json:"transactionsRevision"`
	TransactionsCount    int64          `json:"transactionsCount"`
}

func NewToolAccountResults(accounts []AccountResult) []ToolAccountResult {
	out := make([]ToolAccountResult, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, ToolAccountResult{
			Id:                   a.Id,
			Owner:                a.Owner,
			FolderId:             a.FolderId,
			Name:                 a.Name,
			Position:             a.Position,
			Currency:             a.Currency,
			Balance:              a.Balance,
			Type:                 a.Type,
			Kind:                 a.Kind,
			NegativeLimit:        a.NegativeLimit,
			Icon:                 a.Icon,
			SharedAccess:         a.SharedAccess,
			TransactionsRevision: a.TransactionsRevision,
			TransactionsCount:    a.TransactionsCount,
		})
	}
	return out
}
