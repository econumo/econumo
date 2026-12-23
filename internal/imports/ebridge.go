package imports

import (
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
	FetchedAt  time.Time // zero: now
	// Problem says why Econumo turned the answer into try_later. It never
	// repeats a word of the answer, so it may be logged.
	Problem string
}
