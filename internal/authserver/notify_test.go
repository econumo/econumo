package authserver

import (
	"context"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	pingOrigin  = "https://ping.example.test"
	bellsOrigin = "https://bells.example.test"
)

type notifyFixture struct {
	appsFixture
	alerts vo.Id
	grant  vo.Id
	token  vo.Id
}

// newNotifyFixture approves the global Alerts app with notifications for the
// user and gives the user a live OAuth token of a grant for it.
func newNotifyFixture(t *testing.T) notifyFixture {
	t.Helper()
	a := newAppsFixture(t)
	alerts := a.globalAlerts(t)
	if _, err := a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, true)); err != nil {
		t.Fatal(err)
	}
	n := notifyFixture{appsFixture: a, alerts: alerts}
	n.grant, n.token = n.oauthToken(t, a.user, alerts)
	return n
}

func (n notifyFixture) oauthToken(t *testing.T, user, client vo.Id) (grant, token vo.Id) {
	t.Helper()
	grant = insertAppGrant(t, n.s, user, client)
	token = vo.NewId()
	n.creds.addOAuthToken(user, token, grant)
	return grant, token
}

func (n notifyFixture) lockForNotify(user, client, token vo.Id) (model.AppNotifyAccess, error) {
	var got model.AppNotifyAccess
	err := n.s.tx.WithTx(ctx, func(ctx context.Context) error {
		var err error
		got, err = n.s.LockForNotify(ctx, user, client, token)
		return err
	})
	return got, err
}

// userPing installs an app by address that asks for notifications and
// approves them with the acknowledgement.
func (n notifyFixture) userPing(t *testing.T) vo.Id {
	t.Helper()
	n.f.serve(pingOrigin, notesManifest("Ping", false, true), nil)
	v, err := n.s.InstallApp(ctx, n.user, session, model.InstallAppRequest{URL: pingOrigin, Permissions: []string{"read", "notifications"}, Grant: []string{"notifications"}})
	if err != nil {
		t.Fatal(err)
	}
	id := vo.MustParseId(v.ID)
	if in := mustInstall(t, n.s, n.user, id); in.Approved == nil || !in.Granted.Has(model.PermissionNotifications) {
		t.Fatalf("ping not approved with notifications: %+v", in)
	}
	return id
}

func setStoredManifest(t *testing.T, s *Service, id vo.Id, edit func(*model.AppManifest)) {
	t.Helper()
	c, err := s.repo.GetClient(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	app := *c.App
	edit(&app.Manifest)
	if _, err := s.repo.SetClientApp(ctx, id, app, nil, true); err != nil {
		t.Fatal(err)
	}
}

func isInvalidToken(err error) bool {
	u, ok := errs.AsUnauthorized(err)
	return ok && u.Msg == "Invalid access token"
}

func sameSecond(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Truncate(time.Second).Equal(b.Truncate(time.Second))
}

type notifyResult struct {
	access model.AppNotifyAccess
	err    error
}

func TestLockForNotify(t *testing.T) {
	type result = notifyResult
	cases := []struct {
		name  string
		setup func(t *testing.T, n notifyFixture) result
		check func(t *testing.T, n notifyFixture, r result)
	}{
		{"approved with notifications", func(t *testing.T, n notifyFixture) result {
			got, err := n.lockForNotify(n.user, n.alerts, n.token)
			return result{got, err}
		}, func(t *testing.T, n notifyFixture, r result) {
			in := mustInstall(t, n.s, n.user, n.alerts)
			if r.err != nil || !r.access.ApprovalID.Equal(*in.ApprovalID) || !r.access.Send || !r.access.Dot ||
				!sameSecond(r.access.SendSince, in.NotifySendSince) || r.access.SendSince == nil {
				t.Fatalf("%+v %v", r.access, r.err)
			}
		}},
		{"switches off", func(t *testing.T, n notifyFixture) result {
			if _, err := n.s.repo.SetNotifySwitches(ctx, n.user, n.alerts, model.AppNotificationSettings{}, n.s.clock.Now(), n.s.clock.Now()); err != nil {
				t.Fatal(err)
			}
			got, err := n.lockForNotify(n.user, n.alerts, n.token)
			return result{got, err}
		}, func(t *testing.T, n notifyFixture, r result) {
			in := mustInstall(t, n.s, n.user, n.alerts)
			if r.err != nil || !r.access.ApprovalID.Equal(*in.ApprovalID) || r.access.Send || r.access.Dot {
				t.Fatalf("%+v %v", r.access, r.err)
			}
		}},
		{"a notifying approval keeps its send bound", func(t *testing.T, n notifyFixture) result {
			_, err := n.db.Raw.ExecContext(ctx, n.db.Rebind("UPDATE oauth_app_installs SET notify_send_since = NULL WHERE user_id = ? AND client_id = ?"),
				n.user.String(), n.alerts.String())
			return result{err: err}
		}, func(t *testing.T, n notifyFixture, r result) {
			if r.err == nil {
				t.Fatal("the schema let a notifying approval lose notify_send_since")
			}
		}},
		{"another user's grant", func(t *testing.T, n notifyFixture) result {
			other := newUser(t, n.db, fixture.User{})
			grant := insertAppGrantUnder(t, n.s, other, n.alerts, *mustInstall(t, n.s, n.user, n.alerts).ApprovalID)
			token := vo.NewId()
			n.creds.addOAuthToken(n.user, token, grant)
			got, err := n.lockForNotify(n.user, n.alerts, token)
			return result{got, err}
		}, wantInvalidToken},
		{"another client's grant", func(t *testing.T, n notifyFixture) result {
			_, token := n.oauthToken(t, n.user, n.approvedNotes(t))
			got, err := n.lockForNotify(n.user, n.alerts, token)
			return result{got, err}
		}, wantInvalidToken},
		{"revoked grant", func(t *testing.T, n notifyFixture) result {
			if _, err := n.s.repo.RevokeGrant(ctx, n.grant, n.s.clock.Now()); err != nil {
				t.Fatal(err)
			}
			got, err := n.lockForNotify(n.user, n.alerts, n.token)
			return result{got, err}
		}, wantInvalidToken},
		{"expired grant", func(t *testing.T, n notifyFixture) result {
			old := n.s.clock.Now().Add(-GrantIdleTTL - time.Hour)
			grant := insertGrantOf(t, n.s, &model.OAuthGrant{ID: vo.NewId(), UserID: n.user, ClientID: n.alerts,
				RefreshTokenHash: hashSecret(vo.NewId().String()), CreatedAt: old, LastUsedAt: old, ExpiresAt: old.Add(GrantIdleTTL),
				Scope: model.TokenScopeApp, ApprovalID: mustInstall(t, n.s, n.user, n.alerts).ApprovalID})
			token := vo.NewId()
			n.creds.addOAuthToken(n.user, token, grant)
			got, err := n.lockForNotify(n.user, n.alerts, token)
			return result{got, err}
		}, wantInvalidToken},
		{"a redirect grant of the app", func(t *testing.T, n notifyFixture) result {
			grant := insertGrant(t, n.s, n.user, n.alerts, n.s.clock.Now(), nil)
			token := vo.NewId()
			n.creds.addOAuthToken(n.user, token, grant)
			got, err := n.lockForNotify(n.user, n.alerts, token)
			return result{got, err}
		}, wantInvalidToken},
		{"a grant of a replaced approval", func(t *testing.T, n notifyFixture) result {
			grant := insertAppGrantUnder(t, n.s, n.user, n.alerts, vo.NewId())
			token := vo.NewId()
			n.creds.addOAuthToken(n.user, token, grant)
			got, err := n.lockForNotify(n.user, n.alerts, token)
			return result{got, err}
		}, wantInvalidToken},
		{"a session token", func(t *testing.T, n notifyFixture) result {
			got, err := n.lockForNotify(n.user, n.alerts, session)
			return result{got, err}
		}, wantInvalidToken},
		{"server disabled", func(t *testing.T, n notifyFixture) result {
			n.s.issuer = ""
			got, err := n.lockForNotify(n.user, n.alerts, n.token)
			return result{got, err}
		}, wantInvalidToken},
		{"unknown client", func(t *testing.T, n notifyFixture) result {
			got, err := n.lockForNotify(n.user, vo.NewId(), n.token)
			return result{got, err}
		}, wantInvalidToken},
		{"inert user app", func(t *testing.T, n notifyFixture) result {
			ping := n.userPing(t)
			_, token := n.oauthToken(t, n.user, ping)
			n.s.SetUserInstall(false)
			got, err := n.lockForNotify(n.user, ping, token)
			return result{got, err}
		}, wantInvalidToken},
		{"no install", func(t *testing.T, n notifyFixture) result {
			other := newUser(t, n.db, fixture.User{})
			_, token := n.oauthToken(t, other, n.alerts)
			got, err := n.lockForNotify(other, n.alerts, token)
			return result{got, err}
		}, wantInvalidToken},
		{"uninstalled", func(t *testing.T, n notifyFixture) result {
			if err := n.s.repo.SetInstallUninstalled(ctx, n.user, n.alerts, n.s.clock.Now()); err != nil {
				t.Fatal(err)
			}
			got, err := n.lockForNotify(n.user, n.alerts, n.token)
			return result{got, err}
		}, wantInvalidToken},
		{"approved without notifications", func(t *testing.T, n notifyFixture) result {
			other := newUser(t, n.db, fixture.User{})
			if _, err := n.s.ApproveApp(ctx, other, session, alertsApproval(n.alerts, false)); err != nil {
				t.Fatal(err)
			}
			_, token := n.oauthToken(t, other, n.alerts)
			got, err := n.lockForNotify(other, n.alerts, token)
			return result{got, err}
		}, wantNotApproved},
		{"the stored manifest no longer asks", func(t *testing.T, n notifyFixture) result {
			setStoredManifest(t, n.s, n.alerts, func(m *model.AppManifest) { m.Permissions = []string{"read"} })
			got, err := n.lockForNotify(n.user, n.alerts, n.token)
			return result{got, err}
		}, func(t *testing.T, n notifyFixture, r result) {
			if r.err != nil || !r.access.Send {
				t.Fatalf("the snapshot decides: %+v %v", r.access, r.err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n := newNotifyFixture(t)
			c.check(t, n, c.setup(t, n))
		})
	}
}

func wantInvalidToken(t *testing.T, _ notifyFixture, r notifyResult) {
	t.Helper()
	if !isInvalidToken(r.err) {
		t.Fatalf("want the frozen 401, got %+v %v", r.access, r.err)
	}
}

func wantNotApproved(t *testing.T, _ notifyFixture, r notifyResult) {
	t.Helper()
	if !hasCode(r.err, errs.CodeAuthServerAppNotificationsNotApproved) {
		t.Fatalf("want %s, got %+v %v", errs.CodeAuthServerAppNotificationsNotApproved, r.access, r.err)
	}
}

func TestNotifyEligibility(t *testing.T) {
	n := newNotifyFixture(t)
	setStoredManifest(t, n.s, n.alerts, func(m *model.AppManifest) { m.Names = map[string]string{"de": "Warnungen"} })
	got, err := n.s.NotifyEligibility(ctx, n.user, n.alerts, "de")
	in := mustInstall(t, n.s, n.user, n.alerts)
	if err != nil || got.State != model.AppNotifyAllowed || !got.ApprovalID.Equal(*in.ApprovalID) || !got.Send ||
		got.SendSince == nil || !sameSecond(got.SendSince, in.NotifySendSince) || got.Name != "Warnungen" {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := n.s.NotifyEligibility(ctx, n.user, n.alerts, "en"); err != nil || got.Name != "Alerts" {
		t.Fatalf("%+v %v", got, err)
	}

	state := func(t *testing.T, s *Service, user, client vo.Id) model.AppNotifyState {
		t.Helper()
		got, err := s.NotifyEligibility(ctx, user, client, "en")
		if err != nil {
			t.Fatal(err)
		}
		return got.State
	}

	t.Run("held while the server is disabled", func(t *testing.T) {
		n := newNotifyFixture(t)
		n.s.issuer = ""
		if got := state(t, n.s, n.user, n.alerts); got != model.AppNotifyHeld {
			t.Fatalf("%v", got)
		}
	})
	t.Run("held while the app is inert", func(t *testing.T) {
		n := newNotifyFixture(t)
		ping := n.userPing(t)
		n.s.SetUserInstall(false)
		if got := state(t, n.s, n.user, ping); got != model.AppNotifyHeld {
			t.Fatalf("%v", got)
		}
	})
	gone := map[string]func(t *testing.T, n notifyFixture) (vo.Id, vo.Id){
		"unknown client": func(t *testing.T, n notifyFixture) (vo.Id, vo.Id) { return n.user, vo.NewId() },
		"a client with no app": func(t *testing.T, n notifyFixture) (vo.Id, vo.Id) {
			return n.user, insertGlobalClient(t, n.s, n.s.clock.Now(), appCallback)
		},
		"no install": func(t *testing.T, n notifyFixture) (vo.Id, vo.Id) {
			return newUser(t, n.db, fixture.User{}), n.alerts
		},
		"uninstalled": func(t *testing.T, n notifyFixture) (vo.Id, vo.Id) {
			if err := n.s.repo.SetInstallUninstalled(ctx, n.user, n.alerts, n.s.clock.Now()); err != nil {
				t.Fatal(err)
			}
			return n.user, n.alerts
		},
		"a snapshot without notifications": func(t *testing.T, n notifyFixture) (vo.Id, vo.Id) {
			other := newUser(t, n.db, fixture.User{})
			if _, err := n.s.ApproveApp(ctx, other, session, alertsApproval(n.alerts, false)); err != nil {
				t.Fatal(err)
			}
			return other, n.alerts
		},
	}
	for name, setup := range gone {
		t.Run("gone: "+name, func(t *testing.T) {
			n := newNotifyFixture(t)
			user, client := setup(t, n)
			if got := state(t, n.s, user, client); got != model.AppNotifyGone {
				t.Fatalf("%v", got)
			}
		})
	}
}

func TestNotifyingApps(t *testing.T) {
	n := newNotifyFixture(t)
	n.f.serve(bellsOrigin, notesManifest("Bells", false, true), appLogo)
	bells, _, err := n.s.RegisterEmbeddableApp(ctx, "Bells", bellsOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	setStoredManifest(t, n.s, bells.ID, func(m *model.AppManifest) { m.Icon = "notifications" })
	if _, err := n.s.ApproveApp(ctx, n.user, session, model.ApproveAppRequest{ID: bells.ID.String(), Origin: bellsOrigin,
		Permissions: []string{"read", "notifications"}, Grant: []string{"notifications"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := n.s.repo.SetNotifySwitches(ctx, n.user, bells.ID, model.AppNotificationSettings{Send: true, Status: true}, n.s.clock.Now(), n.s.clock.Now()); err != nil {
		t.Fatal(err)
	}
	n.approvedNotes(t)
	n.globalNotesAt(t, "https://unapproved.example.test")
	n.userPing(t)
	n.s.SetUserInstall(false)

	got, err := n.s.NotifyingApps(ctx, n.user, "en")
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	byID := map[vo.Id]model.AppNotifyFacts{}
	for _, f := range got {
		byID[f.ClientID] = f
	}
	alertsIn, bellsIn := mustInstall(t, n.s, n.user, n.alerts), mustInstall(t, n.s, n.user, bells.ID)
	if a := byID[n.alerts]; !a.ApprovalID.Equal(*alertsIn.ApprovalID) || a.Name != "Alerts" || a.Logo != "" || !a.Send || !a.Dot {
		t.Fatalf("alerts %+v", a)
	}
	if b := byID[bells.ID]; !b.ApprovalID.Equal(*bellsIn.ApprovalID) || b.Name != "Bells" || b.Logo != appLogo.DataURL() ||
		b.Icon != "notifications" || !b.Send || b.Dot {
		t.Fatalf("bells %+v", b)
	}

	n.s.issuer = ""
	if got, err := n.s.NotifyingApps(ctx, n.user, "en"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("disabled: %+v %v", got, err)
	}
}

func TestLockForDismiss_NotFoundWhenTheClientIsGone(t *testing.T) {
	n := newNotifyFixture(t)
	lock := func(client vo.Id) error {
		return n.s.tx.WithTx(ctx, func(ctx context.Context) error { return n.s.LockForDismiss(ctx, n.user, client) })
	}
	if err := lock(n.alerts); err != nil {
		t.Fatal(err)
	}
	if _, err := n.s.DeleteApp(ctx, n.alerts); err != nil {
		t.Fatal(err)
	}
	if _, ok := errs.AsNotFound(lock(n.alerts)); !ok {
		t.Fatalf("want NotFound, got %v", lock(n.alerts))
	}
}

// Dismissal only hides a row, so it stays allowed while the app is inert: the
// lock checks only that the client exists.
func TestLockForDismiss_AllowsAnInertApp(t *testing.T) {
	n := newNotifyFixture(t)
	ping := n.userPing(t)
	lock := func(client vo.Id) error {
		return n.s.tx.WithTx(ctx, func(ctx context.Context) error { return n.s.LockForDismiss(ctx, n.user, client) })
	}
	n.s.SetUserInstall(false)
	if err := lock(ping); err != nil {
		t.Fatalf("apps installed by address off: %v", err)
	}
	n.s.issuer = ""
	if err := lock(n.alerts); err != nil {
		t.Fatalf("OAuth server off: %v", err)
	}
}
