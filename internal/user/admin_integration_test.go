package user_test

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/infra/auth"
	"github.com/econumo/econumo/internal/infra/clock"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

// testSalt is a legacy AES-128 (16 bytes) data salt, used only by
// migrate_test.go to seed/decrypt genuinely encrypted rows for the
// data:remove-salt migration test. Every other harness here is salt-free,
// matching production (server.BuildAPI always builds EncodeService with "").
const testSalt = "0123456789abcdef"

// newUserSvc builds the user Service over a migrated SQLite DB exactly as
// server.BuildAPI does (minus the unused JWT collaborator), plus the encode/hash
// services tests assert against.
func newUserSvc(t *testing.T, db *dbtest.DB) (*appuser.Service, *auth.EncodeService, *auth.PasswordHasher) {
	t.Helper()
	return newUserSvcWithRepo(t, db, userrepo.NewRepo(db.Engine, db.TX))
}

// newUserSvcWithRepo is newUserSvc with the persistence port swapped, so a test
// can wrap it to land a concurrent write between two of a use case's reads.
func newUserSvcWithRepo(t *testing.T, db *dbtest.DB, repo appuser.Repository) (*appuser.Service, *auth.EncodeService, *auth.PasswordHasher) {
	t.Helper()
	return newUserSvcWithPorts(t, db, repo, nil, nil, nil)
}

// newUserSvcWithPorts is newUserSvcWithRepo with the token store and the two
// code stores decorated too, so a test can observe both sides of a credential
// mint and of a code's issue/consume pair.
func newUserSvcWithPorts(t *testing.T, db *dbtest.DB, repo appuser.Repository, wrapTokens func(appuser.AccessTokens) appuser.AccessTokens, wrapRequests func(appuser.PasswordRequests) appuser.PasswordRequests, wrapVerifications func(appuser.EmailVerifications) appuser.EmailVerifications) (*appuser.Service, *auth.EncodeService, *auth.PasswordHasher) {
	t.Helper()
	enc := auth.NewEncodeService("")
	hasher := auth.NewPasswordHasher()
	var tokens appuser.AccessTokens = userrepo.NewAccessTokenRepo(db.Engine, db.TX)
	if wrapTokens != nil {
		tokens = wrapTokens(tokens)
	}
	var requests appuser.PasswordRequests = userrepo.NewPasswordRequestRepo(db.Engine, db.TX)
	if wrapRequests != nil {
		requests = wrapRequests(requests)
	}
	var verifications appuser.EmailVerifications = userrepo.NewEmailVerificationRepo(db.Engine, db.TX)
	if wrapVerifications != nil {
		verifications = wrapVerifications(verifications)
	}
	lookup := currencyrepo.New(db.Engine, db.TX)
	budgets := server.NewUserBudgetAccess(db.Engine, db.TX)
	svc := appuser.NewService(repo, db.TX, enc, hasher, tokens, server.NewUserCurrencyLookup(lookup), budgets,
		requests, nil,
		verifications, nil,
		userrepo.NewEmailChangeRequestRepo(db.Engine, db.TX), nil,
		appuser.FixedAvatarPicker(appuser.DefaultAvatar), clock.New(), nil, false, 0, false)
	return svc, enc, hasher
}

func TestAdminCreateUser(t *testing.T) {
	db := dbtest.New(t)
	svc, enc, hasher := newUserSvc(t, db)
	repo := userrepo.NewRepo(db.Engine, db.TX)
	ctx := context.Background()

	id, err := svc.AdminCreateUser(ctx, "Synth Tester", "Synth@Econumo.test", "secretpass")
	if err != nil {
		t.Fatalf("AdminCreateUser: %v", err)
	}
	if id.String() == "" {
		t.Fatal("empty id")
	}

	// Lookup is case-insensitive by email; the row must be there, active, with
	// a verifiable password and a decryptable email.
	u, err := repo.GetByEmail(ctx, "synth@econumo.test")
	if err != nil {
		t.Fatalf("GetByEmail: %v", err)
	}
	if !u.IsActive {
		t.Error("new user should be active")
	}
	if !hasher.Verify(u.Algorithm, u.Password, "secretpass", u.Salt) {
		t.Error("stored password does not verify")
	}
	email, err := enc.Decode(u.Email)
	if err != nil {
		t.Fatalf("decode email: %v", err)
	}
	if email != "synth@econumo.test" {
		t.Errorf("decoded email = %q, want the normalized form", email)
	}

	// Duplicate (same address, any case) -> validation error, regardless of the
	// registration gate (this is the admin path).
	_, err = svc.AdminCreateUser(ctx, "Dup", "synth@econumo.test", "x")
	if !isValidation(err) {
		t.Fatalf("duplicate create: want validation error, got %v", err)
	}
}

func TestAdminChangeEmail(t *testing.T) {
	db := dbtest.New(t)
	svc, enc, _ := newUserSvc(t, db)
	repo := userrepo.NewRepo(db.Engine, db.TX)
	ctx := context.Background()

	if _, err := svc.AdminCreateUser(ctx, "A", "old@econumo.test", "pw"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AdminChangeEmail(ctx, "old@econumo.test", "new@econumo.test"); err != nil {
		t.Fatalf("AdminChangeEmail: %v", err)
	}

	// Old email gone, new email resolves with the new (decryptable) email.
	if _, err := repo.GetByEmail(ctx, "old@econumo.test"); !isNotFound(err) {
		t.Errorf("old email should be gone, got %v", err)
	}
	u, err := repo.GetByEmail(ctx, "new@econumo.test")
	if err != nil {
		t.Fatalf("new email lookup: %v", err)
	}
	if got, _ := enc.Decode(u.Email); got != "new@econumo.test" {
		t.Errorf("decoded email = %q, want new@econumo.test", got)
	}

	// Changing to an address already taken by another user -> validation error.
	if _, err := svc.AdminCreateUser(ctx, "B", "taken@econumo.test", "pw"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AdminChangeEmail(ctx, "new@econumo.test", "taken@econumo.test"); !isValidation(err) {
		t.Fatalf("change to taken email: want validation error, got %v", err)
	}

	// Unknown source email -> not found.
	if err := svc.AdminChangeEmail(ctx, "ghost@econumo.test", "whatever@econumo.test"); !isNotFound(err) {
		t.Fatalf("change unknown email: want not-found, got %v", err)
	}
}

func TestAdminChangePassword(t *testing.T) {
	db := dbtest.New(t)
	svc, _, hasher := newUserSvc(t, db)
	repo := userrepo.NewRepo(db.Engine, db.TX)
	ctx := context.Background()

	if _, err := svc.AdminCreateUser(ctx, "A", "pw@econumo.test", "oldpw"); err != nil {
		t.Fatal(err)
	}

	// Force the account to the legacy scheme so the test proves the transition.
	u, err := repo.GetByEmail(ctx, "pw@econumo.test")
	if err != nil {
		t.Fatal(err)
	}
	legacyHash := hasher.HashSHA512("oldpw", u.Salt)
	if _, err := db.Raw.Exec(db.Rebind(`UPDATE users SET password = ?, algorithm = 'sha512' WHERE id = ?`), legacyHash, u.ID.String()); err != nil {
		t.Fatalf("seed legacy row: %v", err)
	}

	if err := svc.AdminChangePassword(ctx, "pw@econumo.test", "brandnew"); err != nil {
		t.Fatalf("AdminChangePassword: %v", err)
	}

	u, err = repo.GetByEmail(ctx, "pw@econumo.test")
	if err != nil {
		t.Fatal(err)
	}
	if !hasher.Verify(u.Algorithm, u.Password, "brandnew", u.Salt) {
		t.Error("new password does not verify")
	}
	if hasher.Verify(u.Algorithm, u.Password, "oldpw", u.Salt) {
		t.Error("old password still verifies")
	}
	if u.Algorithm != model.AlgorithmArgon2id {
		t.Errorf("algorithm after admin change-password = %q, want %q", u.Algorithm, model.AlgorithmArgon2id)
	}

	if err := svc.AdminChangePassword(ctx, "ghost@econumo.test", "x"); !isNotFound(err) {
		t.Fatalf("change unknown: want not-found, got %v", err)
	}
}

func TestAdminActivateDeactivate(t *testing.T) {
	db := dbtest.New(t)
	svc, _, _ := newUserSvc(t, db)
	repo := userrepo.NewRepo(db.Engine, db.TX)
	ctx := context.Background()

	// Seed two real (crypto) users at controlled creation times.
	f := fixture.New(t, db).WithCrypto("")
	f.At(time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC))
	f.User(fixture.User{Email: "old@econumo.test"})
	f.At(time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	f.User(fixture.User{Email: "recent@econumo.test"})

	// Deactivate one user by email; the other stays active.
	if err := svc.AdminDeactivate(ctx, "old@econumo.test"); err != nil {
		t.Fatalf("AdminDeactivate: %v", err)
	}
	if isActive(t, repo, "old@econumo.test") {
		t.Error("old user should be deactivated")
	}
	if !isActive(t, repo, "recent@econumo.test") {
		t.Error("recent user should remain active")
	}

	// Re-deactivating an already-inactive user is a no-op (still inactive, no error).
	if err := svc.AdminDeactivate(ctx, "old@econumo.test"); err != nil {
		t.Fatalf("second AdminDeactivate: %v", err)
	}
	if isActive(t, repo, "old@econumo.test") {
		t.Error("old user should still be deactivated")
	}

	// Activate restores it.
	if err := svc.AdminActivate(ctx, "old@econumo.test"); err != nil {
		t.Fatalf("AdminActivate: %v", err)
	}
	if !isActive(t, repo, "old@econumo.test") {
		t.Error("old user should be active again")
	}

	if err := svc.AdminActivate(ctx, "ghost@econumo.test"); !isNotFound(err) {
		t.Fatalf("activate unknown: want not-found, got %v", err)
	}
	if err := svc.AdminDeactivate(ctx, "ghost@econumo.test"); !isNotFound(err) {
		t.Fatalf("deactivate unknown: want not-found, got %v", err)
	}
}

func isActive(t *testing.T, repo *userrepo.Repo, email string) bool {
	t.Helper()
	u, err := repo.GetByEmail(context.Background(), email)
	if err != nil {
		t.Fatalf("lookup %s: %v", email, err)
	}
	return u.IsActive
}

func isValidation(err error) bool {
	var v *errs.ValidationError
	return errors.As(err, &v)
}

func isNotFound(err error) bool {
	var nf *errs.NotFoundError
	return errors.As(err, &nf)
}

func TestAdminCreateUserAssignsPickedAvatar(t *testing.T) {
	db := dbtest.New(t)
	svc, _, _ := newUserSvc(t, db)
	repo := userrepo.NewRepo(db.Engine, db.TX)
	ctx := context.Background()

	if _, err := svc.AdminCreateUser(ctx, "Avatar Tester", "avatar@econumo.test", "secretpass"); err != nil {
		t.Fatalf("AdminCreateUser: %v", err)
	}
	u, err := repo.GetByEmail(ctx, "avatar@econumo.test")
	if err != nil {
		t.Fatalf("GetByEmail: %v", err)
	}
	if u.Avatar != appuser.DefaultAvatar {
		t.Fatalf("Avatar = %q, want the stub picker value %q", u.Avatar, appuser.DefaultAvatar)
	}
}

func TestAdminSetAccessAndShow(t *testing.T) {
	db := dbtest.New(t)
	svc, _, _ := newUserSvc(t, db)
	ctx := context.Background()

	if _, err := svc.AdminCreateUser(ctx, "Access User", "access@econumo.test", "secretpass"); err != nil {
		t.Fatalf("AdminCreateUser: %v", err)
	}
	until := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := svc.AdminSetAccess(ctx, "access@econumo.test", model.AccessLevelFull, &until); err != nil {
		t.Fatalf("AdminSetAccess: %v", err)
	}

	u, effective, err := svc.AdminShowUser(ctx, "access@econumo.test")
	if err != nil {
		t.Fatalf("AdminShowUser: %v", err)
	}
	if u.AccessLevel != model.AccessLevelFull {
		t.Fatalf("level: got %q want full", u.AccessLevel)
	}
	if u.AccessUntil == nil || !u.AccessUntil.Equal(until) {
		t.Fatalf("until: got %v want %v", u.AccessUntil, until)
	}
	if effective != model.AccessLevelFull {
		t.Fatalf("effective: got %q want full (expiry is in the future)", effective)
	}

	if _, err := svc.AdminSetAccess(ctx, "access@econumo.test", model.AccessLevelFull, nil); err != nil {
		t.Fatalf("AdminSetAccess clearing expiry: %v", err)
	}
	u2, _, err := svc.AdminShowUser(ctx, "access@econumo.test")
	if err != nil {
		t.Fatalf("AdminShowUser after clear: %v", err)
	}
	if u2.AccessUntil != nil {
		t.Fatalf("until after clear: got %v want nil", u2.AccessUntil)
	}
}

func TestAdminShowUser_EffectiveDiffersOnceExpired(t *testing.T) {
	db := dbtest.New(t)
	svc, _, _ := newUserSvc(t, db)
	ctx := context.Background()

	if _, err := svc.AdminCreateUser(ctx, "Lapsed", "lapsed@econumo.test", "secretpass"); err != nil {
		t.Fatalf("AdminCreateUser: %v", err)
	}
	past := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := svc.AdminSetAccess(ctx, "lapsed@econumo.test", model.AccessLevelFull, &past); err != nil {
		t.Fatalf("AdminSetAccess: %v", err)
	}

	u, effective, err := svc.AdminShowUser(ctx, "lapsed@econumo.test")
	if err != nil {
		t.Fatalf("AdminShowUser: %v", err)
	}
	if u.AccessLevel != model.AccessLevelFull {
		t.Fatalf("raw level: got %q want full", u.AccessLevel)
	}
	if effective != model.AccessLevelReadonly {
		t.Fatalf("effective: got %q want readonly", effective)
	}
}

func TestAdminSetAccess_UnknownEmail(t *testing.T) {
	db := dbtest.New(t)
	svc, _, _ := newUserSvc(t, db)
	_, err := svc.AdminSetAccess(context.Background(), "nobody@econumo.test", model.AccessLevelReadonly, nil)
	if !isNotFound(err) {
		t.Fatalf("err = %v, want NotFound", err)
	}
}

func TestAdminChangeEmailKeepsAvatar(t *testing.T) {
	db := dbtest.New(t)
	svc, _, _ := newUserSvc(t, db)
	repo := userrepo.NewRepo(db.Engine, db.TX)
	ctx := context.Background()

	if _, err := svc.AdminCreateUser(ctx, "Keep Avatar", "keep@econumo.test", "secretpass"); err != nil {
		t.Fatalf("AdminCreateUser: %v", err)
	}
	if err := svc.AdminChangeEmail(ctx, "keep@econumo.test", "kept@econumo.test"); err != nil {
		t.Fatalf("AdminChangeEmail: %v", err)
	}
	u, err := repo.GetByEmail(ctx, "kept@econumo.test")
	if err != nil {
		t.Fatalf("GetByEmail: %v", err)
	}
	if u.Avatar != appuser.DefaultAvatar {
		t.Fatalf("Avatar = %q after email change, want unchanged %q", u.Avatar, appuser.DefaultAvatar)
	}
}

// The set-access audit line carries the PRIOR state (so a webhook retry is
// distinguishable from a real change) and never an email address.
func TestAdminSetAccessByIDLogsOldStateWithoutPII(t *testing.T) {
	db := dbtest.New(t)
	svc, _, _ := newUserSvc(t, db)
	ctx := reqctx.WithLogAttrs(context.Background())

	id, err := svc.AdminCreateUser(ctx, "Audit User", "audit@econumo.test", "secretpass")
	if err != nil {
		t.Fatalf("AdminCreateUser: %v", err)
	}
	until := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, _, err := svc.AdminSetAccessByID(ctx, id, model.AccessLevelReadonly, &until); err != nil {
		t.Fatalf("AdminSetAccessByID: %v", err)
	}

	attrs := reqctx.LogAttrs(ctx)
	got := map[string]string{}
	for _, a := range attrs {
		got[a.Key] = a.Value.String()
	}
	if got["old_access_level"] != "full" {
		t.Fatalf("old_access_level = %q, want full (the pre-write value)", got["old_access_level"])
	}
	if got["old_access_until"] != "" {
		t.Fatalf("old_access_until = %q, want empty (was NULL)", got["old_access_until"])
	}
	for k, v := range got {
		if strings.Contains(v, "@") {
			t.Fatalf("log attr %s=%q leaks an email address", k, v)
		}
	}
}

func TestAdminChangeEmail_MovesACollidingAccountOffTheAddress(t *testing.T) {
	db := dbtest.New(t)
	svc, _, _ := newUserSvc(t, db)
	ctx := context.Background()
	f := fixture.New(t, db)
	holder := f.User(fixture.User{Email: "jörg@example.test"})
	other := f.User(fixture.User{Email: "placeholder@example.test"})
	if _, err := db.Raw.Exec(db.Rebind(`UPDATE users SET email = 'JÖRG@example.test' WHERE id = ?`), other); err != nil {
		t.Fatal(err)
	}

	if err := svc.AdminChangeEmail(ctx, "JÖRG@example.test", "JöRG@example.test"); err == nil {
		t.Fatal("moving onto the address the other account holds must be refused")
	}
	var validation *errs.ValidationError
	if err := svc.AdminChangeEmail(ctx, "JÖRG@example.test", "JÖRG@example.test"); !errors.As(err, &validation) {
		t.Fatalf("a change to its own spelling normalizes onto the other account: %v", err)
	}
	if err := svc.AdminChangeEmail(ctx, "JÖRG@example.test", "moved@example.test"); err != nil {
		t.Fatalf("move: %v", err)
	}
	repo := userrepo.NewRepo(db.Engine, db.TX)
	moved, err := repo.GetByEmail(ctx, "MOVED@example.test")
	if err != nil || moved.ID.String() != other {
		t.Fatalf("moved account lookup: %v, %v", moved, err)
	}
	kept, err := repo.GetByEmail(ctx, "JÖRG@example.test")
	if err != nil || kept.ID.String() != holder {
		t.Fatalf("the address must now resolve to the holder: %v, %v", kept, err)
	}
	// A case-only change of one's own address is not a collision.
	if err := svc.AdminChangeEmail(ctx, "moved@example.test", "MOVED@example.test"); err != nil {
		t.Fatalf("case-only change: %v", err)
	}
}

func TestAdminActiveUserIDs(t *testing.T) {
	ctx := context.Background()
	db := dbtest.New(t)
	svc, _, _ := newUserSvc(t, db)
	f := fixture.New(t, db).WithCrypto("")
	a := f.User(fixture.User{Email: "a@econumo.test"})
	b := f.User(fixture.User{Email: "b@econumo.test"})
	f.User(fixture.User{Email: "gone@econumo.test"})
	if err := svc.AdminDeactivate(ctx, "gone@econumo.test"); err != nil {
		t.Fatal(err)
	}
	ids, err := svc.AdminActiveUserIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{a, b}
	sort.Strings(want)
	var got []string
	for _, id := range ids {
		got = append(got, id.String())
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

type ghostIDRepo struct {
	appuser.Repository
	ghost vo.Id
}

func (r ghostIDRepo) ListIDs(ctx context.Context) ([]vo.Id, error) {
	ids, err := r.Repository.ListIDs(ctx)
	return append(ids, r.ghost), err
}

func TestAdminActiveUserIDsSkipsDeletedUser(t *testing.T) {
	ctx := context.Background()
	db := dbtest.New(t)
	repo := ghostIDRepo{userrepo.NewRepo(db.Engine, db.TX), vo.MustParseId("019a0000-0000-7000-8000-00000000dead")}
	svc, _, _ := newUserSvcWithRepo(t, db, repo)
	a := fixture.New(t, db).WithCrypto("").User(fixture.User{Email: "a@econumo.test"})
	ids, err := svc.AdminActiveUserIDs(ctx)
	if err != nil || len(ids) != 1 || ids[0].String() != a {
		t.Fatalf("ids = %v, err = %v", ids, err)
	}
}
