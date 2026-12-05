package user_test

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/infra/auth"
	"github.com/econumo/econumo/internal/infra/mailer"
	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

const (
	selfDeleteEmail    = "self-delete@econumo.test"
	selfDeletePassword = "secretpass1"
)

type selfDeleteEnv struct {
	svc      *appuser.Service
	clk      *testClock
	mail     *passMailer
	tokens   *userrepo.AccessTokenRepo
	users    *userrepo.Repo
	store    *userrepo.DeletionRepo
	audit    *userrepo.AuditRepo
	requests *userrepo.DeletionRequestRepo
	pwReqs   *userrepo.PasswordRequestRepo
}

func newSelfDeleteEnv(t *testing.T) *selfDeleteEnv {
	t.Helper()
	return newSelfDeleteEnvWrapped(t, nil)
}

// newSelfDeleteEnvWrapped hands the Service a decorated user repository, so a
// test can act inside one of its calls.
func newSelfDeleteEnvWrapped(t *testing.T, wrap func(appuser.Repository, *testClock) appuser.Repository) *selfDeleteEnv {
	t.Helper()
	return newSelfDeleteEnvIP(t, wrap, 0)
}

// newSelfDeleteEnvIP also sets the limiter's per-client-IP cap per minute.
func newSelfDeleteEnvIP(t *testing.T, wrap func(appuser.Repository, *testClock) appuser.Repository, ipCap int) *selfDeleteEnv {
	t.Helper()
	db := dbtest.New(t)
	clk := &testClock{now: authT0}
	tokens := userrepo.NewAccessTokenRepo(db.Engine, db.TX)
	limiter := ratelimit.New(ratelimit.Config{
		Limits: map[string]int{
			appuser.RateScopeRequestUserDeletion: 3,
			appuser.RateScopeConfirmUserDeletion: 5,
		},
		Window: time.Hour,
		IP:     ipCap,
	}, clk)
	users := userrepo.NewRepo(db.Engine, db.TX)
	pwReqs := userrepo.NewPasswordRequestRepo(db.Engine, db.TX)
	var repo appuser.Repository = users
	if wrap != nil {
		repo = wrap(repo, clk)
	}
	svc := appuser.NewService(repo, db.TX, auth.NewEncodeService(""), auth.NewPasswordHasher(),
		tokens,
		server.NewUserCurrencyLookup(currencyrepo.New(db.Engine, db.TX)),
		server.NewUserBudgetAccess(db.Engine, db.TX),
		pwReqs, nil,
		userrepo.NewEmailVerificationRepo(db.Engine, db.TX), nil,
		userrepo.NewEmailChangeRequestRepo(db.Engine, db.TX), nil,
		appuser.FixedAvatarPicker(appuser.DefaultAvatar), clk, limiter, false, 0, false)
	e := &selfDeleteEnv{
		svc: svc, clk: clk, tokens: tokens, users: users,
		mail:     &passMailer{failTo: map[string]bool{}},
		store:    userrepo.NewDeletionRepo(db.Engine, db.TX),
		audit:    userrepo.NewAuditRepo(db.Engine, db.TX),
		requests: userrepo.NewDeletionRequestRepo(db.Engine, db.TX),
		pwReqs:   pwReqs,
	}
	svc.SetDeletion(e.store, e.audit, e.requests, appuser.DeletionConfig{InactiveMonths: 12, DeletionDays: 30})
	svc.SetDeletionSender(mailer.NewDeletionSender(e.mail, "noreply@econumo.test", "", ""))
	return e
}

func (e *selfDeleteEnv) passwordUser(t *testing.T) vo.Id {
	t.Helper()
	id, err := e.svc.AdminCreateUser(context.Background(), "Self Deleter", selfDeleteEmail, selfDeletePassword)
	if err != nil {
		t.Fatalf("AdminCreateUser: %v", err)
	}
	return id
}

func (e *selfDeleteEnv) marked(t *testing.T, uid vo.Id) model.DeletionState {
	t.Helper()
	st, err := e.store.GetState(context.Background(), uid)
	if err != nil {
		t.Fatalf("GetState: %v", err)
	}
	return st
}

var deletionCodeRe = regexp.MustCompile(`Your confirmation code is: (\d{6})`)

func (e *selfDeleteEnv) lastCode(t *testing.T) string {
	t.Helper()
	if len(e.mail.msgs) == 0 {
		t.Fatal("no email was sent")
	}
	m := deletionCodeRe.FindStringSubmatch(e.mail.msgs[len(e.mail.msgs)-1].Text)
	if m == nil {
		t.Fatalf("no 6-digit code in %q", e.mail.msgs[len(e.mail.msgs)-1].Text)
	}
	return m[1]
}

func (e *selfDeleteEnv) request(t *testing.T, uid vo.Id, password string) {
	t.Helper()
	if _, err := e.svc.RequestUserDeletion(context.Background(), uid, model.RequestUserDeletionRequest{Password: password}); err != nil {
		t.Fatalf("RequestUserDeletion: %v", err)
	}
}

func wantValidationCode(t *testing.T, err error, code string) {
	t.Helper()
	var ve *errs.ValidationError
	if !errors.As(err, &ve) || ve.MsgCode != code {
		t.Fatalf("want ValidationError %s, got %v", code, err)
	}
}

func wantTooMany(t *testing.T, err error) {
	t.Helper()
	if _, ok := errs.AsTooManyRequests(err); !ok {
		t.Fatalf("want TooManyRequestsError, got %v", err)
	}
}

func TestRequestUserDeletion_PasswordUser(t *testing.T) {
	e := newSelfDeleteEnv(t)
	ctx := context.Background()
	uid := e.passwordUser(t)

	_, err := e.svc.RequestUserDeletion(ctx, uid, model.RequestUserDeletionRequest{Password: "wrong-password"})
	wantValidationCode(t, err, errs.CodeUserPasswordIncorrect)
	if len(e.mail.msgs) != 0 {
		t.Fatalf("a wrong password sent %d emails", len(e.mail.msgs))
	}
	if _, err := e.svc.RequestUserDeletion(ctx, uid, model.RequestUserDeletionRequest{}); err == nil {
		t.Fatal("an empty password must be refused for a user with a password")
	}

	e.request(t, uid, selfDeletePassword)
	if len(e.mail.msgs) != 1 || e.mail.msgs[0].To != selfDeleteEmail {
		t.Fatalf("want one email to %s, got %+v", selfDeleteEmail, e.mail.msgs)
	}
	code := e.lastCode(t)
	r, err := e.requests.GetByUser(ctx, uid)
	if err != nil {
		t.Fatalf("GetByUser: %v", err)
	}
	if r.Code != appuser.HashResetCode(code) {
		t.Errorf("stored code = %q, want the hash of the emailed code", r.Code)
	}
	if r.Email != selfDeleteEmail {
		t.Errorf("stored email = %q, want %q", r.Email, selfDeleteEmail)
	}
}

// A handler that authenticated just before a mark committed may read the user
// after it, with the bumped generation that passes the save's fence: the
// request must still be refused, or the page would read the success as proof
// that nothing was marked.
func TestRequestUserDeletion_RefusedForAMarkedUser(t *testing.T) {
	e := newSelfDeleteEnv(t)
	ctx := context.Background()
	uid := e.passwordUser(t)
	if err := e.svc.AdminMarkDeleted(ctx, selfDeleteEmail); err != nil {
		t.Fatalf("AdminMarkDeleted: %v", err)
	}
	sent := len(e.mail.msgs)

	_, err := e.svc.RequestUserDeletion(ctx, uid, model.RequestUserDeletionRequest{Password: selfDeletePassword})
	if !isUnauthorized(err) {
		t.Fatalf("want the fence's Unauthorized, got %v", err)
	}
	e.wantNoRequest(t, uid)
	if len(e.mail.msgs) != sent {
		t.Fatalf("a marked user was sent %d code emails", len(e.mail.msgs)-sent)
	}
}

// goneState reads the user's row as already wiped, as when an operator's wipe
// committed between the caller's authentication and the row lock.
type goneState struct{ appuser.DeletionStore }

func (goneState) GetState(context.Context, vo.Id) (model.DeletionState, error) {
	return model.DeletionState{}, errs.NewNotFound("User not found")
}

func TestRequestUserDeletion_UserWipedMeanwhile(t *testing.T) {
	e := newSelfDeleteEnv(t)
	uid := e.passwordUser(t)
	e.svc.SetDeletion(goneState{e.store}, e.audit, e.requests, appuser.DeletionConfig{InactiveMonths: 12, DeletionDays: 30})

	_, err := e.svc.RequestUserDeletion(context.Background(), uid, model.RequestUserDeletionRequest{Password: selfDeletePassword})
	if !isUnauthorized(err) {
		t.Fatalf("want the fence's Unauthorized, got %v", err)
	}
	e.wantNoRequest(t, uid)
	if len(e.mail.msgs) != 0 {
		t.Fatalf("a wiped user was sent %d emails", len(e.mail.msgs))
	}
}

// A mark drops the request rows, so a code emailed before it confirms nothing.
func TestConfirmUserDeletion_AfterAMark(t *testing.T) {
	e := newSelfDeleteEnv(t)
	ctx := context.Background()
	uid := e.passwordUser(t)
	e.request(t, uid, selfDeletePassword)
	code := e.lastCode(t)
	if err := e.svc.AdminMarkDeleted(ctx, selfDeleteEmail); err != nil {
		t.Fatalf("AdminMarkDeleted: %v", err)
	}
	_, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: code})
	wantValidationCode(t, err, errs.CodeUserVerificationCodeInvalid)
	e.wantNoRequest(t, uid)
}

func TestRequestUserDeletion_Passwordless(t *testing.T) {
	e := newSelfDeleteEnv(t)
	u, err := e.svc.ProvisionExternalUser(context.Background(), "No Password", "no-password@econumo.test")
	if err != nil {
		t.Fatalf("ProvisionExternalUser: %v", err)
	}
	e.request(t, u.ID, "")
	if len(e.mail.msgs) != 1 || e.mail.msgs[0].To != "no-password@econumo.test" {
		t.Fatalf("want one code email, got %+v", e.mail.msgs)
	}
}

func TestRequestUserDeletion_PasswordLoginDisabled(t *testing.T) {
	e := newSelfDeleteEnv(t)
	uid := e.passwordUser(t)
	e.svc.DisablePasswordLogin()
	e.request(t, uid, "")
	if len(e.mail.msgs) != 1 {
		t.Fatalf("want one code email, got %d", len(e.mail.msgs))
	}
}

func TestRequestUserDeletion_RateLimited(t *testing.T) {
	e := newSelfDeleteEnv(t)
	uid := e.passwordUser(t)
	for i := 0; i < 3; i++ {
		e.request(t, uid, selfDeletePassword)
	}
	_, err := e.svc.RequestUserDeletion(context.Background(), uid, model.RequestUserDeletionRequest{Password: selfDeletePassword})
	wantTooMany(t, err)
	if len(e.mail.msgs) != 3 {
		t.Fatalf("emails = %d, want 3", len(e.mail.msgs))
	}
}

func TestRequestUserDeletion_Unwired(t *testing.T) {
	e := newSelfDeleteEnv(t)
	uid := e.passwordUser(t)
	e.svc.SetDeletionSender(nil)
	if _, err := e.svc.RequestUserDeletion(context.Background(), uid, model.RequestUserDeletionRequest{Password: selfDeletePassword}); err == nil {
		t.Fatal("RequestUserDeletion without a sender must fail")
	}
	e.svc.SetDeletion(nil, nil, nil, appuser.DeletionConfig{})
	if _, err := e.svc.ConfirmUserDeletion(context.Background(), uid, model.ConfirmUserDeletionRequest{Code: "123456"}); err == nil {
		t.Fatal("ConfirmUserDeletion without the deletion stores must fail")
	}
	if _, err := e.svc.ScheduleUserDeletion(context.Background(), uid, model.ScheduleUserDeletionRequest{Code: "123456"}); err == nil {
		t.Fatal("ScheduleUserDeletion without the deletion stores must fail")
	}
}

func (e *selfDeleteEnv) confirm(t *testing.T, uid vo.Id) {
	t.Helper()
	if _, err := e.svc.ConfirmUserDeletion(context.Background(), uid, model.ConfirmUserDeletionRequest{Code: e.lastCode(t)}); err != nil {
		t.Fatalf("ConfirmUserDeletion: %v", err)
	}
}

func (e *selfDeleteEnv) markedAudits(t *testing.T) int {
	t.Helper()
	rows, err := e.audit.ListByEvent(context.Background(), model.AuditDeletionMarked, time.Time{}, "", 100)
	if err != nil {
		t.Fatalf("ListByEvent: %v", err)
	}
	return len(rows)
}

func (e *selfDeleteEnv) wantNoRequest(t *testing.T, uid vo.Id) {
	t.Helper()
	if _, err := e.requests.GetByUser(context.Background(), uid); err == nil {
		t.Fatal("the deletion request must be gone")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Fatalf("GetByUser: %v", err)
	}
}

func (e *selfDeleteEnv) wantUnmarked(t *testing.T, uid vo.Id) {
	t.Helper()
	if st := e.marked(t, uid); st.MarkedAt != nil {
		t.Fatalf("marked: %+v", st)
	}
	if n := e.markedAudits(t); n != 0 {
		t.Fatalf("deletion_marked audit rows = %d, want 0", n)
	}
}

func (e *selfDeleteEnv) schedule(uid vo.Id, code string) error {
	_, err := e.svc.ScheduleUserDeletion(context.Background(), uid, model.ScheduleUserDeletionRequest{Code: code})
	return err
}

func wrongCodeFor(code string) string {
	if code == "000000" {
		return "111111"
	}
	return "000000"
}

func TestConfirmUserDeletion_OnlyConfirms(t *testing.T) {
	e := newSelfDeleteEnv(t)
	ctx := context.Background()
	uid := e.passwordUser(t)
	exp := authT0.Add(appuser.SessionTTL)
	seedToken(t, e.tokens, uid, model.TokenKindSession, "eco_ses_self-delete", &exp)
	seedToken(t, e.tokens, uid, model.TokenKindPersonal, "eco_pat_self-delete", nil)
	e.request(t, uid, selfDeletePassword)
	code := e.lastCode(t)
	e.clk.now = e.clk.now.Add(time.Minute)

	if _, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: code}); err != nil {
		t.Fatalf("ConfirmUserDeletion: %v", err)
	}
	r, err := e.requests.GetByUser(ctx, uid)
	if err != nil {
		t.Fatalf("the confirm must keep the request row: %v", err)
	}
	if r.ConfirmedAt == nil || !r.ConfirmedAt.Equal(e.clk.now) {
		t.Fatalf("confirmed_at = %v, want %v", r.ConfirmedAt, e.clk.now)
	}
	e.wantUnmarked(t, uid)
	for _, raw := range []string{"eco_ses_self-delete", "eco_pat_self-delete"} {
		if _, err := e.svc.Authenticate(ctx, raw); err != nil {
			t.Errorf("%s must still authenticate after a confirm: %v", raw, err)
		}
	}
	if len(e.mail.msgs) != 1 {
		t.Errorf("the confirm sent an email: %d messages", len(e.mail.msgs))
	}

	// Idempotent: the page may send it again; the first stamp stays.
	first := *r.ConfirmedAt
	e.clk.now = e.clk.now.Add(time.Minute)
	if _, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: code}); err != nil {
		t.Fatalf("second ConfirmUserDeletion: %v", err)
	}
	if r, err = e.requests.GetByUser(ctx, uid); err != nil || r.ConfirmedAt == nil || !r.ConfirmedAt.Equal(first) {
		t.Fatalf("after a second confirm: %+v, %v; want confirmed_at %v", r, err, first)
	}
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	_, err = e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: wrong})
	wantValidationCode(t, err, errs.CodeUserVerificationCodeInvalid)
}

func TestScheduleUserDeletion_Marks(t *testing.T) {
	e := newSelfDeleteEnv(t)
	ctx := context.Background()
	uid := e.passwordUser(t)
	exp := authT0.Add(appuser.SessionTTL)
	seedToken(t, e.tokens, uid, model.TokenKindSession, "eco_ses_self-delete", &exp)
	e.request(t, uid, selfDeletePassword)
	e.confirm(t, uid)
	e.clk.now = e.clk.now.Add(model.DeletionScheduleWindow)

	if err := e.schedule(uid, e.lastCode(t)); err != nil {
		t.Fatalf("ScheduleUserDeletion at the end of the window: %v", err)
	}
	st := e.marked(t, uid)
	if st.MarkedAt == nil || st.Reason != model.DeletionReasonSelf {
		t.Fatalf("state = %+v, want marked self_initiated", st)
	}
	if n := e.markedAudits(t); n != 1 {
		t.Fatalf("deletion_marked audit rows = %d, want 1", n)
	}
	if _, err := e.svc.Authenticate(ctx, "eco_ses_self-delete"); !isUnauthorized(err) {
		t.Errorf("the presenting session must stop authenticating, got %v", err)
	}
	e.wantNoRequest(t, uid)

	// A second schedule, from whatever session, finds no request.
	wantValidationCode(t, e.schedule(uid, e.lastCode(t)), errs.CodeUserVerificationCodeInvalid)
	if n := e.markedAudits(t); n != 1 {
		t.Fatalf("a refused second schedule wrote an audit row: %d", n)
	}
}

func TestScheduleUserDeletion_Refusals(t *testing.T) {
	ctx := context.Background()

	t.Run("no request", func(t *testing.T) {
		e := newSelfDeleteEnv(t)
		uid := e.passwordUser(t)
		wantValidationCode(t, e.schedule(uid, "123456"), errs.CodeUserVerificationCodeInvalid)
		e.wantUnmarked(t, uid)
	})

	t.Run("not confirmed", func(t *testing.T) {
		e := newSelfDeleteEnv(t)
		uid := e.passwordUser(t)
		e.request(t, uid, selfDeletePassword)
		wantValidationCode(t, e.schedule(uid, e.lastCode(t)), errs.CodeUserVerificationCodeInvalid)
		e.wantUnmarked(t, uid)
		if _, err := e.requests.GetByUser(ctx, uid); err != nil {
			t.Fatalf("an unconfirmed request must stay usable: %v", err)
		}
	})

	t.Run("confirmation too old", func(t *testing.T) {
		e := newSelfDeleteEnv(t)
		uid := e.passwordUser(t)
		e.request(t, uid, selfDeletePassword)
		e.confirm(t, uid)
		e.clk.now = e.clk.now.Add(16 * time.Minute)
		wantValidationCode(t, e.schedule(uid, e.lastCode(t)), errs.CodeUserVerificationCodeExpired)
		e.wantUnmarked(t, uid)
		e.wantNoRequest(t, uid)
	})

	t.Run("address changed after the confirm", func(t *testing.T) {
		e := newSelfDeleteEnv(t)
		uid := e.passwordUser(t)
		e.request(t, uid, selfDeletePassword)
		e.confirm(t, uid)
		if err := e.users.SetEmail(ctx, uid, "moved-away@econumo.test"); err != nil {
			t.Fatalf("SetEmail: %v", err)
		}
		wantValidationCode(t, e.schedule(uid, e.lastCode(t)), errs.CodeUserVerificationCodeInvalid)
		e.wantUnmarked(t, uid)
	})

	t.Run("a new request clears the confirmation", func(t *testing.T) {
		e := newSelfDeleteEnv(t)
		uid := e.passwordUser(t)
		e.request(t, uid, selfDeletePassword)
		e.confirm(t, uid)
		e.request(t, uid, selfDeletePassword)
		r, err := e.requests.GetByUser(ctx, uid)
		if err != nil || r.ConfirmedAt != nil {
			t.Fatalf("after a new request: %+v, %v; want an unconfirmed row", r, err)
		}
		wantValidationCode(t, e.schedule(uid, e.lastCode(t)), errs.CodeUserVerificationCodeInvalid)
		e.wantUnmarked(t, uid)
		e.confirm(t, uid)
		if err := e.schedule(uid, e.lastCode(t)); err != nil {
			t.Fatalf("schedule after confirming the new code: %v", err)
		}
	})
}

// Another credential of the same user (a second device, a personal token)
// must not finish a deletion it never saw the code for.
func TestScheduleUserDeletion_WrongCode(t *testing.T) {
	e := newSelfDeleteEnv(t)
	ctx := context.Background()
	uid := e.passwordUser(t)
	e.request(t, uid, selfDeletePassword)
	e.confirm(t, uid)
	code := e.lastCode(t)
	before, err := e.requests.GetByUser(ctx, uid)
	if err != nil || before.ConfirmedAt == nil {
		t.Fatalf("after the confirm: %+v, %v", before, err)
	}

	wantValidationCode(t, e.schedule(uid, wrongCodeFor(code)), errs.CodeUserVerificationCodeInvalid)
	e.wantUnmarked(t, uid)
	after, err := e.requests.GetByUser(ctx, uid)
	if err != nil || after.ID != before.ID || after.ConfirmedAt == nil || !after.ConfirmedAt.Equal(*before.ConfirmedAt) {
		t.Fatalf("after a wrong code: %+v, %v; want the row kept, still confirmed", after, err)
	}

	if err := e.schedule(uid, code); err != nil {
		t.Fatalf("schedule with the right code after a wrong one: %v", err)
	}
	if st := e.marked(t, uid); st.MarkedAt == nil {
		t.Fatalf("not marked: %+v", st)
	}
}

// The two routes together allow no more guesses than the confirm alone.
func TestScheduleUserDeletion_SharesTheConfirmAttemptCounter(t *testing.T) {
	e := newSelfDeleteEnv(t)
	ctx := context.Background()
	uid := e.passwordUser(t)
	e.request(t, uid, selfDeletePassword)
	e.confirm(t, uid)
	code := e.lastCode(t)
	wrong := wrongCodeFor(code)

	for i := 0; i < 3; i++ {
		wantValidationCode(t, e.schedule(uid, wrong), errs.CodeUserVerificationCodeInvalid)
	}
	for i := 0; i < 2; i++ {
		_, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: wrong})
		wantValidationCode(t, err, errs.CodeUserVerificationCodeInvalid)
	}
	wantTooMany(t, e.schedule(uid, code))
	_, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: code})
	wantTooMany(t, err)
	e.wantUnmarked(t, uid)
}

func TestScheduleUserDeletion_SuccessClearsTheCounter(t *testing.T) {
	e := newSelfDeleteEnv(t)
	ctx := context.Background()
	uid := e.passwordUser(t)
	e.request(t, uid, selfDeletePassword)
	e.confirm(t, uid)
	code := e.lastCode(t)
	for i := 0; i < 4; i++ {
		wantValidationCode(t, e.schedule(uid, wrongCodeFor(code)), errs.CodeUserVerificationCodeInvalid)
	}
	if err := e.schedule(uid, code); err != nil {
		t.Fatalf("schedule: %v", err)
	}
	// Five more refusals fit: the success left no guesses on the counter.
	for i := 0; i < 5; i++ {
		_, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: "123456"})
		wantValidationCode(t, err, errs.CodeUserVerificationCodeInvalid)
	}
}

// ECONUMO_RATE_LIMIT_IP is per endpoint: the confirm must not spend the
// schedule call's allowance from the same address.
func TestScheduleUserDeletion_OwnPerIPAllowance(t *testing.T) {
	e := newSelfDeleteEnvIP(t, nil, 1)
	ctx := reqctx.WithClientIP(context.Background(), "203.0.113.7")
	uid := e.passwordUser(t)
	e.request(t, uid, selfDeletePassword)
	code := e.lastCode(t)
	if _, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: code}); err != nil {
		t.Fatalf("ConfirmUserDeletion: %v", err)
	}
	if _, err := e.svc.ScheduleUserDeletion(ctx, uid, model.ScheduleUserDeletionRequest{Code: code}); err != nil {
		t.Fatalf("schedule from the confirm's address: %v", err)
	}
	if st := e.marked(t, uid); st.MarkedAt == nil {
		t.Fatalf("not marked: %+v", st)
	}
}

func TestScheduleUserDeletion_PerIPCap(t *testing.T) {
	e := newSelfDeleteEnvIP(t, nil, 1)
	ctx := reqctx.WithClientIP(context.Background(), "203.0.113.7")
	uid := e.passwordUser(t)
	e.request(t, uid, selfDeletePassword)
	e.confirm(t, uid)
	code := e.lastCode(t)

	_, err := e.svc.ScheduleUserDeletion(ctx, uid, model.ScheduleUserDeletionRequest{Code: wrongCodeFor(code)})
	wantValidationCode(t, err, errs.CodeUserVerificationCodeInvalid)
	_, err = e.svc.ScheduleUserDeletion(ctx, uid, model.ScheduleUserDeletionRequest{Code: code})
	wantTooMany(t, err)
	e.wantUnmarked(t, uid)

	e.clk.now = e.clk.now.Add(time.Minute)
	if _, err := e.svc.ScheduleUserDeletion(ctx, uid, model.ScheduleUserDeletionRequest{Code: code}); err != nil {
		t.Fatalf("schedule a minute later: %v", err)
	}
}

// Only the schedule window counts here: a code confirmed at minute 9
// schedules at minute 20, after its own ten minutes ran out.
func TestScheduleUserDeletion_CodeExpiredButWindowOpen(t *testing.T) {
	e := newSelfDeleteEnv(t)
	uid := e.passwordUser(t)
	e.request(t, uid, selfDeletePassword)
	e.clk.now = e.clk.now.Add(9 * time.Minute)
	e.confirm(t, uid)
	e.clk.now = e.clk.now.Add(11 * time.Minute)

	if err := e.schedule(uid, e.lastCode(t)); err != nil {
		t.Fatalf("schedule within the window, after the code's own expiry: %v", err)
	}
	if st := e.marked(t, uid); st.MarkedAt == nil {
		t.Fatalf("not marked: %+v", st)
	}
}

// A confirmed request is still a grant issued under the current credential.
func TestConfirmedDeletionRequest_DroppedWithTheCredential(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		run  func(t *testing.T, e *selfDeleteEnv, uid vo.Id)
	}{
		{"update-password", func(t *testing.T, e *selfDeleteEnv, uid vo.Id) {
			exp := authT0.Add(appuser.SessionTTL)
			presenting := seedToken(t, e.tokens, uid, model.TokenKindSession, "eco_ses_rotate", &exp)
			if _, err := e.svc.UpdatePassword(ctx, uid, presenting, model.UpdatePasswordRequest{
				OldPassword: selfDeletePassword, NewPassword: "rotated-secret",
			}); err != nil {
				t.Fatalf("UpdatePassword: %v", err)
			}
		}},
		{"reset-password", func(t *testing.T, e *selfDeleteEnv, uid vo.Id) {
			resetChangeEmailPassword(t, e.svc, e.pwReqs, uid, selfDeleteEmail, "reset-secret")
		}},
		{"admin change-email", func(t *testing.T, e *selfDeleteEnv, uid vo.Id) {
			if err := e.svc.AdminChangeEmail(ctx, selfDeleteEmail, "moved-away@econumo.test"); err != nil {
				t.Fatalf("AdminChangeEmail: %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newSelfDeleteEnv(t)
			uid := e.passwordUser(t)
			e.request(t, uid, selfDeletePassword)
			e.confirm(t, uid)
			code := e.lastCode(t)
			tc.run(t, e, uid)
			e.wantNoRequest(t, uid)
			wantValidationCode(t, e.schedule(uid, code), errs.CodeUserVerificationCodeInvalid)
			e.wantUnmarked(t, uid)
		})
	}
}

func TestConfirmUserDeletion_AddressChanged(t *testing.T) {
	e := newSelfDeleteEnv(t)
	ctx := context.Background()
	uid := e.passwordUser(t)
	e.request(t, uid, selfDeletePassword)
	code := e.lastCode(t)
	// a raw move: user:change-email drops the outstanding codes, but
	// ConfirmEmailChange and a provider's address change do not, and for those
	// the confirm's own address check is the guard tested here
	if err := e.users.SetEmail(ctx, uid, "moved-away@econumo.test"); err != nil {
		t.Fatalf("SetEmail: %v", err)
	}

	_, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: code})
	wantValidationCode(t, err, errs.CodeUserVerificationCodeInvalid)
	if r, err := e.requests.GetByUser(ctx, uid); err != nil || r.ConfirmedAt != nil {
		t.Fatalf("a code sent to the old address confirmed the request: %+v, %v", r, err)
	}
	e.wantUnmarked(t, uid)
}

func TestConfirmUserDeletion_Refusals(t *testing.T) {
	ctx := context.Background()

	t.Run("wrong code", func(t *testing.T) {
		e := newSelfDeleteEnv(t)
		uid := e.passwordUser(t)
		e.request(t, uid, selfDeletePassword)
		wrong := "000000"
		if e.lastCode(t) == wrong {
			wrong = "111111"
		}
		_, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: wrong})
		wantValidationCode(t, err, errs.CodeUserVerificationCodeInvalid)
		if st := e.marked(t, uid); st.MarkedAt != nil {
			t.Fatalf("marked: %+v", st)
		}
	})

	t.Run("no pending request", func(t *testing.T) {
		e := newSelfDeleteEnv(t)
		uid := e.passwordUser(t)
		_, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: "123456"})
		wantValidationCode(t, err, errs.CodeUserVerificationCodeInvalid)
	})

	t.Run("expired", func(t *testing.T) {
		e := newSelfDeleteEnv(t)
		uid := e.passwordUser(t)
		e.request(t, uid, selfDeletePassword)
		code := e.lastCode(t)
		e.clk.now = e.clk.now.Add(model.DeletionRequestTTL + time.Second)
		_, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: code})
		wantValidationCode(t, err, errs.CodeUserVerificationCodeExpired)
		if st := e.marked(t, uid); st.MarkedAt != nil {
			t.Fatalf("marked: %+v", st)
		}
	})

	t.Run("attempt cap", func(t *testing.T) {
		e := newSelfDeleteEnv(t)
		uid := e.passwordUser(t)
		e.request(t, uid, selfDeletePassword)
		code := e.lastCode(t)
		wrong := "000000"
		if code == wrong {
			wrong = "111111"
		}
		for i := 0; i < 5; i++ {
			_, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: wrong})
			wantValidationCode(t, err, errs.CodeUserVerificationCodeInvalid)
		}
		_, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: code})
		wantTooMany(t, err)
		if st := e.marked(t, uid); st.MarkedAt != nil {
			t.Fatalf("marked: %+v", st)
		}
	})
}

// expiringLock moves the clock by `by` when the call takes the user row lock:
// it waited behind another writer meanwhile.
type expiringLock struct {
	appuser.Repository
	clk   *testClock
	armed *bool
	by    time.Duration
}

func (r expiringLock) LockRow(ctx context.Context, id vo.Id) error {
	if *r.armed {
		*r.armed = false
		r.clk.now = r.clk.now.Add(r.by)
	}
	return r.Repository.LockRow(ctx, id)
}

func TestConfirmUserDeletion_CodeExpiresWhileWaitingForTheLock(t *testing.T) {
	ctx := context.Background()
	armed := false
	e := newSelfDeleteEnvWrapped(t, func(inner appuser.Repository, clk *testClock) appuser.Repository {
		return expiringLock{Repository: inner, clk: clk, armed: &armed, by: model.DeletionRequestTTL + time.Second}
	})
	uid := e.passwordUser(t)
	e.request(t, uid, selfDeletePassword)
	code := e.lastCode(t)
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}

	armed = true
	_, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: code})
	wantValidationCode(t, err, errs.CodeUserVerificationCodeExpired)
	if st := e.marked(t, uid); st.MarkedAt != nil {
		t.Fatalf("an expired code marked the user: %+v", st)
	}

	// the refusal counted as an attempt: four more fill the cap of five
	for i := 0; i < 4; i++ {
		_, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: wrong})
		wantValidationCode(t, err, errs.CodeUserVerificationCodeInvalid)
	}
	_, err = e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: wrong})
	wantTooMany(t, err)
}

// hookLock runs hook once, inside the transaction, when the call takes the
// user row lock: another writer committed while the call waited for it.
type hookLock struct {
	appuser.Repository
	hook *func(ctx context.Context)
}

func (r hookLock) LockRow(ctx context.Context, id vo.Id) error {
	if h := *r.hook; h != nil {
		*r.hook = nil
		h(ctx)
	}
	return r.Repository.LockRow(ctx, id)
}

func TestConfirmUserDeletion_RequestDroppedWhileWaitingForTheLock(t *testing.T) {
	ctx := context.Background()
	var hook func(ctx context.Context)
	e := newSelfDeleteEnvWrapped(t, func(inner appuser.Repository, _ *testClock) appuser.Repository {
		return hookLock{Repository: inner, hook: &hook}
	})
	uid := e.passwordUser(t)
	e.request(t, uid, selfDeletePassword)
	code := e.lastCode(t)

	hook = func(ctx context.Context) {
		if err := e.requests.DeleteByUser(ctx, uid); err != nil {
			t.Fatalf("DeleteByUser: %v", err)
		}
	}
	_, err := e.svc.ConfirmUserDeletion(ctx, uid, model.ConfirmUserDeletionRequest{Code: code})
	wantValidationCode(t, err, errs.CodeUserVerificationCodeInvalid)
	// The hook's delete shares the refused transaction and rolls back with it.
	if r, err := e.requests.GetByUser(ctx, uid); err != nil || r.ConfirmedAt != nil {
		t.Fatalf("after the refusal: %+v, %v; want the row back, unconfirmed", r, err)
	}
}

func TestScheduleUserDeletion_WindowEndsWhileWaitingForTheLock(t *testing.T) {
	armed := false
	e := newSelfDeleteEnvWrapped(t, func(inner appuser.Repository, clk *testClock) appuser.Repository {
		return expiringLock{Repository: inner, clk: clk, armed: &armed, by: 2 * time.Minute}
	})
	uid := e.passwordUser(t)
	e.request(t, uid, selfDeletePassword)
	e.confirm(t, uid)
	e.clk.now = e.clk.now.Add(model.DeletionScheduleWindow - time.Minute)

	armed = true
	wantValidationCode(t, e.schedule(uid, e.lastCode(t)), errs.CodeUserVerificationCodeExpired)
	e.wantUnmarked(t, uid)
	e.wantNoRequest(t, uid)
}

func TestAdminChangeEmail_DropsAnOutstandingDeletionRequest(t *testing.T) {
	e := newSelfDeleteEnv(t)
	ctx := context.Background()
	uid := e.passwordUser(t)
	e.request(t, uid, selfDeletePassword)
	if _, err := e.requests.GetByUser(ctx, uid); err != nil {
		t.Fatalf("the request must exist before the change: %v", err)
	}

	if err := e.svc.AdminChangeEmail(ctx, selfDeleteEmail, "moved-away@econumo.test"); err != nil {
		t.Fatalf("AdminChangeEmail: %v", err)
	}
	if _, err := e.requests.GetByUser(ctx, uid); err == nil {
		t.Fatal("the deletion request survived the operator's email change")
	} else if _, ok := errs.AsNotFound(err); !ok {
		t.Fatalf("GetByUser: %v", err)
	}
}
