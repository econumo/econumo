package notification

import (
	"context"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
)

type telegramSender struct{ client telegram.Client }

func NewTelegramSender(client telegram.Client) Sender { return telegramSender{client: client} }

func (telegramSender) Channel() string { return model.ChannelTelegram }

func (t telegramSender) Send(ctx context.Context, r Recipient, m Message) error {
	return t.client.SendMessage(ctx, r.ChatID, m.Text)
}
