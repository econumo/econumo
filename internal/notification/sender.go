package notification

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

type Message struct{ Text string }

// Recipient is the destination a delivery is bound to, as its provider
// addresses it.
type Recipient struct {
	UserID           vo.Id
	DestinationID    vo.Id
	Provider         string
	Address          string
	SenderInstanceID string
}

// Sender delivers one message through one provider. Its errors are the
// telegram client's classified sentinels, which decide whether a send is
// retried.
type Sender interface {
	Provider() string
	// SenderInstance is the identity messages go out under (Telegram: the
	// bot id); ok is false while it is not known yet. A destination verified
	// under another instance is not sent to.
	SenderInstance() (id string, ok bool)
	Send(ctx context.Context, r Recipient, m Message) error
}

// singleDestinationProviders hold at most one destination per user, enforced
// under the user row lock when one is confirmed. A provider not listed (web
// push later) keeps one destination per verified address.
var singleDestinationProviders = map[string]bool{model.ProviderTelegram: true}
