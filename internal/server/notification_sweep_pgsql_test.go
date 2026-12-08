//go:build enginecompare

package server_test

import (
	"context"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

var sweepLease = appnotification.LeaseHold{Generation: 1, Fence: func(context.Context) error { return nil }}

// agedOut makes the device need repair and inactive for 91 days, so the next
// sweep deletes it.
func (r *deviceLockRig) agedOut(t *testing.T, id string) {
	t.Helper()
	since := deviceLockClock{}.Now().Add(-91 * 24 * time.Hour)
	if _, err := r.repo.UpdateDestinationData(context.Background(), vo.MustParseId(id), func(cur model.DestinationData, _ bool) (model.DestinationData, *string, bool) {
		cur.Failures, cur.InactiveSince = 3, &since
		return cur, nil, true
	}); err != nil {
		t.Fatal(err)
	}
}

// pendingPush stores an active warning of the user with a pending delivery to
// the device.
func (r *deviceLockRig) pendingPush(t *testing.T, user vo.Id, id string) (*notificationrepo.Repo, vo.Id) {
	t.Helper()
	ctx := context.Background()
	repo := notificationrepo.NewRepo(r.db.Engine, r.db.TX)
	account := vo.MustParseId(fixture.New(t, r.db).Account(fixture.Account{UserID: user.String()}))
	now := deviceLockClock{}.Now()
	date := now.AddDate(0, 0, 1)
	n := &model.Notification{
		ID: vo.NewId(), UserID: user, AccountID: account, Kind: model.NotificationKindLowBalance, State: model.NotificationActive,
		PaymentKind: model.PaymentKindTransaction, PaymentID: vo.NewId(), PaymentDate: &date,
		FirstSeenAt: now, ActivatedAt: &now, UpdatedAt: now,
	}
	if err := repo.InsertLowBalance(ctx, n); err != nil {
		t.Fatal(err)
	}
	if err := repo.InsertDelivery(ctx, model.Delivery{
		NotificationID: n.ID, Provider: model.ProviderWebPush, DestinationID: vo.MustParseId(id),
		Status: model.DeliveryPending, NextAttemptAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	return repo, n.ID
}

func deliveryStatusOf(t *testing.T, repo *notificationrepo.Repo, n vo.Id) model.DeliveryStatus {
	t.Helper()
	ds, err := repo.Deliveries(context.Background(), n)
	if err != nil || len(ds) != 1 {
		t.Fatalf("deliveries: %+v, err %v", ds, err)
	}
	return ds[0].Status
}

func TestSweep_RacesOnPostgres(t *testing.T) {
	ctx := context.Background()
	now := deviceLockClock{}.Now()
	sweep := func(side *deviceLockSide) func() error {
		return func() error { return side.svc.SweepDevices(ctx, now, sweepLease) }
	}

	// The re-enrolment repairs the device in place between the sweep's re-read
	// and its delete: the delete matches nothing and its skips are undone.
	t.Run("re-enrolment between re-read and delete", func(t *testing.T) {
		r := newDeviceLockRig(t)
		req := r.request(t, "phone", "")
		id := r.addOK(t, r.alice, r.aliceSes, req)
		r.agedOut(t, id)
		repo, n := r.pendingPush(t, r.alice, id)
		swept, sweepGo := pause(t, func(h func()) { r.two.dests.afterReread = h }, sweep(r.two))
		res, err := r.one.svc.AddChannelDevice(ctx, r.alice, r.aliceSes, req)
		if err != nil || res.Result != model.AddDeviceOK || res.Device.ID != id {
			t.Fatalf("re-enrolment: %+v, err %v, want ok in place", res, err)
		}
		sweepGo()
		if err := <-swept; err != nil {
			t.Fatal(err)
		}
		ds := r.devices(t, r.alice)
		if len(ds) != 1 || ds[0].ID.String() != id || ds[0].Data.Failures != 0 || ds[0].Data.InactiveSince != nil {
			t.Fatalf("devices = %+v, want the repaired device kept", ds)
		}
		if st := deliveryStatusOf(t, repo, n); st != model.DeliveryPending {
			t.Fatalf("delivery = %s, want pending", st)
		}
	})

	remove := func(side *deviceLockSide, user vo.Id, id string) func() error {
		return func() error {
			_, err := side.svc.RemoveChannelDevice(ctx, user, model.RemoveChannelDeviceRequest{Provider: model.ProviderWebPush, DeviceId: id})
			return err
		}
	}
	finish := func(t *testing.T, r *deviceLockRig, repo *notificationrepo.Repo, n vo.Id, removed, swept <-chan error) {
		t.Helper()
		if err := <-removed; err != nil {
			t.Fatalf("removal: %v", err)
		}
		if err := <-swept; err != nil {
			t.Fatalf("sweep: %v", err)
		}
		if ds := r.devices(t, r.alice); len(ds) != 0 {
			t.Fatalf("devices = %+v, want none", ds)
		}
		if st := deliveryStatusOf(t, repo, n); st != model.DeliverySkipped {
			t.Fatalf("delivery = %s, want skipped", st)
		}
	}

	t.Run("removal holds its locks first", func(t *testing.T) {
		r := newDeviceLockRig(t)
		id := r.addOK(t, r.alice, r.aliceSes, r.request(t, "phone", ""))
		r.agedOut(t, id)
		repo, n := r.pendingPush(t, r.alice, id)
		removed, removeGo := pause(t, func(h func()) { r.one.dests.afterRemove = h }, remove(r.one, r.alice, id))
		swept := make(chan error, 1)
		go func() { swept <- sweep(r.two)() }()
		r.waitLock(t, r.two.pid, "the sweep's delete", swept)
		removeGo()
		finish(t, r, repo, n, removed, swept)
	})

	t.Run("sweep holds its locks first", func(t *testing.T) {
		r := newDeviceLockRig(t)
		id := r.addOK(t, r.alice, r.aliceSes, r.request(t, "phone", ""))
		r.agedOut(t, id)
		repo, n := r.pendingPush(t, r.alice, id)
		swept, sweepGo := pause(t, func(h func()) { r.two.dests.afterDelete = h }, sweep(r.two))
		removed := make(chan error, 1)
		go func() { removed <- remove(r.one, r.alice, id)() }()
		r.waitLock(t, r.one.pid, "the removal", removed)
		sweepGo()
		finish(t, r, repo, n, removed, swept)
	})
}
