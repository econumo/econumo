package user

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
)

func (s *Service) NotifySettings(ctx context.Context, userID vo.Id) (model.NotifySettings, error) {
	u, err := s.repo.GetByID(ctx, userID)
	if err != nil {
		return model.NotifySettings{}, err
	}
	return u.NotifySettings(), nil
}

// UpdateNotifySettings reads the stored settings, lets apply derive the new
// ones, and writes them, all under the user row lock, so a concurrent write of
// another field cannot be overwritten with a stale copy. The caller validates
// the ranges. Inside the caller's transaction it joins it.
func (s *Service) UpdateNotifySettings(ctx context.Context, userID vo.Id, apply func(model.NotifySettings) model.NotifySettings) (before, after model.NotifySettings, err error) {
	_, err = s.mutate(ctx, userID, func(u *model.User, now time.Time) error {
		before = u.NotifySettings()
		after = apply(before)
		u.SetNotifySettings(after, s.repo.NextIdentity, now)
		return nil
	})
	return before, after, err
}

// TurnOnReminder switches the daily reminder on (its hour clamped into the
// notification hours) under the user row lock and reports whether this call
// switched it.
func (s *Service) TurnOnReminder(ctx context.Context, userID vo.Id) (bool, error) {
	before, after, err := s.UpdateNotifySettings(ctx, userID, func(cur model.NotifySettings) model.NotifySettings {
		cur.Reminder = true
		cur.ReminderHour = model.ClampReminderHour(cur.ReminderHour, cur.From, cur.To)
		return cur
	})
	if err != nil {
		return false, err
	}
	return !before.Reminder && after.Reminder, nil
}
