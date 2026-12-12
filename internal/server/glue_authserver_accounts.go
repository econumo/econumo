package server

import (
	"context"

	appaccount "github.com/econumo/econumo/internal/account"
	appauthserver "github.com/econumo/econumo/internal/authserver"
	"github.com/econumo/econumo/internal/shared/vo"
)

// AuthServerAccountVisibility tells the activity list which accounts the
// viewer can open now (owned or shared, not deleted, hidden folders
// included), so only those entries become links.
type AuthServerAccountVisibility struct {
	accounts *appaccount.Service
}

var _ appauthserver.AccountVisibility = AuthServerAccountVisibility{}

func NewAuthServerAccountVisibility(accounts *appaccount.Service) AuthServerAccountVisibility {
	return AuthServerAccountVisibility{accounts: accounts}
}

func (v AuthServerAccountVisibility) AvailableAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error) {
	return v.accounts.AvailableAccountIDs(ctx, userID)
}
