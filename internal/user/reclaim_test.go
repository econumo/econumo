package user_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

type fakeChannels struct {
	calls []vo.Id
	fail  error
}

func (f *fakeChannels) RevokeAllForUser(_ context.Context, userID vo.Id) error {
	f.calls = append(f.calls, userID)
	return f.fail
}

func TestReclaim_RevokesTelegram(t *testing.T) {
	svc, _, _, uid, pwreqs := newAuthEnvFull(t)
	ctx := context.Background()
	ch := &fakeChannels{}
	svc.SetNotificationChannels(ch)

	if err := svc.AdminChangePassword(ctx, "auth@econumo.test", "operator-set-pw-1"); err != nil {
		t.Fatalf("AdminChangePassword: %v", err)
	}
	pr := &model.PasswordRequest{
		ID: vo.NewId(), UserID: uid, Code: appuser.HashResetCode("482913"),
		CreatedAt: authT0, UpdatedAt: authT0, ExpiredAt: authT0.Add(10 * time.Minute),
	}
	if err := pwreqs.Save(ctx, pr); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResetPassword(ctx, model.ResetPasswordRequest{
		Username: "auth@econumo.test", Code: "482913", Password: "next-secret",
	}); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if len(ch.calls) != 2 || !ch.calls[0].Equal(uid) || !ch.calls[1].Equal(uid) {
		t.Fatalf("revocations = %v", ch.calls)
	}
}

// The revocation shares the reclaim's transaction: when it fails, the new
// password does not land either.
func TestReclaim_RollsBackWhenTheTelegramRevocationFails(t *testing.T) {
	svc, _, _, _ := newAuthEnv(t)
	ctx := context.Background()
	svc.SetNotificationChannels(&fakeChannels{fail: errors.New("boom")})
	if err := svc.AdminChangePassword(ctx, "auth@econumo.test", "operator-set-pw-1"); err == nil {
		t.Fatal("a failed revocation must fail the reclaim")
	}
	if _, err := svc.Login(ctx, model.LoginRequest{Username: "auth@econumo.test", Password: "operator-set-pw-1"}, "ua", authT0); err == nil {
		t.Fatal("the password write must have rolled back")
	}
}

func TestDeactivate_RevokesTelegram(t *testing.T) {
	db := dbtest.New(t)
	svc, _, _, uid := newAuthEnvOn(t, db)
	users := userrepo.NewRepo(db.Engine, db.TX)
	ctx := context.Background()
	ch := &fakeChannels{}
	svc.SetNotificationChannels(ch)
	if err := svc.AdminDeactivate(ctx, "auth@econumo.test"); err != nil {
		t.Fatal(err)
	}
	if len(ch.calls) != 1 || !ch.calls[0].Equal(uid) {
		t.Fatalf("revocations = %v", ch.calls)
	}

	if err := svc.AdminActivate(ctx, "auth@econumo.test"); err != nil {
		t.Fatal(err)
	}
	ch.fail = errors.New("boom")
	if err := svc.AdminDeactivate(ctx, "auth@econumo.test"); err == nil {
		t.Fatal("a failed revocation must fail the deactivation")
	}
	if u, err := users.GetByID(ctx, uid); err != nil || !u.IsActive {
		t.Fatalf("the deactivation must have rolled back: %+v, err %v", u, err)
	}
}

func TestIsLiveSession(t *testing.T) {
	svc, tokens, clk, uid := newAuthEnv(t)
	ctx := context.Background()
	exp := authT0.Add(appuser.SessionTTL)
	past := authT0.Add(-time.Minute)
	live := seedToken(t, tokens, uid, model.TokenKindSession, "eco_ses_live-check", &exp)
	pat := seedToken(t, tokens, uid, model.TokenKindPersonal, "eco_pat_live-check", &exp)
	expired := seedToken(t, tokens, uid, model.TokenKindSession, "eco_ses_expired-check", &past)
	revoked := seedToken(t, tokens, uid, model.TokenKindSession, "eco_ses_revoked-check", &exp)
	if err := tokens.Revoke(ctx, revoked, authT0); err != nil {
		t.Fatal(err)
	}
	other, err := svc.AdminCreateUser(ctx, "Other", "other@econumo.test", "secretpass")
	if err != nil {
		t.Fatal(err)
	}
	clk.now = authT0.Add(time.Second)

	for _, c := range []struct {
		name  string
		user  vo.Id
		token vo.Id
		want  bool
	}{
		{"live session", uid, live, true},
		{"personal token", uid, pat, false},
		{"expired session", uid, expired, false},
		{"revoked session", uid, revoked, false},
		{"another user's session", other, live, false},
		{"unknown token", uid, vo.NewId(), false},
		{"no token", uid, vo.Id{}, false},
	} {
		got, err := svc.IsLiveSession(ctx, c.user, c.token)
		if err != nil || got != c.want {
			t.Errorf("%s: %v, err %v, want %v", c.name, got, err, c.want)
		}
	}
}
