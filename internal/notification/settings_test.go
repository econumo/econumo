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
	"github.com/econumo/econumo/internal/test/fixture"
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

func TestGetSettings_ReminderDefaults(t *testing.T) {
	svc, _, _ := newSettingsService(false)
	got, err := svc.GetSettings(context.Background(), settingsUser, settingsSession)
	if err != nil {
		t.Fatal(err)
	}
	if got.Reminder != (model.NotificationReminder{Enabled: false, Hour: 20, Paused: ""}) {
		t.Fatalf("reminder = %+v", got.Reminder)
	}
}

func TestGetSettings_ReminderPausedReadonly(t *testing.T) {
	svc, users, _ := newSettingsService(false)
	users.readonly[settingsUser] = true
	users.noAccount[settingsUser] = true
	got, err := svc.GetSettings(context.Background(), settingsUser, settingsSession)
	if err != nil {
		t.Fatal(err)
	}
	if got.Reminder.Paused != "readonly" {
		t.Fatalf("paused = %q, want readonly", got.Reminder.Paused)
	}
}

func TestGetSettings_ReminderPausedNoAccount(t *testing.T) {
	svc, users, _ := newSettingsService(false)
	users.noAccount[settingsUser] = true
	got, err := svc.GetSettings(context.Background(), settingsUser, settingsSession)
	if err != nil {
		t.Fatal(err)
	}
	if got.Reminder.Paused != "noAccount" {
		t.Fatalf("paused = %q, want noAccount", got.Reminder.Paused)
	}
}

func TestUpdateSettings_KeepsReminder(t *testing.T) {
	svc, users, _ := newSettingsService(false)
	s := model.DefaultNotifySettings()
	s.Reminder, s.ReminderHour = true, 19
	users.settings[settingsUser] = s
	got, err := svc.UpdateSettings(context.Background(), settingsUser, settingsSession,
		model.UpdateNotificationSettingsRequest{From: 8, To: 22, LowBalance: false, Inbox: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.Reminder != (model.NotificationReminder{Enabled: true, Hour: 19}) {
		t.Fatalf("reminder = %+v", got.Reminder)
	}
}

func TestUpdateSettings_RangeNarrowMovesHour(t *testing.T) {
	svc, users, _ := newSettingsService(false)
	s := model.DefaultNotifySettings()
	s.Reminder, s.ReminderHour = true, 21
	users.settings[settingsUser] = s
	got, err := svc.UpdateSettings(context.Background(), settingsUser, settingsSession,
		model.UpdateNotificationSettingsRequest{From: 9, To: 20, LowBalance: true, Inbox: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.Reminder.Hour != 19 || users.settings[settingsUser].ReminderHour != 19 {
		t.Fatalf("hour = %d (stored %d), want 19", got.Reminder.Hour, users.settings[settingsUser].ReminderHour)
	}
}

func noDestinations(*dispatchEnv) {}

func (e *dispatchEnv) updateReminder(now time.Time, req model.UpdateReminderRequest) *model.NotificationSettings {
	e.t.Helper()
	e.clock.t = now
	got, err := e.svc.UpdateReminder(e.ctx, e.user, settingsSession, req)
	if err != nil {
		e.t.Fatalf("UpdateReminder at %s: %v", now, err)
	}
	return got
}

func TestUpdateReminder_HourOnlyKeepsLowBalanceAndRange(t *testing.T) {
	e, _ := reminderEnv(t, noDestinations)
	e.setReminderSettings(func(s *model.NotifySettings) { s.LowBalance, s.Inbox, s.From, s.To = false, false, 8, 21 })
	hour := 18
	got := e.updateReminder(e.at(2026, 12, 10, 20, 20), model.UpdateReminderRequest{ReminderHour: &hour})
	want := model.NotifySettings{LowBalance: false, Inbox: false, From: 8, To: 21, Reminder: true, ReminderHour: 18}
	if stored := e.users.settings[e.user]; stored != want {
		t.Fatalf("stored = %+v, want %+v", stored, want)
	}
	if got.Reminder != (model.NotificationReminder{Enabled: true, Hour: 18}) || got.LowBalance.Enabled || got.Range != (model.NotificationRange{From: 8, To: 21}) {
		t.Fatalf("result = %+v", got)
	}
}

func TestUpdateReminder_HourClampedToRange(t *testing.T) {
	e, _ := reminderEnv(t, noDestinations)
	hour := 22
	got := e.updateReminder(e.at(2026, 12, 10, 20, 20), model.UpdateReminderRequest{ReminderHour: &hour})
	if got.Reminder.Hour != 21 {
		t.Fatalf("hour = %d, want 21 (the range ends at 22)", got.Reminder.Hour)
	}
}

func TestUpdateReminder_RefusesHourOutOfRange(t *testing.T) {
	e, _ := reminderEnv(t, noDestinations)
	hour := 4
	before := e.users.updates
	_, err := e.svc.UpdateReminder(e.ctx, e.user, settingsSession, model.UpdateReminderRequest{ReminderHour: &hour})
	ve, ok := errs.AsValidation(err)
	if !ok || len(ve.Fields) != 1 || ve.Fields[0].Key != "reminderHour" {
		t.Fatalf("err = %v", err)
	}
	if e.users.updates != before {
		t.Fatal("an invalid request was written")
	}
}

// The off-write resolves today's row and skips both destinations' deliveries
// in its own transaction; an on-write from another device committed after it
// does not bring the row back, and the pass makes no second one that day.
func TestUpdateReminder_SwitchOffResolvesInSameTx(t *testing.T) {
	push := &pushSender{provider: model.ProviderWebPush}
	e, n := reminderEnv(t, func(e *dispatchEnv) { withTelegram(e); withPush(push)(e) })
	if ds := e.deliveries(n.ID); len(ds) != 2 {
		t.Fatalf("deliveries = %d, want 2", len(ds))
	}
	inTx := false
	e.users.onUpdate = func(ctx context.Context) { inTx = e.db.TX.InTx(ctx) }
	txs := e.txs
	off, on := false, true
	got := e.updateReminder(e.at(2026, 12, 10, 20, 20), model.UpdateReminderRequest{Reminder: &off})
	if !inTx || e.txs-txs != 1 {
		t.Fatalf("settings write in a transaction = %v, write transactions = %d, want one shared", inTx, e.txs-txs)
	}
	if got.Reminder.Enabled {
		t.Fatalf("reminder = %+v, want off", got.Reminder)
	}
	if s := e.get(n.ID).State; s != model.NotificationResolved {
		t.Fatalf("state = %s, want resolved", s)
	}
	for _, d := range e.deliveries(n.ID) {
		if d.Status != model.DeliverySkipped {
			t.Fatalf("delivery = %+v, want skipped", d)
		}
	}

	e.updateReminder(e.at(2026, 12, 10, 20, 21), model.UpdateReminderRequest{Reminder: &on})
	if s := e.get(n.ID).State; s != model.NotificationResolved {
		t.Fatalf("after the on-write: state = %s, want resolved", s)
	}
	e.remind(e.at(2026, 12, 10, 20, 25))
	if open := e.openReminders(); len(open) != 0 {
		t.Fatalf("open reminders = %+v, want none", open)
	}
	if r := e.listReminder(e.at(2026, 12, 10, 20, 26)); r != nil {
		t.Fatalf("list reminder = %+v, want none", r)
	}
}

// The hour governs creation only: moving it past now leaves today's reminder
// active, listed and pending; narrowing the range still ends it at the new
// close.
func TestUpdateReminder_HourMovedLaterKeepsTodays(t *testing.T) {
	e, n := reminderEnv(t, withTelegram)
	hour := 21
	e.updateReminder(e.at(2026, 12, 10, 20, 30), model.UpdateReminderRequest{ReminderHour: &hour})
	if s := e.get(n.ID).State; s != model.NotificationActive {
		t.Fatalf("state = %s, want active", s)
	}
	if d := e.deliveryVia(n.ID, model.ProviderTelegram); d.Status != model.DeliveryPending {
		t.Fatalf("delivery = %+v, want pending", d)
	}
	if r := e.listReminder(e.at(2026, 12, 10, 20, 31)); r == nil || r.Id != n.ID.String() {
		t.Fatalf("list reminder = %+v, want today's", r)
	}
	e.remind(e.at(2026, 12, 10, 20, 35))
	if s := e.get(n.ID).State; s != model.NotificationActive {
		t.Fatalf("after the pass: state = %s, want active", s)
	}
	e.dispatchTo(model.ProviderTelegram, e.at(2026, 12, 10, 20, 36))
	if d := e.deliveryVia(n.ID, model.ProviderTelegram); d.Status != model.DeliverySent {
		t.Fatalf("delivery = %+v, want sent", d)
	}

	e.clock.t = e.at(2026, 12, 10, 20, 40)
	if _, err := e.svc.UpdateSettings(e.ctx, e.user, settingsSession,
		model.UpdateNotificationSettingsRequest{From: 9, To: 21, LowBalance: true, Inbox: true}); err != nil {
		t.Fatal(err)
	}
	if r := e.listReminder(e.at(2026, 12, 10, 20, 41)); r == nil || r.ExpiresAt != e.utc(e.at(2026, 12, 10, 21, 0)) {
		t.Fatalf("narrowed: list reminder = %+v, want expiry at 21:00", r)
	}
	e.remind(e.at(2026, 12, 10, 21, 0))
	if s := e.get(n.ID).State; s != model.NotificationResolved {
		t.Fatalf("at the new close: state = %s, want resolved", s)
	}
}

// Dismiss for today: the caller's own reminder is dismissed, nothing more is
// sent for it, the list drops it and the pass makes no second one that day.
func TestDismiss_Reminder(t *testing.T) {
	e, n := reminderEnv(t, withTelegram)
	e.clock.t = e.at(2026, 12, 10, 20, 11)
	if _, err := e.svc.Dismiss(e.ctx, e.user, vo.NewId(), model.DismissNotificationRequest{Id: n.ID.String()}); err != nil {
		t.Fatal(err)
	}
	got := e.get(n.ID)
	if got.State != model.NotificationDismissed || got.Kind != model.NotificationKindDailyReminder || got.DueAtKey != n.DueAtKey ||
		got.ExpiresAt == nil || !got.ExpiresAt.Equal(*n.ExpiresAt) {
		t.Fatalf("row = %+v", got)
	}
	e.dispatchTo(model.ProviderTelegram, e.at(2026, 12, 10, 20, 12))
	if a := e.client.attempts(); a != 0 {
		t.Fatalf("telegram attempts = %d, want 0", a)
	}
	if d := e.deliveryVia(n.ID, model.ProviderTelegram); d.Status != model.DeliverySkipped {
		t.Fatalf("delivery = %+v, want skipped", d)
	}
	if r := e.listReminder(e.at(2026, 12, 10, 20, 13)); r != nil {
		t.Fatalf("list reminder = %+v, want none", r)
	}
	e.remind(e.at(2026, 12, 10, 20, 15))
	if open := e.openReminders(); len(open) != 0 {
		t.Fatalf("open reminders = %+v, want none", open)
	}
}

func TestDismiss_ForeignReminderNotFound(t *testing.T) {
	e, n := reminderEnv(t, noDestinations)
	other := vo.MustParseId(e.f.User(fixture.User{Email: "other@example.test"}))
	_, err := e.svc.Dismiss(e.ctx, other, vo.NewId(), model.DismissNotificationRequest{Id: n.ID.String()})
	if ve, ok := errs.AsValidation(err); !ok || ve.MsgCode != errs.CodeNotificationNotFound {
		t.Fatalf("err = %v, want not found", err)
	}
	if s := e.get(n.ID).State; s != model.NotificationActive {
		t.Fatalf("state = %s, want active", s)
	}
}
