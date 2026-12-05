package notification

import (
	"context"

	"github.com/econumo/econumo/internal/shared/vo"
)

type Message struct{ Text string }

type Recipient struct {
	UserID vo.Id
	LinkID vo.Id
	ChatID int64
}

// Sender delivers one message on one channel. Its errors are the telegram
// client's classified sentinels, which decide whether a send is retried.
type Sender interface {
	Channel() string
	Send(ctx context.Context, r Recipient, m Message) error
}
