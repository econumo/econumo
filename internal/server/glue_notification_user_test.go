package server_test

import (
	"context"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/moneyfmt"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

type noSettings struct{}

func (noSettings) NotifySettings(context.Context, vo.Id) (model.NotifySettings, error) {
	return model.DefaultNotifySettings(), nil
}

func (noSettings) UpdateNotifySettings(_ context.Context, _ vo.Id, apply func(model.NotifySettings) model.NotifySettings) (model.NotifySettings, model.NotifySettings, error) {
	cur := model.DefaultNotifySettings()
	return cur, apply(cur), nil
}

// IsLiveSession answers true only for the token id equal to the user id, so
// the test sees the adapter pass both ids through in order.
func (noSettings) IsLiveSession(_ context.Context, userID, tokenID vo.Id) (bool, error) {
	return userID.Equal(tokenID), nil
}

func TestNotificationUsers_Facts(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	uid := vo.MustParseId(f.User(fixture.User{Name: "Me"}))
	repo := userrepo.NewRepo(db.Engine, db.TX)
	facts := server.NewNotificationUsers(noSettings{}, repo)
	ctx := context.Background()

	if loc, err := facts.Location(ctx, uid); err != nil || loc != time.UTC {
		t.Fatalf("no stored zone: loc = %v, err = %v", loc, err)
	}
	if err := repo.UpdateTimezone(ctx, uid, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	if loc, err := facts.Location(ctx, uid); err != nil || loc.String() != "Europe/Berlin" {
		t.Fatalf("stored zone: loc = %v, err = %v", loc, err)
	}
	if active, err := facts.IsActive(ctx, uid); err != nil || !active {
		t.Fatalf("active = %v, err = %v", active, err)
	}
	g0, err := facts.Generation(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.BumpCredentialsGeneration(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if g1, err := facts.Generation(ctx, uid); err != nil || g1 != g0+1 {
		t.Fatalf("generation %d -> %d, err = %v", g0, g1, err)
	}
	if live, err := facts.PresenterIsLiveSession(ctx, uid, uid); err != nil || !live {
		t.Fatalf("live session: %v, err = %v", live, err)
	}
	if live, err := facts.PresenterIsLiveSession(ctx, uid, vo.NewId()); err != nil || live {
		t.Fatalf("other token: %v, err = %v", live, err)
	}
	if ids, err := facts.UsersToReconcile(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("no accounts: ids = %v, err = %v", ids, err)
	}
	f.Account(fixture.Account{UserID: uid.String()})
	if ids, err := facts.UsersToReconcile(ctx); err != nil || len(ids) != 1 || !ids[0].Equal(uid) {
		t.Fatalf("owner: ids = %v, err = %v", ids, err)
	}
}

func TestNotificationUsers_NumberFormat(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	uid := vo.MustParseId(f.User(fixture.User{Name: "Me"}))
	repo := userrepo.NewRepo(db.Engine, db.TX)
	facts := server.NewNotificationUsers(noSettings{}, repo)
	ctx := context.Background()

	if _, ok, err := facts.NumberFormat(ctx, uid); err != nil || ok {
		t.Fatalf("none stored: ok = %v, err = %v", ok, err)
	}
	want := moneyfmt.Recipe{Locale: "de-DE", Decimal: ",", Group: ".", GroupSizes: []int{3}, MinGrouping: 1, Symbol: moneyfmt.SymbolAfter, Space: true}
	u, err := repo.GetByID(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	u.SetNumberFormat(want, repo.NextIdentity(), time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC))
	if err := repo.Save(ctx, u); err != nil {
		t.Fatal(err)
	}
	got, ok, err := facts.NumberFormat(ctx, uid)
	if err != nil || !ok || got.JSON() != want.JSON() {
		t.Fatalf("stored: %+v, ok = %v, err = %v", got, ok, err)
	}
}

func TestNotificationUsers_WriteAccess(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	full := vo.MustParseId(f.User(fixture.User{Email: "full@example.test"}))
	readonly := vo.MustParseId(f.User(fixture.User{Email: "ro@example.test", AccessLevel: "readonly"}))
	expired := vo.MustParseId(f.User(fixture.User{Email: "expired@example.test", AccessUntil: &past}))
	trial := vo.MustParseId(f.User(fixture.User{Email: "trial@example.test", AccessUntil: &future}))
	marked := vo.MustParseId(f.User(fixture.User{Email: "marked@example.test"}))
	if _, err := db.Raw.ExecContext(context.Background(), db.Rebind("UPDATE users SET deletion_marked_at = ? WHERE id = ?"), past, marked.String()); err != nil {
		t.Fatal(err)
	}
	inactive := vo.MustParseId(f.User(fixture.User{Email: "off@example.test", Inactive: true}))
	facts := server.NewNotificationUsers(noSettings{}, userrepo.NewRepo(db.Engine, db.TX))

	for name, c := range map[string]struct {
		id   vo.Id
		want bool
	}{"full": {full, true}, "readonly": {readonly, false}, "expired": {expired, false}, "trial": {trial, true}, "inactive": {inactive, false}, "marked for deletion": {marked, false}} {
		got, err := facts.WriteAccess(context.Background(), c.id, now)
		if err != nil || got != c.want {
			t.Fatalf("%s: got %v, err %v, want %v", name, got, err, c.want)
		}
	}
}
