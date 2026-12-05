// Package notification warns a user before an upcoming payment would take an
// account below zero, in the Inbox and over Telegram.
package notification

import "github.com/econumo/econumo/internal/shared/port"

type Deps struct {
	Repo     Repository
	Telegram TelegramRepository
	Users    UserFacts
	Clock    port.Clock
	// TelegramAvailable is whether the server has a bot token configured.
	TelegramAvailable bool
}

type Service struct {
	repo              Repository
	telegram          TelegramRepository
	users             UserFacts
	clock             port.Clock
	telegramAvailable bool
}

func NewService(d Deps) *Service {
	return &Service{
		repo:              d.Repo,
		telegram:          d.Telegram,
		users:             d.Users,
		clock:             d.Clock,
		telegramAvailable: d.TelegramAvailable,
	}
}
