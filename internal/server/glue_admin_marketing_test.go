package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	mkU1 = "a2000000-0000-0000-0000-000000000001"
	mkU2 = "a2000000-0000-0000-0000-000000000002"
	mkU3 = "a2000000-0000-0000-0000-000000000003"
	mkU4 = "a2000000-0000-0000-0000-000000000004"
)

func newMarketingAdminHandler(t *testing.T) http.Handler {
	t.Helper()
	db := dbtest.New(t)
	created := time.Date(2026, 10, 5, 8, 30, 0, 0, time.UTC)
	f := fixture.New(t, db)
	future := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
	past := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

	// Seeded out of id order: the response must still be ordered by id.
	f.User(fixture.User{ID: mkU3, Email: "c@example.test", Name: "Casey"})
	f.User(fixture.User{ID: mkU1, Email: "a@example.test", Name: "Alex", AccessUntil: &future})
	f.User(fixture.User{ID: mkU2, Email: "b@example.test", Name: "Blake", Inactive: true, AccessUntil: &past})
	f.User(fixture.User{ID: mkU4, Email: "d@example.test", Name: "Dana", AccessLevel: "readonly"})
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Raw.Exec(db.Rebind(q), args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE users SET email_verified = FALSE, created_at = ?`, created)
	exec(`UPDATE users SET email_verified = TRUE, language = ? WHERE id = ?`, "ru", mkU1)
	exec(`UPDATE users SET email_verified = TRUE WHERE id IN (?, ?)`, mkU3, mkU4)
	// A legacy spelling kept by the email normalization when the normalized
	// address was taken: the export still carries the canonical form.
	exec(`UPDATE users SET email = ? WHERE id = ?`, "C@Example.Test", mkU3)

	completed, steps := model.OnboardingCompleted, "plan,!import"
	f.Option(mkU1, model.OptionOnboarding, &completed)
	f.Option(mkU2, model.OptionOnboarding, &steps)
	f.Option(mkU4, model.OptionOnboarding, nil)

	token := func(userID, kind, hash string, usedAt time.Time) {
		t.Helper()
		id := f.AccessToken(fixture.AccessToken{UserID: userID, Kind: kind, TokenHash: hash})
		exec(`UPDATE access_tokens SET last_used_at = ? WHERE id = ?`, usedAt, id)
	}
	token(mkU1, "session", "h1", time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC))
	token(mkU1, "session", "h2", time.Date(2026, 11, 25, 18, 45, 10, 0, time.UTC))
	// Same second as h2: the user must still come back once.
	token(mkU1, "session", "h5", time.Date(2026, 11, 25, 18, 45, 10, 0, time.UTC))
	token(mkU1, "personal", "h3", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	token(mkU2, "personal", "h4", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	return buildAdminHandler(t, db)
}

func marketingUsers(t *testing.T, h http.Handler, query string) []model.AdminMarketingUser {
	t.Helper()
	rec := adminDo(t, h, http.MethodGet, "/admin/marketing-users?"+query, adminToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data []model.AdminMarketingUser `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	return env.Data
}

func TestListMarketingUsers(t *testing.T) {
	h := newMarketingAdminHandler(t)

	got := marketingUsers(t, h, "")
	want := []model.AdminMarketingUser{
		{UserId: mkU1, Email: "a@example.test", Name: "Alex", Language: "ru", IsActive: 1, EmailVerified: 1,
			AccessLevel: "full", AccessUntil: "2099-01-01 00:00:00", CreatedAt: "2026-10-05 08:30:00",
			LastActiveAt: "2026-11-25 18:45:10", Onboarding: "completed"},
		{UserId: mkU2, Email: "b@example.test", Name: "Blake", Language: "en", IsActive: 0, EmailVerified: 0,
			AccessLevel: "readonly", AccessUntil: "2020-01-01 00:00:00", CreatedAt: "2026-10-05 08:30:00",
			LastActiveAt: "", Onboarding: "in_progress"},
		{UserId: mkU3, Email: "c@example.test", Name: "Casey", Language: "en", IsActive: 1, EmailVerified: 1,
			AccessLevel: "full", AccessUntil: "", CreatedAt: "2026-10-05 08:30:00", LastActiveAt: "", Onboarding: ""},
		{UserId: mkU4, Email: "d@example.test", Name: "Dana", Language: "en", IsActive: 1, EmailVerified: 1,
			AccessLevel: "readonly", AccessUntil: "", CreatedAt: "2026-10-05 08:30:00", LastActiveAt: "", Onboarding: ""},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d users: %+v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("user %d:\n got %+v\nwant %+v", i, got[i], want[i])
		}
	}
}

func TestListMarketingUsersWireShape(t *testing.T) {
	h := newMarketingAdminHandler(t)
	rec := adminDo(t, h, http.MethodGet, "/admin/marketing-users?limit=1", adminToken, "")
	want := `"data":[{"userId":"` + mkU1 + `","email":"a@example.test","name":"Alex","language":"ru","isActive":1,"emailVerified":1,` +
		`"accessLevel":"full","accessUntil":"2099-01-01 00:00:00","createdAt":"2026-10-05 08:30:00",` +
		`"lastActiveAt":"2026-11-25 18:45:10","onboarding":"completed"}]`
	if !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestListMarketingUsersPages(t *testing.T) {
	h := newMarketingAdminHandler(t)

	first := marketingUsers(t, h, "limit=2")
	if len(first) != 2 || first[0].UserId != mkU1 || first[1].UserId != mkU2 {
		t.Fatalf("first page: %+v", first)
	}
	second := marketingUsers(t, h, "limit=2&afterUserId="+first[1].UserId)
	if len(second) != 2 || second[0].UserId != mkU3 || second[1].UserId != mkU4 {
		t.Fatalf("second page: %+v", second)
	}
	if last := marketingUsers(t, h, "limit=2&afterUserId="+second[1].UserId); last == nil || len(last) != 0 {
		t.Fatalf("past the end must be [], got %#v", last)
	}
	// A cursor need not name an existing user.
	if got := marketingUsers(t, h, "limit=2&afterUserId=a1000000-0000-0000-0000-000000000000"); len(got) != 2 || got[0].UserId != mkU1 {
		t.Fatalf("cursor: %+v", got)
	}
}

func TestListMarketingUsersValidation(t *testing.T) {
	h := newMarketingAdminHandler(t)
	for _, q := range []string{
		"afterUserId=nope", "limit=0", "limit=501", "limit=x", "limit=-1",
	} {
		if rec := adminDo(t, h, http.MethodGet, "/admin/marketing-users?"+q, adminToken, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: status = %d, want 400", q, rec.Code)
		}
	}
	if got := marketingUsers(t, h, "limit=500"); len(got) != 4 {
		t.Errorf("limit=500: %d users", len(got))
	}
	if rec := adminDo(t, h, http.MethodGet, "/admin/marketing-users", "", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no bearer: status = %d, want 401", rec.Code)
	}
}

func TestListMarketingUsersEmpty(t *testing.T) {
	h := buildAdminHandler(t, dbtest.New(t))
	if got := marketingUsers(t, h, ""); got == nil || len(got) != 0 {
		t.Fatalf("no users must be [], got %#v", got)
	}
}

// users.last_active_at, the stamp the inactivity rule reads, wins over the
// session's last use; without it the session value is reported as before.
func TestListMarketingUsersPrefersLastActiveAt(t *testing.T) {
	db := dbtest.New(t)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: mkU1, Email: "a@example.test", Name: "Alex"})
	f.User(fixture.User{ID: mkU2, Email: "b@example.test", Name: "Blake"})
	f.User(fixture.User{ID: mkU3, Email: "c@example.test", Name: "Casey"})
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Raw.Exec(db.Rebind(q), args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, userID := range []string{mkU1, mkU2} {
		id := f.AccessToken(fixture.AccessToken{UserID: userID, Kind: "session", TokenHash: "h-" + userID})
		exec(`UPDATE access_tokens SET last_used_at = ? WHERE id = ?`, time.Date(2026, 11, 25, 18, 45, 10, 0, time.UTC), id)
	}
	exec(`UPDATE users SET last_active_at = NULL`)
	exec(`UPDATE users SET last_active_at = ? WHERE id IN (?, ?)`, time.Date(2026, 12, 2, 7, 0, 0, 0, time.UTC), mkU1, mkU3)

	got := marketingUsers(t, buildAdminHandler(t, db), "")
	want := map[string]string{mkU1: "2026-12-02 07:00:00", mkU2: "2026-11-25 18:45:10", mkU3: "2026-12-02 07:00:00"}
	if len(got) != len(want) {
		t.Fatalf("got %d users: %+v", len(got), got)
	}
	for _, u := range got {
		if u.LastActiveAt != want[u.UserId] {
			t.Errorf("%s: lastActiveAt = %q, want %q", u.UserId, u.LastActiveAt, want[u.UserId])
		}
	}
}
