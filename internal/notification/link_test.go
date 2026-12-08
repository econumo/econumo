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

func TestCreateLink_RequiresSession(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	pat := vo.NewId()
	_, err := e.svc.StartChannelLink(ctx, e.alice, pat, startTelegram)
	requireCode(t, err, errs.CodeNotificationSessionRequired)

	_, err = e.svc.StartChannelLink(ctx, e.alice, e.bobSes, startTelegram)
	requireCode(t, err, errs.CodeNotificationSessionRequired)

	delete(e.users.sessions, e.aliceSes)
	_, err = e.svc.StartChannelLink(ctx, e.alice, e.aliceSes, startTelegram)
	requireCode(t, err, errs.CodeNotificationSessionRequired)

	// Nothing was written for the refused requests: a /start finds no code.
	e.client.QueueUpdates(e.update(aliceChat, "private", "/start whatever"))
	e.run(t)
	if p, _ := e.tg.Pairing(ctx, e.alice); p != nil {
		t.Fatalf("pairing created: %+v", p)
	}
}

func TestCreateLink_UnavailableWithoutBot(t *testing.T) {
	ctx := context.Background()
	e := newTgEnv(t)
	noBot := notification.NewService(notification.Deps{
		Repo: e.repo, Destinations: e.tg.r, Users: e.users, Tx: e.db.TX, Clock: e.clock,
		TelegramAvailable: true, TelegramClient: e.client,
	})
	_, err := noBot.StartChannelLink(ctx, e.alice, e.aliceSes, startTelegram)
	requireCode(t, err, errs.CodeNotificationTelegramUnavailable)

	noToken := notification.NewService(notification.Deps{
		Repo: e.repo, Destinations: e.tg.r, Users: e.users, Tx: e.db.TX, Clock: e.clock,
	})
	noToken.SetBot(tgBot)
	_, err = noToken.StartChannelLink(ctx, e.alice, e.aliceSes, startTelegram)
	requireCode(t, err, errs.CodeNotificationTelegramUnavailable)

	// getUpdates answering 409 means a link could never be confirmed.
	e.client.QueueGetUpdatesError(telegram.ErrConflict)
	if err := e.poller.RunOnce(ctx, e.fence); err == nil {
		t.Fatal("RunOnce swallowed the conflict")
	}
	_, err = e.svc.StartChannelLink(ctx, e.alice, e.aliceSes, startTelegram)
	requireCode(t, err, errs.CodeNotificationTelegramUnavailable)
	e.run(t)
	if _, err := e.svc.StartChannelLink(ctx, e.alice, e.aliceSes, startTelegram); err != nil {
		t.Fatalf("after a clean poll: %v", err)
	}
}

func TestCreateLink_ReplacesPreviousCode(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	first := e.createCode(t, e.alice, e.aliceSes)
	second := e.createCode(t, e.alice, e.aliceSes)
	if first == second {
		t.Fatal("codes repeat")
	}
	e.client.QueueUpdates(e.update(aliceChat, "private", "/start "+first))
	e.run(t)
	if p, _ := e.tg.Pairing(ctx, e.alice); p != nil {
		t.Fatal("the replaced code still paired")
	}
	if got := lastText(t, e.client); !contains(got, "expired") {
		t.Fatalf("reply = %q", got)
	}
	e.client.QueueUpdates(e.update(aliceChat, "private", "/start "+second))
	e.run(t)
	if p, _ := e.tg.Pairing(ctx, e.alice); p == nil {
		t.Fatal("the current code did not pair")
	}
}

func TestConfirm_LinksTheChatAndSaysConnected(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	l := e.connect(t, e.alice, e.aliceSes, aliceChat)
	if l.ChatID != aliceChat || l.BotID != tgBot.ID || l.DisplayName != "Chat Person" || !l.ConnectedAt.Equal(tgNow) {
		t.Fatalf("link = %+v", l)
	}
	if p, _ := e.tg.Pairing(ctx, e.alice); p != nil {
		t.Fatal("the pairing outlived the confirmation")
	}
	sent := e.client.Sent()
	if last := sent[len(sent)-1]; last.ChatID != aliceChat || !contains(last.Text, "Connected to Econumo") {
		t.Fatalf("last message = %+v", last)
	}
	st, err := e.svc.GetSettings(ctx, e.alice, e.aliceSes)
	if err != nil || !tgOf(t, st).Connected || tgOf(t, st).ReconnectNeeded {
		t.Fatalf("settings = %+v, err %v", tgOf(t, st), err)
	}
}

func TestConfirm_SendFailureStillLinks(t *testing.T) {
	e := newTgEnv(t)
	p, challenge := e.pair(t, e.alice, e.aliceSes, aliceChat)
	e.client.QueueSendError(telegram.ErrUnknown)
	if _, err := e.svc.ConfirmChannelLink(context.Background(), e.alice, e.aliceSes,
		model.ConfirmChannelLinkRequest{Provider: model.ProviderTelegram, VerificationId: p.ID.String(), Code: challenge}); err != nil {
		t.Fatalf("a failed reply failed the confirmation: %v", err)
	}
	if l, _ := e.tg.Link(context.Background(), e.alice); l == nil {
		t.Fatal("no link")
	}
}

func TestConfirm_RequiresSession(t *testing.T) {
	e := newTgEnv(t)
	p, challenge := e.pair(t, e.alice, e.aliceSes, aliceChat)
	delete(e.users.sessions, e.aliceSes)
	_, err := e.svc.ConfirmChannelLink(context.Background(), e.alice, e.aliceSes,
		model.ConfirmChannelLinkRequest{Provider: model.ProviderTelegram, VerificationId: p.ID.String(), Code: challenge})
	requireCode(t, err, errs.CodeNotificationSessionRequired)
	if l, _ := e.tg.Link(context.Background(), e.alice); l != nil {
		t.Fatal("linked without a live session")
	}
}

func TestConfirm_WrongCodeFiveTimesDeletesPairing(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	p, challenge := e.pair(t, e.alice, e.aliceSes, aliceChat)
	wrong := "000000"
	if challenge == wrong {
		wrong = "111111"
	}
	req := model.ConfirmChannelLinkRequest{Provider: model.ProviderTelegram, VerificationId: p.ID.String(), Code: wrong}
	for i := 1; i <= 5; i++ {
		_, err := e.svc.ConfirmChannelLink(ctx, e.alice, e.aliceSes, req)
		requireCode(t, err, errs.CodeNotificationPairingCodeInvalid)
		got, _ := e.tg.Pairing(ctx, e.alice)
		if i < 5 && (got == nil || got.Attempts != i) {
			t.Fatalf("after %d wrong codes: %+v", i, got)
		}
		if i == 5 && got != nil {
			t.Fatalf("the fifth wrong code kept the pairing: %+v", got)
		}
	}
	req.Code = challenge
	_, err := e.svc.ConfirmChannelLink(ctx, e.alice, e.aliceSes, req)
	requireCode(t, err, errs.CodeNotificationPairingNotFound)
}

func TestConfirm_WrongPairingIDRefused(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	old, oldChallenge := e.pair(t, e.alice, e.aliceSes, aliceChat)
	current, _ := e.pair(t, e.alice, e.aliceSes, aliceChat)
	if old.ID.Equal(current.ID) {
		t.Fatal("a new /start kept the pairing id")
	}
	_, err := e.svc.ConfirmChannelLink(ctx, e.alice, e.aliceSes,
		model.ConfirmChannelLinkRequest{Provider: model.ProviderTelegram, VerificationId: old.ID.String(), Code: oldChallenge})
	requireCode(t, err, errs.CodeNotificationPairingNotFound)
	if got, _ := e.tg.Pairing(ctx, e.alice); got == nil || !got.ID.Equal(current.ID) {
		t.Fatalf("the current pairing was touched: %+v", got)
	}
	// Another user's pairing id is just as unknown.
	bobs, bobChallenge := e.pair(t, e.bob, e.bobSes, bobChat)
	_, err = e.svc.ConfirmChannelLink(ctx, e.alice, e.aliceSes,
		model.ConfirmChannelLinkRequest{Provider: model.ProviderTelegram, VerificationId: bobs.ID.String(), Code: bobChallenge})
	requireCode(t, err, errs.CodeNotificationPairingNotFound)
}

func TestConfirm_ExpiredOrFencedPairingRefused(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	p, challenge := e.pair(t, e.alice, e.aliceSes, aliceChat)
	e.users.gens[e.alice]++
	_, err := e.svc.ConfirmChannelLink(ctx, e.alice, e.aliceSes,
		model.ConfirmChannelLinkRequest{Provider: model.ProviderTelegram, VerificationId: p.ID.String(), Code: challenge})
	requireCode(t, err, errs.CodeNotificationPairingNotFound)
	if got, _ := e.tg.Pairing(ctx, e.alice); got != nil {
		t.Fatal("a pairing from before a reclaim survived")
	}

	p, challenge = e.pair(t, e.alice, e.aliceSes, aliceChat)
	e.advance(t, 10*time.Minute)
	_, err = e.svc.ConfirmChannelLink(ctx, e.alice, e.aliceSes,
		model.ConfirmChannelLinkRequest{Provider: model.ProviderTelegram, VerificationId: p.ID.String(), Code: challenge})
	requireCode(t, err, errs.CodeNotificationPairingNotFound)
}

func TestConfirm_MovesChatFromOtherUser(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	bobLink := e.connect(t, e.bob, e.bobSes, aliceChat)
	bobWarning := e.pendingDelivery(t, e.bob, bobLink.ID)

	e.connect(t, e.alice, e.aliceSes, aliceChat)
	if l, _ := e.tg.Link(ctx, e.bob); l != nil {
		t.Fatalf("the other user kept the chat: %+v", l)
	}
	if got := e.deliveryStatus(t, bobWarning); got != model.DeliverySkipped {
		t.Fatalf("the other user's pending delivery is %s", got)
	}
}

// The chat is unique across bots, so a link made with an earlier bot is
// replaced too, and its unsent deliveries are skipped with it.
func TestConfirm_MovesChatLinkedUnderAnEarlierBot(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	bobLink := e.connect(t, e.bob, e.bobSes, aliceChat)
	bobWarning := e.pendingDelivery(t, e.bob, bobLink.ID)

	e.svc.SetBot(telegram.Bot{ID: tgBot.ID + 1, Username: "new_bot"})
	// The fake keeps updates the old bot already confirmed; start past them.
	if err := e.tg.SetOffset(ctx, tgBot.ID+1, e.nextID+1, tgNow); err != nil {
		t.Fatal(err)
	}
	l := e.connect(t, e.alice, e.aliceSes, aliceChat)
	if l.BotID != tgBot.ID+1 {
		t.Fatalf("link = %+v", l)
	}
	if got, _ := e.tg.Link(ctx, e.bob); got != nil {
		t.Fatalf("the earlier bot's link survived: %+v", got)
	}
	if got := e.deliveryStatus(t, bobWarning); got != model.DeliverySkipped {
		t.Fatalf("the earlier bot's pending delivery is %s", got)
	}
}

func TestConfirm_RelinkSkipsOwnOldLink(t *testing.T) {
	e := newTgEnv(t)
	old := e.connect(t, e.alice, e.aliceSes, aliceChat)
	warning := e.pendingDelivery(t, e.alice, old.ID)
	l := e.connect(t, e.alice, e.aliceSes, bobChat)
	if l.ChatID != bobChat {
		t.Fatalf("link = %+v", l)
	}
	if got := e.deliveryStatus(t, warning); got != model.DeliverySkipped {
		t.Fatalf("delivery to the old chat is %s", got)
	}
}

func TestCancel_DeletesOnlyThatPairing(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	p, _ := e.pair(t, e.alice, e.aliceSes, aliceChat)
	if _, err := e.svc.CancelChannelLink(ctx, e.alice, model.CancelChannelLinkRequest{Provider: model.ProviderTelegram, VerificationId: vo.NewId().String()}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.tg.Pairing(ctx, e.alice); got == nil {
		t.Fatal("another id cancelled the pairing")
	}
	bobs, _ := e.pair(t, e.bob, e.bobSes, bobChat)
	if _, err := e.svc.CancelChannelLink(ctx, e.alice, model.CancelChannelLinkRequest{Provider: model.ProviderTelegram, VerificationId: bobs.ID.String()}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.tg.Pairing(ctx, e.bob); got == nil {
		t.Fatal("a user cancelled another user's pairing")
	}
	if _, err := e.svc.CancelChannelLink(ctx, e.alice, model.CancelChannelLinkRequest{Provider: model.ProviderTelegram, VerificationId: p.ID.String()}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.tg.Pairing(ctx, e.alice); got != nil {
		t.Fatal("the pairing survived its cancel")
	}
}

func TestDisconnect_WorksWithoutToken(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	l := e.connect(t, e.alice, e.aliceSes, aliceChat)
	warning := e.pendingDelivery(t, e.alice, l.ID)

	tokenless := notification.NewService(notification.Deps{
		Repo: e.repo, Destinations: e.tg.r, Users: e.users, Tx: e.db.TX, Clock: e.clock,
	})
	st, err := tokenless.GetSettings(ctx, e.alice, e.aliceSes)
	if err != nil || tgOf(t, st).Available || !tgOf(t, st).Connected {
		t.Fatalf("settings = %+v, err %v", tgOf(t, st), err)
	}
	if _, err := tokenless.DisconnectChannel(ctx, e.alice, disconnectTelegram); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.tg.Link(ctx, e.alice); got != nil {
		t.Fatal("link survived disconnect")
	}
	if got := e.deliveryStatus(t, warning); got != model.DeliverySkipped {
		t.Fatalf("pending delivery is %s", got)
	}
	if _, err := tokenless.DisconnectChannel(ctx, e.alice, disconnectTelegram); err != nil {
		t.Fatalf("disconnect with nothing linked: %v", err)
	}
}

func TestRevokeAllForUser(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	l := e.connect(t, e.alice, e.aliceSes, aliceChat)
	warning := e.pendingDelivery(t, e.alice, l.ID)
	e.pair(t, e.alice, e.aliceSes, bobChat)
	code := e.createCode(t, e.alice, e.aliceSes)
	bobLink := e.connect(t, e.bob, e.bobSes, 2002)

	if err := e.db.TX.WithTx(ctx, func(ctx context.Context) error {
		return e.svc.RevokeAllForUser(ctx, e.alice)
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.tg.Link(ctx, e.alice); got != nil {
		t.Fatal("link survived")
	}
	if got, _ := e.tg.Pairing(ctx, e.alice); got != nil {
		t.Fatal("pairing survived")
	}
	if got := e.deliveryStatus(t, warning); got != model.DeliverySkipped {
		t.Fatalf("pending delivery is %s", got)
	}
	if got, _ := e.tg.Link(ctx, e.bob); got == nil || !got.ID.Equal(bobLink.ID) {
		t.Fatal("another user's link was revoked")
	}
	e.client.QueueUpdates(e.update(aliceChat, "private", "/start "+code))
	e.run(t)
	if got, _ := e.tg.Pairing(ctx, e.alice); got != nil {
		t.Fatal("a link code survived the revocation")
	}
}

func TestSettings_ReconnectNeededForAnotherBot(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	e.connect(t, e.alice, e.aliceSes, aliceChat)
	e.svc.SetBot(telegram.Bot{ID: tgBot.ID + 1, Username: "new_bot"})
	st, err := e.svc.GetSettings(ctx, e.alice, e.aliceSes)
	if err != nil || !tgOf(t, st).Connected || !tgOf(t, st).ReconnectNeeded {
		t.Fatalf("settings = %+v, err %v", tgOf(t, st), err)
	}
}

func TestCleanDisplayName_DropsControlAndFormatCharacters(t *testing.T) {
	got := notification.CleanDisplayNameForTest(" Ali‮ce​\x07 ⁦Bob⁩ ", 64)
	if got != "Alice Bob" {
		t.Fatalf("cleaned = %q, want %q", got, "Alice Bob")
	}
}

// The clock is read once the user row lock is held: a request that waited on
// it gets a full-length code, and a pairing that expired meanwhile is refused.
func TestLink_ClockReadAfterTheUserLock(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	wait := 3 * time.Minute
	e.users.onLock = func() { e.clock.t = e.clock.t.Add(wait); e.users.onLock = nil }
	res, err := e.svc.StartChannelLink(ctx, e.alice, e.aliceSes, startTelegram)
	if err != nil {
		t.Fatal(err)
	}
	if want := tgNow.Add(wait + 10*time.Minute).Format("2006-01-02 15:04:05"); res.ExpiresAt != want {
		t.Fatalf("expiresAt = %s, want %s", res.ExpiresAt, want)
	}
	e.advance(t, 0)

	p, challenge := e.pair(t, e.alice, e.aliceSes, aliceChat)
	until := p.ExpiresAt.Sub(e.clock.t)
	e.users.onLock = func() { e.clock.t = e.clock.t.Add(until); e.users.onLock = nil }
	_, err = e.svc.ConfirmChannelLink(ctx, e.alice, e.aliceSes,
		model.ConfirmChannelLinkRequest{Provider: model.ProviderTelegram, VerificationId: p.ID.String(), Code: challenge})
	requireCode(t, err, errs.CodeNotificationPairingNotFound)
	if got, _ := e.tg.Pairing(ctx, e.alice); got != nil {
		t.Fatal("a pairing that expired while waiting for the lock survived")
	}
}

// A new Connect replaces only the earlier deep link: a challenge the bot
// already sent stays usable.
func TestCreateLink_KeepsAChallengeAlreadyShown(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	p, challenge := e.pair(t, e.alice, e.aliceSes, aliceChat)
	e.createCode(t, e.alice, e.aliceSes)
	if got, _ := e.tg.Pairing(ctx, e.alice); got == nil || !got.ID.Equal(p.ID) {
		t.Fatalf("a new Connect replaced the challenge: %+v", got)
	}
	if _, err := e.svc.ConfirmChannelLink(ctx, e.alice, e.aliceSes,
		model.ConfirmChannelLinkRequest{Provider: model.ProviderTelegram, VerificationId: p.ID.String(), Code: challenge}); err != nil {
		t.Fatalf("the earlier challenge was refused: %v", err)
	}
	if l, _ := e.tg.Link(ctx, e.alice); l == nil || l.ChatID != aliceChat {
		t.Fatalf("link = %+v", l)
	}
}

// The Inbox and unknown names are refused on every link route before any
// write, with the catalogued code.
func TestChannelRoutes_RefuseUnsupportedProviders(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	id := vo.NewId().String()
	for _, provider := range []string{model.ChannelInbox, "whatsapp", "Telegram"} {
		_, err := e.svc.StartChannelLink(ctx, e.alice, e.aliceSes, model.StartChannelLinkRequest{Provider: provider})
		requireCode(t, err, errs.CodeNotificationChannelUnsupported)
		_, err = e.svc.ConfirmChannelLink(ctx, e.alice, e.aliceSes, model.ConfirmChannelLinkRequest{Provider: provider, VerificationId: id, Code: "123456"})
		requireCode(t, err, errs.CodeNotificationChannelUnsupported)
		_, err = e.svc.CancelChannelLink(ctx, e.alice, model.CancelChannelLinkRequest{Provider: provider, VerificationId: id})
		requireCode(t, err, errs.CodeNotificationChannelUnsupported)
		_, err = e.svc.DisconnectChannel(ctx, e.alice, model.DisconnectChannelRequest{Provider: provider})
		requireCode(t, err, errs.CodeNotificationChannelUnsupported)
	}
	_, err := e.svc.StartChannelLink(ctx, e.alice, e.aliceSes, model.StartChannelLinkRequest{})
	if ve, ok := errs.AsValidation(err); !ok || len(ve.Fields) != 1 || ve.Fields[0].Key != "provider" {
		t.Fatalf("blank provider: err = %v", err)
	}
}
