//go:build enginecompare

package server_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/infra/storage/pgsql"
	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

type deviceLockClock struct{}

func (deviceLockClock) Now() time.Time { return time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) }

// deviceLockUsers takes the real user row lock; sessions are a map.
type deviceLockUsers struct {
	appnotification.UserFacts
	repo     *userrepo.Repo
	sessions map[vo.Id]vo.Id
}

func (u deviceLockUsers) LockRow(ctx context.Context, id vo.Id) error { return u.repo.LockRow(ctx, id) }

func (u deviceLockUsers) Generation(context.Context, vo.Id) (int64, error) { return 0, nil }

func (u deviceLockUsers) PresenterIsLiveSession(_ context.Context, userID, tokenID vo.Id) (bool, error) {
	owner, ok := u.sessions[tokenID]
	return ok && owner.Equal(userID), nil
}

// pausingDestinations pauses a device write inside its open transaction.
type pausingDestinations struct {
	appnotification.DestinationRepository
	afterLookup func()
	afterInsert func()
	afterRemove func()
	afterReread func()
	afterDelete func()
}

func (r *pausingDestinations) PushDestinationByAddress(ctx context.Context, address string) (*model.Destination, error) {
	d, err := r.DestinationRepository.PushDestinationByAddress(ctx, address)
	if err == nil {
		fireHook(&r.afterLookup)
	}
	return d, err
}

func (r *pausingDestinations) InsertDestinationIfAbsent(ctx context.Context, d model.Destination) (bool, error) {
	ok, err := r.DestinationRepository.InsertDestinationIfAbsent(ctx, d)
	if err == nil {
		fireHook(&r.afterInsert)
	}
	return ok, err
}

func (r *pausingDestinations) RemoveDestinationOfUser(ctx context.Context, userID vo.Id, provider string, id vo.Id) error {
	err := r.DestinationRepository.RemoveDestinationOfUser(ctx, userID, provider, id)
	if err == nil {
		fireHook(&r.afterRemove)
	}
	return err
}

func (r *pausingDestinations) StoredDestination(ctx context.Context, id vo.Id) (*appnotification.StoredDestination, error) {
	d, err := r.DestinationRepository.StoredDestination(ctx, id)
	if err == nil {
		fireHook(&r.afterReread)
	}
	return d, err
}

func (r *pausingDestinations) DeleteDestinationIfData(ctx context.Context, id vo.Id, rawData string) (bool, error) {
	deleted, err := r.DestinationRepository.DeleteDestinationIfData(ctx, id, rawData)
	if err == nil {
		fireHook(&r.afterDelete)
	}
	return deleted, err
}

type deviceLockSide struct {
	dests *pausingDestinations
	svc   *appnotification.Service
	pid   int
}

type deviceLockRig struct {
	db       *dbtest.DB
	monitor  *sql.DB
	one, two *deviceLockSide
	repo     *notificationrepo.DestinationRepo
	pub      string
	alice    vo.Id
	bob      vo.Id
	aliceSes vo.Id
	bobSes   vo.Id
}

func newDeviceLockRig(t *testing.T) *deviceLockRig {
	t.Helper()
	db := dbtest.New(t)
	if db.Engine != "postgresql" {
		t.Skipf("the race needs two real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", db.Engine)
	}
	ctx := context.Background()
	var schema string
	if err := db.Raw.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatalf("read current_schema: %v", err)
	}
	open := func() *sql.DB {
		raw, err := pgsql.OpenDB(os.Getenv(dbtest.PgsqlURLEnv))
		if err != nil {
			t.Fatalf("open pool: %v", err)
		}
		t.Cleanup(func() { _ = raw.Close() })
		raw.SetMaxOpenConns(1)
		if _, err := raw.ExecContext(ctx, fmt.Sprintf(`SET search_path TO %q`, schema)); err != nil {
			t.Fatalf("set search_path: %v", err)
		}
		return raw
	}
	raw2 := open()
	db2 := &dbtest.DB{Raw: raw2, TX: backend.NewTxManager(raw2), Engine: db.Engine}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := fixture.New(t, db)
	r := &deviceLockRig{
		db: db, monitor: open(), repo: notificationrepo.NewDestinationRepo(db.Engine, db.TX), pub: webpush.PublicKeyB64(key),
		alice: vo.MustParseId(f.User(fixture.User{Email: "alice@devicelock.test"})),
		bob:   vo.MustParseId(f.User(fixture.User{Email: "bob@devicelock.test"})),
	}
	r.aliceSes, r.bobSes = vo.NewId(), vo.NewId()
	sessions := map[vo.Id]vo.Id{r.aliceSes: r.alice, r.bobSes: r.bob}
	side := func(tdb *dbtest.DB) *deviceLockSide {
		s := &deviceLockSide{dests: &pausingDestinations{DestinationRepository: notificationrepo.NewDestinationRepo(tdb.Engine, tdb.TX)}}
		s.svc = appnotification.NewService(appnotification.Deps{
			Destinations: s.dests, Users: deviceLockUsers{repo: userrepo.NewRepo(tdb.Engine, tdb.TX), sessions: sessions},
			Tx: tdb.TX, Clock: deviceLockClock{}, WebPush: &webpush.Fake{}, WebPushKey: key,
		})
		if err := tdb.Raw.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&s.pid); err != nil {
			t.Fatalf("backend pid: %v", err)
		}
		return s
	}
	r.one, r.two = side(db), side(db2)
	return r
}

func (r *deviceLockRig) request(t *testing.T, name, replaces string) model.AddChannelDeviceRequest {
	t.Helper()
	s := newPushSub(t, "https://fcm.googleapis.com/fcm/send/"+name)
	return model.AddChannelDeviceRequest{
		Provider: model.ProviderWebPush, PublicKey: r.pub, Label: name, Replaces: replaces,
		Subscription: model.PushSubscription{Endpoint: s.endpoint, Keys: model.PushSubscriptionKeys{P256dh: s.p256dh, Auth: s.auth}},
	}
}

func (r *deviceLockRig) waitLock(t *testing.T, pid int, who string, done <-chan error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("%s finished (err=%v) while the other transaction was still open; it should have waited on a lock", who, err)
		default:
		}
		var wait sql.NullString
		if err := r.monitor.QueryRow(`SELECT wait_event_type FROM pg_stat_activity WHERE pid = $1`, pid).Scan(&wait); err != nil {
			t.Fatalf("pg_stat_activity: %v", err)
		}
		if wait.String == "Lock" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s never waited on a lock within 5s", who)
}

func (r *deviceLockRig) devices(t *testing.T, user vo.Id) []model.Destination {
	t.Helper()
	ds, err := r.repo.Destinations(context.Background(), user, model.ProviderWebPush)
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

func (r *deviceLockRig) addOK(t *testing.T, user, session vo.Id, req model.AddChannelDeviceRequest) string {
	t.Helper()
	res, err := r.one.svc.AddChannelDevice(context.Background(), user, session, req)
	if err != nil || res.Result != model.AddDeviceOK {
		t.Fatalf("add: %+v, err %v", res, err)
	}
	return res.Device.ID
}

// Both enrolments of one endpoint pass the lookup; the second insert waits
// on the first's uncommitted row and, once it commits, inserts nothing:
// taken, with its whole transaction rolled back.
func TestAddDevice_ConcurrentInsertLoses(t *testing.T) {
	r := newDeviceLockRig(t)
	ctx := context.Background()
	bobOld := r.addOK(t, r.bob, r.bobSes, r.request(t, "bob-old", ""))
	shared := r.request(t, "shared", "")
	bobReq := shared
	bobReq.Replaces = bobOld

	var bobRes *model.AddChannelDeviceResult
	bobDone, bobGo := pause(t, func(h func()) { r.two.dests.afterLookup = h }, func() error {
		var err error
		bobRes, err = r.two.svc.AddChannelDevice(ctx, r.bob, r.bobSes, bobReq)
		return err
	})
	var aliceRes *model.AddChannelDeviceResult
	aliceDone, aliceGo := pause(t, func(h func()) { r.one.dests.afterInsert = h }, func() error {
		var err error
		aliceRes, err = r.one.svc.AddChannelDevice(ctx, r.alice, r.aliceSes, shared)
		return err
	})
	bobGo()
	r.waitLock(t, r.two.pid, "bob's insert", bobDone)
	aliceGo()
	if err := <-aliceDone; err != nil || aliceRes.Result != model.AddDeviceOK {
		t.Fatalf("alice: %+v, err %v", aliceRes, err)
	}
	if err := <-bobDone; err != nil || bobRes.Result != model.AddDeviceTaken || bobRes.Device != nil {
		t.Fatalf("bob: %+v, err %v, want taken", bobRes, err)
	}
	if ds := r.devices(t, r.alice); len(ds) != 1 || ds[0].ID.String() != aliceRes.Device.ID || ds[0].Address != shared.Subscription.Endpoint {
		t.Fatalf("alice's devices = %+v", ds)
	}
	if ds := r.devices(t, r.bob); len(ds) != 1 || ds[0].ID.String() != bobOld {
		t.Fatalf("bob's devices = %+v, want his old device kept", ds)
	}
}

// A removal and an enrolment that replaces the same device take the same
// user row lock, in either order.
func TestDevice_RemovalSerializedWithEnrolment(t *testing.T) {
	ctx := context.Background()
	remove := func(svc *appnotification.Service, user vo.Id, id string) error {
		_, err := svc.RemoveChannelDevice(ctx, user, model.RemoveChannelDeviceRequest{Provider: model.ProviderWebPush, DeviceId: id})
		return err
	}

	t.Run("removal first", func(t *testing.T) {
		r := newDeviceLockRig(t)
		d := r.addOK(t, r.alice, r.aliceSes, r.request(t, "d", ""))
		removed, removeGo := pause(t, func(h func()) { r.two.dests.afterRemove = h }, func() error { return remove(r.two.svc, r.alice, d) })
		var res *model.AddChannelDeviceResult
		req := r.request(t, "n", d)
		enrolled := make(chan error, 1)
		go func() {
			var err error
			res, err = r.one.svc.AddChannelDevice(ctx, r.alice, r.aliceSes, req)
			enrolled <- err
		}()
		r.waitLock(t, r.one.pid, "the enrolment", enrolled)
		removeGo()
		if err := <-removed; err != nil {
			t.Fatal(err)
		}
		if err := <-enrolled; err != nil || res.Result != model.AddDeviceReplacedGone {
			t.Fatalf("enrolment: %+v, err %v, want replacedGone", res, err)
		}
		if ds := r.devices(t, r.alice); len(ds) != 0 {
			t.Fatalf("devices = %+v, want none", ds)
		}
	})

	t.Run("enrolment first", func(t *testing.T) {
		r := newDeviceLockRig(t)
		d := r.addOK(t, r.alice, r.aliceSes, r.request(t, "d", ""))
		var res *model.AddChannelDeviceResult
		req := r.request(t, "n", d)
		enrolled, enrolGo := pause(t, func(h func()) { r.one.dests.afterInsert = h }, func() error {
			var err error
			res, err = r.one.svc.AddChannelDevice(ctx, r.alice, r.aliceSes, req)
			return err
		})
		removed := make(chan error, 1)
		go func() { removed <- remove(r.two.svc, r.alice, d) }()
		r.waitLock(t, r.two.pid, "the removal", removed)
		enrolGo()
		if err := <-enrolled; err != nil || res.Result != model.AddDeviceOK {
			t.Fatalf("enrolment: %+v, err %v", res, err)
		}
		if err := <-removed; err != nil {
			t.Fatal(err)
		}
		ds := r.devices(t, r.alice)
		if len(ds) != 1 || ds[0].ID.String() != res.Device.ID {
			t.Fatalf("devices = %+v, want only the new device", ds)
		}
		if err := remove(r.two.svc, r.alice, res.Device.ID); err != nil {
			t.Fatal(err)
		}
		if ds := r.devices(t, r.alice); len(ds) != 0 {
			t.Fatalf("devices = %+v, want none", ds)
		}
	})
}
