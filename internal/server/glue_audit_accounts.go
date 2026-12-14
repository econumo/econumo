package server

import (
	"context"

	appaccount "github.com/econumo/econumo/internal/account"
	appaudit "github.com/econumo/econumo/internal/audit"
	"github.com/econumo/econumo/internal/shared/vo"
)

// AuditAccountVisibility tells the audit event list which accounts the
// viewer can open now (owned or shared, not deleted, hidden folders
// included), so only those entries become links.
type AuditAccountVisibility struct {
	accounts *appaccount.Service
}

var _ appaudit.AccountVisibility = AuditAccountVisibility{}

func NewAuditAccountVisibility(accounts *appaccount.Service) AuditAccountVisibility {
	return AuditAccountVisibility{accounts: accounts}
}

func (v AuditAccountVisibility) AvailableAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error) {
	return v.accounts.AvailableAccountIDs(ctx, userID)
}
