package audit

import (
	"context"

	"github.com/econumo/econumo/internal/shared/vo"
)

// Sessions tells a live session from every other token; internal/server
// wires the user feature in.
type Sessions interface {
	// IsLiveSession is false for a personal or OAuth token.
	IsLiveSession(ctx context.Context, userID, tokenID vo.Id) (bool, error)
}

// AccountVisibility says which accounts a user can open now; internal/server
// wires the account feature in.
type AccountVisibility interface {
	AvailableAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error)
}
