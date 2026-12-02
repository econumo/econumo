// Package desktop serves the routes only the desktop app's own window may
// call. The credential use cases stay in the user feature, which owns
// authentication; this package holds the key check and thin handlers.
package desktop

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

type Profiles interface {
	ListProfiles(ctx context.Context) (*model.GetProfileListResult, error)
	OpenProfile(ctx context.Context, req model.OpenProfileRequest, userAgent string) (*model.LoginResult, error)
	CreateProfile(ctx context.Context, req model.CreateProfileRequest, userAgent string) (*model.LoginResult, error)
	SetPassword(ctx context.Context, userID, currentTokenID vo.Id, req model.SetPasswordRequest) (*model.SetPasswordResult, error)
	RemovePassword(ctx context.Context, userID, currentTokenID vo.Id, req model.RemovePasswordRequest) (*model.RemovePasswordResult, error)
}
