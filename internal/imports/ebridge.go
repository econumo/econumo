package imports

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
)

// EBridgeRequest is one POST /v1/accounts to a bridge
// (docs/econumo-bridges.md). Connection, Answers and AnswersSealed are
// secrets: never store, log or put them in an error.
type EBridgeRequest struct {
	Service       string
	ConnectionID  string
	Connection    *string
	Session       string
	BalancesOnly  bool
	Start, End    time.Time
	Interactive   bool
	Language      string
	Timezone      string
	CallbackURL   string
	Ask           string
	Answers       map[string]string // nil: nothing is answered
	AnswersSealed string
}

// EBridgeAnswer holds exactly one of Accounts, Ask and Error. Connection
// replaces the browser's copy when it is not empty, whatever the kind.
type EBridgeAnswer struct {
	Accounts   *FetchResult
	Ask        *model.EBridgeQuestion
	Error      string
	RetryAfter int
	Connection string
	Ticket     string    // what the bridge needs to end the connection
	FetchedAt  time.Time // zero: now
	// NoAnswer: the bridge did not answer this request, so its session may
	// still be open.
	NoAnswer bool
	// Problem says why Econumo turned the answer into try_later. It never
	// repeats a word of the answer, so it may be logged.
	Problem string
}

// EBridgeTarget is one service of one bridge as it is known right now.
type EBridgeTarget struct {
	Bridge  model.EBridge
	Service model.EBridgeService
	// Ready is false while the bridge's list was never read or is older than
	// an hour: the connection is still shown, but nothing is asked of it.
	Ready     bool
	AnswerKey string
	// KeyMissing: the bridge had a key for encrypted answers and now has none
	// that works. A user is then never asked for anything.
	KeyMissing bool
}

func (t EBridgeTarget) Provider() string {
	return model.EBridgeProvider(t.Bridge.ID, t.Service.ID)
}

// EBridges finds the services of the bridges the operator added while the
// server runs, and talks to them.
type EBridges interface {
	// Find never waits for a bridge, so it may be used inside a transaction.
	// Get may wait a few seconds for a list that was not read yet.
	Find(ctx context.Context, provider string) (EBridgeTarget, bool)
	Get(ctx context.Context, provider string) (EBridgeTarget, bool)
	All(ctx context.Context) []EBridgeTarget
	Refresh(ctx context.Context, bridgeID string)
	Call(ctx context.Context, t EBridgeTarget, r EBridgeRequest) (EBridgeAnswer, error)
	Cancel(ctx context.Context, t EBridgeTarget, connectionID, session string)
	SearchBanks(ctx context.Context, t EBridgeTarget, query string) []model.EBridgeBank
	// Disconnect returns nil once the bridge confirmed that the connection is
	// over, and ErrTicketRefused when it cannot read the ticket.
	Disconnect(ctx context.Context, provider, connectionID, ticket string) error
}
