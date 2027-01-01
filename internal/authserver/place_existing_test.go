package authserver

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

type savedOrders map[vo.Id][]string

func (o savedOrders) GetAppOrder(_ context.Context, userID vo.Id) ([]string, error) {
	return o[userID], nil
}

func newPlaceFixture(t *testing.T) (appsFixture, savedOrders) {
	t.Helper()
	a, saved := newAppsFixture(t), savedOrders{}
	a.place.remember = true
	a.s.SetAppOrderStore(saved)
	return a, saved
}

// globalCreated registers an official app that the user has, created on the
// given day of December.
func (a appsFixture) globalCreated(t *testing.T, name string, day int) vo.Id {
	t.Helper()
	id := a.globalNotesAt(t, "https://"+name+".example.test")
	a.createdOn(t, id, day)
	optIn(t, a.s, a.user, id)
	return id
}

func (a appsFixture) createdOn(t *testing.T, id vo.Id, day int) {
	t.Helper()
	a.db.Exec(t, a.db.Rebind("UPDATE oauth_clients SET created_at = ? WHERE id = ?"), time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC), id.String())
}

func (a appsFixture) placedFor(user vo.Id) (ids []vo.Id) {
	for _, c := range a.place.placed {
		if c.user.Equal(user) {
			ids = append(ids, c.app)
		}
	}
	return ids
}

func (a appsFixture) mustPlace(t *testing.T, want int) {
	t.Helper()
	if n, err := a.s.PlaceInstalledApps(ctx); err != nil || n != want {
		t.Fatalf("PlaceInstalledApps = %d %v, want %d", n, err, want)
	}
}

func TestPlaceInstalledApps_SavedOrderThenCreation(t *testing.T) {
	a, saved := newPlaceFixture(t)
	// Ids rise in this order, creation does not.
	d, b, x, c := a.globalCreated(t, "d", 4), a.globalCreated(t, "b", 2), a.globalCreated(t, "x", 1), a.globalCreated(t, "c", 3)
	if err := a.s.repo.SetInstallUninstalled(ctx, a.user, x, time.Now()); err != nil {
		t.Fatal(err)
	}
	a.globalNotes(t) // never installed
	saved[a.user] = []string{d.String(), "not-an-id", x.String(), vo.NewId().String()}

	a.mustPlace(t, 3)
	if got, want := a.placedFor(a.user), []vo.Id{d, b, c}; !slices.Equal(got, want) {
		t.Fatalf("placed %v, want %v", got, want)
	}
	for _, p := range a.place.placed {
		if !sameIDs(p.installed, d, b, c) {
			t.Fatalf("placed among %v", p.installed)
		}
	}
	if !slices.ContainsFunc(a.creds.locked, a.user.Equal) {
		t.Fatal("the user row was not locked")
	}

	a.mustPlace(t, 0)
	if len(a.place.placed) != 3 {
		t.Fatalf("a second run placed %v", a.place.placed[3:])
	}
}

func TestPlaceInstalledApps_WhatCountsAsInstalled(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, a appsFixture) vo.Id{
		"by address, approved": func(t *testing.T, a appsFixture) vo.Id { return a.installCalendar(t, a.user) },
		"by address, no row": func(t *testing.T, a appsFixture) vo.Id {
			id := a.installCalendar(t, a.user)
			a.db.Exec(t, a.db.Rebind("DELETE FROM oauth_app_installs WHERE client_id = ?"), id.String())
			return id
		},
		"by address, inert now": func(t *testing.T, a appsFixture) vo.Id {
			id := a.installCalendar(t, a.user)
			a.s.SetUserInstall(false)
			return id
		},
		"awaiting consent": func(t *testing.T, a appsFixture) vo.Id { return a.globalCreated(t, "b", 1) },
		"apps switched off": func(t *testing.T, a appsFixture) vo.Id {
			id := a.globalCreated(t, "b", 1)
			a.s.SetAppsEnabled(false)
			a.s.issuer = ""
			return id
		},
		"a deactivated user": func(t *testing.T, a appsFixture) vo.Id {
			a.db.Exec(t, a.db.Rebind("UPDATE users SET is_active = false, deletion_marked_at = ? WHERE id = ?"), time.Now().UTC(), a.user.String())
			return a.globalCreated(t, "b", 1)
		},
		"permissions that no longer decode": func(t *testing.T, a appsFixture) vo.Id {
			id := a.installCalendar(t, a.user)
			a.db.Exec(t, a.db.Rebind("UPDATE oauth_app_installs SET granted_permissions = 'read unknown' WHERE client_id = ?"), id.String())
			return id
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := newPlaceFixture(t)
			newUser(t, a.db, fixture.User{}) // has no app
			app := setup(t, a)
			a.place.placed, a.place.placements = nil, nil

			a.mustPlace(t, 1)
			if c := a.place.placed; len(c) != 1 || !c[0].user.Equal(a.user) || !c[0].app.Equal(app) {
				t.Fatalf("placed %+v, want %s for %s only", c, app, a.user)
			}
		})
	}
}

// A malformed stored sort key or id reaches the step as a validation error.
func TestPlaceInstalledApps_SkipsAUserWithCorruptData(t *testing.T) {
	a, _ := newPlaceFixture(t)
	app := a.globalCreated(t, "b", 1)
	second := newUser(t, a.db, fixture.User{})
	optIn(t, a.s, second, app)
	a.place.failAt, a.place.failWith = 1, errs.NewValidation("invalid sort key")
	var out bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	a.mustPlace(t, 1)
	calls := a.place.placed
	if len(calls) != 2 || calls[0].user.Equal(calls[1].user) || len(a.place.placements[calls[1].user]) != 1 {
		t.Fatalf("placed %+v, want the next user reached", calls)
	}
	for _, want := range []string{"level=WARN", "user_id=" + calls[0].user.String(), "invalid sort key"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("log lacks %q: %s", want, out.String())
		}
	}
}

// A run that stopped halfway keeps what it did, and the next one does the rest.
func TestPlaceInstalledApps_GoesOnAfterAFailure(t *testing.T) {
	a, _ := newPlaceFixture(t)
	app := a.globalCreated(t, "b", 1)
	second := newUser(t, a.db, fixture.User{})
	optIn(t, a.s, second, app)
	a.place.failAt = 2

	if n, err := a.s.PlaceInstalledApps(ctx); !errors.Is(err, errPlacing) || n != 1 {
		t.Fatalf("PlaceInstalledApps = %d %v, want 1 and the placer's error", n, err)
	} else if !strings.Contains(err.Error(), a.place.placed[1].user.String()) {
		t.Fatalf("err = %v, want the user named", err)
	}
	a.place.failAt, a.place.placed = 0, nil
	a.mustPlace(t, 1)
	if len(a.place.placed) != 1 || len(a.place.placements) != 2 {
		t.Fatalf("placed %+v, places %v", a.place.placed, a.place.placements)
	}
}

// deletedMeanwhile deletes one app right before it is locked, like an
// operator's delete that commits after the installed apps were listed. locked
// records the order of the locks.
type deletedMeanwhile struct {
	Repository
	app    vo.Id
	locked *[]string
}

func (r deletedMeanwhile) ShareLockClient(ctx context.Context, id vo.Id) error {
	*r.locked = append(*r.locked, id.String())
	if id.Equal(r.app) {
		if _, err := r.DeleteClient(ctx, id); err != nil {
			return err
		}
	}
	return r.Repository.ShareLockClient(ctx, id)
}

func TestPlacing_SkipsAnAppDeletedMeanwhile(t *testing.T) {
	a, saved := newPlaceFixture(t)
	b, c, d := a.globalCreated(t, "b", 1), a.globalCreated(t, "c", 2), a.globalCreated(t, "d", 3)
	order := []string{d.String(), c.String(), b.String()}
	saved[a.user] = order
	var locked []string
	real := a.s.repo
	a.s.repo = deletedMeanwhile{Repository: real, app: c, locked: &locked}
	a.mustPlace(t, 2)
	if got := a.placedFor(a.user); !slices.Equal(got, []vo.Id{d, b}) {
		t.Fatalf("placed %v", got)
	}
	if len(locked) != 3 || !slices.IsSortedFunc(locked, strings.Compare) {
		t.Fatalf("clients locked %v, want the three in id order", locked)
	}

	locked = nil
	a.s.repo = deletedMeanwhile{Repository: real, app: b, locked: &locked}
	if _, err := a.s.SetAppOrder(ctx, a.user, session, model.SetAppOrderRequest{IDs: order}); err != nil {
		t.Fatal(err)
	}
	if got := a.place.reordered; len(got) != 1 || !slices.Equal(got[0], []vo.Id{d}) {
		t.Fatalf("reordered %v", got)
	}
	if !slices.Equal(locked, []string{b.String(), d.String()}) {
		t.Fatalf("clients locked %v, want id order", locked)
	}
}

func TestPlaceInstalledApps_FailsWithoutTheSavedOrder(t *testing.T) {
	a := newAppsFixture(t)
	if _, err := a.s.PlaceInstalledApps(ctx); !errors.Is(err, errPlacementNotWired) {
		t.Fatalf("err = %v", err)
	}
}
