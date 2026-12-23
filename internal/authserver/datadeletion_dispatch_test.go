package authserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	authrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/infra/safefetch"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

// syncClock is a fake clock the app's handler may read and move while the
// dispatcher waits for its answer.
type syncClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *syncClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *syncClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type taggedTransport struct {
	name string
	next http.RoundTripper
	used *[]string
	mu   *sync.Mutex
}

func (t taggedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.mu.Lock()
	*t.used = append(*t.used, t.name)
	t.mu.Unlock()
	return t.next.RoundTrip(r)
}

type dispatchFixture struct {
	s     *Service
	db    *dbtest.DB
	clock *syncClock
	srv   *httptest.Server
	d     *DataDeletionDispatcher
	user  vo.Id
	logs  *bytes.Buffer

	mu      sync.Mutex
	handler http.HandlerFunc
	used    []string
	hits    atomic.Int32
}

// newDispatch serves the app over TLS on loopback: the open client trusts
// its certificate, the guarded one too but refuses private addresses.
func newDispatch(t *testing.T, appURL string) *dispatchFixture {
	t.Helper()
	db := dbtest.New(t)
	clock := &syncClock{t: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)}
	f := &dispatchFixture{db: db, clock: clock, user: newUser(t, db, fixture.User{}), logs: &bytes.Buffer{}}
	f.s = NewService(authrepo.NewRepo(db.Engine, db.TX), &fakeCreds{}, db.TX, clock, nil, appURL)
	f.handler = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		f.mu.Lock()
		h := f.handler
		f.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(f.srv.Close)
	base := f.srv.Client().Transport
	open := &http.Client{Transport: taggedTransport{"open", base, &f.used, &f.mu}}
	guarded := &http.Client{Transport: taggedTransport{"guarded", safefetch.GuardTransport(base), &f.used, &f.mu}}
	f.d = NewDataDeletionDispatcher(f.s, open, guarded)
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return f
}

func (f *dispatchFixture) serve(h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.handler = h
}

func (f *dispatchFixture) clientsUsed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.used)
}

func (f *dispatchFixture) now() time.Time { return f.clock.Now() }

func (f *dispatchFixture) appClient(t *testing.T, global bool, origin string) vo.Id {
	t.Helper()
	id := vo.NewId()
	c := &model.OAuthClient{ID: id, Name: "Notes", RedirectURIs: []string{origin}, CreatedAt: f.now(), IsGlobal: global}
	if !global {
		c.OwnerUserID = &f.user
	}
	if err := f.s.repo.InsertClient(ctx, c); err != nil {
		t.Fatal(err)
	}
	f.setOrigin(t, id, origin)
	return id
}

func (f *dispatchFixture) setOrigin(t *testing.T, id vo.Id, origin string) {
	t.Helper()
	app := model.OAuthClientApp{Origin: origin, Manifest: deletingManifest("Notes"), FetchedAt: f.now()}
	if _, err := f.s.repo.SetClientApp(ctx, id, app, nil, false); err != nil {
		t.Fatal(err)
	}
}

// official is an operator's app served by the test server.
func (f *dispatchFixture) official(t *testing.T) vo.Id {
	t.Helper()
	return f.appClient(t, true, f.srv.URL)
}

func (f *dispatchFixture) insertRow(t *testing.T, client vo.Id, issuer string, created time.Time) vo.Id {
	t.Helper()
	id := vo.NewId()
	created = created.UTC().Truncate(time.Second)
	if err := f.s.repo.InsertDataDeletion(ctx, model.AppDataDeletion{
		ID: id, ClientID: client, UserID: f.user, Issuer: issuer, Origin: f.srv.URL, URL: f.srv.URL + deletePath,
		Reason: model.AppDataDeletionUninstalled, NextAttemptAt: created, ClaimedUntil: created, CreatedAt: created,
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

type rowState struct {
	found     bool
	tokenHash string
	attempts  int
}

func (f *dispatchFixture) row(t *testing.T, id vo.Id) rowState {
	t.Helper()
	var r rowState
	err := f.db.Raw.QueryRowContext(ctx, f.db.Rebind("SELECT token_hash, attempts FROM oauth_app_data_deletions WHERE id = ?"), id.String()).
		Scan(&r.tokenHash, &r.attempts)
	if err == nil {
		r.found = true
	} else if !strings.Contains(err.Error(), "no rows") {
		t.Fatal(err)
	}
	return r
}

type deletionBody struct {
	Token    string `json:"token"`
	ClientID string `json:"clientId"`
}

func readDeletionBody(t *testing.T, r *http.Request) deletionBody {
	t.Helper()
	var b deletionBody
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		t.Error(err)
	}
	return b
}

func (f *dispatchFixture) runAndExpectHits(t *testing.T, want int32) {
	t.Helper()
	f.d.RunOnce(ctx)
	if got := f.hits.Load(); got != want {
		t.Fatalf("hits = %d, want %d", got, want)
	}
}

func TestDispatch_ConfirmedAndAnswered2xxDeletesRow(t *testing.T) {
	f := newDispatch(t, testURL)
	client := f.official(t)
	id := f.insertRow(t, client, testURL, f.now())
	var mu sync.Mutex
	var got model.AppDataDeletionConfirmation
	f.serve(func(w http.ResponseWriter, r *http.Request) {
		b := readDeletionBody(t, r)
		c, err := f.s.ConfirmDataDeletion(r.Context(), b.Token, b.ClientID)
		if err != nil {
			t.Error(err)
		}
		mu.Lock()
		got = c
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	f.runAndExpectHits(t, 1)
	mu.Lock()
	defer mu.Unlock()
	if f.row(t, id).found {
		t.Fatal("row kept after a confirmed 2xx")
	}
	if got.ID != id.String() || got.UserID != f.user.String() || got.Origin != f.srv.URL ||
		got.Reason != model.AppDataDeletionUninstalled || !got.RequestedAt.Equal(f.now()) {
		t.Fatalf("%+v", got)
	}
	if !strings.Contains(f.logs.String(), "status=204") {
		t.Fatalf("logs: %s", f.logs)
	}
}

func TestDispatch_2xxWithoutConfirmRetries(t *testing.T) {
	f := newDispatch(t, testURL)
	id := f.insertRow(t, f.official(t), testURL, f.now())
	f.serve(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<!doctype html><title>app</title>")
	})
	f.runAndExpectHits(t, 1)
	r := f.row(t, id)
	if !r.found || r.attempts != 1 || r.tokenHash != "" {
		t.Fatalf("%+v", r)
	}
	f.clock.Advance(time.Minute)
	f.runAndExpectHits(t, 2)
}

func TestDispatch_5xxReschedulesWithBackoff(t *testing.T) {
	f := newDispatch(t, testURL)
	id := f.insertRow(t, f.official(t), testURL, f.now())
	f.runAndExpectHits(t, 1)
	f.clock.Advance(time.Minute - time.Second)
	f.runAndExpectHits(t, 1)
	f.clock.Advance(time.Second)
	f.runAndExpectHits(t, 2)
	f.clock.Advance(5*time.Minute - time.Second)
	f.runAndExpectHits(t, 2)
	f.clock.Advance(time.Second)
	f.runAndExpectHits(t, 3)
	if r := f.row(t, id); r.attempts != 3 || r.tokenHash != "" {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(f.logs.String(), "error=status") || !strings.Contains(f.logs.String(), "status=500") {
		t.Fatalf("logs: %s", f.logs)
	}
}

func TestDispatch_GivesUpAfter15(t *testing.T) {
	f := newDispatch(t, testURL)
	id := f.insertRow(t, f.official(t), testURL, f.now())
	for i := int32(1); i <= 15; i++ {
		f.runAndExpectHits(t, i)
		r := f.row(t, id)
		if i < 15 && (!r.found || r.attempts != int(i)) {
			t.Fatalf("after attempt %d: %+v", i, r)
		}
		f.clock.Advance(13 * time.Hour)
	}
	if f.row(t, id).found {
		t.Fatal("row kept after the 15th attempt")
	}
	f.runAndExpectHits(t, 15)
	if !strings.Contains(f.logs.String(), "given up") {
		t.Fatalf("logs: %s", f.logs)
	}
}

type failingRescheduleRepo struct {
	Repository
}

func (failingRescheduleRepo) RescheduleDataDeletion(context.Context, vo.Id, string, time.Time, time.Time) (bool, error) {
	return false, errors.New("boom")
}

func TestDispatch_LogsAFailedWriteAfterTheSend(t *testing.T) {
	f := newDispatch(t, testURL)
	id := f.insertRow(t, f.official(t), testURL, f.now())
	f.s.repo = failingRescheduleRepo{f.s.repo}
	f.runAndExpectHits(t, 1)
	logs := f.logs.String()
	if !strings.Contains(logs, "app data deletion reschedule failed") || !strings.Contains(logs, "deletion_id="+id.String()) ||
		!strings.Contains(logs, "err_type=") {
		t.Fatalf("logs: %s", logs)
	}
	if strings.Contains(logs, f.srv.URL) || strings.Contains(logs, f.user.String()) {
		t.Fatalf("the log names the address or the user: %s", logs)
	}
}

func TestDispatch_StaleLeaseCannotFinish(t *testing.T) {
	f := newDispatch(t, testURL)
	client := f.official(t)
	id := f.insertRow(t, client, testURL, f.now())
	newer := hashSecret("a newer attempt")
	f.serve(func(w http.ResponseWriter, r *http.Request) {
		b := readDeletionBody(t, r)
		if _, err := f.s.ConfirmDataDeletion(r.Context(), b.Token, b.ClientID); err != nil {
			t.Error(err)
		}
		// The lease runs out while the app works; another worker takes the row.
		f.clock.Advance(3 * time.Minute)
		now := f.now()
		if _, err := f.s.repo.ClaimDataDeletion(r.Context(), now, now.Add(2*time.Minute), newer); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	f.runAndExpectHits(t, 1)
	r := f.row(t, id)
	if !r.found || r.tokenHash != newer || r.attempts != 2 {
		t.Fatalf("the stale attempt changed the newer one: %+v", r)
	}
}

func TestDispatch_OAuthOffKeepsRows(t *testing.T) {
	f := newDispatch(t, "")
	client := f.official(t)
	ours := f.insertRow(t, client, testURL, f.now().Add(-29*24*time.Hour))
	other := f.insertRow(t, client, "https://other.example.test", f.now())
	f.runAndExpectHits(t, 0)
	if !f.row(t, ours).found || !f.row(t, other).found {
		t.Fatal("rows dropped while the OAuth server is off")
	}
}

func TestDispatch_PurgesAfter30Days(t *testing.T) {
	f := newDispatch(t, testURL)
	f.s.SetAppsEnabled(false)
	client := f.official(t)
	expired := f.insertRow(t, client, testURL, f.now().Add(-31*24*time.Hour))
	fresh := f.insertRow(t, client, testURL, f.now().Add(-29*24*time.Hour))
	other := f.insertRow(t, client, "https://other.example.test", f.now())
	f.runAndExpectHits(t, 0)
	if f.row(t, expired).found || f.row(t, other).found {
		t.Fatal("an expired or foreign-issuer row kept")
	}
	if !f.row(t, fresh).found {
		t.Fatal("a fresh row dropped")
	}
	if !strings.Contains(f.logs.String(), "level=WARN") {
		t.Fatalf("no warning for the purge: %s", f.logs)
	}
}

func TestDispatch_RedirectNotFollowed(t *testing.T) {
	f := newDispatch(t, testURL)
	id := f.insertRow(t, f.official(t), testURL, f.now())
	var target atomic.Int32
	f.serve(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/target" {
			target.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Confirmed first: only a 2xx may finish a confirmed attempt.
		b := readDeletionBody(t, r)
		if _, err := f.s.ConfirmDataDeletion(r.Context(), b.Token, b.ClientID); err != nil {
			t.Error(err)
		}
		http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
	})
	f.runAndExpectHits(t, 1)
	if target.Load() != 0 {
		t.Fatal("redirect followed")
	}
	if r := f.row(t, id); !r.found || r.attempts != 1 || r.tokenHash != "" {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(f.logs.String(), "status=307") || !strings.Contains(f.logs.String(), "error=status") {
		t.Fatalf("logs: %s", f.logs)
	}
}

func TestDispatch_UserAppUsesGuard(t *testing.T) {
	cases := []struct {
		name   string
		client func(t *testing.T, f *dispatchFixture) vo.Id
		open   bool
	}{
		{"official at its origin", func(t *testing.T, f *dispatchFixture) vo.Id { return f.official(t) }, true},
		{"official that moved", func(t *testing.T, f *dispatchFixture) vo.Id {
			id := f.official(t)
			f.setOrigin(t, id, "https://moved.example.test")
			return id
		}, false},
		{"user app", func(t *testing.T, f *dispatchFixture) vo.Id { return f.appClient(t, false, f.srv.URL) }, false},
		{"deleted client", func(*testing.T, *dispatchFixture) vo.Id { return vo.NewId() }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newDispatch(t, testURL)
			id := f.insertRow(t, tc.client(t, f), testURL, f.now())
			f.serve(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
			f.d.RunOnce(ctx)
			used := f.clientsUsed()
			if tc.open {
				if f.hits.Load() != 1 || !slices.Equal(used, []string{"open"}) {
					t.Fatalf("hits %d, used %v", f.hits.Load(), used)
				}
				return
			}
			if f.hits.Load() != 0 || !slices.Equal(used, []string{"guarded"}) {
				t.Fatalf("hits %d, used %v", f.hits.Load(), used)
			}
			if r := f.row(t, id); !r.found || r.attempts != 1 {
				t.Fatalf("%+v", r)
			}
			if !strings.Contains(f.logs.String(), "error=blocked_address") {
				t.Fatalf("logs: %s", f.logs)
			}
		})
	}
}

// The production clients: plain http and a loopback address reach a user's
// app only while ECONUMO_APPS_ALLOW_HTTP is on.
func TestDispatch_PlainHTTPOnlyWithAllowance(t *testing.T) {
	for _, allow := range []bool{false, true} {
		f := newDispatch(t, testURL)
		f.s.SetAppsAllowHTTP(allow)
		d := NewDataDeletionDispatcher(f.s, nil, nil)
		var plain atomic.Int32
		app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			plain.Add(1)
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(app.Close)
		user := f.appClient(t, false, app.URL)
		now := f.now()
		if err := f.s.repo.InsertDataDeletion(ctx, model.AppDataDeletion{
			ID: vo.NewId(), ClientID: user, UserID: f.user, Issuer: testURL, Origin: app.URL, URL: app.URL + deletePath,
			Reason: model.AppDataDeletionUninstalled, NextAttemptAt: now, ClaimedUntil: now, CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		d.RunOnce(ctx)
		if allow && plain.Load() != 1 {
			t.Fatalf("allowed: %d requests", plain.Load())
		}
		if !allow && (plain.Load() != 0 || !strings.Contains(f.logs.String(), "error=blocked_address")) {
			t.Fatalf("sent without the allowance: %d %s", plain.Load(), f.logs)
		}
	}
}

// The production guard refuses a loopback https address of a user's app.
func TestDispatch_ProductionGuardRefusesLoopback(t *testing.T) {
	f := newDispatch(t, testURL)
	d := NewDataDeletionDispatcher(f.s, nil, nil)
	f.insertRow(t, f.appClient(t, false, f.srv.URL), testURL, f.now())
	d.RunOnce(ctx)
	if f.hits.Load() != 0 || !strings.Contains(f.logs.String(), "error=blocked_address") {
		t.Fatalf("hits %d, logs %s", f.hits.Load(), f.logs)
	}
}

func TestDispatch_BodyShape(t *testing.T) {
	f := newDispatch(t, testURL)
	client := f.official(t)
	f.insertRow(t, client, testURL, f.now())
	var raw []byte
	var header http.Header
	var method, path string
	var mu sync.Mutex
	f.serve(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		raw, _ = io.ReadAll(r.Body)
		header, method, path = r.Header.Clone(), r.Method, r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	})
	f.runAndExpectHits(t, 1)
	mu.Lock()
	defer mu.Unlock()
	if method != http.MethodPost || path != deletePath || header.Get("Content-Type") != "application/json" {
		t.Fatalf("%s %s %v", method, path, header)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(body))
	for k := range body {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"clientId", "econumo", "issuer", "token", "type"}) {
		t.Fatalf("keys %v", keys)
	}
	if body["econumo"] != float64(1) || body["type"] != "delete-user-data" || body["issuer"] != testURL || body["clientId"] != client.String() {
		t.Fatalf("%s", raw)
	}
	token, _ := body["token"].(string)
	if b, err := base64.RawURLEncoding.DecodeString(token); err != nil || len(token) != 43 || len(b) != 32 {
		t.Fatalf("token %q", token)
	}
	if bytes.Contains(raw, []byte(f.user.String())) {
		t.Fatal("the body names the user")
	}
	logs := f.logs.String()
	if strings.Contains(logs, token) || strings.Contains(logs, f.srv.URL) || strings.Contains(logs, f.user.String()) {
		t.Fatalf("logs leak: %s", logs)
	}
}

func TestDispatch_SendsConcurrentlyWithoutDoubleClaim(t *testing.T) {
	f := newDispatch(t, testURL)
	client := f.official(t)
	var ids []vo.Id
	for range 6 {
		ids = append(ids, f.insertRow(t, client, testURL, f.now()))
	}
	var inFlight, most atomic.Int32
	full := make(chan struct{})
	var once sync.Once
	f.serve(func(w http.ResponseWriter, _ *http.Request) {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		if n == dataDeletionWorkers {
			once.Do(func() { close(full) })
		}
		select {
		case <-full:
		case <-time.After(5 * time.Second):
		}
		w.WriteHeader(http.StatusInternalServerError)
	})
	f.runAndExpectHits(t, 6)
	if got := most.Load(); got != dataDeletionWorkers {
		t.Fatalf("at most %d sends in flight, want %d", got, dataDeletionWorkers)
	}
	for _, id := range ids {
		if r := f.row(t, id); !r.found || r.attempts != 1 || r.tokenHash != "" {
			t.Fatalf("row %s: %+v, want one finished attempt", id, r)
		}
	}
}

func TestDispatch_DrainsABurstLargerThanOnePass(t *testing.T) {
	f := newDispatch(t, testURL)
	client := f.official(t)
	for range dataDeletionBatch + 2 {
		f.insertRow(t, client, testURL, f.now())
	}
	f.runAndExpectHits(t, dataDeletionBatch+2)
}

func TestDispatch_StartPollingPurgesWithOAuthOff(t *testing.T) {
	f := newDispatch(t, "")
	client := f.official(t)
	expired := f.insertRow(t, client, testURL, f.now().Add(-31*24*time.Hour))
	fresh := f.insertRow(t, client, testURL, f.now())
	runCtx, cancel := context.WithCancel(ctx)
	done := f.d.StartPolling(runCtx)
	deadline := time.Now().Add(10 * time.Second)
	for f.row(t, expired).found {
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("expired row never purged")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if !f.row(t, fresh).found {
		t.Fatal("fresh row dropped")
	}
}

func TestDispatch_WakeSendsAtOnce(t *testing.T) {
	f := newDispatch(t, testURL)
	f.d.every = time.Hour
	f.serve(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	runCtx, cancel := context.WithCancel(ctx)
	done := f.d.StartPolling(runCtx)
	defer func() { cancel(); <-done }()
	time.Sleep(50 * time.Millisecond)
	f.insertRow(t, f.official(t), testURL, f.now())
	f.s.WakeDataDeletions()
	deadline := time.Now().Add(10 * time.Second)
	for f.hits.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("a wake sent nothing")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// claimFor claims the next due row with token, as an attempt in flight.
func claimFor(t *testing.T, f *dispatchFixture, token string) *model.AppDataDeletion {
	t.Helper()
	now := f.now()
	d, err := f.s.repo.ClaimDataDeletion(ctx, now, now.Add(2*time.Minute), hashSecret(token))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestConfirm_ReturnsRowOriginAfterClientGoneOrMoved(t *testing.T) {
	f := newDispatch(t, testURL)
	moved := f.official(t)
	f.insertRow(t, moved, testURL, f.now())
	claimFor(t, f, "token-moved")
	f.setOrigin(t, moved, "https://moved.example.test")
	c, err := f.s.ConfirmDataDeletion(ctx, "token-moved", moved.String())
	if err != nil || c.Origin != f.srv.URL {
		t.Fatalf("%+v %v", c, err)
	}

	gone := vo.NewId()
	f.insertRow(t, gone, testURL, f.now())
	claimFor(t, f, "token-gone")
	c, err = f.s.ConfirmDataDeletion(ctx, "token-gone", gone.String())
	if err != nil || c.Origin != f.srv.URL {
		t.Fatalf("%+v %v", c, err)
	}

	relay := f.appClient(t, false, "https://relay.example.test")
	for _, tc := range []struct{ token, client string }{
		{"token-gone", relay.String()},
		{"token-gone", "not-an-id"},
		{"unknown", gone.String()},
		{"", gone.String()},
	} {
		if _, err := f.s.ConfirmDataDeletion(ctx, tc.token, tc.client); !errors.Is(err, ErrDataDeletionInvalid) {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
}

func TestConfirm_RefusedAfterLease(t *testing.T) {
	f := newDispatch(t, testURL)
	client := f.official(t)
	f.insertRow(t, client, testURL, f.now())
	claimFor(t, f, "late")
	f.clock.Advance(2 * time.Minute)
	if _, err := f.s.ConfirmDataDeletion(ctx, "late", client.String()); !errors.Is(err, ErrDataDeletionInvalid) {
		t.Fatalf("%v", err)
	}
}

func TestConfirm_WorksWithAppsOff(t *testing.T) {
	f := newDispatch(t, testURL)
	f.s.SetAppsEnabled(false)
	client := f.official(t)
	f.insertRow(t, client, testURL, f.now())
	claimFor(t, f, "apps-off")
	if c, err := f.s.ConfirmDataDeletion(ctx, "apps-off", client.String()); err != nil || c.Origin != f.srv.URL {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestConfirm_OAuthOff(t *testing.T) {
	f := newDispatch(t, "")
	var oe *OAuthError
	if _, err := f.s.ConfirmDataDeletion(ctx, "any", vo.NewId().String()); !errors.As(err, &oe) || oe.Status != http.StatusNotFound {
		t.Fatalf("%v", err)
	}
}
