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
	locs     map[vo.Id]*time.Location
	inactive map[vo.Id]bool
	owners   []vo.Id
	gens     map[vo.Id]int64
	langs    map[vo.Id]string
	// sessions maps a live session token id to its user.
	sessions map[vo.Id]vo.Id
	genErr   error
	// onLock runs inside LockRow, standing in for time spent waiting on it.
	onLock func()
}

func newFakeUsers() *fakeUsers {
	return &fakeUsers{
		settings: map[vo.Id]notifySettings{}, locs: map[vo.Id]*time.Location{}, inactive: map[vo.Id]bool{},
		gens: map[vo.Id]int64{}, langs: map[vo.Id]string{}, sessions: map[vo.Id]vo.Id{},
	}
}

func (f *fakeUsers) LockRow(context.Context, vo.Id) error {
	if f.onLock != nil {
		f.onLock()
	}
	return nil
}

func (f *fakeUsers) Generation(_ context.Context, userID vo.Id) (int64, error) {
	if f.genErr != nil {
		return 0, f.genErr
	}
	return f.gens[userID], nil
}

func (f *fakeUsers) Language(_ context.Context, userID vo.Id) (string, error) {
	return f.langs[userID], nil
}

func (f *fakeUsers) PresenterIsLiveSession(_ context.Context, userID, tokenID vo.Id) (bool, error) {
	owner, ok := f.sessions[tokenID]
	return ok && owner.Equal(userID), nil
}

func (f *fakeUsers) Location(_ context.Context, userID vo.Id) (*time.Location, error) {
	if l, ok := f.locs[userID]; ok {
		return l, nil
	}
	return time.UTC, nil
}

func (f *fakeUsers) IsActive(_ context.Context, userID vo.Id) (bool, error) {
	return !f.inactive[userID], nil
}

func (f *fakeUsers) UsersToReconcile(context.Context) ([]vo.Id, error) { return f.owners, nil }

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

func (f *fakeTelegram) Offset(context.Context, int64) (int64, time.Time, error) {
	return 0, time.Time{}, nil
}
