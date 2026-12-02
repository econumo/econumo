package user_test

import (
	"context"
	"errors"
	"testing"
	"time"

	connectionrepo "github.com/econumo/econumo/internal/connection/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

func autoConnectHarness(t *testing.T, enable bool) (*appuser.Service, *registerHarness, *connectionrepo.Repo) {
	t.Helper()
	h := newRegisterHarness(t)
	if enable {
		h.svc.EnableAutoConnect(server.NewUserAutoConnector(h.db.Engine, h.db.TX))
	}
	return h.svc, h, connectionrepo.NewRepo(h.db.Engine, h.db.TX)
}

func connectedTo(t *testing.T, links *connectionrepo.Repo, id vo.Id) map[string]bool {
	t.Helper()
	ids, err := links.ConnectedUserIDs(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, o := range ids {
		out[o.String()] = true
	}
	return out
}

func TestPersistNewUser_AutoConnectsActiveUsers(t *testing.T) {
	svc, h, links := autoConnectHarness(t, false)
	ctx := context.Background()
	a := h.registerUser(t, "a@example.test")
	b := h.registerUser(t, "b@example.test")
	gone := h.registerUser(t, "gone@example.test")
	gone.Deactivate(time.Now())
	if err := h.db.TX.WithTx(ctx, func(ctx context.Context) error { return h.repo.Save(ctx, gone) }); err != nil {
		t.Fatal(err)
	}
	svc.EnableAutoConnect(server.NewUserAutoConnector(h.db.Engine, h.db.TX))

	d := h.registerUser(t, "d@example.test")
	got := connectedTo(t, links, d.ID)
	if len(got) != 2 || !got[a.ID.String()] || !got[b.ID.String()] || got[gone.ID.String()] {
		t.Fatalf("connections of new user = %v", got)
	}
	if !connectedTo(t, links, a.ID)[d.ID.String()] {
		t.Fatal("link must be symmetric")
	}
}

func TestPersistNewUser_AutoConnectOffConnectsNobody(t *testing.T) {
	_, h, links := autoConnectHarness(t, false)
	h.registerUser(t, "a@example.test")
	b := h.registerUser(t, "b@example.test")
	if got := connectedTo(t, links, b.ID); len(got) != 0 {
		t.Fatalf("connections = %v", got)
	}
}

func TestPersistNewUser_AutoConnectEveryPath(t *testing.T) {
	svc, h, links := autoConnectHarness(t, true)
	ctx := context.Background()
	first := h.registerUser(t, "first@example.test")

	id, err := svc.AdminCreateUser(ctx, "Admin Made", "admin@example.test", "secretpass")
	if err != nil {
		t.Fatal(err)
	}
	ext, err := svc.ProvisionExternalUser(ctx, "Ext", "ext@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if got := connectedTo(t, links, id); len(got) != 2 || !got[first.ID.String()] || !got[ext.ID.String()] {
		t.Fatalf("admin-created user connections = %v", got)
	}
	if got := connectedTo(t, links, ext.ID); len(got) != 2 || !got[first.ID.String()] || !got[id.String()] {
		t.Fatalf("external user connections = %v", got)
	}
}

func TestPersistNewUser_DuplicateEmailConnectsNobody(t *testing.T) {
	svc, h, links := autoConnectHarness(t, true)
	a := h.registerUser(t, "a@example.test")
	h.registerUser(t, "b@example.test")
	before := connectedTo(t, links, a.ID)
	if _, err := svc.Register(context.Background(), model.RegisterRequest{Name: "Dup", Email: "B@example.test", Password: "secretpass"}); err == nil {
		t.Fatal("duplicate email must fail")
	}
	if after := connectedTo(t, links, a.ID); len(after) != len(before) {
		t.Fatalf("connections changed: %v -> %v", before, after)
	}
}

type failingConnector struct{ calls int }

func (f *failingConnector) ConnectUsers(context.Context, vo.Id, vo.Id) error {
	f.calls++
	return errors.New("connect failed")
}

func TestPersistNewUser_ConnectFailureRollsBackTheUser(t *testing.T) {
	svc, h, _ := autoConnectHarness(t, false)
	ctx := context.Background()
	h.registerUser(t, "first@example.test")
	stub := &failingConnector{}
	svc.EnableAutoConnect(stub)

	if _, err := svc.Register(ctx, model.RegisterRequest{Name: "Reg", Email: "reg@example.test", Password: "secretpass"}); err == nil {
		t.Fatal("Register must fail when connecting fails")
	}
	if _, err := svc.AdminCreateUser(ctx, "Admin Made", "admin@example.test", "secretpass"); err == nil {
		t.Fatal("AdminCreateUser must fail when connecting fails")
	}
	if stub.calls < 2 {
		t.Fatalf("connector calls = %d, want one per creation", stub.calls)
	}
	for _, email := range []string{"reg@example.test", "admin@example.test"} {
		exists, err := h.repo.ExistsByEmail(ctx, email)
		if err != nil {
			t.Fatal(err)
		}
		if exists {
			t.Fatalf("%s was saved although connecting failed", email)
		}
	}
}

// verifiedAutoConnectHarness is the email-verification service (the gate on)
// with auto-connect wired, plus the repos the assertions read.
func verifiedAutoConnectHarness(t *testing.T, enable bool) (*appuser.Service, *captureMailer, *userrepo.Repo, *connectionrepo.Repo) {
	t.Helper()
	db := dbtest.New(t)
	cap := &captureMailer{}
	svc := newVerifySvc(t, db, cap)
	if enable {
		svc.EnableAutoConnect(server.NewUserAutoConnector(db.Engine, db.TX))
	}
	return svc, cap, userrepo.NewRepo(db.Engine, db.TX), connectionrepo.NewRepo(db.Engine, db.TX)
}

// signUpUnverified registers a self-service user behind the verification gate
// and returns it with the code its first login attempt emailed.
func signUpUnverified(t *testing.T, svc *appuser.Service, cap *captureMailer, repo *userrepo.Repo, email string) (*model.User, string) {
	t.Helper()
	ctx := context.Background()
	if _, err := svc.Register(ctx, model.RegisterRequest{Name: "Pending", Email: email, Password: "secretpass1"}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	sent := len(cap.msgs)
	if _, err := svc.Login(ctx, model.LoginRequest{Username: email, Password: "secretpass1"}, "ua", time.Now()); !isVerificationDenied(err, errs.CodeUserEmailVerificationRequired) {
		t.Fatalf("want email_verification_required, got %v", err)
	}
	if len(cap.msgs) != sent+1 {
		t.Fatalf("want one verification email, got %d", len(cap.msgs)-sent)
	}
	u, err := repo.GetByEmail(ctx, email)
	if err != nil {
		t.Fatal(err)
	}
	return u, codeFrom(t, cap.msgs[len(cap.msgs)-1].Text)
}

func TestAutoConnect_UnverifiedSignUpWaitsForVerification(t *testing.T) {
	svc, cap, repo, links := verifiedAutoConnectHarness(t, true)
	ctx := context.Background()
	a, err := svc.AdminCreateUser(ctx, "A", "a@example.test", "secretpass")
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.AdminCreateUser(ctx, "B", "b@example.test", "secretpass")
	if err != nil {
		t.Fatal(err)
	}

	pending, code := signUpUnverified(t, svc, cap, repo, "pending@example.test")
	if got := connectedTo(t, links, pending.ID); len(got) != 0 {
		t.Fatalf("unverified sign-up connections = %v, want none", got)
	}
	if connectedTo(t, links, a)[pending.ID.String()] {
		t.Fatal("an existing user must not see an unverified sign-up")
	}

	other, _ := signUpUnverified(t, svc, cap, repo, "other@example.test")
	if got := connectedTo(t, links, other.ID); len(got) != 0 {
		t.Fatalf("second unverified sign-up connections = %v, want none", got)
	}

	if _, err := svc.ConfirmEmail(ctx, model.ConfirmEmailRequest{Username: "pending@example.test", Code: code}); err != nil {
		t.Fatalf("ConfirmEmail: %v", err)
	}
	got := connectedTo(t, links, pending.ID)
	if len(got) != 2 || !got[a.String()] || !got[b.String()] {
		t.Fatalf("connections after verification = %v, want exactly the verified users", got)
	}
	if !connectedTo(t, links, b)[pending.ID.String()] {
		t.Fatal("link must be symmetric")
	}
	if len(connectedTo(t, links, other.ID)) != 0 {
		t.Fatal("an unverified user must not be a candidate for someone else's verification")
	}

	if err := svc.AdminVerifyEmail(ctx, "other@example.test"); err != nil {
		t.Fatalf("AdminVerifyEmail: %v", err)
	}
	got = connectedTo(t, links, other.ID)
	if len(got) != 3 || !got[a.String()] || !got[b.String()] || !got[pending.ID.String()] {
		t.Fatalf("connections after user:verify-email = %v", got)
	}
}

func TestAutoConnect_OffVerificationConnectsNobody(t *testing.T) {
	svc, cap, repo, links := verifiedAutoConnectHarness(t, false)
	ctx := context.Background()
	if _, err := svc.AdminCreateUser(ctx, "A", "a@example.test", "secretpass"); err != nil {
		t.Fatal(err)
	}
	pending, code := signUpUnverified(t, svc, cap, repo, "pending@example.test")
	if _, err := svc.ConfirmEmail(ctx, model.ConfirmEmailRequest{Username: "pending@example.test", Code: code}); err != nil {
		t.Fatalf("ConfirmEmail: %v", err)
	}
	if got := connectedTo(t, links, pending.ID); len(got) != 0 {
		t.Fatalf("connections = %v, want none with auto-connect off", got)
	}
}

func TestAutoConnect_ResetPasswordVerifiesAndConnects(t *testing.T) {
	svc, cap, repo, links := verifiedAutoConnectHarness(t, true)
	ctx := context.Background()
	a, err := svc.AdminCreateUser(ctx, "A", "a@example.test", "secretpass")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Register(ctx, model.RegisterRequest{Name: "Pending", Email: "pending@example.test", Password: "secretpass1"}); err != nil {
		t.Fatal(err)
	}
	pending, err := repo.GetByEmail(ctx, "pending@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RemindPassword(ctx, model.RemindPasswordRequest{Username: "pending@example.test"}); err != nil {
		t.Fatal(err)
	}
	code := codeFrom(t, cap.msgs[len(cap.msgs)-1].Text)
	if _, err := svc.ResetPassword(ctx, model.ResetPasswordRequest{Username: "pending@example.test", Code: code, Password: "newsecret1"}); err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}
	if got := connectedTo(t, links, pending.ID); len(got) != 1 || !got[a.String()] {
		t.Fatalf("connections after a verifying reset = %v", got)
	}
}
