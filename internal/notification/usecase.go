// Package notification warns a user before an upcoming payment would take an
// account below zero, in the Inbox and over Telegram.
package notification

import (
	"context"

	"github.com/econumo/econumo/internal/shared/port"
)

// TxManager runs the reconciler's two phases: the inputs are read in one
// consistent snapshot, the outcome is written in a separate transaction.
type TxManager interface {
	WithTx(ctx context.Context, fn func(ctx context.Context) error) error
	WithReadSnapshot(ctx context.Context, fn func(ctx context.Context) error) error
}

type Deps struct {
	Repo         Repository
	Telegram     TelegramRepository
	Users        UserFacts
	Accounts     AccountFacts
	Transactions TransactionFacts
	Recurring    RecurringFacts
	Tx           TxManager
	Clock        port.Clock
	// TelegramAvailable is whether the server has a bot token configured.
	TelegramAvailable bool
	// TelegramBotID reports the configured bot's id once getMe has answered;
	// nil or not yet known means no Telegram delivery is created.
	TelegramBotID func() (int64, bool)
}

type Service struct {
	repo              Repository
	telegram          TelegramRepository
	users             UserFacts
	accounts          AccountFacts
	transactions      TransactionFacts
	recurring         RecurringFacts
	tx                TxManager
	clock             port.Clock
	telegramAvailable bool
	telegramBotID     func() (int64, bool)
}

func NewService(d Deps) *Service {
	return &Service{
		repo:              d.Repo,
		telegram:          d.Telegram,
		users:             d.Users,
		accounts:          d.Accounts,
		transactions:      d.Transactions,
		recurring:         d.Recurring,
		tx:                d.Tx,
		clock:             d.Clock,
		telegramAvailable: d.TelegramAvailable,
		telegramBotID:     d.TelegramBotID,
	}
}
