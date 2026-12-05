package user_test

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	appuser "github.com/econumo/econumo/internal/user"
)

var sixDigits = regexp.MustCompile(`^\d{6}$`)

// newDesktopDeleteEnv is the self-service env in desktop mode, with a wiper
// that changes nothing beyond what the user feature deletes itself.
func newDesktopDeleteEnv(t *testing.T) *selfDeleteEnv {
	t.Helper()
	e := newSelfDeleteEnv(t)
	e.svc.SetDeletion(e.store, e.audit, e.requests, appuser.DeletionConfig{Desktop: true})
	e.svc.SetDataWiper(noopWiper{})
	return e
}

// presentedToken seeds a token of the kind and returns its row id, as the
// handler hands it over from the authenticated request.
func (e *selfDeleteEnv) presentedToken(t *testing.T, uid vo.Id, kind string) vo.Id {
	t.Helper()
	exp := authT0.Add(appuser.SessionTTL)
	return seedToken(t, e.tokens, uid, kind, "eco_"+kind+"_"+vo.NewId().String(), &exp)
}

func (e *selfDeleteEnv) desktopRequest(t *testing.T, uid vo.Id, password string) string {
	t.Helper()
	res, err := e.svc.RequestUserDeletion(context.Background(), uid, model.RequestUserDeletionRequest{
		Password: password, TokenID: e.presentedToken(t, uid, model.TokenKindSession)})
	if err != nil {
		t.Fatalf("RequestUserDeletion: %v", err)
	}
	if !sixDigits.MatchString(res.Code) {
		t.Fatalf("returned code = %q, want six digits", res.Code)
	}
	return res.Code
}

func (e *selfDeleteEnv) auditEvents(t *testing.T, event string) []model.UserAuditEvent {
	t.Helper()
	rows, err := e.audit.ListByEvent(context.Background(), event, time.Time{}, "", 100)
	if err != nil {
		t.Fatalf("ListByEvent: %v", err)
	}
	return rows
}

func TestRequestUserDeletion_DesktopReturnsAConfirmedCode(t *testing.T) {
	ctx := context.Background()

	t.Run("a profile with a password", func(t *testing.T) {
		e := newDesktopDeleteEnv(t)
		uid := e.passwordUser(t)

		_, err := e.svc.RequestUserDeletion(ctx, uid, model.RequestUserDeletionRequest{
			Password: "wrong-password", TokenID: e.presentedToken(t, uid, model.TokenKindSession)})
		wantValidationCode(t, err, errs.CodeUserPasswordIncorrect)
		e.wantNoRequest(t, uid)

		code := e.desktopRequest(t, uid, selfDeletePassword)
		r, err := e.requests.GetByUser(ctx, uid)
		if err != nil {
			t.Fatalf("GetByUser: %v", err)
		}
		if r.Code != appuser.HashResetCode(code) {
			t.Errorf("stored code = %q, want the hash of the returned code", r.Code)
		}
		if r.ConfirmedAt == nil || !r.ConfirmedAt.Equal(e.clk.now) {
			t.Errorf("confirmed_at = %v, want %v", r.ConfirmedAt, e.clk.now)
		}
		if len(e.mail.msgs) != 0 {
			t.Fatalf("desktop mode sent %d emails", len(e.mail.msgs))
		}
	})

	t.Run("a passwordless profile", func(t *testing.T) {
		e := newDesktopDeleteEnv(t)
		u, err := e.svc.ProvisionExternalUser(ctx, "No Password", "no-password@econumo.test")
		if err != nil {
			t.Fatalf("ProvisionExternalUser: %v", err)
		}
		e.desktopRequest(t, u.ID, "")
		if r, err := e.requests.GetByUser(ctx, u.ID); err != nil || r.ConfirmedAt == nil {
			t.Fatalf("stored request = %+v, %v; want a confirmed row", r, err)
		}
		if len(e.mail.msgs) != 0 {
			t.Fatalf("desktop mode sent %d emails", len(e.mail.msgs))
		}
	})

	t.Run("needs no sender", func(t *testing.T) {
		e := newDesktopDeleteEnv(t)
		uid := e.passwordUser(t)
		e.svc.SetDeletionSender(nil)
		e.desktopRequest(t, uid, selfDeletePassword)
	})
}

func TestRequestUserDeletion_ServerModeReturnsNoCode(t *testing.T) {
	e := newSelfDeleteEnv(t)
	uid := e.passwordUser(t)
	res, err := e.svc.RequestUserDeletion(context.Background(), uid, model.RequestUserDeletionRequest{Password: selfDeletePassword})
	if err != nil {
		t.Fatalf("RequestUserDeletion: %v", err)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "{}" {
		t.Fatalf("server-mode result = %s, want {}", raw)
	}
	if len(e.mail.msgs) != 1 {
		t.Fatalf("emails = %d, want 1", len(e.mail.msgs))
	}
	if r, err := e.requests.GetByUser(context.Background(), uid); err != nil || r.ConfirmedAt != nil {
		t.Fatalf("stored request = %+v, %v; want an unconfirmed row", r, err)
	}
}

func (e *selfDeleteEnv) wantUserGone(t *testing.T, uid vo.Id) {
	t.Helper()
	if _, err := e.users.GetByID(context.Background(), uid); err == nil {
		t.Fatal("the user row survived")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Fatalf("GetByID: %v", err)
	}
}

func (e *selfDeleteEnv) wantUserKept(t *testing.T, uid vo.Id) {
	t.Helper()
	if _, err := e.users.GetByID(context.Background(), uid); err != nil {
		t.Fatalf("the user row must stay: %v", err)
	}
}

func TestScheduleUserDeletion_DesktopMarksAndWipes(t *testing.T) {
	e := newDesktopDeleteEnv(t)
	uid := e.passwordUser(t)
	code := e.desktopRequest(t, uid, selfDeletePassword)

	if err := e.schedule(uid, code); err != nil {
		t.Fatalf("ScheduleUserDeletion: %v", err)
	}
	e.wantUserGone(t, uid)
	marked := e.auditEvents(t, model.AuditDeletionMarked)
	deleted := e.auditEvents(t, model.AuditDeleted)
	if len(marked) != 1 || !marked[0].UserID.Equal(uid) || !strings.Contains(marked[0].Details, `"reason":"self_initiated"`) {
		t.Fatalf("deletion_marked rows = %+v, want one self_initiated for the user", marked)
	}
	// A CLI-created user has lifetime access, which the wipe records with the
	// address's hash so a later account on it gets it back.
	if len(deleted) != 1 || !deleted[0].UserID.Equal(uid) || !strings.Contains(deleted[0].Details, `"reason":"self_initiated"`) ||
		!strings.Contains(deleted[0].Details, `"lifetimeAccess":true`) || deleted[0].EmailHash == nil {
		t.Fatalf("deleted rows = %+v, want one self_initiated lifetime row for the user", deleted)
	}
}

func TestScheduleUserDeletion_DesktopWrongCode(t *testing.T) {
	ctx := context.Background()
	e := newDesktopDeleteEnv(t)
	uid := e.passwordUser(t)
	code := e.desktopRequest(t, uid, selfDeletePassword)

	wantValidationCode(t, e.schedule(uid, wrongCodeFor(code)), errs.CodeUserVerificationCodeInvalid)
	e.wantUnmarked(t, uid)
	e.wantUserKept(t, uid)
	if n := len(e.auditEvents(t, model.AuditDeleted)); n != 0 {
		t.Fatalf("deleted audit rows = %d, want 0", n)
	}
	if r, err := e.requests.GetByUser(ctx, uid); err != nil || r.ConfirmedAt == nil {
		t.Fatalf("after a wrong code: %+v, %v; want the row kept, still confirmed", r, err)
	}
	// The limit is 5 shared guesses: the first wrong code counted, so four
	// more use them up and even the right code is refused.
	for i := 0; i < 4; i++ {
		wantValidationCode(t, e.schedule(uid, wrongCodeFor(code)), errs.CodeUserVerificationCodeInvalid)
	}
	wantTooMany(t, e.schedule(uid, code))
	e.wantUserKept(t, uid)
}

func TestScheduleUserDeletion_DesktopWindowPassed(t *testing.T) {
	e := newDesktopDeleteEnv(t)
	uid := e.passwordUser(t)
	code := e.desktopRequest(t, uid, selfDeletePassword)
	e.clk.now = e.clk.now.Add(model.DeletionScheduleWindow + time.Second)

	wantValidationCode(t, e.schedule(uid, code), errs.CodeUserVerificationCodeExpired)
	e.wantUnmarked(t, uid)
	e.wantUserKept(t, uid)
	e.wantNoRequest(t, uid)
}

var errEraseFailed = errors.New("erase failed")

type failingEraseWiper struct{}

func (failingEraseWiper) LockBudgets(context.Context, vo.Id) error { return nil }
func (failingEraseWiper) Erase(context.Context, vo.Id) error       { return errEraseFailed }

func TestScheduleUserDeletion_DesktopWipeFailureRollsBackTheMark(t *testing.T) {
	ctx := context.Background()
	e := newDesktopDeleteEnv(t)
	uid := e.passwordUser(t)
	exp := authT0.Add(appuser.SessionTTL)
	seedToken(t, e.tokens, uid, model.TokenKindSession, "eco_ses_desktop-delete", &exp)
	code := e.desktopRequest(t, uid, selfDeletePassword)
	e.svc.SetDataWiper(failingEraseWiper{})

	if err := e.schedule(uid, code); !errors.Is(err, errEraseFailed) {
		t.Fatalf("ScheduleUserDeletion = %v, want %v", err, errEraseFailed)
	}
	e.wantUnmarked(t, uid)
	e.wantUserKept(t, uid)
	if n := len(e.auditEvents(t, model.AuditDeletionMarked)); n != 0 {
		t.Fatalf("deletion_marked audit rows = %d, want 0", n)
	}
	if n := len(e.auditEvents(t, model.AuditDeleted)); n != 0 {
		t.Fatalf("deleted audit rows = %d, want 0", n)
	}
	if r, err := e.requests.GetByUser(ctx, uid); err != nil || r.ConfirmedAt == nil {
		t.Fatalf("after a failed wipe: %+v, %v; want the row kept, still confirmed", r, err)
	}
	if _, err := e.svc.Authenticate(ctx, "eco_ses_desktop-delete"); err != nil {
		t.Fatalf("the session must still authenticate: %v", err)
	}

	e.svc.SetDataWiper(noopWiper{})
	if err := e.schedule(uid, code); err != nil {
		t.Fatalf("ScheduleUserDeletion with a healthy wiper: %v", err)
	}
	e.wantUserGone(t, uid)
}

func TestScheduleUserDeletion_DesktopUnwiredWipe(t *testing.T) {
	e := newDesktopDeleteEnv(t)
	uid := e.passwordUser(t)
	code := e.desktopRequest(t, uid, selfDeletePassword)
	e.svc.SetDataWiper(nil)
	if err := e.schedule(uid, code); err == nil {
		t.Fatal("a desktop schedule without a wiper succeeded")
	}
	e.wantUnmarked(t, uid)
	e.wantUserKept(t, uid)
}

func wantCredentialRefused(t *testing.T, err error) {
	t.Helper()
	var ad *errs.AccessDeniedError
	if !errors.As(err, &ad) || ad.Code != errs.CodeInvalidCredentials {
		t.Fatalf("want AccessDeniedError %s, got %v", errs.CodeInvalidCredentials, err)
	}
}

// On desktop the answer is the proof for an immediate wipe, so only the
// window's own session may receive it.
func TestRequestUserDeletion_DesktopOnlyForASession(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name  string
		token func(e *selfDeleteEnv, uid vo.Id) vo.Id
	}{
		{"a personal token", func(e *selfDeleteEnv, uid vo.Id) vo.Id { return e.presentedToken(t, uid, model.TokenKindPersonal) }},
		{"an OAuth token", func(e *selfDeleteEnv, uid vo.Id) vo.Id { return e.presentedToken(t, uid, model.TokenKindOAuth) }},
		{"no token", func(*selfDeleteEnv, vo.Id) vo.Id { return vo.Id{} }},
		{"another user's session", func(e *selfDeleteEnv, _ vo.Id) vo.Id {
			other, err := e.svc.ProvisionExternalUser(ctx, "Other", "other@econumo.test")
			if err != nil {
				t.Fatalf("ProvisionExternalUser: %v", err)
			}
			return e.presentedToken(t, other.ID, model.TokenKindSession)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newDesktopDeleteEnv(t)
			u, err := e.svc.ProvisionExternalUser(ctx, "No Password", "no-password@econumo.test")
			if err != nil {
				t.Fatalf("ProvisionExternalUser: %v", err)
			}
			res, err := e.svc.RequestUserDeletion(ctx, u.ID, model.RequestUserDeletionRequest{TokenID: tc.token(e, u.ID)})
			wantCredentialRefused(t, err)
			if res != nil {
				t.Fatalf("refused request returned %+v", res)
			}
			e.wantNoRequest(t, u.ID)
		})
	}

	t.Run("a session", func(t *testing.T) {
		e := newDesktopDeleteEnv(t)
		uid := e.passwordUser(t)
		e.desktopRequest(t, uid, selfDeletePassword)
	})
}

func TestRequestUserDeletion_ServerModeAcceptsAPersonalToken(t *testing.T) {
	e := newSelfDeleteEnv(t)
	uid := e.passwordUser(t)
	res, err := e.svc.RequestUserDeletion(context.Background(), uid, model.RequestUserDeletionRequest{
		Password: selfDeletePassword, TokenID: e.presentedToken(t, uid, model.TokenKindPersonal)})
	if err != nil {
		t.Fatalf("RequestUserDeletion: %v", err)
	}
	if res.Code != "" || len(e.mail.msgs) != 1 {
		t.Fatalf("result %+v, emails %d; want no code and one email", res, len(e.mail.msgs))
	}
}
