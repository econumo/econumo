package notification_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/notification"
)

func TestPoller_StartCreatesPairingAndSendsChallenge(t *testing.T) {
	e := newTgEnv(t)
	e.users.langs[e.alice] = "de"
	code := e.createCode(t, e.alice, e.aliceSes)
	u := e.update(aliceChat, "private", "/start "+code)
	e.client.QueueUpdates(u)
	e.run(t)

	sent := e.client.Sent()
	if len(sent) != 1 || sent[0].ChatID != aliceChat {
		t.Fatalf("sent = %+v", sent)
	}
	challenge := challengeRe.FindString(sent[0].Text)
	if challenge == "" || !contains(sent[0].Text, "Econumo") {
		t.Fatalf("challenge message = %q", sent[0].Text)
	}
	if contains(sent[0].Text, "Your Econumo code") {
		t.Fatalf("reply not in the user's language: %q", sent[0].Text)
	}
	p, err := e.tg.Pairing(context.Background(), e.alice)
	if err != nil || p == nil {
		t.Fatalf("pairing = %+v, err %v", p, err)
	}
	if p.ChatID != aliceChat || p.BotID != tgBot.ID || p.DisplayName != "Chat Person" || p.Attempts != 0 ||
		!p.ExpiresAt.Equal(tgNow.Add(10*time.Minute)) {
		t.Fatalf("pairing = %+v", p)
	}
	if len(p.ChallengeHash) != 64 || contains(p.ChallengeHash, challenge) {
		t.Fatalf("challenge stored in the clear: %q", p.ChallengeHash)
	}
	if off, _ := e.offset(t); off != u.ID+1 {
		t.Fatalf("offset = %d, want %d", off, u.ID+1)
	}
}

func TestPoller_DisplayNameDropsControlCharacters(t *testing.T) {
	e := newTgEnv(t)
	code := e.createCode(t, e.alice, e.aliceSes)
	u := e.update(aliceChat, "private", "/start "+code)
	u.FromName = "Ann\x00a\u200b\nB" + strings.Repeat("x", 100)
	e.client.QueueUpdates(u)
	e.run(t)
	p, err := e.tg.Pairing(context.Background(), e.alice)
	if err != nil || p == nil {
		t.Fatalf("pairing = %+v, err %v", p, err)
	}
	if strings.ContainsAny(p.DisplayName, "\x00\n") || utf8.RuneCountInString(p.DisplayName) != 64 || !strings.HasPrefix(p.DisplayName, "Anna") {
		t.Fatalf("display name = %q", p.DisplayName)
	}
}

func TestPoller_StartExpiredCode(t *testing.T) {
	e := newTgEnv(t)
	code := e.createCode(t, e.alice, e.aliceSes)
	e.advance(t, 10*time.Minute)
	e.client.QueueUpdates(e.update(aliceChat, "private", "/start "+code))
	e.run(t)
	if got := lastText(t, e.client); !contains(got, "This link has expired") {
		t.Fatalf("reply = %q", got)
	}
	if p, _ := e.tg.Pairing(context.Background(), e.alice); p != nil {
		t.Fatalf("pairing created: %+v", p)
	}
}

func TestPoller_StartRefusedAfterReclaimOrDeactivation(t *testing.T) {
	e := newTgEnv(t)
	code := e.createCode(t, e.alice, e.aliceSes)
	e.users.gens[e.alice]++
	e.client.QueueUpdates(e.update(aliceChat, "private", "/start "+code))
	e.run(t)
	if p, _ := e.tg.Pairing(context.Background(), e.alice); p != nil {
		t.Fatal("a code from before the generation bump paired")
	}

	code = e.createCode(t, e.alice, e.aliceSes)
	e.users.inactive[e.alice] = true
	e.client.QueueUpdates(e.update(aliceChat, "private", "/start "+code))
	e.run(t)
	if p, _ := e.tg.Pairing(context.Background(), e.alice); p != nil {
		t.Fatal("an inactive user paired")
	}
	if got := lastText(t, e.client); !contains(got, "This link has expired") {
		t.Fatalf("reply = %q", got)
	}
}

func TestPoller_IgnoresGroupChats(t *testing.T) {
	e := newTgEnv(t)
	code := e.createCode(t, e.alice, e.aliceSes)
	group := e.update(-5001, "group", "/start "+code)
	empty := e.update(0, "", "")
	e.client.QueueUpdates(group, empty)
	e.run(t)
	if sent := e.client.Sent(); len(sent) != 0 {
		t.Fatalf("replied to a group: %+v", sent)
	}
	if p, _ := e.tg.Pairing(context.Background(), e.alice); p != nil {
		t.Fatal("a group chat paired")
	}
	if off, _ := e.offset(t); off != empty.ID+1 {
		t.Fatalf("offset = %d, want %d", off, empty.ID+1)
	}
	// The code was not consumed by the group message.
	e.client.QueueUpdates(e.update(aliceChat, "private", "/start "+code))
	e.run(t)
	if p, _ := e.tg.Pairing(context.Background(), e.alice); p == nil {
		t.Fatal("the code no longer pairs")
	}
}

func TestPoller_HelpForOtherMessages(t *testing.T) {
	e := newTgEnv(t)
	e.client.QueueUpdates(e.update(aliceChat, "private", "hello"), e.update(aliceChat, "private", "/start"))
	e.run(t)
	sent := e.client.Sent()
	if len(sent) != 2 || sent[0].Text != sent[1].Text || sent[0].Text == "" {
		t.Fatalf("sent = %+v", sent)
	}
}

func TestPoller_StopRemovesOnlyThatBotChat(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	aliceLink := e.connect(t, e.alice, e.aliceSes, aliceChat)
	warning := e.pendingDelivery(t, e.alice, aliceLink.ID)
	e.connect(t, e.bob, e.bobSes, bobChat)
	e.pair(t, e.bob, e.bobSes, aliceChat)

	e.client.QueueUpdates(e.update(aliceChat, "private", "/stop@econumo_test_bot"))
	e.run(t)
	if l, _ := e.tg.Link(ctx, e.alice); l != nil {
		t.Fatal("/stop kept the link")
	}
	if l, _ := e.tg.Link(ctx, e.bob); l == nil {
		t.Fatal("/stop removed another chat's link")
	}
	if p, _ := e.tg.Pairing(ctx, e.bob); p != nil {
		t.Fatal("/stop kept the chat's pending pairing")
	}
	if got := e.deliveryStatus(t, warning); got != "skipped" {
		t.Fatalf("pending delivery is %s", got)
	}
	if got := lastText(t, e.client); got == "" {
		t.Fatal("no stop reply")
	}

	// The same chat under another bot is not this bot's to drop.
	e.svc.SetBot(telegram.Bot{ID: tgBot.ID + 1, Username: "other_bot"})
	e.client.QueueUpdates(e.update(bobChat, "private", "/stop"))
	e.run(t)
	if l, _ := e.tg.Link(ctx, e.bob); l == nil {
		t.Fatal("another bot's /stop removed the link")
	}
}

func TestPoller_StaleOffsetCleared(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	if err := e.tg.SetOffset(ctx, tgBot.ID, 50, tgNow.Add(-7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	offs := e.client.Offsets()
	if len(offs) != 1 || offs[0] != nil {
		t.Fatalf("offsets = %v, want one nil", offs)
	}
	if _, at := e.offset(t); !at.IsZero() {
		t.Fatal("the stale offset was not cleared")
	}

	u := e.update(aliceChat, "private", "hi")
	u.ID = 9
	e.client.QueueUpdates(u)
	e.run(t)
	if off, _ := e.offset(t); off != 10 {
		t.Fatalf("offset = %d, want 10 (set by the first update after the clear)", off)
	}
}

func TestPoller_FreshOffsetIsSent(t *testing.T) {
	e := newTgEnv(t)
	if err := e.tg.SetOffset(context.Background(), tgBot.ID, 50, tgNow.Add(-5*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	offs := e.client.Offsets()
	if len(offs) != 1 || offs[0] == nil || *offs[0] != 50 {
		t.Fatalf("offsets = %v", offs)
	}
}

func TestPoller_StaleOffsetClearIsFenced(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	if err := e.tg.SetOffset(ctx, tgBot.ID, 50, tgNow.Add(-7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	lost := func(context.Context) error { return notification.ErrLeaseLost }
	if err := e.poller.RunOnce(ctx, lost); !errors.Is(err, notification.ErrLeaseLost) {
		t.Fatalf("err = %v", err)
	}
	if off, _ := e.offset(t); off != 50 {
		t.Fatal("cleared without the lease")
	}
	if len(e.client.Offsets()) != 0 {
		t.Fatal("polled without the lease")
	}
}

func TestPoller_SkipsUpdateBelowOffset(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	code := e.createCode(t, e.alice, e.aliceSes)
	first := e.update(aliceChat, "private", "/start "+code)
	second := e.update(bobChat, "private", "hello")
	e.client.QueueUpdates(first, second)
	// Another worker committed the first update between this poll and its
	// processing.
	calls := 0
	fence := func(ctx context.Context) error {
		calls++
		if calls == 1 {
			if err := e.tg.SetOffset(ctx, tgBot.ID, first.ID+1, e.clock.Now()); err != nil {
				return err
			}
		}
		return e.fence(ctx)
	}
	if err := e.poller.RunOnce(ctx, fence); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.tg.Pairing(ctx, e.alice); p != nil {
		t.Fatal("an already processed update ran again")
	}
	sent := e.client.Sent()
	if len(sent) != 1 || sent[0].ChatID != bobChat {
		t.Fatalf("sent = %+v", sent)
	}
	if off, _ := e.offset(t); off != second.ID+1 {
		t.Fatalf("offset = %d", off)
	}
}

func TestPoller_EffectAndOffsetAtomic(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	aliceCode := e.createCode(t, e.alice, e.aliceSes)
	bobCode := e.createCode(t, e.bob, e.bobSes)
	first := e.update(aliceChat, "private", "/start "+aliceCode)
	second := e.update(bobChat, "private", "/start "+bobCode)
	e.client.QueueUpdates(first, second)

	// The lease is taken over after the first update committed.
	calls := 0
	fence := func(ctx context.Context) error {
		calls++
		if calls == 2 {
			return notification.ErrLeaseLost
		}
		return e.fence(ctx)
	}
	if err := e.poller.RunOnce(ctx, fence); !errors.Is(err, notification.ErrLeaseLost) {
		t.Fatalf("err = %v", err)
	}
	if p, _ := e.tg.Pairing(ctx, e.alice); p == nil {
		t.Fatal("the committed update lost its effect")
	}
	if p, _ := e.tg.Pairing(ctx, e.bob); p != nil {
		t.Fatal("the fenced update took effect")
	}
	if off, _ := e.offset(t); off != first.ID+1 {
		t.Fatalf("offset = %d, want %d", off, first.ID+1)
	}
	if sent := e.client.Sent(); len(sent) != 1 || sent[0].ChatID != aliceChat {
		t.Fatalf("sent = %+v", sent)
	}

	// A real takeover refuses the very first write.
	if _, ok, err := e.lease.Acquire(ctx, "w2", tgNow.Add(3*time.Minute)); err != nil || !ok {
		t.Fatalf("takeover: ok=%v err=%v", ok, err)
	}
	e.clock.t = tgNow.Add(3 * time.Minute)
	if err := e.poller.RunOnce(ctx, e.fence); !errors.Is(err, notification.ErrLeaseLost) {
		t.Fatalf("err = %v", err)
	}
	if p, _ := e.tg.Pairing(ctx, e.bob); p != nil {
		t.Fatal("a stale worker wrote")
	}
	if off, _ := e.offset(t); off != first.ID+1 {
		t.Fatalf("offset = %d", off)
	}
}

// An update whose handling keeps failing is confirmed without effect after a
// few tries, so it cannot hold back the updates behind it.
func TestPoller_SkipsAnUpdateThatKeepsFailing(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	code := e.createCode(t, e.alice, e.aliceSes)
	stuck := e.update(aliceChat, "private", "/start "+code)
	next := e.update(bobChat, "private", "hello")
	e.client.QueueUpdates(stuck, next)
	boom := errors.New("boom")
	e.users.genErr = boom

	for i := range 2 {
		if err := e.poller.RunOnce(ctx, e.fence); !errors.Is(err, boom) {
			t.Fatalf("run %d: err = %v", i, err)
		}
	}
	// a lost lease is not a failure of the update
	for range 3 {
		lost := func(context.Context) error { return notification.ErrLeaseLost }
		if err := e.poller.RunOnce(ctx, lost); !errors.Is(err, notification.ErrLeaseLost) {
			t.Fatalf("err = %v", err)
		}
	}
	if err := e.poller.RunOnce(ctx, e.fence); !errors.Is(err, boom) {
		t.Fatalf("third failure: err = %v", err)
	}
	if off, at := e.offset(t); !at.IsZero() {
		t.Fatalf("offset moved before the skip: %d", off)
	}

	e.run(t)
	if p, _ := e.tg.Pairing(ctx, e.alice); p != nil {
		t.Fatal("the skipped update took effect")
	}
	sent := e.client.Sent()
	if len(sent) != 1 || sent[0].ChatID != bobChat {
		t.Fatalf("sent = %+v", sent)
	}
	if off, _ := e.offset(t); off != next.ID+1 {
		t.Fatalf("offset = %d, want %d", off, next.ID+1)
	}
}

// Each bot keeps its own update cursor: switching to another bot and back
// resumes the first bot where it stopped and never hands it the other's.
func TestPoller_CursorPerBotAcrossASwitch(t *testing.T) {
	e := newTgEnv(t)
	ctx := context.Background()
	first := e.update(aliceChat, "private", "hello")
	e.client.QueueUpdates(first)
	e.run(t)
	e.run(t) // drops the confirmed update from the fake
	if off, _ := e.offset(t); off != first.ID+1 {
		t.Fatalf("bot A offset = %d, want %d", off, first.ID+1)
	}

	other := telegram.Bot{ID: tgBot.ID + 1, Username: "other_bot"}
	e.svc.SetBot(other)
	e.client.SetBot(other)
	b := telegram.Update{ID: 9000, ChatID: bobChat, ChatType: "private", FromName: "B", Text: "hello"}
	e.client.QueueUpdates(b)
	e.run(t)
	offs := e.client.Offsets()
	if last := offs[len(offs)-1]; last != nil {
		t.Fatalf("bot B polled with bot A's offset %d", *last)
	}
	if off, _, _ := e.tg.Offset(ctx, other.ID); off != b.ID+1 {
		t.Fatalf("bot B offset = %d, want %d", off, b.ID+1)
	}
	if off, _ := e.offset(t); off != first.ID+1 {
		t.Fatalf("bot A offset moved to %d while bot B polled", off)
	}

	e.svc.SetBot(tgBot)
	e.client.SetBot(tgBot)
	e.run(t)
	offs = e.client.Offsets()
	if last := offs[len(offs)-1]; last == nil || *last != first.ID+1 {
		t.Fatalf("bot A resumed with offset %v, want %d", last, first.ID+1)
	}
}
