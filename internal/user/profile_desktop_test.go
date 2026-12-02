package user_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/infra/auth"
	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

type profileEnv struct {
	svc     *appuser.Service
	users   *userrepo.Repo
	tokens  *userrepo.AccessTokenRepo
	pwreqs  *userrepo.PasswordRequestRepo
	changes *userrepo.EmailChangeRequestRepo
}

// newProfileEnv wires the service with a real limiter capping open-profile at
// limit failures per profile (0 disables it).
func newProfileEnv(t *testing.T, limit int) *profileEnv {
	t.Helper()
	return newProfileEnvWith(t, limit, nil)
}

func newProfileEnvWith(t *testing.T, limit int, wrap func(appuser.Repository) appuser.Repository) *profileEnv {
	t.Helper()
	db := dbtest.New(t)
	clk := &testClock{now: authT0}
	users := userrepo.NewRepo(db.Engine, db.TX)
	tokens := userrepo.NewAccessTokenRepo(db.Engine, db.TX)
	pwreqs := userrepo.NewPasswordRequestRepo(db.Engine, db.TX)
	changes := userrepo.NewEmailChangeRequestRepo(db.Engine, db.TX)
	var limiter appuser.AttemptLimiter
	if limit > 0 {
		limiter = ratelimit.New(ratelimit.Config{
			Limits: map[string]int{appuser.RateScopeOpenProfile: limit},
			Window: time.Hour,
		}, clk)
	}
	var svcUsers appuser.Repository = users
	if wrap != nil {
		svcUsers = wrap(users)
	}
	svc := appuser.NewService(svcUsers, db.TX, auth.NewEncodeService(""), auth.NewPasswordHasher(), tokens,
		server.NewUserCurrencyLookup(currencyrepo.New(db.Engine, db.TX)), server.NewUserBudgetAccess(db.Engine, db.TX),
		pwreqs, nil,
		userrepo.NewEmailVerificationRepo(db.Engine, db.TX), nil,
		changes, nil,
		appuser.FixedAvatarPicker(appuser.DefaultAvatar), clk, limiter, false, 0, false)
	return &profileEnv{svc: svc, users: users, tokens: tokens, pwreqs: pwreqs, changes: changes}
}

func (e *profileEnv) create(t *testing.T, name, email, password string) *model.LoginResult {
	t.Helper()
	res, err := e.svc.CreateProfile(context.Background(), model.CreateProfileRequest{Name: name, Email: email, Password: password}, "desktop-test")
	if err != nil {
		t.Fatalf("CreateProfile(%s): %v", email, err)
	}
	return res
}

func (e *profileEnv) principal(t *testing.T, token string) model.Principal {
	t.Helper()
	p, err := e.svc.Authenticate(context.Background(), token)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	return p
}

func (e *profileEnv) live(t *testing.T, id vo.Id) bool {
	t.Helper()
	tok, err := e.tokens.GetByID(context.Background(), id)
	if err != nil {
		t.Fatalf("GetByID(%s): %v", id, err)
	}
	return tok.IsLive(authT0.Add(time.Minute))
}

func isInvalidCredentials(err error) bool {
	var ue *errs.UnauthorizedError
	return errors.As(err, &ue) && ue.Code == errs.CodeInvalidCredentials
}

func isPasswordIncorrect(err error) bool {
	var ve *errs.ValidationError
	return errors.As(err, &ve) && ve.MsgCode == errs.CodeUserPasswordIncorrect
}

func TestListProfiles_ActiveOnlyNoEmail(t *testing.T) {
	e := newProfileEnv(t, 0)
	ctx := context.Background()
	anna := e.create(t, "Anna", "anna@example.test", "")
	dmitry := e.create(t, "Dmitry", "dmitry@example.test", "secretpass")
	e.create(t, "Gone", "gone@example.test", "")
	if err := e.svc.AdminDeactivate(ctx, "gone@example.test"); err != nil {
		t.Fatalf("AdminDeactivate: %v", err)
	}

	res, err := e.svc.ListProfiles(ctx)
	if err != nil {
		t.Fatalf("ListProfiles: %v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("items = %+v, want the two active profiles", res.Items)
	}
	want := []model.ProfileResult{
		{ID: anna.User.Id, Name: "Anna", Avatar: appuser.DefaultAvatar, HasPassword: 0},
		{ID: dmitry.User.Id, Name: "Dmitry", Avatar: appuser.DefaultAvatar, HasPassword: 1},
	}
	for i, w := range want {
		if res.Items[i] != w {
			t.Errorf("item %d = %+v, want %+v", i, res.Items[i], w)
		}
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "email") || strings.Contains(string(raw), "@example.test") {
		t.Errorf("profile list leaks an email: %s", raw)
	}
	if !strings.Contains(string(raw), `"hasPassword":1`) {
		t.Errorf("hasPassword must be a 0/1 flag: %s", raw)
	}
}

// vanishingRepo lists one id more than exists, as if a user were deleted
// between the list read and the per-user read.
type vanishingRepo struct{ appuser.Repository }

func (r vanishingRepo) ListActiveUserIDs(ctx context.Context) ([]vo.Id, error) {
	ids, err := r.Repository.ListActiveUserIDs(ctx)
	return append(ids, vo.NewId()), err
}

func TestListProfiles_SkipsAUserDeletedMeanwhile(t *testing.T) {
	e := newProfileEnvWith(t, 0, func(r appuser.Repository) appuser.Repository { return vanishingRepo{r} })
	anna := e.create(t, "Anna", "anna@example.test", "")
	res, err := e.svc.ListProfiles(context.Background())
	if err != nil {
		t.Fatalf("ListProfiles: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != anna.User.Id {
		t.Fatalf("items = %+v, want only Anna", res.Items)
	}
}

func TestOpenProfile_PasswordlessOpensWithoutPassword(t *testing.T) {
	e := newProfileEnv(t, 0)
	ctx := context.Background()
	anna := e.create(t, "Anna", "anna@example.test", "")

	res, err := e.svc.OpenProfile(ctx, model.OpenProfileRequest{ID: anna.User.Id}, "desktop-test")
	if err != nil {
		t.Fatalf("OpenProfile: %v", err)
	}
	if !strings.HasPrefix(res.Token, "eco_ses_") {
		t.Errorf("token = %q, want a session token", res.Token)
	}
	if res.User.Id != anna.User.Id || res.User.Email != "anna@example.test" {
		t.Errorf("user = %+v", res.User)
	}
	if p := e.principal(t, res.Token); p.UserID.String() != anna.User.Id {
		t.Errorf("token authenticates %s, want %s", p.UserID, anna.User.Id)
	}

	for name, req := range map[string]model.OpenProfileRequest{
		"unknown":   {ID: vo.NewId().String()},
		"malformed": {ID: "not-an-id"},
	} {
		if _, err := e.svc.OpenProfile(ctx, req, "desktop-test"); !isInvalidCredentials(err) {
			t.Errorf("%s id: err = %v, want invalid credentials", name, err)
		}
	}
	if err := e.svc.AdminDeactivate(ctx, "anna@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.OpenProfile(ctx, model.OpenProfileRequest{ID: anna.User.Id}, "desktop-test"); !isInvalidCredentials(err) {
		t.Errorf("inactive profile: err = %v, want invalid credentials", err)
	}
}

func TestOpenProfile_PasswordProfileNeedsCorrectPassword(t *testing.T) {
	e := newProfileEnv(t, 0)
	ctx := context.Background()
	d := e.create(t, "Dmitry", "dmitry@example.test", "secretpass")

	for _, pw := range []string{"", "wrong-pass"} {
		if _, err := e.svc.OpenProfile(ctx, model.OpenProfileRequest{ID: d.User.Id, Password: pw}, "desktop-test"); !isInvalidCredentials(err) {
			t.Errorf("password %q: err = %v, want login's invalid credentials", pw, err)
		}
	}
	res, err := e.svc.OpenProfile(ctx, model.OpenProfileRequest{ID: d.User.Id, Password: "secretpass"}, "desktop-test")
	if err != nil {
		t.Fatalf("OpenProfile: %v", err)
	}
	if p := e.principal(t, res.Token); p.UserID.String() != d.User.Id {
		t.Errorf("token authenticates %s, want %s", p.UserID, d.User.Id)
	}
}

func TestOpenProfile_RateLimitedPerProfile(t *testing.T) {
	e := newProfileEnv(t, 2)
	ctx := context.Background()
	a := e.create(t, "Anna", "anna@example.test", "secretpass")
	b := e.create(t, "Boris", "boris@example.test", "secretpass")
	free := e.create(t, "Free", "free@example.test", "")

	// Passwordless opens are never counted.
	for i := 0; i < 3; i++ {
		if _, err := e.svc.OpenProfile(ctx, model.OpenProfileRequest{ID: free.User.Id}, "desktop-test"); err != nil {
			t.Fatalf("passwordless open %d: %v", i, err)
		}
	}
	// A success gives its attempt back.
	if _, err := e.svc.OpenProfile(ctx, model.OpenProfileRequest{ID: a.User.Id, Password: "secretpass"}, "desktop-test"); err != nil {
		t.Fatalf("open A: %v", err)
	}
	wrongA := func(label string) {
		t.Helper()
		if _, err := e.svc.OpenProfile(ctx, model.OpenProfileRequest{ID: a.User.Id, Password: "wrong-pass"}, "desktop-test"); !isInvalidCredentials(err) {
			t.Fatalf("%s: err = %v", label, err)
		}
	}
	// A correct password clears the failures counted before it.
	wrongA("wrong 1")
	if _, err := e.svc.OpenProfile(ctx, model.OpenProfileRequest{ID: a.User.Id, Password: "secretpass"}, "desktop-test"); err != nil {
		t.Fatalf("right after one wrong: %v", err)
	}
	wrongA("wrong after the reset")
	wrongA("second wrong after the reset")
	var tooMany *errs.TooManyRequestsError
	if _, err := e.svc.OpenProfile(ctx, model.OpenProfileRequest{ID: a.User.Id, Password: "secretpass"}, "desktop-test"); !errors.As(err, &tooMany) {
		t.Fatalf("A over the limit: err = %v, want 429", err)
	}
	if _, err := e.svc.OpenProfile(ctx, model.OpenProfileRequest{ID: b.User.Id, Password: "secretpass"}, "desktop-test"); err != nil {
		t.Fatalf("B must still open: %v", err)
	}
}

func TestCreateProfile_WithAndWithoutPassword(t *testing.T) {
	e := newProfileEnv(t, 0)
	ctx := context.Background()
	for _, tc := range []struct {
		email, password, algorithm string
		hasPassword                bool
	}{
		{"free@example.test", "", model.AlgorithmNone, false},
		{"locked@example.test", "secretpass", model.AlgorithmArgon2id, true},
	} {
		res := e.create(t, "Profile", tc.email, tc.password)
		if !strings.HasPrefix(res.Token, "eco_ses_") {
			t.Errorf("%s: token = %q", tc.email, res.Token)
		}
		if res.User.HasPassword != tc.hasPassword || res.User.Email != tc.email {
			t.Errorf("%s: user = %+v", tc.email, res.User)
		}
		if p := e.principal(t, res.Token); p.UserID.String() != res.User.Id {
			t.Errorf("%s: token authenticates %s", tc.email, p.UserID)
		}
		u, err := e.users.GetByEmail(ctx, tc.email)
		if err != nil {
			t.Fatal(err)
		}
		if u.Algorithm != tc.algorithm {
			t.Errorf("%s: algorithm = %q, want %q", tc.email, u.Algorithm, tc.algorithm)
		}
		if !u.EmailVerified || u.AccessUntil != nil || u.AccessLevel != model.AccessLevelFull {
			t.Errorf("%s: want verified full access without a trial, got verified=%v level=%s until=%v", tc.email, u.EmailVerified, u.AccessLevel, u.AccessUntil)
		}
	}
}

func TestCreateProfile_DuplicateEmail(t *testing.T) {
	e := newProfileEnv(t, 0)
	e.create(t, "Anna", "anna@example.test", "")
	_, err := e.svc.CreateProfile(context.Background(), model.CreateProfileRequest{Name: "Anna Two", Email: "Anna@Example.test"}, "desktop-test")
	var ve *errs.ValidationError
	if !errors.As(err, &ve) || ve.MsgCode != errs.CodeUserAlreadyExists {
		t.Fatalf("err = %v, want user already exists", err)
	}
}

func TestSetPassword_OnlyForPasswordless(t *testing.T) {
	e := newProfileEnv(t, 0)
	ctx := context.Background()
	free := e.create(t, "Free", "free@example.test", "")
	current := e.principal(t, free.Token)
	other := e.principal(t, mustOpen(t, e, free.User.Id, "").Token)
	uid := current.UserID
	patExp := authT0.Add(90 * 24 * time.Hour)
	pat := seedToken(t, e.tokens, uid, model.TokenKindPersonal, "eco_pat_set-password", &patExp)
	seedPendingGrants(t, e, uid)
	before, err := e.users.GetByID(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := e.svc.SetPassword(ctx, uid, current.TokenID, model.SetPasswordRequest{Password: "fresh-secret"}); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	after, err := e.users.GetByID(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if after.Algorithm != model.AlgorithmArgon2id {
		t.Errorf("algorithm = %q, want argon2id", after.Algorithm)
	}
	if after.CredentialsGeneration != before.CredentialsGeneration+1 {
		t.Errorf("generation %d -> %d, want +1", before.CredentialsGeneration, after.CredentialsGeneration)
	}
	if !e.live(t, current.TokenID) || e.live(t, other.TokenID) || !e.live(t, pat) {
		t.Errorf("want current session and PAT kept, other session revoked")
	}
	assertNoPendingGrants(t, e, uid)
	if _, err := e.svc.OpenProfile(ctx, model.OpenProfileRequest{ID: free.User.Id}, "desktop-test"); !isInvalidCredentials(err) {
		t.Errorf("open without password after set: err = %v", err)
	}
	mustOpen(t, e, free.User.Id, "fresh-secret")

	if _, err := e.svc.SetPassword(ctx, uid, current.TokenID, model.SetPasswordRequest{Password: "another-secret"}); !isPasswordIncorrect(err) {
		t.Errorf("second SetPassword: err = %v, want password is not correct", err)
	}
	mustOpen(t, e, free.User.Id, "fresh-secret")
}

func TestRemovePassword_RequiresCurrentAndRevokesOthers(t *testing.T) {
	e := newProfileEnv(t, 0)
	ctx := context.Background()
	d := e.create(t, "Dmitry", "dmitry@example.test", "secretpass")
	current := e.principal(t, d.Token)
	other := e.principal(t, mustOpen(t, e, d.User.Id, "secretpass").Token)
	uid := current.UserID
	patExp := authT0.Add(90 * 24 * time.Hour)
	pat := seedToken(t, e.tokens, uid, model.TokenKindPersonal, "eco_pat_remove-password", &patExp)
	seedPendingGrants(t, e, uid)
	before, err := e.users.GetByID(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := e.svc.RemovePassword(ctx, uid, current.TokenID, model.RemovePasswordRequest{Password: "wrong-pass"}); !isPasswordIncorrect(err) {
		t.Fatalf("wrong password: err = %v, want password is not correct", err)
	}
	if !e.live(t, other.TokenID) {
		t.Fatal("a refused removal must revoke nothing")
	}

	if _, err := e.svc.RemovePassword(ctx, uid, current.TokenID, model.RemovePasswordRequest{Password: "secretpass"}); err != nil {
		t.Fatalf("RemovePassword: %v", err)
	}
	after, err := e.users.GetByID(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if after.Algorithm != model.AlgorithmNone || after.Password != "" {
		t.Errorf("algorithm = %q password = %q, want passwordless", after.Algorithm, after.Password)
	}
	if after.CredentialsGeneration != before.CredentialsGeneration+1 {
		t.Errorf("generation %d -> %d, want +1", before.CredentialsGeneration, after.CredentialsGeneration)
	}
	if !e.live(t, current.TokenID) || e.live(t, other.TokenID) || !e.live(t, pat) {
		t.Errorf("want current session and PAT kept, other session revoked")
	}
	assertNoPendingGrants(t, e, uid)
	mustOpen(t, e, d.User.Id, "")

	if _, err := e.svc.RemovePassword(ctx, uid, current.TokenID, model.RemovePasswordRequest{Password: "secretpass"}); !isPasswordIncorrect(err) {
		t.Errorf("removing again: err = %v, want password is not correct", err)
	}
}

func mustOpen(t *testing.T, e *profileEnv, id, password string) *model.LoginResult {
	t.Helper()
	res, err := e.svc.OpenProfile(context.Background(), model.OpenProfileRequest{ID: id, Password: password}, "desktop-test")
	if err != nil {
		t.Fatalf("OpenProfile: %v", err)
	}
	return res
}

func seedPendingGrants(t *testing.T, e *profileEnv, uid vo.Id) {
	t.Helper()
	ctx := context.Background()
	if err := e.pwreqs.Save(ctx, model.NewPasswordRequest(vo.NewId(), uid, appuser.HashResetCode("482913"), authT0)); err != nil {
		t.Fatalf("seed password request: %v", err)
	}
	cr := model.NewEmailChangeRequest(vo.NewId(), uid, "moved@example.test", appuser.HashResetCode("135790"), authT0)
	u, err := e.users.GetByID(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := e.changes.Save(ctx, cr, u.CredentialsGeneration); err != nil || n != 1 {
		t.Fatalf("seed email change request: %d %v", n, err)
	}
}

func assertNoPendingGrants(t *testing.T, e *profileEnv, uid vo.Id) {
	t.Helper()
	ctx := context.Background()
	if _, err := e.pwreqs.GetByUserAndCode(ctx, uid, appuser.HashResetCode("482913")); !isNotFoundErr(err) {
		t.Errorf("pending reset code survived: %v", err)
	}
	if _, err := e.changes.GetByUser(ctx, uid); !isNotFoundErr(err) {
		t.Errorf("pending email change survived: %v", err)
	}
}

func isNotFoundErr(err error) bool {
	_, ok := errs.AsNotFound(err)
	return ok
}
