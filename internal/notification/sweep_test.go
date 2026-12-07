package notification_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
)

const sweepDay = 24 * time.Hour

var openLease = notification.LeaseHold{Generation: 1, Fence: func(context.Context) error { return nil }}

func sweep(t *testing.T, svc *notification.Service, now time.Time) {
	t.Helper()
	if err := svc.SweepDevices(context.Background(), now, openLease); err != nil {
		t.Fatalf("sweep at %s: %v", now, err)
	}
}

// row answers the stored destination, nil once it is gone.
func (e *deviceEnv) row(t *testing.T, id string) *model.Destination {
	t.Helper()
	d, err := e.dest.Destination(context.Background(), mustID(t, id))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (e *deviceEnv) inactiveSince(t *testing.T, id string) *time.Time {
	t.Helper()
	d := e.row(t, id)
	if d == nil {
		t.Fatalf("device %s gone", id)
	}
	return d.Data.InactiveSince
}

func requireSince(t *testing.T, name string, got *time.Time, want time.Time) {
	t.Helper()
	if got == nil || !got.Equal(want) {
		t.Fatalf("%s: inactiveSince = %v, want %s", name, got, want)
	}
}

func requireActive(t *testing.T, name string, got *time.Time) {
	t.Helper()
	if got != nil {
		t.Fatalf("%s: inactiveSince = %s, want none", name, got)
	}
}

func (e *deviceEnv) setData(t *testing.T, id string, fn func(*model.DestinationData)) {
	t.Helper()
	if _, err := e.dest.UpdateDestinationData(context.Background(), mustID(t, id), func(cur model.DestinationData, _ bool) (model.DestinationData, *string, bool) {
		fn(&cur)
		return cur, nil, true
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSweep_SetsClearsDeletes(t *testing.T) {
	e := newDeviceEnv(t)
	ses3, bobSes2 := vo.NewId(), vo.NewId()
	e.users.sessions[ses3] = e.alice
	e.users.sessions[bobSes2] = e.bob

	gone := e.addOK(t, e.alice, e.aliceSes2, newSub(t, "gone"), "Old phone", "")
	goneDelivery := e.pendingDelivery(t, e.alice, mustID(t, gone.ID), model.ProviderWebPush)
	// Signed in again on a device: the same subscription under a live session
	// is a new row.
	moved := newSub(t, "moved")
	e.addOK(t, e.alice, e.aliceSes2, moved, "Tablet", "")
	rebound := e.addOK(t, e.alice, e.aliceSes, moved, "Tablet", "")
	back := e.addOK(t, e.alice, ses3, newSub(t, "back"), "Laptop", "")
	steady := e.addOK(t, e.alice, e.aliceSes, newSub(t, "steady"), "Desk", "")
	// Bob receives no warnings, so reconciliation never visits him.
	e.users.settings[e.bob] = model.NotifySettings{LowBalance: false, Inbox: false, From: 9, To: 22}
	bobs := e.addOK(t, e.bob, bobSes2, newSub(t, "bob"), "Bob", "")
	delete(e.users.sessions, e.aliceSes2)
	delete(e.users.sessions, ses3)
	delete(e.users.sessions, bobSes2)

	sweep(t, e.svc, tgNow)
	requireSince(t, "token purged", e.inactiveSince(t, gone.ID), tgNow)
	requireSince(t, "session gone", e.inactiveSince(t, back.ID), tgNow)
	requireSince(t, "outside reconciliation", e.inactiveSince(t, bobs.ID), tgNow)
	requireActive(t, "rebound", e.inactiveSince(t, rebound.ID))
	requireActive(t, "steady", e.inactiveSince(t, steady.ID))

	// A later pass keeps the first time it was seen inactive.
	sweep(t, e.svc, tgNow.Add(sweepDay))
	requireSince(t, "seen again", e.inactiveSince(t, gone.ID), tgNow)

	e.users.sessions[ses3] = e.alice
	sweep(t, e.svc, tgNow.Add(30*sweepDay))
	requireActive(t, "active again", e.inactiveSince(t, back.ID))

	sweep(t, e.svc, tgNow.Add(90*sweepDay))
	if e.row(t, gone.ID) == nil {
		t.Fatal("deleted at exactly 90 days")
	}
	sweep(t, e.svc, tgNow.Add(90*sweepDay+time.Second))
	if e.row(t, gone.ID) != nil || e.row(t, bobs.ID) != nil {
		t.Fatal("devices inactive for more than 90 days kept")
	}
	if st := e.deliveryStatus(t, goneDelivery); st != model.DeliverySkipped {
		t.Fatalf("delivery of the deleted device = %s, want skipped", st)
	}
	for name, id := range map[string]string{"rebound": rebound.ID, "active again": back.ID, "steady": steady.ID} {
		if d := e.row(t, id); d == nil || d.Data.InactiveSince != nil {
			t.Fatalf("%s: %+v, want kept and active", name, d)
		}
	}

	// A server that stops offering push starts every device's clock; offering
	// it again clears it.
	off := e.service(deviceOpts{pushOff: true})
	sweep(t, off, tgNow.Add(100*sweepDay))
	requireSince(t, "push off", e.inactiveSince(t, steady.ID), tgNow.Add(100*sweepDay))
	sweep(t, e.svc, tgNow.Add(101*sweepDay))
	requireActive(t, "push on again", e.inactiveSince(t, steady.ID))
}

func TestSweep_CorruptAndHealthy(t *testing.T) {
	e := newDeviceEnv(t)
	ctx := context.Background()
	removed := e.addOK(t, e.alice, e.aliceSes, newSub(t, "c1"), "One", "")
	aged := e.addOK(t, e.alice, e.aliceSes, newSub(t, "c2"), "Two", "")
	healthy := e.addOK(t, e.alice, e.aliceSes, newSub(t, "ok"), "Fine", "")
	agedDelivery := e.pendingDelivery(t, e.alice, mustID(t, aged.ID), model.ProviderWebPush)
	healthyBefore := e.row(t, healthy.ID).Data
	for _, id := range []string{removed.ID, aged.ID} {
		if _, err := e.db.Raw.Exec(e.db.Rebind(`UPDATE notification_destinations SET data = ? WHERE id = ?`), `{"p256dh":`, id); err != nil {
			t.Fatal(err)
		}
	}

	sweep(t, e.svc, tgNow)
	for _, id := range []string{removed.ID, aged.ID} {
		d := e.row(t, id)
		if d == nil || d.Corrupt || d.Data.Failures != 3 || d.Data.P256dh != "" || d.Data.SessionID != "" {
			t.Fatalf("corrupt row after the sweep = %+v, want the tombstone", d)
		}
		requireSince(t, "tombstone", d.Data.InactiveSince, tgNow)
	}
	if got := e.row(t, healthy.ID).Data; got != healthyBefore {
		t.Fatalf("healthy data = %+v, want untouched %+v", got, healthyBefore)
	}
	for _, d := range pushOf(t, e.settings(t, e.alice, e.aliceSes)).Devices {
		want := model.PushDeviceRepair
		if d.ID == healthy.ID {
			want = model.PushDeviceActive
		}
		if d.State != want {
			t.Fatalf("device %s state = %s, want %s", d.Label, d.State, want)
		}
	}
	if _, err := e.svc.RemoveChannelDevice(ctx, e.alice, model.RemoveChannelDeviceRequest{Provider: model.ProviderWebPush, DeviceId: removed.ID}); err != nil {
		t.Fatal(err)
	}
	if e.row(t, removed.ID) != nil {
		t.Fatal("tombstone not removable")
	}

	sweep(t, e.svc, tgNow.Add(90*sweepDay+time.Second))
	if e.row(t, aged.ID) != nil {
		t.Fatal("tombstone kept after 90 days")
	}
	if st := e.deliveryStatus(t, agedDelivery); st != model.DeliverySkipped {
		t.Fatalf("delivery = %s, want skipped", st)
	}
	if got := e.row(t, healthy.ID); got == nil || got.Data != healthyBefore {
		t.Fatalf("healthy = %+v, want untouched", got)
	}
}

// afterList runs hook once the sweep has read the devices, standing in for a
// write that commits between the sweep's read and its own write.
type afterList struct {
	notification.DestinationRepository
	hook func()
}

func (r afterList) ListDestinationsByProvider(ctx context.Context, provider string) ([]notification.StoredDestination, error) {
	rows, err := r.DestinationRepository.ListDestinationsByProvider(ctx, provider)
	if err == nil {
		r.hook()
	}
	return rows, err
}

func TestSweep_LosesToConcurrentUpdate(t *testing.T) {
	e := newDeviceEnv(t)
	d := e.addOK(t, e.alice, e.aliceSes, newSub(t, "a1"), "iPhone", "")
	e.setData(t, d.ID, func(cur *model.DestinationData) { cur.Failures = 3 })
	svc := e.service(deviceOpts{wrap: func(r notification.DestinationRepository) notification.DestinationRepository {
		return afterList{r, func() { e.setData(t, d.ID, func(cur *model.DestinationData) { cur.Failures = 0 }) }}
	}})
	sweep(t, svc, tgNow)
	got := e.row(t, d.ID)
	if got == nil || got.Data.Failures != 0 || got.Data.InactiveSince != nil {
		t.Fatalf("device = %+v, want the concurrent repair kept", got)
	}
}

// A sweep whose lease is gone deletes nothing and tells the worker.
func TestSweep_LeaseLostDeletesNothing(t *testing.T) {
	e := newDeviceEnv(t)
	d := e.addOK(t, e.alice, e.aliceSes2, newSub(t, "a1"), "iPhone", "")
	delete(e.users.sessions, e.aliceSes2)
	sweep(t, e.svc, tgNow)
	lost := notification.LeaseHold{Generation: 1, Fence: func(context.Context) error { return notification.ErrLeaseLost }}
	err := e.svc.SweepDevices(context.Background(), tgNow.Add(91*sweepDay), lost)
	if !errors.Is(err, notification.ErrLeaseLost) {
		t.Fatalf("err = %v, want the lease lost", err)
	}
	if e.row(t, d.ID) == nil {
		t.Fatal("deleted without the lease")
	}
}

// The worker sweeps on its reconcile tick.
func TestWorker_SweepsDevices(t *testing.T) {
	e := newDeviceEnv(t)
	d := e.addOK(t, e.alice, e.aliceSes2, newSub(t, "a1"), "iPhone", "")
	delete(e.users.sessions, e.aliceSes2)
	w := notification.NewWorker(e.svc, &fakeLease{}, nil, fixedClock{tgNow}, "w1")
	w.SetTimingsForTest(5*time.Millisecond, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	done := w.Start(ctx)
	defer func() { cancel(); <-done }()
	eventually(t, "the device to be marked inactive", func() bool {
		got, err := e.dest.Destination(context.Background(), mustID(t, d.ID))
		return err == nil && got != nil && got.Data.InactiveSince != nil && got.Data.InactiveSince.Equal(tgNow)
	})
}

// failFirstWrite fails the first device the sweep writes and passes every
// other write through.
type failFirstWrite struct {
	notification.DestinationRepository
	err    error
	failed *string
}

func (r failFirstWrite) UpdateDestinationData(ctx context.Context, id vo.Id, fn func(model.DestinationData, bool) (model.DestinationData, *string, bool)) (bool, error) {
	if *r.failed == "" {
		*r.failed = id.String()
		return false, r.err
	}
	return r.DestinationRepository.UpdateDestinationData(ctx, id, fn)
}

func TestSweep_RowFailureIsLoggedAndSkipped(t *testing.T) {
	logs := &attrHandler{lines: map[string][]map[string]any{}}
	prev := slog.Default()
	slog.SetDefault(slog.New(logs))
	t.Cleanup(func() { slog.SetDefault(prev) })
	e := newDeviceEnv(t)
	a := e.addOK(t, e.alice, e.aliceSes2, newSub(t, "a1"), "One", "")
	b := e.addOK(t, e.alice, e.aliceSes2, newSub(t, "a2"), "Two", "")
	delete(e.users.sessions, e.aliceSes2)
	var failed string
	svc := e.service(deviceOpts{wrap: func(r notification.DestinationRepository) notification.DestinationRepository {
		return failFirstWrite{r, errors.New("write failed"), &failed}
	}})

	sweep(t, svc, tgNow)

	lines := logs.lines["notification device sweep row failed"]
	if len(lines) != 1 || len(lines[0]) != 2 || lines[0]["destination_id"] != failed || lines[0]["err_type"] == nil {
		t.Fatalf("warn lines = %v, want one with destination_id %s and err_type only", lines, failed)
	}
	marked := 0
	for _, id := range []string{a.ID, b.ID} {
		if id == failed {
			requireActive(t, "failed row", e.inactiveSince(t, id))
			continue
		}
		requireSince(t, "other row", e.inactiveSince(t, id), tgNow)
		marked++
	}
	if marked != 1 {
		t.Fatalf("failed row %s is neither device", failed)
	}
}

func TestSweep_RowLeaseLostStops(t *testing.T) {
	e := newDeviceEnv(t)
	a := e.addOK(t, e.alice, e.aliceSes2, newSub(t, "a1"), "One", "")
	b := e.addOK(t, e.alice, e.aliceSes2, newSub(t, "a2"), "Two", "")
	delete(e.users.sessions, e.aliceSes2)
	var failed string
	svc := e.service(deviceOpts{wrap: func(r notification.DestinationRepository) notification.DestinationRepository {
		return failFirstWrite{r, fmt.Errorf("fenced: %w", notification.ErrLeaseLost), &failed}
	}})

	err := svc.SweepDevices(context.Background(), tgNow, openLease)
	if !errors.Is(err, notification.ErrLeaseLost) {
		t.Fatalf("err = %v, want the lease lost", err)
	}
	for _, id := range []string{a.ID, b.ID} {
		requireActive(t, "after the lease was lost", e.inactiveSince(t, id))
	}
}
