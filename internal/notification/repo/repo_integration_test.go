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
	dest    *notificationrepo.DestinationRepo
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
		dest:    notificationrepo.NewDestinationRepo(db.Engine, db.TX),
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
	return model.Delivery{NotificationID: nid, DestinationID: vo.NewId(), Provider: model.ProviderTelegram, Status: status, NextAttemptAt: t0}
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

func TestRepo_ListLowBalanceFiltersStates(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, s := range []model.NotificationState{model.NotificationCandidate, model.NotificationActive, model.NotificationResolved} {
		mustNoErr(t, e.repo.Insert(ctx, e.notification(s, model.PaymentKindTransaction, vo.NewId(), "")))
	}
	all, err := e.repo.ListLowBalance(ctx, e.userID)
	mustNoErr(t, err)
	some, err := e.repo.ListLowBalance(ctx, e.userID, model.NotificationActive, model.NotificationCandidate)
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
	d := e.delivery(n.ID, model.DeliveryPending)
	mustNoErr(t, e.repo.InsertDelivery(ctx, d))

	due, err := e.repo.DueDeliveries(ctx, model.ProviderTelegram, t0, 10)
	mustNoErr(t, err)
	if len(due) != 1 || due[0].NotificationID != n.ID {
		t.Fatalf("due deliveries: %+v", due)
	}

	until := t0.Add(2 * time.Minute)
	first, err := e.repo.ClaimDelivery(ctx, n.ID, d.DestinationID, "claim-a", t0, until)
	mustNoErr(t, err)
	second, err := e.repo.ClaimDelivery(ctx, n.ID, d.DestinationID, "claim-b", t0, until)
	mustNoErr(t, err)
	if !first || second {
		t.Fatalf("claims: first=%v second=%v, want true/false", first, second)
	}
	if status, claim, _ := e.deliveryState(t, n.ID); status != string(model.DeliverySending) || claim != "claim-a" {
		t.Fatalf("after claim: %q %q", status, claim)
	}
	if due, _ := e.repo.DueDeliveries(ctx, model.ProviderTelegram, t0, 10); len(due) != 0 {
		t.Fatalf("a claimed delivery is still due: %+v", due)
	}
}

// Deliveries for another provider never fill the batch ahead of the active
// provider's.
func TestRepo_DueDeliveriesOnlyForTheProvider(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for range 3 {
		n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
		mustNoErr(t, e.repo.Insert(ctx, n))
		d := e.delivery(n.ID, model.DeliveryPending)
		d.Provider, d.NextAttemptAt = "webpush", t0.Add(-time.Hour)
		mustNoErr(t, e.repo.InsertDelivery(ctx, d))
	}
	n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.Insert(ctx, n))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(n.ID, model.DeliveryPending)))

	due, err := e.repo.DueDeliveries(ctx, model.ProviderTelegram, t0, 2)
	mustNoErr(t, err)
	if len(due) != 1 || due[0].NotificationID != n.ID {
		t.Fatalf("due deliveries: %+v", due)
	}
}

func TestRepo_ExpiredClaimBecomesUnknown(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.Insert(ctx, n))
	d := e.delivery(n.ID, model.DeliveryPending)
	mustNoErr(t, e.repo.InsertDelivery(ctx, d))
	ok, err := e.repo.ClaimDelivery(ctx, n.ID, d.DestinationID, "claim-a", t0, t0.Add(2*time.Minute))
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
	foreign := model.Delivery{NotificationID: n.ID, DestinationID: d.DestinationID, Provider: model.ProviderTelegram, Status: model.DeliverySent, Attempts: 1, NextAttemptAt: sentAt, ClaimID: "claim-b", SentAt: &sentAt}
	if err := e.repo.FinishDelivery(ctx, foreign); !errors.Is(err, notification.ErrClaimLost) {
		t.Fatalf("finish with a foreign claim: %v, want ErrClaimLost", err)
	}
	foreign.ClaimID = "claim-a"
	mustNoErr(t, e.repo.FinishDelivery(ctx, foreign))
	if status, _, _ := e.deliveryState(t, n.ID); status != string(model.DeliverySent) {
		t.Fatalf("finish by the original claimer: %q", status)
	}
}

func TestRepo_SkipPendingForDestination(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.Insert(ctx, n))
	d := e.delivery(n.ID, model.DeliveryPending)
	mustNoErr(t, e.repo.InsertDelivery(ctx, d))
	mustNoErr(t, e.repo.SkipPendingForDestination(ctx, d.DestinationID))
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

func TestLease_Release(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	genA, ok, err := e.lease.Acquire(ctx, "a", t0)
	mustNoErr(t, err)
	if !ok {
		t.Fatal("A could not acquire a free lease")
	}
	mustNoErr(t, e.lease.Release(ctx, "b", genA))
	mustNoErr(t, e.lease.Release(ctx, "a", genA+1))
	if _, ok, _ := e.lease.Acquire(ctx, "b", t0.Add(time.Second)); ok {
		t.Fatal("a release by the wrong owner or generation freed the lease")
	}

	mustNoErr(t, e.lease.Release(ctx, "a", genA))
	genB, ok, err := e.lease.Acquire(ctx, "b", t0.Add(time.Second))
	mustNoErr(t, err)
	if !ok || genB <= genA {
		t.Fatalf("B after release: ok=%v genA=%d genB=%d", ok, genA, genB)
	}
	err = e.db.TX.WithTx(ctx, func(ctx context.Context) error {
		return e.lease.Fence(ctx, "a", genA, t0.Add(time.Second))
	})
	if !errors.Is(err, notification.ErrLeaseLost) {
		t.Fatalf("A fence after release and takeover: %v, want ErrLeaseLost", err)
	}
	mustNoErr(t, e.lease.Release(ctx, "a", genA))
	if _, ok, _ := e.lease.Acquire(ctx, "c", t0.Add(2*time.Second)); ok {
		t.Fatal("stale A release freed B's lease")
	}
}

func TestRepo_DeleteForUserWipe(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	partner := vo.MustParseId(e.f.User(fixture.User{Email: "partner@notification.test"}))
	partnerAccount := vo.MustParseId(e.f.Account(fixture.Account{UserID: partner.String()}))
	insert := func(userID, accountID vo.Id) vo.Id {
		n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
		n.UserID, n.AccountID = userID, accountID
		mustNoErr(t, e.repo.Insert(ctx, n))
		mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(n.ID, model.DeliveryPending)))
		return n.ID
	}
	own := insert(e.userID, e.account)
	ownAboutPartner := insert(e.userID, partnerAccount)
	partnerAboutUser := insert(partner, e.account)
	partnerOwn := insert(partner, partnerAccount)

	mustNoErr(t, e.repo.DeleteForUserWipe(ctx, e.userID))

	var nf *errs.NotFoundError
	for _, id := range []vo.Id{own, ownAboutPartner, partnerAboutUser} {
		if _, err := e.repo.Get(ctx, id); !errors.As(err, &nf) {
			t.Fatalf("notification %s kept: %v", id, err)
		}
		if _, _, ok := e.deliveryState(t, id); ok {
			t.Fatalf("delivery of %s kept", id)
		}
	}
	if _, err := e.repo.Get(ctx, partnerOwn); err != nil {
		t.Fatalf("the partner's warning about their own account: %v", err)
	}
	if _, _, ok := e.deliveryState(t, partnerOwn); !ok {
		t.Fatal("the partner's own delivery was deleted")
	}
}

func (e env) reminder(date string, first time.Time) *model.Notification {
	activated, expires := first, first.Add(12*time.Hour)
	return &model.Notification{
		ID: vo.NewId(), UserID: e.userID, Kind: model.NotificationKindDailyReminder, State: model.NotificationActive,
		DueAtKey: date, FirstSeenAt: first, ActivatedAt: &activated, UpdatedAt: first, ExpiresAt: &expires,
	}
}

func TestRepo_InsertReminderOncePerDate(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	first := e.reminder("2026-12-05", t0)
	ok, err := e.repo.InsertReminder(ctx, first)
	mustNoErr(t, err)
	if !ok {
		t.Fatal("first reminder not inserted")
	}
	ok, err = e.repo.InsertReminder(ctx, e.reminder("2026-12-05", t0.Add(time.Hour)))
	mustNoErr(t, err)
	if ok {
		t.Fatal("second reminder for the same day inserted")
	}
	has, err := e.repo.HasReminder(ctx, e.userID, "2026-12-05")
	mustNoErr(t, err)
	other, err := e.repo.HasReminder(ctx, e.userID, "2026-12-06")
	mustNoErr(t, err)
	if !has || other {
		t.Fatalf("HasReminder = %v for the day, %v for another", has, other)
	}
	mustNoErr(t, e.repo.Dismiss(ctx, first.ID, t0))
	if has, _ = e.repo.HasReminder(ctx, e.userID, "2026-12-05"); !has {
		t.Fatal("a dismissed reminder stopped counting for its day")
	}
	if ok, err = e.repo.InsertReminder(ctx, e.reminder("2026-12-05", t0.Add(2*time.Hour))); err != nil || ok {
		t.Fatalf("reinsert after dismiss: %v %v", ok, err)
	}
	got, err := e.repo.Get(ctx, first.ID)
	mustNoErr(t, err)
	if got.State != model.NotificationDismissed {
		t.Fatalf("state = %s, want dismissed", got.State)
	}
}

func TestRepo_ListLowBalanceSkipsReminders(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	mustNoErr(t, e.repo.Insert(ctx, e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")))
	_, err := e.repo.InsertReminder(ctx, e.reminder("2026-12-05", t0))
	mustNoErr(t, err)

	all, err := e.repo.ListLowBalance(ctx, e.userID)
	mustNoErr(t, err)
	active, err := e.repo.ListLowBalance(ctx, e.userID, model.NotificationActive)
	mustNoErr(t, err)
	if len(all) != 1 || len(active) != 1 || all[0].Kind != model.NotificationKindLowBalance {
		t.Fatalf("low-balance lists: %d, %d", len(all), len(active))
	}
	users, err := e.repo.UsersWithOpenLowBalance(ctx)
	mustNoErr(t, err)
	if len(users) != 1 {
		t.Fatalf("users with open low balance = %v", users)
	}

	// A user holding only an open reminder is not a low-balance user.
	other := vo.MustParseId(e.f.User(fixture.User{ID: "66666666-6666-6666-6666-666666666666"}))
	r := e.reminder("2026-12-05", t0)
	r.UserID = other
	_, err = e.repo.InsertReminder(ctx, r)
	mustNoErr(t, err)
	if users, err = e.repo.UsersWithOpenLowBalance(ctx); err != nil || len(users) != 1 {
		t.Fatalf("users with open low balance = %v, %v", users, err)
	}
	withReminders, err := e.repo.UsersWithOpenReminders(ctx)
	mustNoErr(t, err)
	if len(withReminders) != 2 {
		t.Fatalf("users with open reminders = %v", withReminders)
	}
}

func TestRepo_ResolveReminderTx(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	n := e.reminder("2026-12-05", t0)
	_, err := e.repo.InsertReminder(ctx, n)
	mustNoErr(t, err)
	d1, d2 := e.delivery(n.ID, model.DeliveryPending), e.delivery(n.ID, model.DeliveryPending)
	d2.Provider = model.ProviderWebPush
	mustNoErr(t, e.repo.InsertDelivery(ctx, d1))
	mustNoErr(t, e.repo.InsertDelivery(ctx, d2))

	open, err := e.repo.OpenReminders(ctx, e.userID)
	mustNoErr(t, err)
	if len(open) != 1 {
		t.Fatalf("open reminders = %d", len(open))
	}

	now := t0.Add(time.Hour)
	resolved, err := e.repo.ResolveReminderTx(ctx, n.ID, now)
	mustNoErr(t, err)
	if !resolved {
		t.Fatal("first resolve answered false")
	}
	ds, err := e.repo.Deliveries(ctx, n.ID)
	mustNoErr(t, err)
	if len(ds) != 2 || ds[0].Status != model.DeliverySkipped || ds[1].Status != model.DeliverySkipped {
		t.Fatalf("deliveries = %+v", ds)
	}
	got, err := e.repo.Get(ctx, n.ID)
	mustNoErr(t, err)
	if got.State != model.NotificationResolved || got.ResolvedAt == nil || !got.ResolvedAt.Equal(now) {
		t.Fatalf("row = %+v", got)
	}
	if resolved, err = e.repo.ResolveReminderTx(ctx, n.ID, now); err != nil || resolved {
		t.Fatalf("second resolve = %v, %v; want false", resolved, err)
	}
	if open, _ = e.repo.OpenReminders(ctx, e.userID); len(open) != 0 {
		t.Fatalf("open reminders after resolve = %d", len(open))
	}
	if users, _ := e.repo.UsersWithOpenReminders(ctx); len(users) != 0 {
		t.Fatalf("users with open reminders = %v", users)
	}
}

func TestRepo_PurgeDropsRemindersAfterSevenDays(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	old := e.reminder("2026-11-27", t0.AddDate(0, 0, -8))
	fresh := e.reminder("2026-12-02", t0.AddDate(0, 0, -6))
	for _, n := range []*model.Notification{old, fresh} {
		_, err := e.repo.InsertReminder(ctx, n)
		mustNoErr(t, err)
		mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(n.ID, model.DeliverySent)))
	}
	lowBalance := e.notification(model.NotificationActive, model.PaymentKindTransaction, e.transaction(t), "")
	lowBalance.FirstSeenAt = t0.AddDate(0, 0, -30)
	mustNoErr(t, e.repo.Insert(ctx, lowBalance))

	mustNoErr(t, e.repo.Purge(ctx, t0))

	var nf *errs.NotFoundError
	if _, err := e.repo.Get(ctx, old.ID); !errors.As(err, &nf) {
		t.Fatalf("old reminder kept: %v", err)
	}
	if _, _, ok := e.deliveryState(t, old.ID); ok {
		t.Fatal("old reminder kept its delivery")
	}
	if _, err := e.repo.Get(ctx, fresh.ID); err != nil {
		t.Fatalf("fresh reminder purged: %v", err)
	}
	if _, _, ok := e.deliveryState(t, fresh.ID); !ok {
		t.Fatal("fresh reminder lost its delivery")
	}
	if _, err := e.repo.Get(ctx, lowBalance.ID); err != nil {
		t.Fatalf("low-balance row purged by the reminder rule: %v", err)
	}
}

func TestRepo_ReminderNullsRoundTrip(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	n := e.reminder("2026-12-05", t0)
	_, err := e.repo.InsertReminder(ctx, n)
	mustNoErr(t, err)

	got, err := e.repo.Get(ctx, n.ID)
	mustNoErr(t, err)
	if !got.AccountID.IsZero() || !got.PaymentID.IsZero() || got.PaymentKind != "" || got.Kind != model.NotificationKindDailyReminder ||
		got.ExpiresAt == nil || !got.ExpiresAt.Equal(*n.ExpiresAt) {
		t.Fatalf("reminder = %+v", got)
	}

	extended := t0.Add(20 * time.Hour)
	got.ExpiresAt = &extended
	mustNoErr(t, e.repo.Save(ctx, got))
	again, err := e.repo.Get(ctx, n.ID)
	mustNoErr(t, err)
	if !again.AccountID.IsZero() || !again.PaymentID.IsZero() || again.PaymentKind != "" || !again.ExpiresAt.Equal(extended) {
		t.Fatalf("after Save = %+v", again)
	}

	lb := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.Insert(ctx, lb))
	back, err := e.repo.Get(ctx, lb.ID)
	mustNoErr(t, err)
	if back.ExpiresAt != nil || back.AccountID.IsZero() || back.PaymentKind != model.PaymentKindTransaction {
		t.Fatalf("low-balance row = %+v", back)
	}
}

func TestRepo_ResolveReminderTxLeavesLowBalanceAlone(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	lb := e.notification(model.NotificationActive, model.PaymentKindTransaction, e.transaction(t), "")
	mustNoErr(t, e.repo.Insert(ctx, lb))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(lb.ID, model.DeliveryPending)))

	resolved, err := e.repo.ResolveReminderTx(ctx, lb.ID, t0)
	mustNoErr(t, err)
	if resolved {
		t.Fatal("a low-balance row was resolved as a reminder")
	}
	if status, _, _ := e.deliveryState(t, lb.ID); status != string(model.DeliveryPending) {
		t.Fatalf("low-balance delivery status = %q, want pending", status)
	}
	got, err := e.repo.Get(ctx, lb.ID)
	mustNoErr(t, err)
	if got.State != model.NotificationActive {
		t.Fatalf("state = %s", got.State)
	}
}

func TestRepo_DismissUnknownIsNotFound(t *testing.T) {
	e := newEnv(t)
	var nf *errs.NotFoundError
	if err := e.repo.Dismiss(context.Background(), vo.NewId(), t0); !errors.As(err, &nf) {
		t.Fatalf("Dismiss unknown: want NotFound, got %v", err)
	}
}
