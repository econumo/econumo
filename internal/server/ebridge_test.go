package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

// bridgeHarness is Econumo as it runs, with a bridge in its table that
// answers over HTTP.
type bridgeHarness struct {
	t       *testing.T
	db      *dbtest.DB
	ts      *httptest.Server
	token   string
	account string
	user    string
	log     *lockedBuffer

	mu     sync.Mutex
	answer func(body map[string]any) (int, string)
}

func newBridgeHarness(t *testing.T, mutate func(*config.Config)) *bridgeHarness {
	t.Helper()
	h := &bridgeHarness{t: t, db: dbtest.New(t), token: "eco_ses_bridge-test-token", log: &lockedBuffer{}}
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(h.log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(before) })
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer leak-marker-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1/services" {
			_, _ = io.WriteString(w, `{"services":[{"id":"citybank","name":"City Bank","background":true}]}`)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		h.mu.Lock()
		answer := h.answer
		h.mu.Unlock()
		status, text := answer(body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, text)
	}))
	t.Cleanup(bridge.Close)

	f := fixture.New(t, h.db)
	h.user = f.User(fixture.User{})
	h.account = f.Account(fixture.Account{UserID: h.user, CurrencyID: "dffc2a06-6f29-4704-8575-31709adee926", Name: "Card"})
	exp := time.Now().UTC().Add(24 * time.Hour)
	f.AccessToken(fixture.AccessToken{UserID: h.user, Kind: "session", TokenHash: appuser.HashAccessToken(h.token), UserAgent: "bridge-test", ExpiresAt: &exp})
	at := time.Now().UTC()
	if _, err := h.db.Raw.Exec(h.db.Rebind(`INSERT INTO import_bridges (id, name, address, secret, answer_key_seen, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		"example", "Example", bridge.URL, "leak-marker-secret", false, at, at); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{DatabaseDriver: h.db.Engine, CurrencyBase: "USD", AppURL: "https://app.example.test", RateLimitWindow: 15 * time.Minute}
	if mutate != nil {
		mutate(&cfg)
	}
	h.ts = httptest.NewServer(server.BuildAPI(cfg, h.db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)}))
	t.Cleanup(h.ts.Close)
	return h
}

func (h *bridgeHarness) answers(status int, body string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.answer = func(map[string]any) (int, string) { return status, body }
}

func (h *bridgeHarness) post(route string, body map[string]any) (int, map[string]any, string) {
	h.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		h.t.Fatal(err)
	}
	return h.postRaw(route, raw)
}

func (h *bridgeHarness) postRaw(route string, raw []byte) (int, map[string]any, string) {
	h.t.Helper()
	req, err := http.NewRequest(http.MethodPost, h.ts.URL+"/api/v1/import/"+route, bytes.NewReader(raw))
	if err != nil {
		h.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("X-Timezone", "Europe/Kyiv")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	text, _ := io.ReadAll(resp.Body)
	var env struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(text, &env)
	return resp.StatusCode, env.Data, string(text)
}

// testPublicKey is the one of internal/imports/testdata/bridge_connection.json.
const testPublicKey = "Q9EuzzYPwOYlxz-xLwI955mh01xjIvrdTnF-w9rLMDg"

func (h *bridgeHarness) start() (source, connection string) {
	h.t.Helper()
	if status, _, text := h.post("set-credential-key", map[string]any{"wrappedDataKey": "v1:a:b", "kdf": "{}", "replaces": 0,
		"publicKey": testPublicKey, "privateKeyCiphertext": "v1:c:d"}); status != http.StatusOK {
		h.t.Fatalf("set-credential-key = %d %s", status, text)
	}
	status, data, text := h.post("start-bridge-connection", map[string]any{"provider": "ebridge:example:citybank"})
	if status != http.StatusOK {
		h.t.Fatalf("start-bridge-connection = %d %s", status, text)
	}
	return data["sourceId"].(string), data["connectionId"].(string)
}

const leakAccounts = `{"accounts":[{"id":"ACT-1","name":"Checking","currency":"USD","balance":"10.00","balance-date":1772000000,
	"transactions":[{"id":"T1","posted":%d,"amount":"-5.00","description":"Coffee"}]}],"connection":"leak-marker-conn-2","disconnect_ticket":"leak-marker-ticket"}`

// The markers go through every step a real sign-in takes, a failing one
// included, on the server as it runs and with the log at debug.
func TestBridge_SecretsAreNowhereAfterwards(t *testing.T) {
	h := newBridgeHarness(t, nil)
	source, connection := h.start()
	today := time.Now().UTC()
	base := func(over map[string]any) map[string]any {
		b := map[string]any{"sourceId": source, "connectionId": connection, "session": "leak-marker-session-0123456789", "interactive": true,
			"startDate": today.AddDate(0, 0, -20).Format("2006-01-02"), "endDate": today.Format("2006-01-02")}
		for k, v := range over {
			b[k] = v
		}
		return b
	}
	step := func(over map[string]any, wantStatus int, wantKind string) {
		t.Helper()
		status, data, text := h.post("call-bridge", base(over))
		kind, _ := data["kind"].(string)
		if status != wantStatus || kind != wantKind {
			t.Fatalf("call-bridge = %d %s, want %d %q", status, text, wantStatus, wantKind)
		}
	}
	balances := map[string]any{"balancesOnly": true}
	with := func(over map[string]any) map[string]any {
		out := map[string]any{"balancesOnly": true}
		for k, v := range over {
			out[k] = v
		}
		return out
	}
	h.answers(200, `{"ask":{"id":"q1","title":"leak-marker-title","text":"leak-marker-text","fields":[{"id":"password","type":"password","label":"leak-marker-label"}]},"connection":"leak-marker-conn-1"}`)
	step(balances, 200, "ask")
	h.answers(200, `{"ask":{"id":"q2","text":"leak-marker-text-2","fields":[{"id":"code","type":"code","label":"Code"}]}}`)
	step(with(map[string]any{"connection": "leak-marker-conn-1", "ask": "q1", "answers": map[string]string{"password": "leak-marker-pw"}}), 200, "ask")
	for _, broken := range []string{`leak-marker-body`, `{"ask":{"id":"leak marker id","text":"leak-marker-text-3"}}`, `{"accounts":[{"id":" leak-marker-account "}]}`} {
		h.answers(200, broken)
		step(map[string]any{"connection": "leak-marker-conn-1", "ask": "q2", "answers": map[string]string{"code": "leak-marker-code"}}, 200, "error")
	}
	h.answers(500, `leak-marker-body-2`)
	step(map[string]any{"ask": "q2", "answersSealed": "leak-marker-sealed-A"}, 200, "error")
	step(map[string]any{"ask": "leak marker ask", "answers": map[string]string{"leak marker field": "leak-marker-pw"}}, 400, "")
	if status, _, text := h.postRaw("call-bridge", []byte(`{"connection":leak-marker-conn-1}`)); status != 400 || strings.Contains(text, "leak-marker") {
		t.Fatalf("broken JSON = %d %s", status, text)
	}
	if status, _, _ := h.post("cancel-bridge-session", map[string]any{"sourceId": source, "connectionId": connection, "session": "leak-marker-session-0123456789"}); status != 200 {
		t.Fatalf("cancel = %d", status)
	}
	h.answers(200, fmt.Sprintf(leakAccounts, today.AddDate(0, 0, -3).Unix()))
	step(with(map[string]any{"connection": "leak-marker-conn-1", "ask": "q2", "answers": map[string]string{"code": "leak-marker-code"}}), 200, "accounts")
	if status, _, text := h.post("link-account", map[string]any{"sourceId": source, "externalAccountId": "ACT-1", "externalName": "Checking", "externalCurrency": "USD", "accountId": h.account}); status != 200 {
		t.Fatalf("link-account = %d %s", status, text)
	}
	status, data, text := h.post("call-bridge", base(map[string]any{"connection": "leak-marker-conn-2"}))
	run, _ := data["run"].(map[string]any)
	if status != 200 || run["importedCount"] != float64(1) || data["connection"] != "leak-marker-conn-2" {
		t.Fatalf("sync = %d %s", status, text)
	}

	req, err := http.NewRequest(http.MethodGet, h.ts.URL+"/api/v1/import/get-bridge-connection?sourceId="+source, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.Header.Get("Cache-Control") != "no-store" || !strings.Contains(string(stored), `"ciphertext":"v1.`) || strings.Contains(string(stored), "leak-marker") {
		t.Fatalf("get-bridge-connection = %s, %s", resp.Header.Get("Cache-Control"), stored)
	}

	log := h.log.String()
	if !strings.Contains(log, "call-bridge") {
		t.Fatal("the log caught nothing")
	}
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "leak-marker") || strings.Contains(line, "leak marker") {
			t.Errorf("logged: %s", line)
		}
	}
	for where, text := range dumpDatabase(t, h.db) {
		if strings.Contains(text, "leak-marker") || strings.Contains(text, "leak marker") {
			// The bridge sealed the ticket for itself; here it is only passed on.
			if where != "import_bridges" && (where != "import_bridge_tickets" || strings.Count(text, "leak-marker") != 1) {
				t.Errorf("stored in %s: %s", where, text)
			}
		}
	}
}

func dumpDatabase(t *testing.T, db *dbtest.DB) map[string]string {
	t.Helper()
	list := `SELECT name FROM sqlite_master WHERE type = 'table'`
	if db.Engine != "sqlite" {
		list = `SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema()`
	}
	column := func(query string) (out []string) {
		rows, err := db.Raw.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		return out
	}
	tables := column(list)
	if len(tables) < 20 {
		t.Fatalf("only %d tables found", len(tables))
	}
	dump := map[string]string{}
	for _, table := range tables {
		rows, err := db.Raw.Query(`SELECT * FROM "` + table + `"`)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		var b strings.Builder
		for rows.Next() {
			cells, into := make([]any, len(cols)), make([]any, len(cols))
			for i := range cells {
				into[i] = &cells[i]
			}
			if err := rows.Scan(into...); err != nil {
				t.Fatal(err)
			}
			for _, c := range cells {
				if raw, ok := c.([]byte); ok {
					c = string(raw)
				}
				fmt.Fprintf(&b, "%v\n", c)
			}
		}
		rows.Close()
		dump[table] = b.String()
	}
	if !strings.Contains(dump["import_bridges"], "leak-marker-secret") {
		t.Fatal("the dump does not find what is there")
	}
	return dump
}

func TestBridge_BodyAndCallLimits(t *testing.T) {
	h := newBridgeHarness(t, func(c *config.Config) { c.RateLimitBridgeStart, c.RateLimitBridgeAnswer = 2, 1 })
	h.answers(200, `{"ask":{"id":"q1","text":"Wait"}}`)
	source, connection := h.start()
	call := func(over map[string]any) int {
		t.Helper()
		b := map[string]any{"sourceId": source, "connectionId": connection, "session": "0123456789012345678901", "balancesOnly": true}
		for k, v := range over {
			b[k] = v
		}
		status, _, text := h.post("call-bridge", b)
		if status == http.StatusInternalServerError {
			t.Fatalf("call-bridge: %s", text)
		}
		return status
	}
	mib := strings.Repeat("x", 1<<20)
	if got := call(nil); got != 200 {
		t.Errorf("the first start = %d", got)
	}
	if got := call(map[string]any{"connection": mib, "ask": "q1", "answersSealed": strings.Repeat("eA", 1<<18)}); got != 200 {
		t.Errorf("1.5 MiB = %d", got)
	}
	if got := call(map[string]any{"connection": mib, "ask": "q1", "answersSealed": mib}); got != 400 {
		t.Errorf("over 2 MiB = %d", got)
	}
	if got := call(map[string]any{"ask": "q1", "answers": map[string]string{}}); got != http.StatusTooManyRequests {
		t.Errorf("the second answer = %d, want 429", got)
	}
	for i, want := range []int{200, http.StatusTooManyRequests} {
		if got := call(nil); got != want {
			t.Errorf("start %d = %d, want %d", i+2, got, want)
		}
	}
	if got := call(map[string]any{"ask": "q1"}); got != 200 {
		t.Errorf("asking \"what now?\" = %d", got)
	}
}
