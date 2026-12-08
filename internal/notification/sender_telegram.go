package notification

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
)

type telegramSender struct {
	client telegram.Client
	bot    func() (telegram.Bot, bool)
}

func newTelegramSender(client telegram.Client, bot func() (telegram.Bot, bool)) Sender {
	return telegramSender{client: client, bot: bot}
}

func (telegramSender) Provider() string { return model.ProviderTelegram }

func (t telegramSender) SenderInstance() (string, bool) {
	b, ok := t.bot()
	if !ok {
		return "", false
	}
	return telegramInstance(b.ID), true
}

func (t telegramSender) Send(ctx context.Context, r Recipient, m Message) error {
	chatID, err := parseTelegramAddress(r.Address)
	if err == nil {
		err = t.client.SendMessage(ctx, chatID, m.Text)
	}
	return telegramSendError(err)
}

// telegramSendError classifies a Telegram error and keeps it in the chain,
// which the send failure WARN reads. A retry-after wraps ErrTemporary, so it
// is checked first.
func telegramSendError(err error) error {
	if err == nil {
		return nil
	}
	var retry *telegram.RetryAfterError
	var class error
	switch {
	case errors.As(err, &retry):
		class = SendRetryAfter{After: retry.After}
	case errors.Is(err, telegram.ErrBlocked):
		class = ErrSendGone
	case errors.Is(err, telegram.ErrPermanent):
		class = ErrSendPermanent
	case errors.Is(err, telegram.ErrTemporary):
		class = ErrSendTemporary
	default:
		class = ErrSendUnknown
	}
	return fmt.Errorf("%w: %w", class, err)
}

// telegramAddress is a chat id as a destination stores it.
func telegramAddress(chatID int64) string { return strconv.FormatInt(chatID, 10) }

// parseTelegramAddress fails with the permanent sentinel: a stored address
// that is not a chat id can never be sent to.
func parseTelegramAddress(address string) (int64, error) {
	chatID, err := strconv.ParseInt(address, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: destination address is not a chat id", telegram.ErrPermanent)
	}
	return chatID, nil
}

// telegramInstance is the bot id as a destination's sender instance.
func telegramInstance(botID int64) string { return strconv.FormatInt(botID, 10) }
