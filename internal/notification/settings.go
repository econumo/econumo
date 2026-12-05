package notification

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (s *Service) GetSettings(ctx context.Context, userID vo.Id) (*model.NotificationSettings, error) {
	enabled, days, hour, err := s.users.NotifySettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	tg, err := s.telegramStatus(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &model.NotificationSettings{
		LowBalance: model.LowBalanceSettings{Enabled: enabled, Days: days, Hour: hour},
		Telegram:   tg,
	}, nil
}

func (s *Service) UpdateSettings(ctx context.Context, userID vo.Id, req model.UpdateNotificationSettingsRequest) (*model.NotificationSettings, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if err := s.users.UpdateNotifySettings(ctx, userID, req.Enabled, req.Days, req.Hour); err != nil {
		return nil, err
	}
	return s.GetSettings(ctx, userID)
}

// telegramStatus reports a stored link even when the server has no token, so
// the user can still disconnect it. Available is whether connecting would
// work right now, the same check create-telegram-link makes.
func (s *Service) telegramStatus(ctx context.Context, userID vo.Id) (model.TelegramStatus, error) {
	_, connectable := s.connectableBot()
	st := model.TelegramStatus{Available: connectable, Checking: s.botChecking()}
	link, err := s.telegram.Link(ctx, userID)
	if err != nil {
		return st, err
	}
	if link != nil {
		st.Connected = true
		st.DisplayName = link.DisplayName
		st.ConnectedAt = link.ConnectedAt.UTC().Format(datetime.Layout)
		// while checking (a 409 included) the bot is not settled, so neither is this
		if bot, known := s.currentBot(); !st.Checking && known && bot.ID != link.BotID {
			st.ReconnectNeeded = true
		}
	}
	p, err := s.telegram.Pairing(ctx, userID)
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
