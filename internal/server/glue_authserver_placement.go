package server

import (
	"context"

	appaccount "github.com/econumo/econumo/internal/account"
	appauthserver "github.com/econumo/econumo/internal/authserver"
	"github.com/econumo/econumo/internal/infra/i18n"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

// AppPlacer lets the account feature, which owns the user's one order of
// accounts and apps, place the apps authserver installs.
type AppPlacer struct {
	accounts *appaccount.Service
	users    *userrepo.Repo
}

var _ appauthserver.AppPlacer = (*AppPlacer)(nil)

func NewAppPlacer(accounts *appaccount.Service, users *userrepo.Repo) *AppPlacer {
	return &AppPlacer{accounts: accounts, users: users}
}

// PlaceApp names a folder it has to create in the user's stored language, not
// the request's: the operator can install an app for everyone.
func (p *AppPlacer) PlaceApp(ctx context.Context, userID, appID vo.Id, installed []vo.Id) error {
	lang, err := p.users.GetLanguage(ctx, userID)
	if err != nil {
		return err
	}
	return p.accounts.PlaceApp(ctx, userID, appID, installed, i18n.T(lang, "apps.sidebar.group", nil))
}

func (p *AppPlacer) MoveApp(ctx context.Context, userID, appID vo.Id, afterID string, folderID vo.Id) error {
	return p.accounts.MoveApp(ctx, userID, appID, afterID, folderID)
}

func (p *AppPlacer) ReorderApps(ctx context.Context, userID vo.Id, ids []vo.Id) error {
	return p.accounts.ReorderApps(ctx, userID, ids)
}

func (p *AppPlacer) AppPlacements(ctx context.Context, userID vo.Id) ([]model.AppPlacement, error) {
	return p.accounts.AppPlacements(ctx, userID)
}
