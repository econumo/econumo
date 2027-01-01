package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

func captureOutput(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	prevOut, prevErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	var outBuf, errBuf bytes.Buffer
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(&outBuf, outR); done <- struct{}{} }()
	go func() { _, _ = io.Copy(&errBuf, errR); done <- struct{}{} }()
	defer func() {
		os.Stdout, os.Stderr = prevOut, prevErr
	}()
	fn()
	_ = outW.Close()
	_ = errW.Close()
	<-done
	<-done
	return outBuf.String(), errBuf.String()
}

func runApp(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	stdout, stderr = captureOutput(t, func() { code = Run(args) })
	return code, stdout, stderr
}

var (
	clientIDLine     = regexp.MustCompile(`(?m)^client_id: (\S+)$`)
	clientSecretLine = regexp.MustCompile(`(?m)^client_secret: (\S+)$`)
)

func clientID(t *testing.T, stdout string) string {
	t.Helper()
	m := clientIDLine.FindStringSubmatch(stdout)
	if m == nil {
		t.Fatalf("no client_id line in %q", stdout)
	}
	return m[1]
}

// appDB opens the CLI test database for seeding and inspection, with a busy
// timeout so it never races the container's own connection into SQLITE_BUSY.
func appDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	t.Setenv("SQLITE_BUSY_TIMEOUT", "5000")
	t.Setenv("ECONUMO_URL", "")
	be := sqlite.New()
	be.SetBusyTimeout(5000)
	db, err := be.Open(context.Background(), "sqlite://"+path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func countClients(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM oauth_clients`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func createCLIUser(t *testing.T, db *sql.DB, email string) string {
	t.Helper()
	if code, _, stderr := runApp(t, "user:create", "User", email, "secret-pw-1"); code != 0 {
		t.Fatalf("user:create %s = %d: %s", email, code, stderr)
	}
	var id string
	if err := db.QueryRow(`SELECT id FROM users WHERE email = ?`, email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

const (
	seedUserAppID = "019a0000-0000-7000-8000-0000000000aa"
	seedGrantA    = "019a0000-0000-7000-8000-0000000000a1"
	seedGrantB    = "019a0000-0000-7000-8000-0000000000b1"
)

// seedUserApp inserts a user app owned by owner with one live grant per user.
func seedUserApp(t *testing.T, db *sql.DB, owner string, secretHash any, users ...string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, owner_user_id, is_global)
		VALUES (?, 'Codex', '["http://127.0.0.1/cb","https://codex.example.test/cb"]', ?, '2026-11-01 10:00:00', ?, 0)`,
		seedUserAppID, secretHash, owner); err != nil {
		t.Fatal(err)
	}
	grantIDs := []string{seedGrantA, seedGrantB}
	for i, u := range users {
		if _, err := db.Exec(`INSERT INTO oauth_grants (id, user_id, client_id, refresh_token_hash, created_at, last_used_at, expires_at)
			VALUES (?, ?, ?, ?, '2026-11-02 10:00:00', ?, '2099-01-01 00:00:00')`,
			grantIDs[i], u, seedUserAppID, "refresh-"+grantIDs[i], "2026-11-0"+string(rune('3'+i))+" 10:00:00"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestParseAppArgs(t *testing.T) {
	pos, flags, err := parseAppArgs([]string{"Claude", "--public", "https://a/cb"}, []string{"public"}, []string{"redirect-uri"})
	if err != nil || !slices.Equal(pos, []string{"Claude", "https://a/cb"}) || len(flags["public"]) != 1 {
		t.Fatalf("bool flag between positionals: %v %v %v", pos, flags, err)
	}
	pos, flags, err = parseAppArgs([]string{"--redirect-uri=https://a", "--redirect-uri", "https://b", "id"}, nil, []string{"redirect-uri", "name"})
	if err != nil || !slices.Equal(pos, []string{"id"}) || !slices.Equal(flags["redirect-uri"], []string{"https://a", "https://b"}) {
		t.Fatalf("repeated value flag: %v %v %v", pos, flags, err)
	}
	if _, _, err := parseAppArgs([]string{"id", "--name"}, nil, []string{"name"}); err == nil {
		t.Fatal("a value flag without a value must be an error")
	}
	if _, _, err := parseAppArgs([]string{"--bogus"}, []string{"public"}, []string{"name"}); err == nil {
		t.Fatal("an unknown flag must be an error")
	}
	if _, _, err := parseAppArgs([]string{"id", "--name", "--public"}, []string{"public"}, []string{"name"}); err == nil {
		t.Fatal("a value flag must not take the next option as its value")
	}
	if _, _, err := parseAppArgs([]string{"--public=yes"}, []string{"public"}, nil); err == nil {
		t.Fatal("a bool flag with a value must be an error")
	}
}

func TestAppRegister(t *testing.T) {
	path := cliEnvDB(t)
	db := appDB(t, path)

	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	code, stdout, stderr := runApp(t, "app:register", "Claude", "https://claude.ai/api/mcp/auth_callback")
	if code != 0 {
		t.Fatalf("app:register = %d: %s", code, stderr)
	}
	id := clientID(t, stdout)
	m := clientSecretLine.FindStringSubmatch(stdout)
	if m == nil || len(m[1]) != 43 {
		t.Fatalf("no 43-char secret in %q", stdout)
	}
	secret := m[1]
	if !strings.Contains(stdout, `App "Claude" registered (global).`) || !strings.Contains(stdout, "The secret is shown only once.") {
		t.Fatalf("stdout: %q", stdout)
	}
	if !strings.Contains(stderr, "warning: the OAuth server is disabled (ECONUMO_URL is not an https origin (or an http loopback origin)); the app will work once it is enabled") {
		t.Fatalf("stderr lacks the disabled warning: %q", stderr)
	}
	var global bool
	var owner, hash sql.NullString
	if err := db.QueryRow(`SELECT is_global, owner_user_id, secret_hash FROM oauth_clients WHERE id = ?`, id).Scan(&global, &owner, &hash); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(secret))
	if !global || owner.Valid || hash.String != hex.EncodeToString(sum[:]) {
		t.Fatalf("row: global=%v owner=%v hash=%v", global, owner, hash)
	}
	if !strings.Contains(logs.String(), "app-register") || !strings.Contains(logs.String(), id) {
		t.Fatalf("no audit line: %s", logs.String())
	}
	if strings.Contains(logs.String(), secret) {
		t.Fatalf("the secret reached the log: %s", logs.String())
	}

	code, stdout, _ = runApp(t, "app:register", "--public", "Share", "https://share.example.test/cb")
	if code != 0 || !strings.Contains(stdout, "client_secret: none (public client, PKCE only)") {
		t.Fatalf("public: %d %q", code, stdout)
	}
	if err := db.QueryRow(`SELECT secret_hash FROM oauth_clients WHERE id = ?`, clientID(t, stdout)).Scan(&hash); err != nil || hash.Valid {
		t.Fatalf("public secret_hash: %v %v", hash, err)
	}

	before := countClients(t, db)
	for _, args := range [][]string{
		{"app:register", "NoURI"},
		{"app:register", "Plain", "http://example.com/cb"},
		{"app:register", strings.Repeat("a", 101), "https://a.example.test/cb"},
	} {
		if code, _, _ := runApp(t, args...); code != 1 {
			t.Errorf("%v = %d, want 1", args, code)
		}
	}
	if got := countClients(t, db); got != before {
		t.Fatalf("rejected registrations wrote rows: %d -> %d", before, got)
	}
}

func TestAppRegisterUnknownFlagWritesNothing(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	if code, _, stderr := runApp(t, "app:register", "X", "https://a.example.test/cb", "--bogus"); code != 1 || !strings.Contains(stderr, "--bogus") {
		t.Fatalf("unknown flag = %d %q", code, stderr)
	}
	if n := countClients(t, db); n != 0 {
		t.Fatalf("rows written: %d", n)
	}
}

func TestAppListAndShow(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	a := createCLIUser(t, db, "a@example.test")
	b := createCLIUser(t, db, "b@example.test")
	code, stdout, _ := runApp(t, "app:register", "Share", "https://share.example.test/cb")
	if code != 0 {
		t.Fatal("register")
	}
	global := clientID(t, stdout)
	seedUserApp(t, db, a, nil, a, b)
	if _, err := db.Exec(`UPDATE oauth_grants SET scope = 'read' WHERE id = ?`, seedGrantB); err != nil {
		t.Fatal(err)
	}

	code, stdout, _ = runApp(t, "app:list")
	if code != 0 {
		t.Fatalf("app:list = %d", code)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "ID") || !strings.Contains(lines[0], "LAST USED") || !strings.Contains(lines[0], "CONNECTIONS") {
		t.Fatalf("app:list: %q", stdout)
	}
	var offLine, userLine string
	for _, l := range lines[1:] {
		if strings.HasPrefix(l, global) {
			offLine = l
		}
		if strings.HasPrefix(l, seedUserAppID) {
			userLine = l
		}
	}
	offFields := strings.Fields(offLine)
	if len(offFields) < 3 || offFields[1] != "global" || !strings.Contains(offLine, "share.example.test") ||
		!strings.Contains(offLine, "never") || offFields[len(offFields)-1] != "0" {
		t.Fatalf("global row: %q", offLine)
	}
	if !strings.Contains(userLine, " user ") || !strings.Contains(userLine, a) || !strings.Contains(userLine, "127.0.0.1") ||
		!strings.HasSuffix(userLine, "2 (1 from other users)") || !strings.Contains(userLine, "2026-11-04 10:00:00") {
		t.Fatalf("user row: %q", userLine)
	}

	_, stdout, _ = runApp(t, "app:list", "--global")
	if !strings.Contains(stdout, global) || strings.Contains(stdout, seedUserAppID) {
		t.Fatalf("--global: %q", stdout)
	}
	_, stdout, _ = runApp(t, "app:list", "--user")
	if strings.Contains(stdout, global) || !strings.Contains(stdout, seedUserAppID) {
		t.Fatalf("--user: %q", stdout)
	}
	_, stdout, _ = runApp(t, "app:list", "--user", "--global")
	if !strings.Contains(stdout, global) || !strings.Contains(stdout, seedUserAppID) {
		t.Fatalf("both flags: %q", stdout)
	}

	code, stdout, _ = runApp(t, "app:show", seedUserAppID)
	if code != 0 {
		t.Fatalf("app:show = %d", code)
	}
	for _, want := range []string{"http://127.0.0.1/cb", "https://codex.example.test/cb", "public", "Connections: 2 (1 from other users)", a, b, "USER", "CONNECTED"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("app:show lacks %q:\n%s", want, stdout)
		}
	}
	scopes := map[string]string{}
	for _, l := range strings.Split(stdout, "\n") {
		if f := strings.Fields(l); len(f) >= 2 && (f[0] == "USER" || f[0] == a || f[0] == b) {
			scopes[f[0]] = f[1]
		}
	}
	if scopes["USER"] != "SCOPE" || scopes[a] != "mcp" || scopes[b] != "read" {
		t.Fatalf("app:show connection scopes = %v:\n%s", scopes, stdout)
	}
	code, stdout, _ = runApp(t, "app:show", " "+global+" ")
	if code != 0 || !strings.Contains(stdout, "confidential") || !strings.Contains(stdout, "global") || !strings.Contains(stdout, "never") {
		t.Fatalf("app:show global: %d %q", code, stdout)
	}
	if code, _, _ := runApp(t, "app:show", "019a0000-0000-7000-8000-00000000ffff"); code != 1 {
		t.Fatalf("unknown id = %d", code)
	}
	if code, _, stderr := runApp(t, "app:show", "nope"); code != 1 || !strings.Contains(stderr, `invalid app id "nope"`) {
		t.Fatalf("bad id = %d %q", code, stderr)
	}
}

func TestAppUpdateRefusals(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	a := createCLIUser(t, db, "a@example.test")
	seedUserApp(t, db, a, nil, a)
	_, stdout, _ := runApp(t, "app:register", "Share", "https://share.example.test/cb")
	global := clientID(t, stdout)

	row := func(id string) string {
		var name, uris string
		if err := db.QueryRow(`SELECT name, redirect_uris FROM oauth_clients WHERE id = ?`, id).Scan(&name, &uris); err != nil {
			t.Fatal(err)
		}
		return name + "|" + uris
	}
	offBefore, userBefore := row(global), row(seedUserAppID)
	if code, _, _ := runApp(t, "app:update", global); code != 1 {
		t.Fatalf("no options = %d", code)
	}
	if code, _, _ := runApp(t, "app:update", seedUserAppID, "--name", "Renamed"); code != 1 {
		t.Fatalf("user app = %d", code)
	}
	if row(global) != offBefore || row(seedUserAppID) != userBefore {
		t.Fatal("a refused update changed a row")
	}

	code, stdout, stderr := runApp(t, "app:update", "--redirect-uri=https://share.example.test/a", global, "--name", "Econumo Share", "--redirect-uri", "https://share.example.test/b")
	if code != 0 || !strings.Contains(stdout, "App "+global+" updated.") {
		t.Fatalf("update = %d %q %q", code, stdout, stderr)
	}
	if got := row(global); got != `Econumo Share|["https://share.example.test/a","https://share.example.test/b"]` {
		t.Fatalf("stored: %s", got)
	}
}

func TestAppMakeGlobalAndRotate(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	a := createCLIUser(t, db, "a@example.test")
	seedUserApp(t, db, a, "old-hash", a)

	if code, stdout, _ := runApp(t, "app:make-global", seedUserAppID); code != 0 || !strings.Contains(stdout, "App "+seedUserAppID+" is now global.") {
		t.Fatalf("make-global = %d %q", code, stdout)
	}
	var global bool
	var owner sql.NullString
	if err := db.QueryRow(`SELECT is_global, owner_user_id FROM oauth_clients WHERE id = ?`, seedUserAppID).Scan(&global, &owner); err != nil || !global || owner.Valid {
		t.Fatalf("after make-global: %v %v %v", global, owner, err)
	}
	if code, _, _ := runApp(t, "app:make-global", seedUserAppID); code != 1 {
		t.Fatalf("second make-global = %d", code)
	}

	code, stdout, _ := runApp(t, "app:rotate-secret", seedUserAppID)
	m := clientSecretLine.FindStringSubmatch(stdout)
	if code != 0 || m == nil || !strings.Contains(stdout, "The old secret no longer works.") {
		t.Fatalf("rotate = %d %q", code, stdout)
	}
	var hash string
	if err := db.QueryRow(`SELECT secret_hash FROM oauth_clients WHERE id = ?`, seedUserAppID).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(m[1]))
	if hash == "old-hash" || hash != hex.EncodeToString(sum[:]) {
		t.Fatalf("stored hash %q", hash)
	}

	_, stdout, _ = runApp(t, "app:register", "--public", "Share", "https://share.example.test/cb")
	if code, _, _ := runApp(t, "app:rotate-secret", clientID(t, stdout)); code != 1 {
		t.Fatalf("rotate on a public app = %d", code)
	}
}

func TestAppDisconnect(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	a := createCLIUser(t, db, "a@example.test")
	b := createCLIUser(t, db, "b@example.test")
	c := createCLIUser(t, db, "c@example.test")
	seedUserApp(t, db, a, nil, a, b)

	revoked := func(grant string) bool {
		var at sql.NullString
		if err := db.QueryRow(`SELECT revoked_at FROM oauth_grants WHERE id = ?`, grant).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at.Valid
	}
	if code, stdout, _ := runApp(t, "app:disconnect", seedUserAppID, "--user", a); code != 0 || !strings.Contains(stdout, "1 connection(s) revoked.") {
		t.Fatalf("--user a = %d %q", code, stdout)
	}
	if !revoked(seedGrantA) || revoked(seedGrantB) {
		t.Fatal("--user a must revoke only a's grant")
	}
	if code, stdout, _ := runApp(t, "app:disconnect", "--user="+c, seedUserAppID); code != 0 || !strings.Contains(stdout, "0 connection(s) revoked.") {
		t.Fatalf("--user c = %d %q", code, stdout)
	}
	if revoked(seedGrantB) {
		t.Fatal("--user c touched b's grant")
	}
	if code, stdout, _ := runApp(t, "app:disconnect", seedUserAppID); code != 0 || !strings.Contains(stdout, "1 connection(s) revoked.") {
		t.Fatalf("all = %d %q", code, stdout)
	}
	if !revoked(seedGrantB) {
		t.Fatal("b's grant not revoked")
	}
	if code, _, _ := runApp(t, "app:disconnect", "019a0000-0000-7000-8000-00000000ffff"); code != 1 {
		t.Fatalf("unknown app = %d", code)
	}
	if code, _, stderr := runApp(t, "app:disconnect", seedUserAppID, "--user", "x"); code != 1 || !strings.Contains(stderr, `invalid user id "x"`) {
		t.Fatalf("bad user id = %d %q", code, stderr)
	}
}

// TestAppDeleteKillsLiveTokensOnARunningServer deletes an app from the CLI
// while a server built over the same database file holds a live access token
// for it: the server reads tokens from the database per request, so the next
// /mcp call fails without any signal between the processes.
func TestAppDeleteKillsLiveTokensOnARunningServer(t *testing.T) {
	path := cliEnvDB(t)
	db := appDB(t, path)
	h := server.BuildAPI(config.Config{
		DatabaseDriver:    "sqlite",
		CurrencyBase:      "USD",
		AllowRegistration: true,
		RateLimitWindow:   15 * time.Minute,
		AppURL:            "https://econumo.example.test",
	}, db, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)})

	const callback = "https://share.example.test/cb"
	code, stdout, stderr := runApp(t, "app:register", "Share", callback, "--public")
	if code != 0 {
		t.Fatalf("app:register = %d %s", code, stderr)
	}
	id := clientID(t, stdout)

	do := func(method, target, token, contentType, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	jsonBody := func(v any) string { b, _ := json.Marshal(v); return string(b) }

	if status, out := do("POST", "/api/v1/user/register-user", "", "application/json",
		jsonBody(map[string]any{"email": "flow@example.test", "password": "flow-password-1", "name": "Flow"})); status != 200 {
		t.Fatalf("register-user: %d %v", status, out)
	}
	status, out := do("POST", "/api/v1/user/login-user", "", "application/json",
		jsonBody(map[string]any{"username": "flow@example.test", "password": "flow-password-1"}))
	session, _ := out["token"].(string)
	if status != 200 || session == "" {
		t.Fatalf("login-user: %d %v", status, out)
	}
	status, out = do("POST", "/api/v1/authserver/approve-authorization", session, "application/json", jsonBody(map[string]any{
		"clientId": id, "redirectUri": callback, "responseType": "code", "codeChallenge": "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
		"codeChallengeMethod": "S256", "resource": "https://econumo.example.test/mcp", "state": "st"}))
	data, _ := out["data"].(map[string]any)
	redirect, _ := data["redirectUrl"].(string)
	u, err := url.Parse(redirect)
	if status != 200 || err != nil || u.Query().Get("code") == "" {
		t.Fatalf("approve-authorization: %d %v", status, out)
	}
	status, tok := do("POST", "/oauth/token", "", "application/x-www-form-urlencoded", url.Values{
		"grant_type": {"authorization_code"}, "code": {u.Query().Get("code")}, "redirect_uri": {callback},
		"code_verifier": {"dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"}, "client_id": {id}}.Encode())
	access, _ := tok["access_token"].(string)
	if status != 200 || access == "" {
		t.Fatalf("token exchange: %d %v", status, tok)
	}
	const initBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	if status, out := do("POST", "/mcp", access, "application/json", initBody); status != http.StatusOK {
		t.Fatalf("mcp before delete: %d %v", status, out)
	}

	code, stdout, stderr = runApp(t, "app:delete", id)
	if code != 0 || !strings.Contains(stdout, "App "+id+" deleted (1 connection(s) revoked).") {
		t.Fatalf("app:delete = %d %q %q", code, stdout, stderr)
	}
	if status, out := do("POST", "/mcp", access, "application/json", initBody); status != http.StatusUnauthorized {
		t.Fatalf("mcp after delete: %d %v", status, out)
	}
	var clients, grants int
	if err := db.QueryRow(`SELECT COUNT(*) FROM oauth_clients WHERE id = ?`, id).Scan(&clients); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM oauth_grants WHERE client_id = ?`, id).Scan(&grants); err != nil {
		t.Fatal(err)
	}
	if clients != 0 || grants != 0 {
		t.Fatalf("rows left: clients=%d grants=%d", clients, grants)
	}
	if code, _, _ := runApp(t, "app:delete", id); code != 1 {
		t.Fatalf("second delete = %d", code)
	}
}

func TestAppConnections(t *testing.T) {
	owner, other := vo.NewId(), vo.NewId()
	grants := []model.OAuthGrant{{UserID: owner}, {UserID: other}}
	for _, tc := range []struct {
		name   string
		client model.OAuthClient
		want   string
	}{
		{"global", model.OAuthClient{IsGlobal: true}, "2"},
		{"unowned user app", model.OAuthClient{}, "2"},
		{"owned user app", model.OAuthClient{OwnerUserID: &owner}, "2 (1 from other users)"},
	} {
		if got := appConnections(model.OAuthApp{Client: tc.client, Grants: grants}); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := appConnections(model.OAuthApp{Client: model.OAuthClient{OwnerUserID: &owner}, Grants: grants[:1]}); got != "1" {
		t.Errorf("owner only: %q", got)
	}
}

func TestCLIReclaimAndDeactivateRevokeOAuthGrants(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	a := createCLIUser(t, db, "a@example.test")
	b := createCLIUser(t, db, "b@example.test")
	seedUserApp(t, db, a, nil, a, b)
	revoked := func(grant string) bool {
		t.Helper()
		var at sql.NullString
		if err := db.QueryRow(`SELECT revoked_at FROM oauth_grants WHERE id = ?`, grant).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at.Valid
	}

	if code, _, stderr := runApp(t, "user:change-password", "a@example.test", "new-pw-123456"); code != 0 {
		t.Fatalf("user:change-password = %d: %s", code, stderr)
	}
	if !revoked(seedGrantA) || revoked(seedGrantB) {
		t.Fatal("the reclaim must revoke the reclaimed user's grant only")
	}
	if code, _, stderr := runApp(t, "user:deactivate", "b@example.test"); code != 0 {
		t.Fatalf("user:deactivate = %d: %s", code, stderr)
	}
	if !revoked(seedGrantB) {
		t.Fatal("deactivate must revoke the user's grant")
	}
}

// serveManifest serves an app manifest on a loopback origin; the name it
// serves can be changed between requests.
func serveManifest(t *testing.T, name string) (origin string, setName func(string)) {
	t.Helper()
	var current atomic.Value
	current.Store(name)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != model.AppManifestPath {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":1,"name":"` + current.Load().(string) + `","permissions":["read","write","import"],"page":"/"}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func(n string) { current.Store(n) }
}

func TestAppRegisterWithAppURL(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	origin, _ := serveManifest(t, "Notes")
	code, stdout, stderr := runApp(t, "app:register", "Notes", "--app-url", origin)
	if code != 0 || !strings.Contains(stdout, "client_secret: none") {
		t.Fatalf("app:register = %d %q %q", code, stdout, stderr)
	}
	id := clientID(t, stdout)
	var uris string
	if err := db.QueryRow(`SELECT redirect_uris FROM oauth_clients WHERE id = ?`, id).Scan(&uris); err != nil || uris != `["`+origin+`"]` {
		t.Fatalf("redirect_uris %s %v", uris, err)
	}
	code, stdout, _ = runApp(t, "app:show", id)
	for _, want := range []string{"Embeddable: yes", "Origin: " + origin, "Permissions: read write import", "Manifest fetched: "} {
		if code != 0 || !strings.Contains(stdout, want) {
			t.Errorf("app:show lacks %q:\n%s", want, stdout)
		}
	}
}

func TestAppURLWarnsWhileAppsAreOff(t *testing.T) {
	appDB(t, cliEnvDB(t))
	origin, _ := serveManifest(t, "Notes")
	const warning = "embedded apps are off"
	t.Setenv("ECONUMO_APPS", "false")
	code, stdout, stderr := runApp(t, "app:register", "Notes", "--app-url", origin)
	if code != 0 || !strings.Contains(stderr, warning) {
		t.Fatalf("app:register = %d %q %q", code, stdout, stderr)
	}
	id := clientID(t, stdout)
	if code, _, stderr := runApp(t, "app:update", id, "--app-url", origin); code != 0 || !strings.Contains(stderr, warning) {
		t.Fatalf("app:update --app-url = %d %q", code, stderr)
	}
	if code, _, stderr := runApp(t, "app:register", "MCP", "https://claude.ai/cb"); code != 0 || strings.Contains(stderr, warning) {
		t.Fatalf("a client with no app URL: %d %q", code, stderr)
	}
	t.Setenv("ECONUMO_APPS", "true")
	if code, _, stderr := runApp(t, "app:update", id, "--app-url", origin); code != 0 || strings.Contains(stderr, warning) {
		t.Fatalf("apps on: %d %q", code, stderr)
	}
}

func TestAppUpdateRefreshAndNoAppURL(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	origin, setName := serveManifest(t, "Notes")
	_, stdout, _ := runApp(t, "app:register", "Notes", "--app-url", origin, "--confidential")
	id := clientID(t, stdout)
	if _, err := db.Exec(`UPDATE oauth_apps SET fetched_at = '2026-01-01 00:00:00' WHERE client_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	setName("Notes 2")

	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	if code, _, stderr := runApp(t, "app:update", id, "--refresh"); code != 0 {
		t.Fatalf("--refresh = %d %q", code, stderr)
	}
	var manifest string
	if err := db.QueryRow(`SELECT manifest FROM oauth_apps WHERE client_id = ?`, id).Scan(&manifest); err != nil || !strings.Contains(manifest, `"Notes 2"`) {
		t.Fatalf("manifest %s %v", manifest, err)
	}
	_, stdout, _ = runApp(t, "app:show", id)
	if !strings.Contains(stdout, "Manifest fetched: ") || strings.Contains(stdout, "2026-01-01 00:00:00") {
		t.Fatalf("fetched time not renewed:\n%s", stdout)
	}
	if !strings.Contains(logs.String(), "app-update") || !strings.Contains(logs.String(), "refresh=true") || strings.Contains(logs.String(), "127.0.0.1") {
		t.Fatalf("audit line: %s", logs.String())
	}

	code, stdout, stderr := runApp(t, "app:update", id, "--no-app-url")
	if code != 0 || !strings.Contains(stdout, "approvals and connections were revoked") {
		t.Fatalf("--no-app-url = %d %q %q", code, stdout, stderr)
	}
	_, stdout, _ = runApp(t, "app:show", id)
	if !strings.Contains(stdout, "Embeddable: no") {
		t.Fatalf("app:show:\n%s", stdout)
	}
	code, stdout, stderr = runApp(t, "app:update", id, "--no-app-url")
	if code != 0 || !strings.Contains(stdout, "has no app URL") || strings.Contains(stdout, "revoked") {
		t.Fatalf("second --no-app-url = %d %q %q", code, stdout, stderr)
	}
	if code, _, stderr := runApp(t, "app:update", id, "--refresh", "--no-app-url"); code != 1 || !strings.Contains(stderr, "app:update") {
		t.Fatalf("two app options = %d %q", code, stderr)
	}
}

func TestAppInstall(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	t.Setenv("ECONUMO_APPS", "true")
	origin, _ := serveManifest(t, "Notes")
	_, stdout, _ := runApp(t, "app:register", "Notes", "--app-url", origin)
	id := clientID(t, stdout)
	_, stdout, _ = runApp(t, "app:register", "Share", "https://share.example.test/cb")
	plain := clientID(t, stdout)
	first := createCLIUser(t, db, "first@example.test")
	createCLIUser(t, db, "second@example.test")

	if code, _, stderr := runApp(t, "app:install", id, "--notifications"); code == 0 || !strings.Contains(stderr, "does not ask to send notifications") {
		t.Fatalf("--notifications for a manifest that does not ask = %d %q", code, stderr)
	}
	if code, _, stderr := runApp(t, "app:install", plain); code == 0 || !strings.Contains(stderr, "no app URL") {
		t.Fatalf("a plain client = %d %q", code, stderr)
	}
	if code, _, stderr := runApp(t, "app:install", id, "--ai"); code == 0 || !strings.Contains(stderr, "--ai: the app's manifest does not ask to use AI") {
		t.Fatalf("--ai for a manifest that does not ask = %d %q", code, stderr)
	}
	if code, _, stderr := runApp(t, "app:install", id, "--off"); code != 1 || !strings.Contains(stderr, "off") {
		t.Fatalf("--off is gone = %d %q", code, stderr)
	}
	code, stdout, stderr := runApp(t, "app:install", id)
	if code != 0 || !strings.Contains(stdout, "Installed for 2 user(s): "+origin+", permissions read write import, granted read write import.") ||
		!strings.Contains(stdout, "users created later install it themselves") || strings.Contains(stderr, "embedded apps are off") {
		t.Fatalf("app:install = %d %q %q", code, stdout, stderr)
	}
	var state string
	var byOperator bool
	if err := db.QueryRow(`SELECT state, approved_by_operator FROM oauth_app_installs WHERE client_id = ? AND user_id = ?`, id, first).Scan(&state, &byOperator); err != nil ||
		state != "approved" || !byOperator {
		t.Fatalf("install row %q %v %v", state, byOperator, err)
	}
	var placed int
	if err := db.QueryRow(`SELECT COUNT(*) FROM app_placements p JOIN folders f ON f.id = p.folder_id AND f.user_id = p.user_id
		WHERE p.app_id = ? AND f.is_apps AND f.name = 'Apps'`, id).Scan(&placed); err != nil || placed != 2 {
		t.Fatalf("placed for %d users, want 2: %v", placed, err)
	}
	var at sql.NullString
	if err := db.QueryRow(`SELECT preinstalled_at FROM oauth_apps WHERE client_id = ?`, id).Scan(&at); err != nil || at.Valid {
		t.Fatalf("nothing standing is stored: %v %v", at, err)
	}
	if code, stdout, _ = runApp(t, "app:install", id); code != 0 || !strings.Contains(stdout, "Installed for 0 user(s)") {
		t.Fatalf("a re-run = %d %q", code, stdout)
	}
	createCLIUser(t, db, "third@example.test")
	if code, stdout, _ = runApp(t, "app:install", id); code != 0 || !strings.Contains(stdout, "Installed for 1 user(s)") {
		t.Fatalf("a re-run after a new user = %d %q", code, stdout)
	}
	_, stdout, _ = runApp(t, "app:list")
	if strings.Contains(stdout, "FOR EVERYONE") {
		t.Fatalf("app:list:\n%s", stdout)
	}
	if _, stdout, _ = runApp(t, "app:show", id); strings.Contains(stdout, "Installed for everyone") {
		t.Fatalf("app:show:\n%s", stdout)
	}

	t.Setenv("ECONUMO_APPS", "false")
	if code, _, stderr := runApp(t, "app:install", id); code != 0 || !strings.Contains(stderr, "embedded apps are off") {
		t.Fatalf("apps off = %d %q", code, stderr)
	}
}

func TestAppIssuers(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	t.Setenv("ECONUMO_APPS", "true")
	t.Setenv("ECONUMO_URL", "https://econumo.example.test")
	var issuers atomic.Value
	issuers.Store(`["https://other.example.test"]`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":1,"name":"Notes","permissions":["read"],"page":"/","issuers":` + issuers.Load().(string) + `}`))
	}))
	t.Cleanup(srv.Close)

	const refusal = "does not list this server among its issuers"
	before := countClients(t, db)
	if code, _, stderr := runApp(t, "app:register", "Notes", "--app-url", srv.URL); code == 0 || !strings.Contains(stderr, refusal) {
		t.Fatalf("app:register = %d %q", code, stderr)
	}
	if countClients(t, db) != before {
		t.Fatal("a refused register must store nothing")
	}

	issuers.Store(`["https://other.example.test","https://econumo.example.test"]`)
	code, stdout, stderr := runApp(t, "app:register", "Notes", "--app-url", srv.URL)
	if code != 0 {
		t.Fatalf("listed app:register = %d %q", code, stderr)
	}
	id := clientID(t, stdout)
	if _, stdout, _ = runApp(t, "app:show", id); !strings.Contains(stdout, "Issuers: https://other.example.test, https://econumo.example.test\n") {
		t.Fatalf("app:show:\n%s", stdout)
	}

	issuers.Store(`["https://other.example.test"]`)
	if code, _, stderr := runApp(t, "app:update", id, "--refresh"); code == 0 || !strings.Contains(stderr, "no longer lists this server") {
		t.Fatalf("--refresh dropping this server = %d %q", code, stderr)
	}
	var stored string
	if err := db.QueryRow(`SELECT issuers FROM oauth_apps WHERE client_id = ?`, id).Scan(&stored); err != nil || stored != "https://other.example.test" {
		t.Fatalf("the refresh must store the new copy: %q %v", stored, err)
	}
	if _, stdout, _ = runApp(t, "app:show", id); !strings.Contains(stdout, "(not this server: users cannot open it)") {
		t.Fatalf("app:show after refresh:\n%s", stdout)
	}
	if code, _, stderr := runApp(t, "app:install", id); code == 0 || !strings.Contains(stderr, refusal) {
		t.Fatalf("app:install = %d %q", code, stderr)
	}
}

func TestAppShowMCPAddress(t *testing.T) {
	appDB(t, cliEnvDB(t))
	t.Setenv("ECONUMO_APPS", "true")
	t.Setenv("ECONUMO_URL", "https://econumo.example.test")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":1,"name":"Notes","permissions":["read"],"page":"/","mcp":"/mcp"}`))
	}))
	t.Cleanup(srv.Close)

	_, stdout, _ := runApp(t, "app:register", "Notes", "--app-url", srv.URL, "--confidential")
	if _, stdout, _ = runApp(t, "app:show", clientID(t, stdout)); !strings.Contains(stdout, "MCP address: "+srv.URL+"/mcp\n") {
		t.Errorf("app:show:\n%s", stdout)
	}
	_, stdout, _ = runApp(t, "app:register", "Public notes", "--app-url", srv.URL)
	if _, stdout, _ = runApp(t, "app:show", clientID(t, stdout)); !strings.Contains(stdout, "MCP address: "+srv.URL+"/mcp\n") {
		t.Errorf("app:show of a public app:\n%s", stdout)
	}
}

func TestAppRegisterConfidentialNeedsAppURL(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	code, _, stderr := runApp(t, "app:register", "X", "https://a.example.test/cb", "--confidential")
	if code == 0 || !strings.Contains(stderr, "app:register") {
		t.Fatalf("--confidential without --app-url = %d %q", code, stderr)
	}
	if n := countClients(t, db); n != 0 {
		t.Fatalf("rows written: %d", n)
	}
}

func TestAppListShowsOriginColumns(t *testing.T) {
	appDB(t, cliEnvDB(t))
	origin, _ := serveManifest(t, "Notes")
	_, stdout, _ := runApp(t, "app:register", "Notes", "--app-url", origin)
	id := clientID(t, stdout)
	if code, _, _ := runApp(t, "app:register", "Share", "https://share.example.test/cb"); code != 0 {
		t.Fatal("register")
	}
	code, stdout, _ := runApp(t, "app:list")
	if code != 0 {
		t.Fatalf("app:list = %d", code)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	header := strings.Fields(lines[0])
	if !slices.Contains(header, "ORIGIN") || !slices.Contains(header, "PERMISSIONS") || !slices.Contains(header, "FETCHED") || header[len(header)-1] != "CONNECTIONS" {
		t.Fatalf("header: %q", lines[0])
	}
	for _, l := range lines[1:] {
		f := strings.Fields(l)
		if f[0] == id && (!strings.Contains(l, origin) || !strings.Contains(l, " read write import ") || f[len(f)-1] != "0") {
			t.Fatalf("embeddable row: %q", l)
		}
	}
}

func TestAppUpdateInvalidNameChangesNothing(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	origin, _ := serveManifest(t, "Notes")
	other, _ := serveManifest(t, "Other")
	_, stdout, _ := runApp(t, "app:register", "Notes", "--app-url", origin)
	id := clientID(t, stdout)
	row := func() string {
		var name, uris, appOrigin string
		if err := db.QueryRow(`SELECT name, redirect_uris, app_origin FROM oauth_clients WHERE id = ?`, id).Scan(&name, &uris, &appOrigin); err != nil {
			t.Fatal(err)
		}
		return name + "|" + uris + "|" + appOrigin
	}
	before := row()
	if code, _, _ := runApp(t, "app:update", id, "--app-url", other, "--name", strings.Repeat("a", 101)); code != 1 {
		t.Fatalf("invalid name = %d", code)
	}
	if code, _, _ := runApp(t, "app:update", id, "--app-url", other, "--redirect-uri", "http://example.com/cb"); code != 1 {
		t.Fatalf("invalid redirect URI = %d", code)
	}
	if got := row(); got != before {
		t.Fatalf("a refused update changed the row: %s -> %s", before, got)
	}
}

func TestAppUpdateRedirectURIKeepsAppOrigin(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	origin, _ := serveManifest(t, "Notes")
	_, stdout, _ := runApp(t, "app:register", "Notes", "--app-url", origin)
	id := clientID(t, stdout)
	if code, _, stderr := runApp(t, "app:update", id, "--redirect-uri", "https://notes.example.test/cb"); code != 0 {
		t.Fatalf("app:update = %d %q", code, stderr)
	}
	var uris string
	if err := db.QueryRow(`SELECT redirect_uris FROM oauth_clients WHERE id = ?`, id).Scan(&uris); err != nil || uris != `["https://notes.example.test/cb","`+origin+`"]` {
		t.Fatalf("redirect_uris %s %v", uris, err)
	}
}

// seedAppNotification gives user an approved install of client with one app
// notification and its pending delivery, and makes the database refuse to
// drop an install (or replace its approval) while app notifications of it
// remain: the cascade would delete them notifications first.
func seedAppNotification(t *testing.T, db *sql.DB, user, client, origin string) {
	t.Helper()
	approval, row := vo.NewId().String(), vo.NewId().String()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, requested_permissions, granted_permissions,
			approval_id, approved_at, created_at, updated_at, notify_send_since)
			VALUES (?, ?, 'approved', ?, 'import notifications read write', 'import notifications read write', ?, '2026-12-01 10:00:00', '2026-12-01 10:00:00', '2026-12-01 10:00:00', '2026-12-01 10:00:00')`,
			[]any{user, client, origin, approval}},
		{`INSERT INTO notifications (id, user_id, kind, state, client_id, approval_id, app_notification_id, app_text, expires_at,
			first_seen_at, activated_at, updated_at) VALUES (?, ?, 'app', 'active', ?, ?, 'k1', 'Hello', '2099-01-01 00:00:00',
			'2026-12-01 10:00:00', '2026-12-01 10:00:00', '2026-12-01 10:00:00')`, []any{row, user, client, approval}},
		{`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, next_attempt_at)
			VALUES (?, ?, 'telegram', 'pending', '2026-12-01 10:00:00')`, []any{row, vo.NewId().String()}},
		{`CREATE TRIGGER IF NOT EXISTS app_rows_first_on_delete BEFORE DELETE ON oauth_app_installs
			WHEN EXISTS (SELECT 1 FROM notifications WHERE kind = 'app' AND user_id = OLD.user_id AND client_id = OLD.client_id)
			BEGIN SELECT RAISE(ABORT, 'app notifications outlived their install'); END`, nil},
	} {
		if _, err := db.Exec(q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
}

func appRowsLeft(t *testing.T, db *sql.DB, user, client string) int {
	t.Helper()
	var rows, deliveries int
	if err := db.QueryRow(`SELECT COUNT(*) FROM notifications WHERE kind = 'app' AND user_id = ? AND client_id = ?`, user, client).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM notification_deliveries d WHERE NOT EXISTS (
		SELECT 1 FROM notifications n WHERE n.id = d.notification_id)`).Scan(&deliveries); err != nil {
		t.Fatal(err)
	}
	return rows + deliveries
}

// serveAccess serves an app manifest whose access (read, or read write
// import for write) can be changed between requests.
func serveAccess(t *testing.T) (origin string, setAccess func(string)) {
	t.Helper()
	var access atomic.Value
	access.Store("write")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != model.AppManifestPath {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		perms := `"read"`
		if access.Load().(string) == "write" {
			perms = `"read","write","import"`
		}
		_, _ = w.Write([]byte(`{"version":1,"name":"Alerts","permissions":[` + perms + `,"notifications"],"page":"/"}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func(a string) { access.Store(a) }
}

func TestAppCommands_RemoveNotifications(t *testing.T) {
	cases := map[string]func(t *testing.T, id, user string, setAccess func(string)) []string{
		"app:disconnect": func(_ *testing.T, id, user string, _ func(string)) []string {
			return []string{"app:disconnect", id, "--user", user}
		},
		"app:delete": func(_ *testing.T, id, _ string, _ func(string)) []string { return []string{"app:delete", id} },
		"app:update --no-app-url": func(_ *testing.T, id, _ string, _ func(string)) []string {
			return []string{"app:update", id, "--no-app-url"}
		},
		"app:update --refresh": func(_ *testing.T, id, _ string, setAccess func(string)) []string {
			setAccess("read")
			return []string{"app:update", id, "--refresh"}
		},
		"user:deactivate": func(_ *testing.T, _, _ string, _ func(string)) []string {
			return []string{"user:deactivate", "alerts@example.test"}
		},
		"user:change-password": func(_ *testing.T, _, _ string, _ func(string)) []string {
			return []string{"user:change-password", "alerts@example.test", "new-pw-123456"}
		},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			db := appDB(t, cliEnvDB(t))
			origin, setAccess := serveAccess(t)
			code, stdout, stderr := runApp(t, "app:register", "Alerts", "--app-url", origin)
			if code != 0 {
				t.Fatalf("app:register = %d %q", code, stderr)
			}
			id := clientID(t, stdout)
			user := createCLIUser(t, db, "alerts@example.test")
			seedAppNotification(t, db, user, id, origin)
			if code, stdout, stderr := runApp(t, args(t, id, user, setAccess)...); code != 0 {
				t.Fatalf("%s = %d %q %q", name, code, stdout, stderr)
			}
			if n := appRowsLeft(t, db, user, id); n != 0 {
				t.Fatalf("%d app notifications or orphan deliveries left", n)
			}
		})
	}
}

func TestAppInstall_InvalidStoredManifestAsksForARefresh(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	t.Setenv("ECONUMO_APPS", "true")
	origin, _ := serveManifest(t, "Notes")
	_, stdout, _ := runApp(t, "app:register", "Notes", "--app-url", origin)
	id := clientID(t, stdout)
	if _, err := db.Exec(`UPDATE oauth_apps SET manifest = '{"version":1,"name":"Notes","page":"/","permissions":["teleport"]}' WHERE client_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runApp(t, "app:install", id)
	if code == 0 || !strings.Contains(stderr, "app:update "+id+" --refresh") {
		t.Fatalf("app:install of an invalid stored manifest = %d %q", code, stderr)
	}
}

func TestAppInstall_Notifications(t *testing.T) {
	appDB(t, cliEnvDB(t))
	t.Setenv("ECONUMO_APPS", "true")
	origin, _ := serveAccess(t)
	_, stdout, _ := runApp(t, "app:register", "Alerts", "--app-url", origin)
	id := clientID(t, stdout)

	code, stdout, stderr := runApp(t, "app:install", id)
	if code != 0 || !strings.Contains(stdout, origin+", permissions read write import notifications, granted read write import.") ||
		!strings.Contains(stdout, "without --notifications it may not") {
		t.Fatalf("app:install = %d %q %q", code, stdout, stderr)
	}
	code, stdout, stderr = runApp(t, "app:install", id, "--notifications")
	if code != 0 || !strings.Contains(stdout, "permissions read write import notifications, granted read write import notifications.") ||
		strings.Contains(stdout, "without --notifications") {
		t.Fatalf("app:install --notifications = %d %q %q", code, stdout, stderr)
	}
	if code, _, stderr := runApp(t, "app:install", id, "--notifications", "--ai"); code == 0 || !strings.Contains(stderr, "--ai: the app's manifest does not ask to use AI") {
		t.Fatalf("--ai without ai in the manifest = %d %q", code, stderr)
	}
}

func serveAIManifest(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != model.AppManifestPath {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":1,"name":"Assistant","permissions":["read","ai"],"page":"/"}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestAppInstall_AI(t *testing.T) {
	appDB(t, cliEnvDB(t))
	t.Setenv("ECONUMO_APPS", "true")
	origin := serveAIManifest(t)
	_, stdout, _ := runApp(t, "app:register", "Assistant", "--app-url", origin)
	id := clientID(t, stdout)

	if code, _, stderr := runApp(t, "app:install", id, "--notifications", "--ai"); code == 0 || !strings.Contains(stderr, "--notifications: the app's manifest does not ask to send notifications") {
		t.Fatalf("--notifications without notifications in the manifest = %d %q", code, stderr)
	}
	code, stdout, stderr := runApp(t, "app:install", id)
	if code != 0 || !strings.Contains(stdout, "permissions read ai, granted read.") || !strings.Contains(stdout, "The app asks to use AI; without --ai it may not.") {
		t.Fatalf("app:install = %d %q %q", code, stdout, stderr)
	}
	code, stdout, stderr = runApp(t, "app:install", id, "--ai")
	if code != 0 || !strings.Contains(stdout, "permissions read ai, granted read ai.") || strings.Contains(stdout, "without --ai") {
		t.Fatalf("app:install --ai = %d %q %q", code, stdout, stderr)
	}
}

func TestInstallNotRequested_NamesTheFlag(t *testing.T) {
	for p, want := range map[model.Permission]string{
		model.PermissionAI:            "--ai: ",
		model.PermissionNotifications: "--notifications: ",
		model.Permission("future"):    "--future: ",
	} {
		if got := installNotRequested(p).Error(); !strings.HasPrefix(got, want) {
			t.Fatalf("%s: %q", p, got)
		}
	}
}

func TestMigrationMaterializeAppPreinstalls(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	t.Setenv("ECONUMO_APPS", "true")
	origin, _ := serveManifest(t, "Notes")
	_, stdout, _ := runApp(t, "app:register", "Notes", "--app-url", origin)
	id := clientID(t, stdout)
	user := createCLIUser(t, db, "user@example.test")
	if _, err := db.Exec(`UPDATE oauth_apps SET preinstall_origin = ?, preinstall_requested = 'import read write',
		preinstall_granted = 'import read write', preinstalled_at = '2026-12-10 00:00:00' WHERE client_id = ?`, origin, id); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if code, _, stderr := runApp(t, "migration:materialize-app-preinstalls"); code != 0 {
			t.Fatalf("migration = %d %q", code, stderr)
		}
	}
	var state string
	if err := db.QueryRow(`SELECT state FROM oauth_app_installs WHERE client_id = ? AND user_id = ? AND approved_by_operator = true`, id, user).Scan(&state); err != nil || state != "approved" {
		t.Fatalf("install %q %v", state, err)
	}
	var at sql.NullString
	if err := db.QueryRow(`SELECT preinstalled_at FROM oauth_apps WHERE client_id = ?`, id).Scan(&at); err != nil || at.Valid {
		t.Fatalf("the snapshot must be cleared: %v %v", at, err)
	}
}

func TestMigrationPlaceApps(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	t.Setenv("ECONUMO_APPS", "false")
	user, other := createCLIUser(t, db, "user@example.test"), createCLIUser(t, db, "other@example.test")
	folders := func(user string) []string {
		t.Helper()
		return queryStrings(t, db, `SELECT name FROM folders WHERE user_id = ? ORDER BY sort_key`, user)
	}
	before := folders(other)

	f := fixture.New(t, &dbtest.DB{Raw: db, Engine: sqlite.Name})
	app := func(name string, day int) string {
		id := f.At(time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC)).OAuthClient(fixture.OAuthClient{
			Name: name, RedirectURIs: []string{}, IsGlobal: true, AppOrigin: "https://" + name + ".example.test"})
		f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: user, ClientID: id, State: model.AppInstallConsentRequired})
		return id
	}
	a, b, c := app("a", 1), app("b", 2), app("c", 3)
	order := c + "," + a
	f.Option(user, model.OptionAppsOrder, &order)
	apps := func() []string {
		t.Helper()
		return queryStrings(t, db, `SELECT p.app_id FROM app_placements p JOIN folders f ON f.id = p.folder_id
			WHERE f.user_id = ? AND f.name = 'Apps' ORDER BY p.sort_key`, user)
	}

	place := func(want string) {
		t.Helper()
		if code, stdout, stderr := runApp(t, "migration:place-apps"); code != 0 || stdout != want {
			t.Fatalf("migration:place-apps = %d %q %q, want %q", code, stdout, stderr, want)
		}
	}
	place("placed 3 app(s) for users\n")
	if got, want := apps(), []string{c, a, b}; !slices.Equal(got, want) {
		t.Fatalf("apps %v, want %v", got, want)
	}
	if got := folders(other); !slices.Equal(got, before) {
		t.Fatalf("a user without apps has folders %v, had %v", got, before)
	}

	// The user moved b to the front since.
	first := queryStrings(t, db, `SELECT MIN(sort_key) FROM app_placements WHERE user_id = ?`, user)[0]
	front, err := sortkey.Between("", sortkey.Key(first))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE app_placements SET sort_key = ? WHERE app_id = ?`, string(front), b); err != nil {
		t.Fatal(err)
	}
	place("placed 0 app(s) for users\n")
	if got, want := apps(), []string{b, c, a}; !slices.Equal(got, want) {
		t.Fatalf("apps after a second run %v, want %v", got, want)
	}
}

// A stored key nothing can be placed after must not stop every boot.
func TestMigrationPlaceApps_SkipsAUserWithACorruptRow(t *testing.T) {
	db := appDB(t, cliEnvDB(t))
	corrupt, next := createCLIUser(t, db, "corrupt@example.test"), createCLIUser(t, db, "next@example.test")
	if corrupt > next {
		corrupt, next = next, corrupt
	}
	f := fixture.New(t, &dbtest.DB{Raw: db, Engine: sqlite.Name})
	app := func(name string) string {
		return f.OAuthClient(fixture.OAuthClient{Name: name, RedirectURIs: []string{}, IsGlobal: true, AppOrigin: "https://" + name + ".example.test"})
	}
	notes, gone := app("notes"), app("gone")
	for _, user := range []string{corrupt, next} {
		f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: user, ClientID: notes, State: model.AppInstallConsentRequired})
	}
	if _, err := db.Exec(`INSERT INTO app_placements (user_id, app_id, sort_key, created_at, updated_at)
		VALUES (?, ?, '~', '2026-12-01 00:00:00', '2026-12-01 00:00:00')`, corrupt, gone); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runApp(t, "migration:place-apps")
	if code != 0 || stdout != "placed 1 app(s) for users\n" {
		t.Fatalf("migration:place-apps = %d %q %q", code, stdout, stderr)
	}
	if got := queryStrings(t, db, `SELECT user_id FROM app_placements WHERE app_id = ?`, notes); !slices.Equal(got, []string{next}) {
		t.Fatalf("placed for %v, want %s only", got, next)
	}
	if got := queryStrings(t, db, `SELECT user_id FROM folders WHERE is_apps = TRUE`); !slices.Equal(got, []string{next}) {
		t.Fatalf("apps folders of %v, want the skipped user's rolled back", got)
	}
}

func queryStrings(t *testing.T, db *sql.DB, q string, args ...any) []string {
	t.Helper()
	rows, err := db.Query(q, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
