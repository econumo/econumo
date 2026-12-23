package repo_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	authrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
)

type deletionEnv struct {
	t   *testing.T
	ctx context.Context
	r   *authrepo.Repo
	now time.Time
}

func newDeletionEnv(t *testing.T) *deletionEnv {
	db := dbtest.New(t)
	return &deletionEnv{t: t, ctx: context.Background(), r: authrepo.NewRepo(db.Engine, db.TX),
		now: time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)}
}

func (e *deletionEnv) insert(created time.Time, issuer, origin string) model.AppDataDeletion {
	e.t.Helper()
	d := model.AppDataDeletion{ID: vo.NewId(), ClientID: vo.NewId(), UserID: vo.NewId(), Issuer: issuer, Origin: origin,
		URL: origin + "/econumo/delete", Reason: model.AppDataDeletionUninstalled,
		NextAttemptAt: created, ClaimedUntil: created, CreatedAt: created}
	if err := e.r.InsertDataDeletion(e.ctx, d); err != nil {
		e.t.Fatal(err)
	}
	return d
}

func (e *deletionEnv) claim(now time.Time, hash string) *model.AppDataDeletion {
	e.t.Helper()
	got, err := e.r.ClaimDataDeletion(e.ctx, now, now.Add(2*time.Minute), hash)
	if err != nil {
		e.t.Fatalf("ClaimDataDeletion(%s) = %v", hash, err)
	}
	return got
}

func TestDataDeletion_ClaimConfirmFinish(t *testing.T) {
	e := newDeletionEnv(t)
	d := e.insert(e.now, "https://econumo.test", "https://app.test")

	got := e.claim(e.now, "h1")
	want := d
	want.TokenHash, want.Attempts, want.ClaimedUntil = "h1", 1, e.now.Add(2*time.Minute)
	if !reflect.DeepEqual(*got, want) {
		t.Fatalf("claim = %+v, want %+v", *got, want)
	}
	if _, err := e.r.ClaimDataDeletion(e.ctx, e.now.Add(time.Minute), e.now.Add(3*time.Minute), "h2"); !isNotFound(err) {
		t.Fatalf("a claim inside the lease must find nothing, got %v", err)
	}

	if _, err := e.r.ConfirmDataDeletion(e.ctx, "h1", vo.NewId(), e.now); !isNotFound(err) {
		t.Fatalf("confirm with another client: want NotFound, got %v", err)
	}
	if _, err := e.r.ConfirmDataDeletion(e.ctx, "h1", d.ClientID, e.now.Add(2*time.Minute)); !isNotFound(err) {
		t.Fatalf("confirm once the lease ended: want NotFound, got %v", err)
	}
	if ok, err := e.r.FinishDataDeletion(e.ctx, d.ID, "h1"); err != nil || ok {
		t.Fatalf("finish without a confirmation = %v %v", ok, err)
	}
	conf, err := e.r.ConfirmDataDeletion(e.ctx, "h1", d.ClientID, e.now.Add(time.Minute))
	want.Confirmed = true
	if err != nil || !reflect.DeepEqual(*conf, want) {
		t.Fatalf("confirm = %+v %v, want %+v", conf, err, want)
	}
	if open, err := e.r.HasOpenDataDeletion(e.ctx, d.UserID, d.Origin); err != nil || !open {
		t.Fatalf("HasOpenDataDeletion before finish = %v %v", open, err)
	}
	if open, _ := e.r.HasOpenDataDeletion(e.ctx, d.UserID, "https://other.test"); open {
		t.Fatal("another origin has no open request")
	}
	if ok, err := e.r.FinishDataDeletion(e.ctx, d.ID, "h1"); err != nil || !ok {
		t.Fatalf("finish = %v %v", ok, err)
	}
	if open, err := e.r.HasOpenDataDeletion(e.ctx, d.UserID, d.Origin); err != nil || open {
		t.Fatalf("HasOpenDataDeletion after finish = %v %v", open, err)
	}
}

func TestDataDeletion_StaleLeaseCannotTouchTheNewAttempt(t *testing.T) {
	e := newDeletionEnv(t)
	d := e.insert(e.now, "https://econumo.test", "https://app.test")
	e.claim(e.now, "old")

	later := e.now.Add(3 * time.Minute)
	e.claim(later, "new")
	if _, err := e.r.ConfirmDataDeletion(e.ctx, "old", d.ClientID, later); !isNotFound(err) {
		t.Fatalf("the old token must not confirm, got %v", err)
	}
	conf, err := e.r.ConfirmDataDeletion(e.ctx, "new", d.ClientID, later)
	if err != nil || conf.Attempts != 2 || !conf.Confirmed {
		t.Fatalf("confirm new = %+v %v", conf, err)
	}

	if ok, err := e.r.FinishDataDeletion(e.ctx, d.ID, "old"); err != nil || ok {
		t.Fatalf("stale finish = %v %v", ok, err)
	}
	if ok, err := e.r.RescheduleDataDeletion(e.ctx, d.ID, "old", later.Add(time.Hour), later); err != nil || ok {
		t.Fatalf("stale reschedule = %v %v", ok, err)
	}
	if ok, err := e.r.GiveUpDataDeletion(e.ctx, d.ID, "old"); err != nil || ok {
		t.Fatalf("stale give up = %v %v", ok, err)
	}

	again, err := e.r.ConfirmDataDeletion(e.ctx, "new", d.ClientID, later)
	if err != nil || !reflect.DeepEqual(again, conf) {
		t.Fatalf("the new attempt changed: %+v %v, want %+v", again, err, conf)
	}
	if ok, err := e.r.FinishDataDeletion(e.ctx, d.ID, "new"); err != nil || !ok {
		t.Fatalf("finish new = %v %v", ok, err)
	}
}

func TestDataDeletion_ClaimPrefersAFirstAttempt(t *testing.T) {
	e := newDeletionEnv(t)
	failing := e.insert(e.now.Add(-time.Hour), "https://econumo.test", "https://stuck.test")
	e.claim(e.now.Add(-time.Hour), "h1")
	if ok, err := e.r.RescheduleDataDeletion(e.ctx, failing.ID, "h1", e.now.Add(-30*time.Minute), e.now.Add(-time.Hour)); err != nil || !ok {
		t.Fatalf("reschedule = %v %v", ok, err)
	}
	fresh := e.insert(e.now.Add(-10*time.Minute), "https://econumo.test", "https://app.test")

	if got := e.claim(e.now, "h2"); got.ID != fresh.ID {
		t.Fatalf("first claim took %s, want the never-attempted %s", got.ID, fresh.ID)
	}
	if got := e.claim(e.now, "h3"); got.ID != failing.ID || got.Attempts != 2 {
		t.Fatalf("second claim = %+v, want the failing row's second attempt", got)
	}
}

func TestDataDeletion_RescheduleAndGiveUp(t *testing.T) {
	e := newDeletionEnv(t)
	d := e.insert(e.now, "https://econumo.test", "https://app.test")
	e.claim(e.now, "h1")

	at := e.now.Add(10 * time.Second)
	next := at.Add(time.Minute)
	if ok, err := e.r.RescheduleDataDeletion(e.ctx, d.ID, "h1", next, at); err != nil || !ok {
		t.Fatalf("reschedule = %v %v", ok, err)
	}
	if _, err := e.r.ConfirmDataDeletion(e.ctx, "h1", d.ClientID, at); !isNotFound(err) {
		t.Fatalf("a rescheduled row keeps no token, got %v", err)
	}
	if _, err := e.r.ConfirmDataDeletion(e.ctx, "", d.ClientID, e.now.Add(-time.Hour)); !isNotFound(err) {
		t.Fatalf("an empty token confirms nothing, got %v", err)
	}
	if _, err := e.r.ClaimDataDeletion(e.ctx, next.Add(-time.Second), next.Add(time.Minute), "h2"); !isNotFound(err) {
		t.Fatalf("a claim before next_attempt_at must find nothing, got %v", err)
	}
	got := e.claim(next, "h2")
	if got.Attempts != 2 || got.TokenHash != "h2" || got.Confirmed || !got.NextAttemptAt.Equal(next) {
		t.Fatalf("second claim = %+v", got)
	}
	if ok, err := e.r.GiveUpDataDeletion(e.ctx, d.ID, "h2"); err != nil || !ok {
		t.Fatalf("give up = %v %v", ok, err)
	}
	if open, _ := e.r.HasOpenDataDeletion(e.ctx, d.UserID, d.Origin); open {
		t.Fatal("a given up request is not open")
	}
}

func TestDataDeletion_ClaimSkipsExhaustedAndTakesOldestFirst(t *testing.T) {
	e := newDeletionEnv(t)
	newer := e.insert(e.now.Add(-time.Minute), "https://econumo.test", "https://new.test")
	older := e.insert(e.now.Add(-time.Hour), "https://econumo.test", "https://old.test")

	if got := e.claim(e.now, "a"); got.ID != older.ID {
		t.Fatalf("claimed %s, want the oldest %s", got.ID, older.ID)
	}
	if got := e.claim(e.now, "b"); got.ID != newer.ID {
		t.Fatalf("claimed %s, want %s", got.ID, newer.ID)
	}

	e2 := newDeletionEnv(t)
	d := e2.insert(e2.now, "https://econumo.test", "https://app.test")
	at := e2.now
	for i := 1; i <= model.AppDataDeletionMaxAttempts; i++ {
		hash := "h" + string(rune('a'+i))
		got := e2.claim(at, hash)
		if got.Attempts != i {
			t.Fatalf("attempt %d: got %d", i, got.Attempts)
		}
		if ok, err := e2.r.RescheduleDataDeletion(e2.ctx, d.ID, hash, at, at); err != nil || !ok {
			t.Fatalf("reschedule %d = %v %v", i, ok, err)
		}
		at = at.Add(time.Second)
	}
	if _, err := e2.r.ClaimDataDeletion(e2.ctx, at, at.Add(2*time.Minute), "last"); !isNotFound(err) {
		t.Fatalf("an exhausted row must not be claimed, got %v", err)
	}
}

func TestDataDeletion_PurgeExhaustedOnceLeaseExpired(t *testing.T) {
	e := newDeletionEnv(t)
	d := e.insert(e.now, "https://econumo.test", "https://app.test")
	at := e.now
	for i := 1; i < model.AppDataDeletionMaxAttempts; i++ {
		hash := "h" + string(rune('a'+i))
		e.claim(at, hash)
		if ok, err := e.r.RescheduleDataDeletion(e.ctx, d.ID, hash, at, at); err != nil || !ok {
			t.Fatalf("reschedule %d = %v %v", i, ok, err)
		}
		at = at.Add(time.Second)
	}
	// The last attempt crashes: its lease is left to expire.
	last := e.claim(at, "last")
	if last.Attempts != model.AppDataDeletionMaxAttempts {
		t.Fatalf("last attempt = %d", last.Attempts)
	}
	old := e.now.Add(-30 * 24 * time.Hour)
	if n, err := e.r.PurgeDataDeletions(e.ctx, at.Add(time.Minute), old, ""); err != nil || n != 0 {
		t.Fatalf("purge inside the lease = %d %v", n, err)
	}
	if n, err := e.r.PurgeDataDeletions(e.ctx, last.ClaimedUntil, old, ""); err != nil || n != 1 {
		t.Fatalf("purge once the lease expired = %d %v", n, err)
	}
}

func TestDataDeletion_PurgeByAgeAndIssuer(t *testing.T) {
	e := newDeletionEnv(t)
	stale := e.insert(e.now.Add(-31*24*time.Hour), "https://econumo.test", "https://a.test")
	fresh := e.insert(e.now, "https://econumo.test", "https://b.test")
	moved := e.insert(e.now, "https://old-econumo.test", "https://c.test")
	cutoff := e.now.Add(-30 * 24 * time.Hour)

	if n, err := e.r.PurgeDataDeletions(e.ctx, e.now, cutoff, ""); err != nil || n != 1 {
		t.Fatalf("purge by age only = %d %v", n, err)
	}
	if open, _ := e.r.HasOpenDataDeletion(e.ctx, stale.UserID, stale.Origin); open {
		t.Fatal("the stale row must go")
	}
	if open, _ := e.r.HasOpenDataDeletion(e.ctx, moved.UserID, moved.Origin); !open {
		t.Fatal("an empty issuer must not purge by issuer")
	}
	if n, err := e.r.PurgeDataDeletions(e.ctx, e.now, cutoff, "https://econumo.test"); err != nil || n != 1 {
		t.Fatalf("purge by issuer = %d %v", n, err)
	}
	if open, _ := e.r.HasOpenDataDeletion(e.ctx, moved.UserID, moved.Origin); open {
		t.Fatal("a row of another issuer must go")
	}
	if open, _ := e.r.HasOpenDataDeletion(e.ctx, fresh.UserID, fresh.Origin); !open {
		t.Fatal("a fresh row of this issuer stays")
	}
}

func TestDataDeletion_TokenHashUnique(t *testing.T) {
	e := newDeletionEnv(t)
	e.insert(e.now, "https://econumo.test", "https://a.test")
	e.insert(e.now, "https://econumo.test", "https://b.test")
	e.claim(e.now, "same")
	if _, err := e.r.ClaimDataDeletion(e.ctx, e.now, e.now.Add(2*time.Minute), "same"); err == nil || isNotFound(err) {
		t.Fatalf("a second live row with the same token hash must fail, got %v", err)
	}
}

func TestInstall_ConnectedOrigin(t *testing.T) {
	e := newAppsEnv(t)
	user := vo.MustParseId(userA)
	client := e.client(nil, true)
	e.setApp(client, testApp("https://reports.test", nil, e.now), nil)
	e.approve(user, client, "https://reports.test")

	if got, _ := e.r.GetInstall(e.ctx, user, client); got.ConnectedOrigin != "" {
		t.Fatalf("an approval alone connects nothing: %+v", got)
	}
	if err := e.r.SetConnectedOrigin(e.ctx, user, client, "https://reports.test"); err != nil {
		t.Fatal(err)
	}
	check := func(step string) {
		t.Helper()
		got, err := e.r.GetInstall(e.ctx, user, client)
		if err != nil || got.ConnectedOrigin != "https://reports.test" {
			t.Fatalf("%s: GetInstall = %+v %v", step, got, err)
		}
		v, err := e.r.GetVisibleApp(e.ctx, user, client)
		if err != nil || v.Install == nil || v.Install.ConnectedOrigin != "https://reports.test" {
			t.Fatalf("%s: GetVisibleApp = %+v %v", step, v.Install, err)
		}
		list, err := e.r.ListVisibleApps(e.ctx, user)
		if err != nil || len(list) != 1 || list[0].Install == nil || list[0].Install.ConnectedOrigin != "https://reports.test" {
			t.Fatalf("%s: ListVisibleApps = %+v %v", step, list, err)
		}
	}
	check("connected")
	e.approve(user, client, "https://reports.test")
	check("re-approved")
	if _, err := e.r.DropClientApprovals(e.ctx, client, &user, e.now); err != nil {
		t.Fatal(err)
	}
	check("consent_required")
	e.approve(user, client, "https://reports.test")
	if _, err := e.r.DropClientApprovals(e.ctx, client, nil, e.now); err != nil {
		t.Fatal(err)
	}
	check("client consent_required")
	e.approve(user, client, "https://reports.test")
	if _, err := e.r.RequireUserConsent(e.ctx, user, e.now); err != nil {
		t.Fatal(err)
	}
	check("user consent_required")
	if err := e.r.SetInstallUninstalled(e.ctx, user, client, e.now); err != nil {
		t.Fatal(err)
	}
	check("uninstalled")
}
