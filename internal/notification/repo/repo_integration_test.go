package repo_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

var t0 = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

type env struct {
	db      *dbtest.DB
	f       *fixture.Builder
	repo    *notificationrepo.Repo
	tg      *notificationrepo.TelegramRepo
	lease   *notificationrepo.Lease
	userID  vo.Id
	account vo.Id
}

func newEnv(t *testing.T) env {
	t.Helper()
	db := dbtest.New(t)
	f := fixture.New(t, db)
	user := f.User(fixture.User{})
	account := f.Account(fixture.Account{UserID: user})
	return env{
		db: db, f: f,
		repo:    notificationrepo.NewRepo(db.Engine, db.TX),
		tg:      notificationrepo.NewTelegramRepo(db.Engine, db.TX),
		lease:   notificationrepo.NewLease(db.Engine, db.TX),
		userID:  vo.MustParseId(user),
		account: vo.MustParseId(account),
	}
}

func (e env) notification(state model.NotificationState, kind model.PaymentKind, paymentID vo.Id, dueAtKey string) *model.Notification {
	date := t0.AddDate(0, 0, 2)
	amount := vo.NewDecimal("120.5")
	needed := vo.NewDecimal("20.25")
	return &model.Notification{
		ID: vo.NewId(), UserID: e.userID, AccountID: e.account,
		Kind: model.NotificationKindLowBalance, State: state,
		PaymentKind: kind, PaymentID: paymentID, DueAtKey: dueAtKey,
		PaymentDate: &date, Amount: &amount, Needed: &needed,
		FirstSeenAt: t0, UpdatedAt: t0,
	}
}

func (e env) transaction(t *testing.T) vo.Id {
	t.Helper()
	return vo.MustParseId(e.f.Transaction(fixture.Transaction{UserID: e.userID.String(), AccountID: e.account.String(), Amount: "10"}))
}

func (e env) delivery(nid vo.Id, status model.DeliveryStatus) model.Delivery {
	return model.Delivery{NotificationID: nid, Channel: model.ChannelTelegram, LinkID: vo.NewId(), Status: status, NextAttemptAt: t0}
}

func (e env) deliveryState(t *testing.T, nid vo.Id) (status, claimID string, found bool) {
	t.Helper()
	err := e.db.Raw.QueryRowContext(context.Background(),
		e.db.Rebind("SELECT status, claim_id FROM notification_deliveries WHERE notification_id = ?"), nid.String()).Scan(&status, &claimID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return status, claimID, true
}

func mustNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestRepo_InsertGetSaveRoundTrip(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	n := e.notification(model.NotificationCandidate, model.PaymentKindRecurring, vo.NewId(), "2026-12-07")
	mustNoErr(t, e.repo.Insert(ctx, n))

	got, err := e.repo.Get(ctx, n.ID)
	mustNoErr(t, err)
	if got.State != model.NotificationCandidate || got.DueAtKey != "2026-12-07" || got.Amount.String() != "120.5" || got.Needed.String() != "20.25" || !got.PaymentDate.Equal(*n.PaymentDate) {
		t.Fatalf("round trip mismatch: %+v", got)
	}

	activated := t0.Add(5 * time.Minute)
	got.State, got.ActivatedAt, got.Amount, got.UpdatedAt = model.NotificationActive, &activated, nil, activated
	mustNoErr(t, e.repo.Save(ctx, got))
	again, err := e.repo.Get(ctx, n.ID)
	mustNoErr(t, err)
	if again.State != model.NotificationActive || again.Amount != nil || again.ActivatedAt == nil || !again.ActivatedAt.Equal(activated) {
		t.Fatalf("save mismatch: %+v", again)
	}

	var nf *errs.NotFoundError
	if _, err := e.repo.Get(ctx, vo.NewId()); !errors.As(err, &nf) {
		t.Fatalf("Get unknown: want NotFound, got %v", err)
	}
	missing := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	if err := e.repo.Save(ctx, missing); !errors.As(err, &nf) {
		t.Fatalf("Save unknown: want NotFound, got %v", err)
	}
}

func TestRepo_ListForUserFiltersStates(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, s := range []model.NotificationState{model.NotificationCandidate, model.NotificationActive, model.NotificationResolved} {
		mustNoErr(t, e.repo.Insert(ctx, e.notification(s, model.PaymentKindTransaction, vo.NewId(), "")))
	}
	all, err := e.repo.ListForUser(ctx, e.userID)
	mustNoErr(t, err)
	some, err := e.repo.ListForUser(ctx, e.userID, model.NotificationActive, model.NotificationCandidate)
	mustNoErr(t, err)
	if len(all) != 3 || len(some) != 2 {
		t.Fatalf("all=%d some=%d, want 3 and 2", len(all), len(some))
	}
}

func TestRepo_InsertUniqueIdentity(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	payment := vo.NewId()
	mustNoErr(t, e.repo.Insert(ctx, e.notification(model.NotificationCandidate, model.PaymentKindRecurring, payment, "2026-12-07")))
	mustNoErr(t, e.repo.Insert(ctx, e.notification(model.NotificationCandidate, model.PaymentKindRecurring, payment, "2027-01-07")))
	err := e.db.TX.WithTx(ctx, func(ctx context.Context) error {
		return e.repo.Insert(ctx, e.notification(model.NotificationActive, model.PaymentKindRecurring, payment, "2026-12-07"))
	})
	if err == nil {
		t.Fatal("second insert of the same identity succeeded")
	}
}

func TestRepo_RekeyKeepsState(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	template, txID := vo.NewId(), vo.NewId()
	n := e.notification(model.NotificationActive, model.PaymentKindRecurring, template, "2026-12-07")
	mustNoErr(t, e.repo.Insert(ctx, n))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(n.ID, model.DeliverySent)))

	mustNoErr(t, e.repo.Rekey(ctx, template, "2026-12-07", txID, t0))

	got, err := e.repo.Get(ctx, n.ID)
	mustNoErr(t, err)
	if got.PaymentKind != model.PaymentKindTransaction || got.PaymentID != txID || got.DueAtKey != "" || got.State != model.NotificationActive {
		t.Fatalf("rekeyed row: %+v", got)
	}
	if status, _, ok := e.deliveryState(t, n.ID); !ok || status != string(model.DeliverySent) {
		t.Fatalf("delivery after rekey: %q found=%v", status, ok)
	}
	mustNoErr(t, e.repo.Rekey(ctx, vo.NewId(), "2026-12-07", vo.NewId(), t0))
}

func TestRepo_RekeyOntoExistingTransactionRowKeepsRecurringRow(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	template, txID := vo.NewId(), vo.NewId()
	recurring := e.notification(model.NotificationDismissed, model.PaymentKindRecurring, template, "2026-12-07")
	mustNoErr(t, e.repo.Insert(ctx, recurring))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(recurring.ID, model.DeliverySent)))
	conflicting := e.notification(model.NotificationCandidate, model.PaymentKindTransaction, txID, "")
	mustNoErr(t, e.repo.Insert(ctx, conflicting))

	err := e.db.TX.WithTx(ctx, func(ctx context.Context) error {
		return e.repo.Rekey(ctx, template, "2026-12-07", txID, t0)
	})
	mustNoErr(t, err)

	got, err := e.repo.Get(ctx, recurring.ID)
	mustNoErr(t, err)
	if got.PaymentID != txID || got.State != model.NotificationDismissed {
		t.Fatalf("recurring row after rekey: %+v", got)
	}
	var nf *errs.NotFoundError
	if _, err := e.repo.Get(ctx, conflicting.ID); !errors.As(err, &nf) {
		t.Fatalf("conflicting row should be gone, got %v", err)
	}
	if status, _, ok := e.deliveryState(t, recurring.ID); !ok || status != string(model.DeliverySent) {
		t.Fatalf("delivery after rekey: %q found=%v", status, ok)
	}
}

// TestRepo_RekeyResolvesConflictsPerRecipient: every user with write access
// holds their own rows for the same payment; each user's recurring row wins
// over THAT user's transaction row only.
func TestRepo_RekeyResolvesConflictsPerRecipient(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	member := vo.MustParseId(e.f.User(fixture.User{Email: "member@example.test"}))
	other := vo.MustParseId(e.f.User(fixture.User{Email: "other@example.test"}))
	template, txID := vo.NewId(), vo.NewId()
	as := func(user vo.Id, n *model.Notification) *model.Notification {
		n.UserID = user
		mustNoErr(t, e.repo.Insert(ctx, n))
		mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(n.ID, model.DeliverySent)))
		return n
	}
	ownerRecurring := as(e.userID, e.notification(model.NotificationDismissed, model.PaymentKindRecurring, template, "2026-12-07"))
	ownerTx := as(e.userID, e.notification(model.NotificationCandidate, model.PaymentKindTransaction, txID, ""))
	memberRecurring := as(member, e.notification(model.NotificationActive, model.PaymentKindRecurring, template, "2026-12-07"))
	otherTx := as(other, e.notification(model.NotificationActive, model.PaymentKindTransaction, txID, ""))

	err := e.db.TX.WithTx(ctx, func(ctx context.Context) error {
		return e.repo.Rekey(ctx, template, "2026-12-07", txID, t0)
	})
	mustNoErr(t, err)

	for _, c := range []struct {
		label string
		n     *model.Notification
		state model.NotificationState
	}{
		{"owner's recurring row", ownerRecurring, model.NotificationDismissed},
		{"member's recurring row", memberRecurring, model.NotificationActive},
		{"other's transaction row", otherTx, model.NotificationActive},
	} {
		got, err := e.repo.Get(ctx, c.n.ID)
		if err != nil || got.PaymentKind != model.PaymentKindTransaction || got.PaymentID != txID || got.DueAtKey != "" ||
			got.State != c.state || !got.UserID.Equal(c.n.UserID) {
			t.Fatalf("%s after rekey: %+v, %v", c.label, got, err)
		}
		if status, _, ok := e.deliveryState(t, c.n.ID); !ok || status != string(model.DeliverySent) {
			t.Fatalf("%s delivery after rekey: %q found=%v", c.label, status, ok)
		}
	}
	var nf *errs.NotFoundError
	if _, err := e.repo.Get(ctx, ownerTx.ID); !errors.As(err, &nf) {
		t.Fatalf("owner's transaction row should be gone, got %v", err)
	}
	if _, _, ok := e.deliveryState(t, ownerTx.ID); ok {
		t.Fatal("owner's transaction row delivery should be gone")
	}
}

func TestRepo_RekeyWithoutRecurringRowKeepsTransactionRow(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	txID := vo.NewId()
	existing := e.notification(model.NotificationActive, model.PaymentKindTransaction, txID, "")
	mustNoErr(t, e.repo.Insert(ctx, existing))

	mustNoErr(t, e.repo.Rekey(ctx, vo.NewId(), "2026-12-07", txID, t0))

	if _, err := e.repo.Get(ctx, existing.ID); err != nil {
		t.Fatalf("transaction row deleted by a rekey that matched nothing: %v", err)
	}
}

func TestRepo_ClaimOnlyOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.Insert(ctx, n))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(n.ID, model.DeliveryPending)))

	due, err := e.repo.DueDeliveries(ctx, t0, 10)
	mustNoErr(t, err)
	if len(due) != 1 || due[0].NotificationID != n.ID {
		t.Fatalf("due deliveries: %+v", due)
	}

	until := t0.Add(2 * time.Minute)
	first, err := e.repo.ClaimDelivery(ctx, n.ID, model.ChannelTelegram, "claim-a", t0, until)
	mustNoErr(t, err)
	second, err := e.repo.ClaimDelivery(ctx, n.ID, model.ChannelTelegram, "claim-b", t0, until)
	mustNoErr(t, err)
	if !first || second {
		t.Fatalf("claims: first=%v second=%v, want true/false", first, second)
	}
	if status, claim, _ := e.deliveryState(t, n.ID); status != string(model.DeliverySending) || claim != "claim-a" {
		t.Fatalf("after claim: %q %q", status, claim)
	}
	if due, _ := e.repo.DueDeliveries(ctx, t0, 10); len(due) != 0 {
		t.Fatalf("a claimed delivery is still due: %+v", due)
	}
}

func TestRepo_ExpiredClaimBecomesUnknown(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.Insert(ctx, n))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(n.ID, model.DeliveryPending)))
	ok, err := e.repo.ClaimDelivery(ctx, n.ID, model.ChannelTelegram, "claim-a", t0, t0.Add(2*time.Minute))
	mustNoErr(t, err)
	if !ok {
		t.Fatal("claim failed")
	}

	mustNoErr(t, e.repo.ExpireClaims(ctx, t0.Add(time.Minute)))
	if status, _, _ := e.deliveryState(t, n.ID); status != string(model.DeliverySending) {
		t.Fatalf("live claim expired early: %q", status)
	}
	mustNoErr(t, e.repo.ExpireClaims(ctx, t0.Add(3*time.Minute)))
	if status, _, _ := e.deliveryState(t, n.ID); status != string(model.DeliveryUnknown) {
		t.Fatalf("expired claim: %q, want unknown", status)
	}

	sentAt := t0.Add(3 * time.Minute)
	foreign := model.Delivery{NotificationID: n.ID, Channel: model.ChannelTelegram, Status: model.DeliverySent, Attempts: 1, NextAttemptAt: sentAt, ClaimID: "claim-b", SentAt: &sentAt}
	if err := e.repo.FinishDelivery(ctx, foreign); !errors.Is(err, notification.ErrClaimLost) {
		t.Fatalf("finish with a foreign claim: %v, want ErrClaimLost", err)
	}
	foreign.ClaimID = "claim-a"
	mustNoErr(t, e.repo.FinishDelivery(ctx, foreign))
	if status, _, _ := e.deliveryState(t, n.ID); status != string(model.DeliverySent) {
		t.Fatalf("finish by the original claimer: %q", status)
	}
}

func TestRepo_SkipPendingForLink(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.Insert(ctx, n))
	d := e.delivery(n.ID, model.DeliveryPending)
	mustNoErr(t, e.repo.InsertDelivery(ctx, d))
	mustNoErr(t, e.repo.SkipPendingForLink(ctx, d.LinkID))
	if status, _, _ := e.deliveryState(t, n.ID); status != string(model.DeliverySkipped) {
		t.Fatalf("status %q, want skipped", status)
	}
}

func TestRepo_PurgeKeepsIdentity(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := t0

	old := e.notification(model.NotificationActive, model.PaymentKindTransaction, e.transaction(t), "")
	oldDate := now.AddDate(0, 0, -91)
	old.PaymentDate = &oldDate
	mustNoErr(t, e.repo.Insert(ctx, old))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(old.ID, model.DeliverySent)))

	recent := e.notification(model.NotificationActive, model.PaymentKindTransaction, e.transaction(t), "")
	recentDate := now.AddDate(0, 0, -89)
	recent.PaymentDate = &recentDate
	mustNoErr(t, e.repo.Insert(ctx, recent))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(recent.ID, model.DeliverySent)))

	orphanTx := e.notification(model.NotificationDismissed, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.Insert(ctx, orphanTx))
	orphanRecurring := e.notification(model.NotificationResolved, model.PaymentKindRecurring, vo.NewId(), "2026-12-07")
	mustNoErr(t, e.repo.Insert(ctx, orphanRecurring))

	staleCandidate := e.notification(model.NotificationCandidate, model.PaymentKindTransaction, e.transaction(t), "")
	staleCandidate.FirstSeenAt = now.Add(-25 * time.Hour)
	mustNoErr(t, e.repo.Insert(ctx, staleCandidate))
	freshCandidate := e.notification(model.NotificationCandidate, model.PaymentKindTransaction, e.transaction(t), "")
	freshCandidate.FirstSeenAt = now.Add(-time.Hour)
	mustNoErr(t, e.repo.Insert(ctx, freshCandidate))

	mustNoErr(t, e.repo.Purge(ctx, now))

	got, err := e.repo.Get(ctx, old.ID)
	mustNoErr(t, err)
	if got.Amount != nil || got.Needed != nil || got.PaymentDate != nil || got.State != model.NotificationActive || got.PaymentID != old.PaymentID {
		t.Fatalf("expired row: %+v", got)
	}
	if _, _, ok := e.deliveryState(t, old.ID); ok {
		t.Fatal("expired row kept its delivery")
	}

	kept, err := e.repo.Get(ctx, recent.ID)
	mustNoErr(t, err)
	if kept.Amount == nil || kept.PaymentDate == nil {
		t.Fatalf("recent row lost its facts: %+v", kept)
	}
	if _, _, ok := e.deliveryState(t, recent.ID); !ok {
		t.Fatal("recent row lost its delivery")
	}
	if _, err := e.repo.Get(ctx, freshCandidate.ID); err != nil {
		t.Fatalf("fresh candidate: %v", err)
	}

	var nf *errs.NotFoundError
	for name, id := range map[string]vo.Id{"orphan transaction": orphanTx.ID, "orphan recurring": orphanRecurring.ID, "stale candidate": staleCandidate.ID} {
		if _, err := e.repo.Get(ctx, id); !errors.As(err, &nf) {
			t.Errorf("%s should be deleted, got %v", name, err)
		}
	}
}

func TestLease_FenceAfterTakeover(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	genA, ok, err := e.lease.Acquire(ctx, "a", t0)
	mustNoErr(t, err)
	if !ok {
		t.Fatal("A could not acquire a free lease")
	}
	if _, ok, _ := e.lease.Acquire(ctx, "b", t0.Add(time.Minute)); ok {
		t.Fatal("B took a live lease")
	}
	renewed, err := e.lease.Renew(ctx, "a", genA, t0.Add(time.Minute))
	mustNoErr(t, err)
	if !renewed {
		t.Fatal("A could not renew its lease")
	}

	takeover := t0.Add(time.Minute + notification.LeaseDuration + time.Second)
	genB, ok, err := e.lease.Acquire(ctx, "b", takeover)
	mustNoErr(t, err)
	if !ok || genB <= genA {
		t.Fatalf("B takeover: ok=%v genA=%d genB=%d", ok, genA, genB)
	}

	err = e.db.TX.WithTx(ctx, func(ctx context.Context) error {
		return e.lease.Fence(ctx, "a", genA, takeover)
	})
	if !errors.Is(err, notification.ErrLeaseLost) {
		t.Fatalf("A fence after takeover: %v, want ErrLeaseLost", err)
	}
	if renewed, _ := e.lease.Renew(ctx, "a", genA, takeover); renewed {
		t.Fatal("A renewed a lease B holds")
	}
	mustNoErr(t, e.db.TX.WithTx(ctx, func(ctx context.Context) error {
		return e.lease.Fence(ctx, "b", genB, takeover)
	}))
}

func TestTelegram_LinkReplacesChatOwner(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	userB := vo.MustParseId(e.f.User(fixture.User{Email: "second@example.test"}))

	linkA := model.TelegramLink{ID: vo.NewId(), UserID: e.userID, BotID: 1, ChatID: 7, DisplayName: "a", ConnectedAt: t0}
	mustNoErr(t, e.tg.SaveLink(ctx, linkA))
	got, err := e.tg.Link(ctx, e.userID)
	mustNoErr(t, err)
	if got == nil || got.ChatID != 7 {
		t.Fatalf("link A: %+v", got)
	}

	linkB := model.TelegramLink{ID: vo.NewId(), UserID: userB, BotID: 1, ChatID: 7, DisplayName: "b", ConnectedAt: t0}
	mustNoErr(t, e.tg.SaveLink(ctx, linkB))
	if got, err := e.tg.Link(ctx, e.userID); err != nil || got != nil {
		t.Fatalf("user A still linked: %+v %v", got, err)
	}
	byChat, err := e.tg.LinkByChat(ctx, 1, 7)
	mustNoErr(t, err)
	if byChat == nil || byChat.UserID != userB {
		t.Fatalf("chat 7 owner: %+v", byChat)
	}

	relink := model.TelegramLink{ID: vo.NewId(), UserID: userB, BotID: 1, ChatID: 8, DisplayName: "b", ConnectedAt: t0}
	mustNoErr(t, e.tg.SaveLink(ctx, relink))
	if got, _ := e.tg.LinkByChat(ctx, 1, 7); got != nil {
		t.Fatalf("user B's old chat still linked: %+v", got)
	}
	mustNoErr(t, e.tg.DeleteLink(ctx, relink.ID))
	if got, _ := e.tg.Link(ctx, userB); got != nil {
		t.Fatalf("deleted link still there: %+v", got)
	}
}

func TestTelegram_ConsumeCodeOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mustNoErr(t, e.tg.PutCode(ctx, e.userID, "hash-1", 4, t0.Add(10*time.Minute)))

	if _, _, ok, err := e.tg.ConsumeCode(ctx, "hash-1", t0.Add(11*time.Minute)); err != nil || ok {
		t.Fatalf("expired code consumed: ok=%v err=%v", ok, err)
	}
	userID, gen, ok, err := e.tg.ConsumeCode(ctx, "hash-1", t0.Add(time.Minute))
	mustNoErr(t, err)
	if !ok || userID != e.userID || gen != 4 {
		t.Fatalf("consume: ok=%v user=%v gen=%d", ok, userID, gen)
	}
	if _, _, ok, err := e.tg.ConsumeCode(ctx, "hash-1", t0.Add(time.Minute)); err != nil || ok {
		t.Fatalf("second consume: ok=%v err=%v", ok, err)
	}
}

func TestTelegram_PairingAndOffset(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	if p, err := e.tg.Pairing(ctx, e.userID); err != nil || p != nil {
		t.Fatalf("no pairing yet: %+v %v", p, err)
	}
	p := model.TelegramPairing{ID: vo.NewId(), UserID: e.userID, BotID: 1, ChatID: 7, DisplayName: "a", ChallengeHash: "h", Generation: 2, ExpiresAt: t0.Add(10 * time.Minute)}
	mustNoErr(t, e.tg.PutPairing(ctx, p))
	n, err := e.tg.BumpPairingAttempts(ctx, p.ID)
	mustNoErr(t, err)
	if n != 1 {
		t.Fatalf("attempts %d, want 1", n)
	}
	got, err := e.tg.Pairing(ctx, e.userID)
	mustNoErr(t, err)
	if got == nil || got.Attempts != 1 || got.Generation != 2 || got.ChatID != 7 {
		t.Fatalf("pairing: %+v", got)
	}
	mustNoErr(t, e.tg.DeletePairingsForChat(ctx, 1, 7))
	if got, _ := e.tg.Pairing(ctx, e.userID); got != nil {
		t.Fatalf("pairing survived chat delete: %+v", got)
	}

	if off, at, err := e.tg.Offset(ctx, 1); err != nil || off != 0 || !at.IsZero() {
		t.Fatalf("empty offset: %d %v %v", off, at, err)
	}
	mustNoErr(t, e.tg.SetOffset(ctx, 1, 42, t0))
	mustNoErr(t, e.tg.SetOffset(ctx, 1, 43, t0.Add(time.Minute)))
	off, at, err := e.tg.Offset(ctx, 1)
	mustNoErr(t, err)
	if off != 43 || !at.Equal(t0.Add(time.Minute)) {
		t.Fatalf("offset: %d %v", off, at)
	}
	mustNoErr(t, e.tg.ClearOffset(ctx, 1))
	if off, _, _ := e.tg.Offset(ctx, 1); off != 0 {
		t.Fatalf("offset after clear: %d", off)
	}
}

func TestTelegram_DeleteAllForUser(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mustNoErr(t, e.tg.SaveLink(ctx, model.TelegramLink{ID: vo.NewId(), UserID: e.userID, BotID: 1, ChatID: 7, DisplayName: "a", ConnectedAt: t0}))
	mustNoErr(t, e.tg.PutCode(ctx, e.userID, "hash-1", 1, t0.Add(10*time.Minute)))
	mustNoErr(t, e.tg.PutPairing(ctx, model.TelegramPairing{ID: vo.NewId(), UserID: e.userID, BotID: 1, ChatID: 9, ChallengeHash: "h", ExpiresAt: t0.Add(10 * time.Minute)}))

	mustNoErr(t, e.tg.DeleteAllForUser(ctx, e.userID))

	if l, _ := e.tg.Link(ctx, e.userID); l != nil {
		t.Fatal("link survived")
	}
	if _, _, ok, _ := e.tg.ConsumeCode(ctx, "hash-1", t0); ok {
		t.Fatal("code survived")
	}
	if p, _ := e.tg.Pairing(ctx, e.userID); p != nil {
		t.Fatal("pairing survived")
	}
}
