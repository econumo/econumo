package notification

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

// GetSettings lists the channels in a fixed order: the Inbox, web push, then
// the link channels. tokenID is the caller's token row, which a push device
// compares to tell the device of this session.
func (s *Service) GetSettings(ctx context.Context, userID, tokenID vo.Id) (*model.NotificationSettings, error) {
	ns, err := s.users.NotifySettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	channels := []any{model.InboxChannel{
		NotificationChannel: model.NotificationChannel{Provider: model.ChannelInbox, Kind: model.ChannelKindToggle},
		Toggleable:          true,
		Enabled:             ns.Inbox,
	}}
	push, err := s.pushChannel(ctx, userID, tokenID)
	if err != nil {
		return nil, err
	}
	if push != nil {
		channels = append(channels, push)
	}
	for _, provider := range linkProviders {
		ch, err := s.linkChannel(ctx, userID, provider)
		if err != nil {
			return nil, err
		}
		if ch != nil {
			channels = append(channels, ch)
		}
	}
	paused, err := s.reminderPaused(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &model.NotificationSettings{
		Range:      model.NotificationRange{From: ns.From, To: ns.To},
		LowBalance: model.NotificationToggle{Enabled: ns.LowBalance},
		Reminder:   model.NotificationReminder{Enabled: ns.Reminder, Hour: ns.ReminderHour, Paused: paused},
		Channels:   channels,
	}, nil
}

// reminderPaused names the first reason the reminder cannot fire, whether or
// not it is on, so the page can say why before it is switched on.
func (s *Service) reminderPaused(ctx context.Context, userID vo.Id) (string, error) {
	if ok, err := s.users.WriteAccess(ctx, userID, s.clock.Now()); err != nil || !ok {
		return model.ReminderPausedReadonly, err
	}
	if ok, err := s.users.HasWritableAccount(ctx, userID); err != nil || !ok {
		return model.ReminderPausedNoAccount, err
	}
	return "", nil
}

func (s *Service) UpdateSettings(ctx context.Context, userID, tokenID vo.Id, req model.UpdateNotificationSettingsRequest) (*model.NotificationSettings, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if _, _, err := s.users.UpdateNotifySettings(ctx, userID, req.Apply); err != nil {
		return nil, err
	}
	return s.GetSettings(ctx, userID, tokenID)
}

// UpdateReminder writes only the given reminder fields and, in the same
// transaction under the user row lock the write took, resolves today's
// reminder when the new settings no longer make it due.
func (s *Service) UpdateReminder(ctx context.Context, userID, tokenID vo.Id, req model.UpdateReminderRequest) (*model.NotificationSettings, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	now := s.clock.Now()
	err := s.tx.WithTx(ctx, func(ctx context.Context) error {
		if _, _, err := s.users.UpdateNotifySettings(ctx, userID, req.Apply); err != nil {
			return err
		}
		return s.resolveStaleLocked(ctx, userID, now)
	})
	if err != nil {
		return nil, err
	}
	return s.GetSettings(ctx, userID, tokenID)
}

// linkChannel is nil for a provider the installation does not offer and the
// user has no destination of; a stored one is always listed so it can be
// disconnected.
func (s *Service) linkChannel(ctx context.Context, userID vo.Id, provider string) (any, error) {
	l := s.linkers[provider]
	dests, err := s.destinations.Destinations(ctx, userID, provider)
	if err != nil {
		return nil, err
	}
	if !l.offered() && len(dests) == 0 {
		return nil, nil
	}
	p, err := s.destinations.Verification(ctx, userID, provider, model.VerificationChallenge)
	if err != nil {
		return nil, err
	}
	if p != nil && !s.clock.Now().Before(p.ExpiresAt) {
		p = nil
	}
	return l.describe(dests, p), nil
}
