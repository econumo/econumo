// Adapter bridging the admin feature to the user feature. It lives here
// because features must not import each other; only the composition root may
// join them. The connection, affiliate, marketing and deletion sides need no
// adapter: the repos below already satisfy the admin ports (asserted) and are
// wired directly.
package server

import (
	"context"
	"time"

	appadmin "github.com/econumo/econumo/internal/admin"
	connectionrepo "github.com/econumo/econumo/internal/connection/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

var _ appadmin.ConnectionLookup = (*connectionrepo.Repo)(nil)
var _ appadmin.AffiliateLister = (*userrepo.Repo)(nil)
var _ appadmin.MarketingLister = (*userrepo.Repo)(nil)
var _ appadmin.DeletedUserLister = (*userrepo.AuditRepo)(nil)
var _ appadmin.DeletionStateReader = (*userrepo.DeletionRepo)(nil)

type AdminUserAccess struct{ users *appuser.Service }

var _ appadmin.UserLookup = (*AdminUserAccess)(nil)

func NewAdminUserAccess(users *appuser.Service) *AdminUserAccess {
	return &AdminUserAccess{users: users}
}

func (a *AdminUserAccess) GetUser(ctx context.Context, id vo.Id) (appadmin.UserRecord, error) {
	u, email, err := a.users.AdminUserByID(ctx, id)
	if err != nil {
		return appadmin.UserRecord{}, err
	}
	return record(u, email), nil
}

func (a *AdminUserAccess) SetAccess(ctx context.Context, id vo.Id, level model.AccessLevel, until *time.Time) (appadmin.UserRecord, error) {
	u, email, err := a.users.AdminSetAccessByID(ctx, id, level, until)
	if err != nil {
		return appadmin.UserRecord{}, err
	}
	return record(u, email), nil
}

func record(u *model.User, email string) appadmin.UserRecord {
	return appadmin.UserRecord{
		ID:            u.ID.String(),
		Name:          u.Name,
		Email:         email,
		Avatar:        u.Avatar,
		AccessLevel:   u.AccessLevel,
		AccessUntil:   u.AccessUntil,
		Affiliate:     u.Affiliate(),
		AffiliateCode: u.AffiliateCode(),
	}
}
