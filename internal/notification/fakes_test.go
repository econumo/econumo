package notification_test

import (
	"context"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
)

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

type notifySettings struct {
	enabled    bool
	days, hour int
}

// fakeUsers stores settings per user; methods a test does not need panic
// through the embedded nil interface.
type fakeUsers struct {
	notification.UserFacts
	settings map[vo.Id]notifySettings
	updates  int
}

func newFakeUsers() *fakeUsers { return &fakeUsers{settings: map[vo.Id]notifySettings{}} }

func (f *fakeUsers) NotifySettings(_ context.Context, userID vo.Id) (bool, int, int, error) {
	s, ok := f.settings[userID]
	if !ok {
		return true, model.NotifyDaysDef, model.NotifyHourDef, nil
	}
	return s.enabled, s.days, s.hour, nil
}

func (f *fakeUsers) UpdateNotifySettings(_ context.Context, userID vo.Id, enabled bool, days, hour int) error {
	f.updates++
	f.settings[userID] = notifySettings{enabled, days, hour}
	return nil
}

type fakeTelegram struct {
	notification.TelegramRepository
	links    map[vo.Id]*model.TelegramLink
	pairings map[vo.Id]*model.TelegramPairing
}

func newFakeTelegram() *fakeTelegram {
	return &fakeTelegram{links: map[vo.Id]*model.TelegramLink{}, pairings: map[vo.Id]*model.TelegramPairing{}}
}

func (f *fakeTelegram) Link(_ context.Context, userID vo.Id) (*model.TelegramLink, error) {
	return f.links[userID], nil
}

func (f *fakeTelegram) Pairing(_ context.Context, userID vo.Id) (*model.TelegramPairing, error) {
	return f.pairings[userID], nil
}
