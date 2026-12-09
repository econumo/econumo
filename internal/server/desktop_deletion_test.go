package server_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

// keyedCall is an authenticated API call carrying a fresh Idempotency-Key,
// as the SPA sends on every POST.
func keyedCall(t *testing.T, ts *httptest.Server, method, path, bearer, body string) (int, []byte) {
	t.Helper()
	return callWithKey(t, ts, method, path, bearer, body, uuid.Must(uuid.NewV7()).String())
}

func callWithKey(t *testing.T, ts *httptest.Server, method, path, bearer, body, key string) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, ts.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	if method == http.MethodPost {
		req.Header.Set("Idempotency-Key", key)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, out
}

func createDesktopProfile(t *testing.T, ts *httptest.Server, body string) (token, id string) {
	t.Helper()
	status, raw := desktopCall(t, ts, http.MethodPost, "/api/v1/desktop/create-profile", testDesktopKey, "", body)
	if status != http.StatusOK {
		t.Fatalf("create-profile = %d %s", status, raw)
	}
	var created struct {
		Token string `json:"token"`
		User  struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}
	return created.Token, created.User.ID
}

func countRows(t *testing.T, db *dbtest.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.Raw.QueryRow(db.Rebind(query), args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func requestDesktopDeletion(t *testing.T, ts *httptest.Server, token, password string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"password": password})
	status, raw := keyedCall(t, ts, http.MethodPost, "/api/v1/user/request-user-deletion", token, string(body))
	if status != http.StatusOK {
		t.Fatalf("request-user-deletion = %d %s", status, raw)
	}
	var res struct {
		Data struct {
			Code string `json:"code"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Data.Code) != 6 {
		t.Fatalf("request-user-deletion = %s, want a six-digit code", raw)
	}
	return res.Data.Code
}

func TestDesktopDeletion_RequestAndScheduleWipeAtOnce(t *testing.T) {
	ts, db := desktopServerDB(t, true)
	aliceToken, alice := createDesktopProfile(t, ts, `{"name":"Alice","email":"alice@example.test","password":"alice-secret-1"}`)
	bobToken, bob := createDesktopProfile(t, ts, `{"name":"Bob","email":"bob@example.test"}`)

	f := fixture.New(t, db)
	aliceCash := f.Account(fixture.Account{UserID: alice, Name: "Alice cash"})
	bobCash := f.Account(fixture.Account{UserID: bob, Name: "Bob cash"})
	f.AccountAccess(aliceCash, bob, 1)
	f.AccountAccess(bobCash, alice, 1)
	f.Transaction(fixture.Transaction{UserID: alice, AccountID: aliceCash, Type: 1, Amount: "500"})
	bobOwn := f.Transaction(fixture.Transaction{UserID: bob, AccountID: bobCash, Type: 1, Amount: "70"})
	transfer := f.Transaction(fixture.Transaction{UserID: alice, AccountID: aliceCash, Type: 2, Amount: "100",
		AccountRecipientID: bobCash, AmountRecipient: "100", Description: "rent share"})

	code := requestDesktopDeletion(t, ts, aliceToken, "alice-secret-1")
	status, raw := keyedCall(t, ts, http.MethodPost, "/api/v1/user/schedule-user-deletion", aliceToken, `{"code":"`+code+`"}`)
	if status != http.StatusOK {
		t.Fatalf("schedule-user-deletion = %d %s", status, raw)
	}

	if n := countRows(t, db, `SELECT COUNT(*) FROM users WHERE id = ?`, alice); n != 0 {
		t.Fatal("Alice's user row survived")
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM accounts WHERE user_id = ?`, alice); n != 0 {
		t.Fatalf("Alice still owns %d accounts", n)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM transactions WHERE user_id = ? OR account_id = ?`, alice, aliceCash); n != 0 {
		t.Fatalf("%d of Alice's transactions survived", n)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM idempotency_keys WHERE user_id = ?`, alice); n != 0 {
		t.Fatalf("%d idempotency keys name Alice", n)
	}
	var events []string
	rows, err := db.Raw.Query(db.Rebind(`SELECT event, details FROM users_audit WHERE user_id = ? ORDER BY event DESC`), alice)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var event, details string
		if err := rows.Scan(&event, &details); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(details, `"reason":"self_initiated"`) {
			t.Errorf("audit %s details = %s, want reason self_initiated", event, details)
		}
		events = append(events, event)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	// Both rows can carry the same second, so they are compared as a set.
	if strings.Join(events, ",") != "deletion_marked,deleted" {
		t.Fatalf("audit events = %v, want deletion_marked and deleted", events)
	}

	status, raw = desktopCall(t, ts, http.MethodGet, "/api/v1/desktop/get-profile-list", testDesktopKey, "", "")
	if status != http.StatusOK || strings.Contains(string(raw), alice) || !strings.Contains(string(raw), bob) {
		t.Fatalf("get-profile-list = %d %s, want Bob only", status, raw)
	}
	if status, raw = keyedCall(t, ts, http.MethodGet, "/api/v1/user/get-user-data", aliceToken, ""); status != http.StatusUnauthorized {
		t.Fatalf("Alice's old token = %d %s, want 401", status, raw)
	}
	if status, raw = keyedCall(t, ts, http.MethodGet, "/api/v1/user/get-user-data", bobToken, ""); status != http.StatusOK {
		t.Fatalf("Bob's token = %d %s, want 200", status, raw)
	}

	if n := countRows(t, db, `SELECT COUNT(*) FROM transactions WHERE id IN (?, ?)`, bobOwn, transfer); n != 1 {
		t.Fatalf("Bob's own row and the transfer: %d rows, want Bob's own row only", n)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM transactions WHERE account_id = ? AND user_id = ? AND type = 1
		AND description = 'Original transaction deleted: rent share'`, bobCash, bob); n != 1 {
		t.Fatalf("income corrections on Bob's account = %d, want 1", n)
	}
}

func TestDesktopDeletion_PasswordlessProfile(t *testing.T) {
	ts, db := desktopServerDB(t, true)
	token, id := createDesktopProfile(t, ts, `{"name":"Carol","email":"carol@example.test"}`)
	code := requestDesktopDeletion(t, ts, token, "")
	if status, raw := keyedCall(t, ts, http.MethodPost, "/api/v1/user/schedule-user-deletion", token, `{"code":"`+code+`"}`); status != http.StatusOK {
		t.Fatalf("schedule-user-deletion = %d %s", status, raw)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM users WHERE id = ?`, id); n != 0 {
		t.Fatal("Carol's user row survived")
	}
}

func TestDesktopDeletion_RefusedForAPersonalToken(t *testing.T) {
	ts, db := desktopServerDB(t, true)
	session, id := createDesktopProfile(t, ts, `{"name":"Erin","email":"erin@example.test"}`)
	status, raw := keyedCall(t, ts, http.MethodPost, "/api/v1/user/create-personal-token", session, `{"name":"MCP","scope":"full","expiresAt":""}`)
	if status != http.StatusOK {
		t.Fatalf("create-personal-token = %d %s", status, raw)
	}
	var created struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.Data.Token == "" {
		t.Fatalf("create-personal-token = %s (%v)", raw, err)
	}

	status, raw = keyedCall(t, ts, http.MethodPost, "/api/v1/user/request-user-deletion", created.Data.Token, `{"password":""}`)
	if status != http.StatusForbidden || strings.Contains(string(raw), `"code":"`) {
		t.Fatalf("request-user-deletion with a personal token = %d %s, want 403 and no code", status, raw)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM users_deletion_requests WHERE user_id = ?`, id); n != 0 {
		t.Fatalf("a refused request stored %d rows", n)
	}
	requestDesktopDeletion(t, ts, session, "")
}

// The wipe runs in the request's first transaction, which also records its
// key: a refused schedule must leave the key unused, so the same key with the
// right code deletes (not a 409 replay), and the success leaves no key behind.
func TestDesktopDeletion_ARefusedScheduleReleasesItsKey(t *testing.T) {
	ts, db := desktopServerDB(t, true)
	token, id := createDesktopProfile(t, ts, `{"name":"Fay","email":"fay@example.test"}`)
	code := requestDesktopDeletion(t, ts, token, "")
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	key := uuid.Must(uuid.NewV7()).String()
	status, raw := callWithKey(t, ts, http.MethodPost, "/api/v1/user/schedule-user-deletion", token, `{"code":"`+wrong+`"}`, key)
	if status != http.StatusBadRequest {
		t.Fatalf("wrong code = %d %s, want 400", status, raw)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM idempotency_keys WHERE idempotency_key = ?`, key); n != 0 {
		t.Fatalf("a refused schedule kept its key (%d rows)", n)
	}
	status, raw = callWithKey(t, ts, http.MethodPost, "/api/v1/user/schedule-user-deletion", token, `{"code":"`+code+`"}`, key)
	if status != http.StatusOK {
		t.Fatalf("right code with the same key = %d %s, want 200", status, raw)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM users WHERE id = ?`, id); n != 0 {
		t.Fatal("the user row survived")
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM idempotency_keys WHERE user_id = ?`, id); n != 0 {
		t.Fatalf("%d idempotency keys name the wiped user", n)
	}
}

type slowWiper struct {
	appuser.DataWiper
	delay time.Duration
}

func (w slowWiper) Erase(ctx context.Context, userID vo.Id) error {
	time.Sleep(w.delay)
	return w.DataWiper.Erase(ctx, userID)
}

// A wipe that outlasts the server's write timeout still answers: the route
// extends its own write deadline to the page's five-minute wait.
func TestDesktopDeletion_SlowWipeOutlastsTheWriteTimeout(t *testing.T) {
	db := dbtest.NewSQLite(t)
	cfg := baseTestConfig(db.Engine)
	if err := config.ApplyDesktopMode(&cfg); err != nil {
		t.Fatal(err)
	}
	cfg.DesktopKey = testDesktopKey
	b, err := server.BuildWithServices(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)})
	if err != nil {
		t.Fatal(err)
	}
	b.Users.SetDataWiper(slowWiper{DataWiper: b.Wiper, delay: 400 * time.Millisecond})
	ts := httptest.NewUnstartedServer(b.API)
	ts.Config.WriteTimeout = 150 * time.Millisecond
	ts.Start()
	t.Cleanup(ts.Close)

	token, id := createDesktopProfile(t, ts, `{"name":"Gus","email":"gus@example.test"}`)
	code := requestDesktopDeletion(t, ts, token, "")
	status, raw := keyedCall(t, ts, http.MethodPost, "/api/v1/user/schedule-user-deletion", token, `{"code":"`+code+`"}`)
	if status != http.StatusOK {
		t.Fatalf("schedule-user-deletion = %d %s, want 200", status, raw)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM users WHERE id = ?`, id); n != 0 {
		t.Fatal("the user row survived")
	}
}
