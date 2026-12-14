package server

import (
	"context"

	appauthserver "github.com/econumo/econumo/internal/authserver"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/vo"
)

type authServerUserAIRepo interface {
	GetByID(ctx context.Context, id vo.Id) (*model.User, error)
}

// AuthServerUserAI reads whether a user's AI is active for the app AI routes;
// the caller's transaction travels in ctx.
type AuthServerUserAI struct {
	users authServerUserAIRepo
	clk   port.Clock
}

func NewAuthServerUserAI(users authServerUserAIRepo, clk port.Clock) *AuthServerUserAI {
	return &AuthServerUserAI{users: users, clk: clk}
}

func (a *AuthServerUserAI) AIActive(ctx context.Context, userID vo.Id) (bool, error) {
	u, err := a.users.GetByID(ctx, userID)
	if err != nil {
		return false, err
	}
	return u.AIActive(a.clk.Now()), nil
}

var _ appauthserver.UserAI = (*AuthServerUserAI)(nil)
