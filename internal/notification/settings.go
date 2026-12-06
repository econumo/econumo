package notification

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (s *Service) GetSettings(ctx context.Context, userID vo.Id) (*model.NotificationSettings, error) {
	ns, err := s.users.NotifySettings(ctx, userID)
	if err != nil {
		return nil, err
	}
	channels := []any{model.InboxChannel{
		NotificationChannel: model.NotificationChannel{Provider: model.ChannelInbox, Kind: model.ChannelKindToggle},
		Toggleable:          true,
		Enabled:             ns.Inbox,
	}}
	for _, provider := range linkProviders {
		ch, err := s.linkChannel(ctx, userID, provider)
		if err != nil {
			return nil, err
		}
		if ch != nil {
			channels = append(channels, ch)
		}
	}
	return &model.NotificationSettings{
		Range:      model.NotificationRange{From: ns.From, To: ns.To},
		LowBalance: model.NotificationToggle{Enabled: ns.LowBalance},
		Channels:   channels,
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
