package oauthhttp_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/authserver"
	"github.com/econumo/econumo/internal/authserver/oauthhttp"
	authrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
)

const formType = "application/x-www-form-urlencoded"

type setClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *setClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *setClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type deletionFixture struct {
	repo   *authrepo.Repo
	clock  *setClock
	h      http.Handler
	id     vo.Id
	client vo.Id
	user   vo.Id
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newDeletion(t *testing.T, appURL string, limiter *ratelimit.Limiter) *deletionFixture {
	t.Helper()
	db := dbtest.New(t)
	f := &deletionFixture{
		repo:  authrepo.NewRepo(db.Engine, db.TX),
		clock: &setClock{t: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)},
		id:    vo.NewId(), client: vo.NewId(), user: vo.NewId(),
	}
	svc := authserver.NewService(f.repo, &fakeCreds{}, db.TX, f.clock, nil, appURL)
	f.h = oauthhttp.Handler(svc, limiter)
	now := f.clock.Now()
	if err := f.repo.InsertDataDeletion(ctx, model.AppDataDeletion{
		ID: f.id, ClientID: f.client, UserID: f.user, Issuer: testURL,
		Origin: "https://checklists.example.test", URL: "https://checklists.example.test/econumo/delete",
		Reason: model.AppDataDeletionUninstalled, NextAttemptAt: now, ClaimedUntil: now, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *deletionFixture) claim(t *testing.T, token string) {
	t.Helper()
	now := f.clock.Now()
	if d, err := f.repo.ClaimDataDeletion(ctx, now, now.Add(2*time.Minute), hashToken(token)); err != nil || d == nil || d.ID != f.id {
		t.Fatalf("claim: %+v %v", d, err)
	}
}

func confirmReq(body string) *http.Request {
	req := httptest.NewRequest("POST", oauthhttp.AppDataDeletionPath, strings.NewReader(body))
	req.Header.Set("Content-Type", formType)
	return req.WithContext(reqctx.WithClientIP(req.Context(), "203.0.113.7"))
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAppDataDeletion_Confirms(t *testing.T) {
	f := newDeletion(t, testURL, nil)
	f.claim(t, "tok-1")
	form := url.Values{"token": {"tok-1"}, "client_id": {f.client.String()}}
	rec := serve(f.h, confirmReq(form.Encode()))
	want := `{"id":"` + f.id.String() + `","user_id":"` + f.user.String() +
		`","origin":"https://checklists.example.test","reason":"uninstalled","requested_at":"2026-12-21T10:00:00Z"}` + "\n"
	if rec.Code != 200 || rec.Body.String() != want {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Content-Type") != "application/json" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("headers %v", rec.Header())
	}
	if ok, err := f.repo.FinishDataDeletion(ctx, f.id, hashToken("tok-1")); err != nil || !ok {
		t.Fatalf("confirmed not set: %v %v", ok, err)
	}
	for _, m := range []string{"GET", "OPTIONS"} {
		if rec := do(f.h, m, oauthhttp.AppDataDeletionPath, "", nil); rec.Code != 405 {
			t.Fatalf("%s = %d", m, rec.Code)
		}
	}
}

func TestAppDataDeletion_Refusals(t *testing.T) {
	const invalid = `{"error":"invalid_request"}` + "\n"
	f := newDeletion(t, testURL, nil)
	f.claim(t, "tok-1")
	client := f.client.String()
	good := url.Values{"token": {"tok-1"}, "client_id": {client}}.Encode()

	basic := confirmReq(url.Values{"token": {"tok-1"}}.Encode())
	basic.SetBasicAuth(client, "secret")
	query := httptest.NewRequest("POST", oauthhttp.AppDataDeletionPath+"?"+good, strings.NewReader(""))
	query.Header.Set("Content-Type", formType)

	for name, req := range map[string]*http.Request{
		"wrong client":    confirmReq(url.Values{"token": {"tok-1"}, "client_id": {vo.NewId().String()}}.Encode()),
		"unknown token":   confirmReq(url.Values{"token": {"tok-2"}, "client_id": {client}}.Encode()),
		"malformed id":    confirmReq(url.Values{"token": {"tok-1"}, "client_id": {"not-an-id"}}.Encode()),
		"query only":      query,
		"malformed form":  confirmReq("token=%zz&client_id=" + client),
		"oversized body":  confirmReq(good + "&pad=" + strings.Repeat("a", 64<<10)),
		"basic auth only": basic,
		"empty":           confirmReq(""),
	} {
		if rec := serve(f.h, req); rec.Code != 400 || rec.Body.String() != invalid {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}

	f.clock.advance(2 * time.Minute)
	if rec := serve(f.h, confirmReq(good)); rec.Code != 400 || rec.Body.String() != invalid {
		t.Fatalf("after the lease: %d %s", rec.Code, rec.Body)
	}
}

func TestAppDataDeletion_OAuthOff(t *testing.T) {
	f := newDeletion(t, "", nil)
	f.claim(t, "tok-1")
	rec := serve(f.h, confirmReq(url.Values{"token": {"tok-1"}, "client_id": {f.client.String()}}.Encode()))
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), `"error":"invalid_request"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func deletionLimiter() *ratelimit.Limiter {
	return ratelimit.New(ratelimit.Config{Limits: map[string]int{oauthhttp.RateScopeAppDataDeletion: 60}, Window: time.Minute},
		&setClock{t: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)})
}

func TestAppDataDeletion_ConfirmationsAreNotThrottled(t *testing.T) {
	f := newDeletion(t, testURL, deletionLimiter())
	f.claim(t, "tok-1")
	body := url.Values{"token": {"tok-1"}, "client_id": {f.client.String()}}.Encode()
	for i := range 61 {
		if rec := serve(f.h, confirmReq(body)); rec.Code != 200 {
			t.Fatalf("call %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
}

func TestAppDataDeletion_Throttled(t *testing.T) {
	f := newDeletion(t, testURL, deletionLimiter())
	body := url.Values{"token": {"nope"}, "client_id": {f.client.String()}}.Encode()
	for i := range 60 {
		if rec := serve(f.h, confirmReq(body)); rec.Code != 400 {
			t.Fatalf("call %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	rec := serve(f.h, confirmReq(body))
	if rec.Code != 429 || rec.Body.String() != `{"error":"temporarily_unavailable"}`+"\n" || rec.Header().Get("Retry-After") != "60" {
		t.Fatalf("61st: %d %s %v", rec.Code, rec.Body, rec.Header())
	}
	other := confirmReq(body).WithContext(reqctx.WithClientIP(ctx, "198.51.100.9"))
	if rec := serve(f.h, other); rec.Code != 400 {
		t.Fatalf("another address: %d %s", rec.Code, rec.Body)
	}
}
