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
	mustNoErr(t, e.repo.InsertLowBalance(ctx, n))

	got, err := e.repo.Get(ctx, n.ID)
	mustNoErr(t, err)
	if got.State != model.NotificationCandidate || got.DueAtKey != "2026-12-07" || got.Amount.String() != "120.5" || got.Needed.String() != "20.25" || !got.PaymentDate.Equal(*n.PaymentDate) {
		t.Fatalf("round trip mismatch: %+v", got)
	}

	activated := t0.Add(5 * time.Minute)
	got.State, got.ActivatedAt, got.Amount, got.UpdatedAt = model.NotificationActive, &activated, nil, activated
	mustNoErr(t, e.repo.SaveLowBalance(ctx, got))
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
	if err := e.repo.SaveLowBalance(ctx, missing); !errors.As(err, &nf) {
		t.Fatalf("SaveLowBalance unknown: want NotFound, got %v", err)
	}
}

func TestRepo_ListLowBalanceFiltersStates(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, s := range []model.NotificationState{model.NotificationCandidate, model.NotificationActive, model.NotificationResolved} {
		mustNoErr(t, e.repo.InsertLowBalance(ctx, e.notification(s, model.PaymentKindTransaction, vo.NewId(), "")))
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
	mustNoErr(t, e.repo.InsertLowBalance(ctx, e.notification(model.NotificationCandidate, model.PaymentKindRecurring, payment, "2026-12-07")))
	mustNoErr(t, e.repo.InsertLowBalance(ctx, e.notification(model.NotificationCandidate, model.PaymentKindRecurring, payment, "2027-01-07")))
	err := e.db.TX.WithTx(ctx, func(ctx context.Context) error {
		return e.repo.InsertLowBalance(ctx, e.notification(model.NotificationActive, model.PaymentKindRecurring, payment, "2026-12-07"))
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
	mustNoErr(t, e.repo.InsertLowBalance(ctx, n))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(n.ID, model.DeliverySent)))

	mustNoErr(t, e.repo.RekeyLowBalance(ctx, template, "2026-12-07", txID, t0))

	got, err := e.repo.Get(ctx, n.ID)
	mustNoErr(t, err)
	if got.PaymentKind != model.PaymentKindTransaction || got.PaymentID != txID || got.DueAtKey != "" || got.State != model.NotificationActive {
		t.Fatalf("rekeyed row: %+v", got)
	}
	if status, _, ok := e.deliveryState(t, n.ID); !ok || status != string(model.DeliverySent) {
		t.Fatalf("delivery after rekey: %q found=%v", status, ok)
	}
	mustNoErr(t, e.repo.RekeyLowBalance(ctx, vo.NewId(), "2026-12-07", vo.NewId(), t0))
}

func TestRepo_RekeyOntoExistingTransactionRowKeepsRecurringRow(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	template, txID := vo.NewId(), vo.NewId()
	recurring := e.notification(model.NotificationDismissed, model.PaymentKindRecurring, template, "2026-12-07")
	mustNoErr(t, e.repo.InsertLowBalance(ctx, recurring))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(recurring.ID, model.DeliverySent)))
	conflicting := e.notification(model.NotificationCandidate, model.PaymentKindTransaction, txID, "")
	mustNoErr(t, e.repo.InsertLowBalance(ctx, conflicting))

	err := e.db.TX.WithTx(ctx, func(ctx context.Context) error {
		return e.repo.RekeyLowBalance(ctx, template, "2026-12-07", txID, t0)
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
		mustNoErr(t, e.repo.InsertLowBalance(ctx, n))
		mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(n.ID, model.DeliverySent)))
		return n
	}
	ownerRecurring := as(e.userID, e.notification(model.NotificationDismissed, model.PaymentKindRecurring, template, "2026-12-07"))
	ownerTx := as(e.userID, e.notification(model.NotificationCandidate, model.PaymentKindTransaction, txID, ""))
	memberRecurring := as(member, e.notification(model.NotificationActive, model.PaymentKindRecurring, template, "2026-12-07"))
	otherTx := as(other, e.notification(model.NotificationActive, model.PaymentKindTransaction, txID, ""))

	err := e.db.TX.WithTx(ctx, func(ctx context.Context) error {
		return e.repo.RekeyLowBalance(ctx, template, "2026-12-07", txID, t0)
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
	mustNoErr(t, e.repo.InsertLowBalance(ctx, existing))

	mustNoErr(t, e.repo.RekeyLowBalance(ctx, vo.NewId(), "2026-12-07", txID, t0))

	if _, err := e.repo.Get(ctx, existing.ID); err != nil {
		t.Fatalf("transaction row deleted by a rekey that matched nothing: %v", err)
	}
}

func TestRepo_ClaimOnlyOnce(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.InsertLowBalance(ctx, n))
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
		mustNoErr(t, e.repo.InsertLowBalance(ctx, n))
		d := e.delivery(n.ID, model.DeliveryPending)
		d.Provider, d.NextAttemptAt = "webpush", t0.Add(-time.Hour)
		mustNoErr(t, e.repo.InsertDelivery(ctx, d))
	}
	n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.InsertLowBalance(ctx, n))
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
	mustNoErr(t, e.repo.InsertLowBalance(ctx, n))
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
	mustNoErr(t, e.repo.InsertLowBalance(ctx, n))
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
	mustNoErr(t, e.repo.InsertLowBalance(ctx, old))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(old.ID, model.DeliverySent)))

	recent := e.notification(model.NotificationActive, model.PaymentKindTransaction, e.transaction(t), "")
	recentDate := now.AddDate(0, 0, -89)
	recent.PaymentDate = &recentDate
	mustNoErr(t, e.repo.InsertLowBalance(ctx, recent))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(recent.ID, model.DeliverySent)))

	orphanTx := e.notification(model.NotificationDismissed, model.PaymentKindTransaction, vo.NewId(), "")
	mustNoErr(t, e.repo.InsertLowBalance(ctx, orphanTx))
	orphanRecurring := e.notification(model.NotificationResolved, model.PaymentKindRecurring, vo.NewId(), "2026-12-07")
	mustNoErr(t, e.repo.InsertLowBalance(ctx, orphanRecurring))

	staleCandidate := e.notification(model.NotificationCandidate, model.PaymentKindTransaction, e.transaction(t), "")
	staleCandidate.FirstSeenAt = now.Add(-25 * time.Hour)
	mustNoErr(t, e.repo.InsertLowBalance(ctx, staleCandidate))
	freshCandidate := e.notification(model.NotificationCandidate, model.PaymentKindTransaction, e.transaction(t), "")
	freshCandidate.FirstSeenAt = now.Add(-time.Hour)
	mustNoErr(t, e.repo.InsertLowBalance(ctx, freshCandidate))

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
		mustNoErr(t, e.repo.InsertLowBalance(ctx, n))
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
