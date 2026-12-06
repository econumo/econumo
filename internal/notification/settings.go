package notification

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (s *Service) GetSettings(ctx context.Context, userID vo.Id) (*model.NotificationSettings, error) {
	ns, err := s.users.NotifySettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	tg, err := s.telegramStatus(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &model.NotificationSettings{
		Range:      model.NotificationRange{From: ns.From, To: ns.To},
		LowBalance: model.NotificationToggle{Enabled: ns.LowBalance},
		Inbox:      model.NotificationToggle{Enabled: ns.Inbox},
		Telegram:   tg,
	}, nil
}

func (s *Service) UpdateSettings(ctx context.Context, userID vo.Id, req model.UpdateNotificationSettingsRequest) (*model.NotificationSettings, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if err := s.users.UpdateNotifySettings(ctx, userID, req.Settings()); err != nil {
		return nil, err
	}
	return s.GetSettings(ctx, userID)
}

// telegramStatus reports a stored destination even when the server has no
// token, so the user can still disconnect it. Available is whether connecting
// would work right now, the same check create-telegram-link makes.
func (s *Service) telegramStatus(ctx context.Context, userID vo.Id) (model.TelegramStatus, error) {
	_, connectable := s.connectableBot()
	st := model.TelegramStatus{Available: connectable, Checking: s.botChecking()}
	dests, err := s.destinations.Destinations(ctx, userID, model.ProviderTelegram)
	if err != nil {
		return st, err
	}
	if len(dests) > 0 {
		d := dests[0]
		st.Connected = true
		st.DisplayName = d.DisplayName
		st.ConnectedAt = d.ConnectedAt.UTC().Format(datetime.Layout)
		// while checking (a 409 included) the bot is not settled, so neither is this
		if bot, known := s.currentBot(); !st.Checking && known && telegramInstance(bot.ID) != d.SenderInstanceID {
			st.ReconnectNeeded = true
		}
	}
	p, err := s.destinations.Verification(ctx, userID, model.ProviderTelegram, model.VerificationChallenge)
	if err != nil {
		return st, err
	}
	if p != nil && s.clock.Now().Before(p.ExpiresAt) {
		st.Pending = &model.TelegramPendingLink{
			ID:          p.ID.String(),
			DisplayName: p.DisplayName,
			ExpiresAt:   p.ExpiresAt.UTC().Format(datetime.Layout),
		}
	}
	return st, nil
}
