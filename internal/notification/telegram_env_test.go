package notification_test

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

var (
	tgNow = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	tgBot = telegram.Bot{ID: 777, Username: "econumo_test_bot"}
)

const (
	aliceChat int64 = 1001
	bobChat   int64 = 1002
)

type movingClock struct{ t time.Time }

func (c *movingClock) Now() time.Time { return c.t }

// tgEnv runs the linking flow over the real repositories, so rollbacks, the
// ON CONFLICT replacements and the chat-unique move are the database's.
type tgEnv struct {
	db       *dbtest.DB
	f        *fixture.Builder
	svc      *notification.Service
	poller   *notification.Poller
	users    *fakeUsers
	client   *telegram.Fake
	repo     *notificationrepo.Repo
	tg       tgStore
	lease    *notificationrepo.Lease
	clock    *movingClock
	alice    vo.Id
	bob      vo.Id
	aliceSes vo.Id
	bobSes   vo.Id
	leaseGen int64
	nextID   int64
}

func newTgEnv(t *testing.T) *tgEnv {
	t.Helper()
	db := dbtest.New(t)
	f := fixture.New(t, db)
	e := &tgEnv{
		db: db, f: f,
		users:  newFakeUsers(),
		client: telegram.NewFake(tgBot),
		repo:   notificationrepo.NewRepo(db.Engine, db.TX),
		tg:     newTgStore(notificationrepo.NewDestinationRepo(db.Engine, db.TX)),
		lease:  notificationrepo.NewLease(db.Engine, db.TX),
		clock:  &movingClock{tgNow},
		alice:  vo.MustParseId(f.User(fixture.User{Email: "alice@example.test"})),
		bob:    vo.MustParseId(f.User(fixture.User{Email: "bob@example.test"})),
		nextID: 100,
	}
	e.aliceSes, e.bobSes = vo.NewId(), vo.NewId()
	e.users.sessions[e.aliceSes] = e.alice
	e.users.sessions[e.bobSes] = e.bob
	e.svc = notification.NewService(notification.Deps{
		Repo: e.repo, Destinations: e.tg.r, Users: e.users, Tx: db.TX, Clock: e.clock,
		TelegramAvailable: true, TelegramClient: e.client,
		Background: func(f func()) { f() },
	})
	e.svc.SetBot(tgBot)
	e.poller = notification.NewPoller(e.svc)
	gen, ok, err := e.lease.Acquire(context.Background(), "w1", tgNow)
	if err != nil || !ok {
		t.Fatalf("acquire lease: ok=%v err=%v", ok, err)
	}
	e.leaseGen = gen
	return e
}

func (e *tgEnv) fence(ctx context.Context) error {
	return e.lease.Fence(ctx, "w1", e.leaseGen, e.clock.Now())
}

// advance moves the clock and renews the worker lease past it.
func (e *tgEnv) advance(t *testing.T, d time.Duration) {
	t.Helper()
	e.clock.t = e.clock.t.Add(d)
	gen, ok, err := e.lease.Acquire(context.Background(), "w1", e.clock.t)
	if err != nil || !ok {
		t.Fatalf("renew lease: ok=%v err=%v", ok, err)
	}
	e.leaseGen = gen
}

func (e *tgEnv) run(t *testing.T) {
	t.Helper()
	if err := e.poller.RunOnce(context.Background(), e.fence); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
}

func (e *tgEnv) update(chatID int64, chatType, text string) telegram.Update {
	e.nextID++
	return telegram.Update{ID: e.nextID, ChatID: chatID, ChatType: chatType, FromName: "Chat Person", Text: text}
}

// createCode returns the start code of a fresh deep link for the user.
func (e *tgEnv) createCode(t *testing.T, userID, tokenID vo.Id) string {
	t.Helper()
	res, err := e.svc.StartChannelLink(context.Background(), userID, tokenID, startTelegram)
	if err != nil {
		t.Fatalf("StartChannelLink: %v", err)
	}
	u, err := url.Parse(res.Url)
	if err != nil || u.Scheme != "https" || u.Host != "t.me" || len(u.Path) < 2 {
		t.Fatalf("deep link %q: %v", res.Url, err)
	}
	code := u.Query().Get("start")
	if len(code) != 43 {
		t.Fatalf("start code length %d", len(code))
	}
	return code
}

var challengeRe = regexp.MustCompile(`\b\d{6}\b`)

// pair walks a user through the deep link and /start, returning the pending
// pairing and the challenge the bot sent.
func (e *tgEnv) pair(t *testing.T, userID, tokenID vo.Id, chatID int64) (*tgPairing, string) {
	t.Helper()
	code := e.createCode(t, userID, tokenID)
	before := len(e.client.Sent())
	e.client.QueueUpdates(e.update(chatID, "private", "/start "+code))
	e.run(t)
	sent := e.client.Sent()
	if len(sent) != before+1 || sent[len(sent)-1].ChatID != chatID {
		t.Fatalf("challenge not sent: %+v", sent)
	}
	challenge := challengeRe.FindString(sent[len(sent)-1].Text)
	if challenge == "" {
		t.Fatalf("no 6-digit challenge in %q", sent[len(sent)-1].Text)
	}
	p, err := e.tg.Pairing(context.Background(), userID)
	if err != nil || p == nil {
		t.Fatalf("pairing: %+v, err %v", p, err)
	}
	return p, challenge
}

func (e *tgEnv) connect(t *testing.T, userID, tokenID vo.Id, chatID int64) *tgLink {
	t.Helper()
	p, challenge := e.pair(t, userID, tokenID, chatID)
	if _, err := e.svc.ConfirmChannelLink(context.Background(), userID, tokenID,
		model.ConfirmChannelLinkRequest{Provider: model.ProviderTelegram, VerificationId: p.ID.String(), Code: challenge}); err != nil {
		t.Fatalf("ConfirmChannelLink: %v", err)
	}
	l, err := e.tg.Link(context.Background(), userID)
	if err != nil || l == nil {
		t.Fatalf("link: %+v, err %v", l, err)
	}
	return l
}

// pendingDelivery stores an active warning of the user with a pending
// Telegram delivery bound to linkID.
func (e *tgEnv) pendingDelivery(t *testing.T, userID, linkID vo.Id) vo.Id {
	t.Helper()
	ctx := context.Background()
	account := vo.MustParseId(e.f.Account(fixture.Account{UserID: userID.String()}))
	date := tgNow.AddDate(0, 0, 1)
	activated := tgNow
	n := &model.Notification{
		ID: vo.NewId(), UserID: userID, AccountID: account,
		Kind: model.NotificationKindLowBalance, State: model.NotificationActive,
		PaymentKind: model.PaymentKindTransaction, PaymentID: vo.NewId(),
		PaymentDate: &date, FirstSeenAt: tgNow, ActivatedAt: &activated, UpdatedAt: tgNow,
	}
	if err := e.repo.InsertLowBalance(ctx, n); err != nil {
		t.Fatal(err)
	}
	if err := e.repo.InsertDelivery(ctx, model.Delivery{
		NotificationID: n.ID, Provider: model.ProviderTelegram, DestinationID: linkID,
		Status: model.DeliveryPending, NextAttemptAt: tgNow,
	}); err != nil {
		t.Fatal(err)
	}
	return n.ID
}

func (e *tgEnv) deliveryStatus(t *testing.T, notificationID vo.Id) model.DeliveryStatus {
	t.Helper()
	ds, err := e.repo.Deliveries(context.Background(), notificationID)
	if err != nil || len(ds) != 1 {
		t.Fatalf("deliveries: %+v, err %v", ds, err)
	}
	return ds[0].Status
}

func (e *tgEnv) offset(t *testing.T) (int64, time.Time) {
	t.Helper()
	off, at, err := e.tg.Offset(context.Background(), tgBot.ID)
	if err != nil {
		t.Fatal(err)
	}
	return off, at
}

func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var ve *errs.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want validation error %s", err, code)
	}
	if ve.MsgCode == code {
		return
	}
	for _, f := range ve.Fields {
		if f.Code == code {
			return
		}
	}
	t.Fatalf("err = %+v, want code %s", ve, code)
}

func lastText(t *testing.T, c *telegram.Fake) string {
	t.Helper()
	sent := c.Sent()
	if len(sent) == 0 {
		t.Fatal("nothing sent")
	}
	return sent[len(sent)-1].Text
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }
