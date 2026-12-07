package notification_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

var (
	settingsNow     = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	settingsUser    = vo.MustParseId("01900000-0000-7000-8000-0000000000c1")
	settingsSession = vo.MustParseId("01900000-0000-7000-8000-0000000000c2")
)

func newSettingsService(available bool) (*notification.Service, *fakeUsers, *fakeTelegram) {
	users, tg := newFakeUsers(), newFakeTelegram()
	d := notification.Deps{Destinations: tg, Users: users, Clock: fixedClock{settingsNow}, TelegramAvailable: available}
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
	got, err := svc.GetSettings(context.Background(), settingsUser, settingsSession)
	if err != nil {
		t.Fatal(err)
	}
	if got.Range != (model.NotificationRange{From: 9, To: 22}) || !got.LowBalance.Enabled || !inboxOf(got).Enabled {
		t.Fatalf("settings = %+v", got)
	}
	if !tgOf(t, got).Available || tgOf(t, got).Connected || tgOf(t, got).Pending != nil {
		t.Fatalf("telegram = %+v", tgOf(t, got))
	}
}

func TestSettings_ValidateRanges(t *testing.T) {
	svc, users, _ := newSettingsService(true)
	cases := []struct {
		from, to int
		field    string
	}{
		{4, 22, "from"}, {23, 23, "from"}, {9, 5, "to"}, {9, 24, "to"}, {12, 12, "to"}, {20, 10, "to"},
	}
	for _, c := range cases {
		_, err := svc.UpdateSettings(context.Background(), settingsUser, settingsSession,
			model.UpdateNotificationSettingsRequest{From: c.from, To: c.to, LowBalance: true, Inbox: true})
		ve, ok := errs.AsValidation(err)
		if !ok || len(ve.Fields) != 1 || ve.Fields[0].Key != c.field || ve.Fields[0].Code != errs.CodeOutOfRange {
			t.Fatalf("from %d to %d: err = %v", c.from, c.to, err)
		}
	}
	if users.updates != 0 {
		t.Fatalf("an invalid request was written %d times", users.updates)
	}
}

func TestSettings_UpdatePersists(t *testing.T) {
	svc, _, _ := newSettingsService(true)
	ctx := context.Background()
	res, err := svc.UpdateSettings(ctx, settingsUser, settingsSession, model.UpdateNotificationSettingsRequest{From: 22, To: 23, LowBalance: false, Inbox: false})
	if err != nil {
		t.Fatal(err)
	}
	check := func(label string, got *model.NotificationSettings) {
		t.Helper()
		if got.Range != (model.NotificationRange{From: 22, To: 23}) || got.LowBalance.Enabled || inboxOf(got).Enabled {
			t.Fatalf("%s = %+v", label, got)
		}
	}
	check("result", res)
	got, err := svc.GetSettings(ctx, settingsUser, settingsSession)
	if err != nil {
		t.Fatal(err)
	}
	check("read back", got)
}

// Available is the predicate create-telegram-link uses, so the Settings page
// never offers a Connect button that would fail.
func TestSettings_AvailableOnlyWhenConnectable(t *testing.T) {
	ctx := context.Background()
	users, tg := newFakeUsers(), newFakeTelegram()
	client := telegram.NewFake(tgBot)
	svc := notification.NewService(notification.Deps{
		Destinations: tg, Users: users, Clock: fixedClock{settingsNow}, TelegramAvailable: true, TelegramClient: client,
	})
	if got, err := svc.GetSettings(ctx, settingsUser, settingsSession); err != nil || tgOf(t, got).Available {
		t.Fatalf("bot not known yet: %+v, err %v", tgOf(t, got), err)
	}
	svc.SetBot(tgBot)
	if got, err := svc.GetSettings(ctx, settingsUser, settingsSession); err != nil || !tgOf(t, got).Available {
		t.Fatalf("bot known: %+v, err %v", tgOf(t, got), err)
	}
	client.QueueGetUpdatesError(telegram.ErrConflict)
	_ = notification.NewPoller(svc).RunOnce(ctx, func(context.Context) error { return nil })
	if got, err := svc.GetSettings(ctx, settingsUser, settingsSession); err != nil || tgOf(t, got).Available {
		t.Fatalf("getUpdates conflict: %+v, err %v", tgOf(t, got), err)
	}
}

// A provider the installation does not offer is left out of the list, so
// the page never shows a channel it cannot use.
func TestSettings_ListsOnlyOfferedChannels(t *testing.T) {
	svc, _, _ := newSettingsService(false)
	got, err := svc.GetSettings(context.Background(), settingsUser, settingsSession)
	if err != nil {
		t.Fatal(err)
	}
	if providers := channelProviders(got); len(providers) != 1 || providers[0] != model.ChannelInbox {
		t.Fatalf("providers = %v, want the Inbox only", providers)
	}
	inbox, ok := got.Channels[0].(model.InboxChannel)
	if !ok || inbox.Kind != model.ChannelKindToggle || !inbox.Toggleable || !inbox.Enabled {
		t.Fatalf("inbox = %+v", got.Channels[0])
	}

	offered, _, _ := newSettingsService(true)
	got, err = offered.GetSettings(context.Background(), settingsUser, settingsSession)
	if err != nil {
		t.Fatal(err)
	}
	if providers := channelProviders(got); len(providers) != 2 || providers[0] != model.ChannelInbox || providers[1] != model.ProviderTelegram {
		t.Fatalf("providers = %v, want the Inbox, then telegram", providers)
	}
	if tg := tgOf(t, got); tg.Kind != model.ChannelKindLink {
		t.Fatalf("telegram = %+v", tg)
	}
}

func TestSettings_InboxEntryFollowsTheSwitch(t *testing.T) {
	svc, _, _ := newSettingsService(false)
	got, err := svc.UpdateSettings(context.Background(), settingsUser, settingsSession, model.UpdateNotificationSettingsRequest{From: 9, To: 22, LowBalance: true, Inbox: false})
	if err != nil {
		t.Fatal(err)
	}
	if inbox := inboxOf(got); inbox.Enabled {
		t.Fatalf("inbox = %+v, want off", inbox)
	}
}

func TestSettings_TelegramLinkAndPending(t *testing.T) {
	svc, _, tg := newSettingsService(false)
	ctx := context.Background()
	tg.links[settingsUser] = &tgLink{
		ID: vo.MustParseId("01900000-0000-7000-8000-0000000000d1"), UserID: settingsUser,
		DisplayName: "@me", ConnectedAt: time.Date(2026, 12, 1, 8, 30, 0, 0, time.FixedZone("x", 3600)),
	}
	pairingID := vo.MustParseId("01900000-0000-7000-8000-0000000000d2")
	tg.pairings[settingsUser] = &tgPairing{
		ID: pairingID, UserID: settingsUser, DisplayName: "@other", ExpiresAt: settingsNow.Add(5 * time.Minute),
	}
	got, err := svc.GetSettings(ctx, settingsUser, settingsSession)
	if err != nil {
		t.Fatal(err)
	}
	tgs := tgOf(t, got)
	// A stored link shows even without a token, so the user can still disconnect.
	if tgs.Available || !tgs.Connected || tgs.DisplayName != "@me" || tgs.ConnectedAt != "2026-12-01 07:30:00" {
		t.Fatalf("telegram = %+v", tgs)
	}
	if tgs.Pending == nil || tgs.Pending.ID != pairingID.String() || tgs.Pending.DisplayName != "@other" || tgs.Pending.ExpiresAt != "2026-12-05 12:05:00" {
		t.Fatalf("pending = %+v", tgs.Pending)
	}

	tg.pairings[settingsUser].ExpiresAt = settingsNow
	if got, err = svc.GetSettings(ctx, settingsUser, settingsSession); err != nil || tgOf(t, got).Pending != nil {
		t.Fatalf("expired pairing shown: %+v, err %v", tgOf(t, got).Pending, err)
	}
}

// Until getMe answers (after a restart or a token change), and while
// getUpdates answers 409, the server cannot say whether connecting works or
// a stored link is still current: checking tells the page to keep asking.
func TestSettings_CheckingUntilTheBotIsKnown(t *testing.T) {
	ctx := context.Background()
	users, tg := newFakeUsers(), newFakeTelegram()
	svc := notification.NewService(notification.Deps{Destinations: tg, Users: users, Clock: fixedClock{settingsNow},
		TelegramAvailable: true, TelegramClient: telegram.NewFake(tgBot)})
	tg.links[settingsUser] = &tgLink{ID: vo.NewId(), UserID: settingsUser, BotID: tgBot.ID + 1, ChatID: 1, DisplayName: "me", ConnectedAt: settingsNow}

	got, err := svc.GetSettings(ctx, settingsUser, settingsSession)
	if err != nil {
		t.Fatal(err)
	}
	if !tgOf(t, got).Checking || tgOf(t, got).Available || tgOf(t, got).ReconnectNeeded || !tgOf(t, got).Connected {
		t.Fatalf("bot unknown: telegram = %+v, want checking with the link shown", tgOf(t, got))
	}

	svc.SetBot(tgBot)
	got, _ = svc.GetSettings(ctx, settingsUser, settingsSession)
	if tgOf(t, got).Checking || !tgOf(t, got).Available || !tgOf(t, got).ReconnectNeeded {
		t.Fatalf("bot known: telegram = %+v, want available, reconnect needed, not checking", tgOf(t, got))
	}

	svc.SetPollConflictForTest(true)
	got, _ = svc.GetSettings(ctx, settingsUser, settingsSession)
	if !tgOf(t, got).Checking || tgOf(t, got).Available || tgOf(t, got).ReconnectNeeded {
		t.Fatalf("409 conflict: telegram = %+v, want checking, unavailable, reconnect not computed", tgOf(t, got))
	}
}

var (
	startTelegram      = model.StartChannelLinkRequest{Provider: model.ProviderTelegram}
	disconnectTelegram = model.DisconnectChannelRequest{Provider: model.ProviderTelegram}
)

func channelProviders(s *model.NotificationSettings) []string {
	var out []string
	for _, c := range s.Channels {
		switch ch := c.(type) {
		case model.InboxChannel:
			out = append(out, ch.Provider)
		case model.TelegramChannel:
			out = append(out, ch.Provider)
		case model.WebPushChannel:
			out = append(out, ch.Provider)
		default:
			out = append(out, fmt.Sprintf("%T", c))
		}
	}
	return out
}

func tgOf(t *testing.T, s *model.NotificationSettings) model.TelegramChannel {
	t.Helper()
	for _, c := range s.Channels {
		if ch, ok := c.(model.TelegramChannel); ok {
			return ch
		}
	}
	t.Fatalf("no telegram channel in %v", channelProviders(s))
	return model.TelegramChannel{}
}

func inboxOf(s *model.NotificationSettings) model.InboxChannel {
	inbox, _ := s.Channels[0].(model.InboxChannel)
	return inbox
}
