package notification_test

import (
	"context"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

var (
	settingsNow  = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	settingsUser = vo.MustParseId("01900000-0000-7000-8000-0000000000c1")
)

func newSettingsService(available bool) (*notification.Service, *fakeUsers, *fakeTelegram) {
	users, tg := newFakeUsers(), newFakeTelegram()
	d := notification.Deps{Telegram: tg, Users: users, Clock: fixedClock{settingsNow}, TelegramAvailable: available}
	if available {
		d.TelegramClient = telegram.NewFake(tgBot)
	}
	svc := notification.NewService(d)
	if available {
		svc.SetBot(tgBot)
	}
	return svc, users, tg
}

func TestSettings_DefaultsWhenAbsent(t *testing.T) {
	svc, _, _ := newSettingsService(true)
	got, err := svc.GetSettings(context.Background(), settingsUser)
	if err != nil {
		t.Fatal(err)
	}
	want := model.LowBalanceSettings{Enabled: true, Days: 3, Hour: 9}
	if got.LowBalance != want {
		t.Fatalf("lowBalance = %+v, want %+v", got.LowBalance, want)
	}
	if !got.Telegram.Available || got.Telegram.Connected || got.Telegram.Pending != nil {
		t.Fatalf("telegram = %+v", got.Telegram)
	}
}

func TestSettings_ValidateRanges(t *testing.T) {
	svc, users, _ := newSettingsService(true)
	cases := []struct {
		days, hour int
		field      string
	}{
		{0, 9, "days"}, {15, 9, "days"}, {3, 4, "hour"}, {3, 22, "hour"},
	}
	for _, c := range cases {
		_, err := svc.UpdateSettings(context.Background(), settingsUser,
			model.UpdateNotificationSettingsRequest{Enabled: true, Days: c.days, Hour: c.hour})
		ve, ok := errs.AsValidation(err)
		if !ok || len(ve.Fields) != 1 || ve.Fields[0].Key != c.field || ve.Fields[0].Code != errs.CodeOutOfRange {
			t.Fatalf("days %d hour %d: err = %v", c.days, c.hour, err)
		}
	}
	if users.updates != 0 {
		t.Fatalf("an invalid request was written %d times", users.updates)
	}
}

func TestSettings_UpdatePersists(t *testing.T) {
	svc, _, _ := newSettingsService(true)
	ctx := context.Background()
	res, err := svc.UpdateSettings(ctx, settingsUser, model.UpdateNotificationSettingsRequest{Enabled: false, Days: 14, Hour: 21})
	if err != nil {
		t.Fatal(err)
	}
	want := model.LowBalanceSettings{Enabled: false, Days: 14, Hour: 21}
	if res.LowBalance != want {
		t.Fatalf("result = %+v", res.LowBalance)
	}
	got, err := svc.GetSettings(ctx, settingsUser)
	if err != nil || got.LowBalance != want {
		t.Fatalf("read back = %+v, err %v", got, err)
	}
}

// Available is the predicate create-telegram-link uses, so the Settings page
// never offers a Connect button that would fail.
func TestSettings_AvailableOnlyWhenConnectable(t *testing.T) {
	ctx := context.Background()
	users, tg := newFakeUsers(), newFakeTelegram()
	client := telegram.NewFake(tgBot)
	svc := notification.NewService(notification.Deps{
		Telegram: tg, Users: users, Clock: fixedClock{settingsNow}, TelegramAvailable: true, TelegramClient: client,
	})
	if got, err := svc.GetSettings(ctx, settingsUser); err != nil || got.Telegram.Available {
		t.Fatalf("bot not known yet: %+v, err %v", got.Telegram, err)
	}
	svc.SetBot(tgBot)
	if got, err := svc.GetSettings(ctx, settingsUser); err != nil || !got.Telegram.Available {
		t.Fatalf("bot known: %+v, err %v", got.Telegram, err)
	}
	client.QueueGetUpdatesError(telegram.ErrConflict)
	_ = notification.NewPoller(svc).RunOnce(ctx, func(context.Context) error { return nil })
	if got, err := svc.GetSettings(ctx, settingsUser); err != nil || got.Telegram.Available {
		t.Fatalf("getUpdates conflict: %+v, err %v", got.Telegram, err)
	}
}

func TestSettings_TelegramUnavailableWithoutToken(t *testing.T) {
	svc, _, _ := newSettingsService(false)
	got, err := svc.GetSettings(context.Background(), settingsUser)
	if err != nil {
		t.Fatal(err)
	}
	if got.Telegram.Available {
		t.Fatalf("telegram = %+v, want unavailable", got.Telegram)
	}
}

func TestSettings_TelegramLinkAndPending(t *testing.T) {
	svc, _, tg := newSettingsService(false)
	ctx := context.Background()
	tg.links[settingsUser] = &model.TelegramLink{
		ID: vo.MustParseId("01900000-0000-7000-8000-0000000000d1"), UserID: settingsUser,
		DisplayName: "@me", ConnectedAt: time.Date(2026, 12, 1, 8, 30, 0, 0, time.FixedZone("x", 3600)),
	}
	pairingID := vo.MustParseId("01900000-0000-7000-8000-0000000000d2")
	tg.pairings[settingsUser] = &model.TelegramPairing{
		ID: pairingID, UserID: settingsUser, DisplayName: "@other", ExpiresAt: settingsNow.Add(5 * time.Minute),
	}
	got, err := svc.GetSettings(ctx, settingsUser)
	if err != nil {
		t.Fatal(err)
	}
	tgs := got.Telegram
	// A stored link shows even without a token, so the user can still disconnect.
	if tgs.Available || !tgs.Connected || tgs.DisplayName != "@me" || tgs.ConnectedAt != "2026-12-01 07:30:00" {
		t.Fatalf("telegram = %+v", tgs)
	}
	if tgs.Pending == nil || tgs.Pending.ID != pairingID.String() || tgs.Pending.DisplayName != "@other" || tgs.Pending.ExpiresAt != "2026-12-05 12:05:00" {
		t.Fatalf("pending = %+v", tgs.Pending)
	}

	tg.pairings[settingsUser].ExpiresAt = settingsNow
	if got, err = svc.GetSettings(ctx, settingsUser); err != nil || got.Telegram.Pending != nil {
		t.Fatalf("expired pairing shown: %+v, err %v", got.Telegram.Pending, err)
	}
}

// Until getMe answers (after a restart or a token change), and while
// getUpdates answers 409, the server cannot say whether connecting works or
// a stored link is still current: checking tells the page to keep asking.
func TestSettings_CheckingUntilTheBotIsKnown(t *testing.T) {
	ctx := context.Background()
	users, tg := newFakeUsers(), newFakeTelegram()
	svc := notification.NewService(notification.Deps{Telegram: tg, Users: users, Clock: fixedClock{settingsNow},
		TelegramAvailable: true, TelegramClient: telegram.NewFake(tgBot)})
	tg.links[settingsUser] = &model.TelegramLink{ID: vo.NewId(), UserID: settingsUser, BotID: tgBot.ID + 1, ChatID: 1, DisplayName: "me", ConnectedAt: settingsNow}

	got, err := svc.GetSettings(ctx, settingsUser)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Telegram.Checking || got.Telegram.Available || got.Telegram.ReconnectNeeded || !got.Telegram.Connected {
		t.Fatalf("bot unknown: telegram = %+v, want checking with the link shown", got.Telegram)
	}

	svc.SetBot(tgBot)
	got, _ = svc.GetSettings(ctx, settingsUser)
	if got.Telegram.Checking || !got.Telegram.Available || !got.Telegram.ReconnectNeeded {
		t.Fatalf("bot known: telegram = %+v, want available, reconnect needed, not checking", got.Telegram)
	}

	svc.SetPollConflictForTest(true)
	got, _ = svc.GetSettings(ctx, settingsUser)
	if !got.Telegram.Checking || got.Telegram.Available || got.Telegram.ReconnectNeeded {
		t.Fatalf("409 conflict: telegram = %+v, want checking, unavailable, reconnect not computed", got.Telegram)
	}
}

func TestSettings_NotCheckingWithoutAToken(t *testing.T) {
	svc, _, _ := newSettingsService(false)
	got, err := svc.GetSettings(context.Background(), settingsUser)
	if err != nil {
		t.Fatal(err)
	}
	if got.Telegram.Checking || got.Telegram.Available {
		t.Fatalf("telegram = %+v, want neither checking nor available", got.Telegram)
	}
}
