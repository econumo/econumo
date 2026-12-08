package api_test

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	_ "modernc.org/sqlite"

	appaccount "github.com/econumo/econumo/internal/account"
	handleraccount "github.com/econumo/econumo/internal/account/api"
	accountrepo "github.com/econumo/econumo/internal/account/repo"
	"github.com/econumo/econumo/internal/config"
	connectionrepo "github.com/econumo/econumo/internal/connection/repo"
	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	"github.com/econumo/econumo/internal/infra/clock"
	operationrepo "github.com/econumo/econumo/internal/infra/operation"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/test/authstub"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	userrepo "github.com/econumo/econumo/internal/user/repo"
	"github.com/econumo/econumo/internal/web/router"
)

const (
	testDataSalt = "0123456789abcdef"

	seedUserID  = "11111111-1111-1111-1111-111111111111"
	otherUserID = "22222222-2222-2222-2222-222222222222"
	seedEmail   = "user@example.test"
	seedName    = "Seed User"
	seedSalt    = "0000000000000000000000000000000000000001"
	seedAvatar  = "https://avatar.test/x"

	// USD is seeded by the baseline migration (dffc2a06-...).
	usdID = "dffc2a06-6f29-4704-8575-31709adee926"

	seedFolderID = "ffffffff-0000-0000-0000-00000000f01d"
)

type harness struct {
	srv *httptest.Server
	db  *sql.DB
	f   *fixture.Builder
	svc *appaccount.Service
}

func newHarness(t *testing.T) *harness {
	return newHarnessWithClock(t, clock.New())
}

// newHarnessWithClock injects the account-service clock so tests can fix "now"
// (the balance day boundary depends on it).
func newHarnessWithClock(t *testing.T, clk port.Clock) *harness {
	t.Helper()
	return newHarnessWithRepo(t, clk, nil)
}

// newHarnessWithRepo lets a test wrap the account repository the service uses.
func newHarnessWithRepo(t *testing.T, clk port.Clock, wrap func(appaccount.Repository) appaccount.Repository) *harness {
	t.Helper()

	tdb := dbtest.NewSQLite(t)
	db := tdb.Raw

	f := fixture.New(t, tdb).WithCrypto(testDataSalt)
	seedUsers(t, f)
	f.Folder(fixture.Folder{ID: seedFolderID, UserID: seedUserID, Name: "Main", Position: 0})

	txm := tdb.TX
	var repo appaccount.Repository = accountrepo.NewRepo("sqlite", txm)
	if wrap != nil {
		repo = wrap(repo)
	}
	folderRepo := accountrepo.NewFolderRepo("sqlite", txm)
	curLookup := currencyrepo.New("sqlite", txm)
	accCur := server.NewAccountCurrencyLookup(curLookup)
	accUser := server.NewUserOwnerLookup(userrepo.NewRepo("sqlite", txm))
	opGuard := operationrepo.NewGuard("sqlite", txm)

	cfg := config.Config{CORSAllowedOrigins: []string{"*"}}
	accessRepo := accountrepo.NewAccessRepo("sqlite", txm)
	connections := connectionrepo.NewAccountAccessResolver(connectionrepo.NewRepo("sqlite", txm))
	svc := appaccount.NewService(repo, folderRepo, accessRepo, accCur, accUser, connections, txm, opGuard, clk)
	handlers := handleraccount.NewHandlers(svc)

	h := router.New(router.Deps{
		Cfg:         cfg,
		DB:          nil,
		RegisterAPI: handleraccount.RegisterAPI(handlers, authstub.Authenticator{}),
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	return &harness{srv: srv, db: db, f: f, svc: svc}
}

func seedUsers(t *testing.T, f *fixture.Builder) {
	t.Helper()
	for _, u := range []struct{ id, email string }{
		{seedUserID, seedEmail},
		{otherUserID, "other@example.test"},
	} {
		f.User(fixture.User{ID: u.id, Email: u.email, Name: seedName, Avatar: seedAvatar, Password: "pw", Salt: seedSalt})
	}
	// Sharing an account requires a connection between the two users.
	f.Connect(seedUserID, otherUserID)
}

func (h *harness) token(t *testing.T) string {
	t.Helper()
	// authstub: the bearer token IS the user id string.
	return seedUserID
}

func (h *harness) do(t *testing.T, method, path, token string, body any) (int, envelope) {
	return h.doH(t, method, path, token, body, nil)
}

// doH is do with optional extra request headers (e.g. X-Timezone).
func (h *harness) doH(t *testing.T, method, path, token string, body any, headers map[string]string) (int, envelope) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, h.srv.URL+path, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := h.srv.Client().Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var env envelope
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("decode envelope (status %d): %v\nbody: %s", resp.StatusCode, err, raw)
		}
	}
	env.raw = raw
	return resp.StatusCode, env
}

type envelope struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Code    int             `json:"code"`
	Data    json.RawMessage `json:"data"`
	Errors  json.RawMessage `json:"errors"`
	raw     []byte
}

type accountItem struct {
	ID                   string `json:"id"`
	TransactionsRevision *int64 `json:"transactionsRevision"`
	Owner                struct {
		ID     string `json:"id"`
		Avatar string `json:"avatar"`
		Name   string `json:"name"`
	} `json:"owner"`
	FolderID *string `json:"folderId"`
	Name     string  `json:"name"`
	Position int     `json:"position"`
	Currency struct {
		ID             string `json:"id"`
		Code           string `json:"code"`
		Name           string `json:"name"`
		Symbol         string `json:"symbol"`
		FractionDigits int    `json:"fractionDigits"`
	} `json:"currency"`
	Balance       string  `json:"balance"`
	Type          int     `json:"type"`
	Kind          *string `json:"kind"`
	NegativeLimit *string `json:"negativeLimit"`
	Icon          string  `json:"icon"`
	SharedAccess  []any   `json:"sharedAccess"`
}

type folderItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Position  int    `json:"position"`
	IsVisible int    `json:"isVisible"`
}

func mustUnmarshal[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("unmarshal %T: %v\nraw: %s", v, err, raw)
	}
	return v
}

func mustDecode(t *testing.T, raw json.RawMessage, v any) {
	t.Helper()
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("decode %T: %v\nraw: %s", v, err, raw)
	}
}

// seedAccount inserts an account row directly (bypassing the API) for ownership
// tests: kind none, USD, not deleted.
func (h *harness) seedAccount(t *testing.T, id, ownerID, name string) {
	t.Helper()
	h.f.Account(fixture.Account{ID: id, UserID: ownerID, CurrencyID: usdID, Name: name, Icon: "wallet"})
}

// errorsMap decodes the validation-form errors object (field -> messages).
// Access-denied / exception responses emit an empty array ([]) instead, which
// won't unmarshal into a map and leaves the returned map empty.
func (e envelope) errorsMap() map[string][]string {
	m := map[string][]string{}
	if len(e.Errors) > 0 {
		_ = json.Unmarshal(e.Errors, &m)
	}
	return m
}

// folderSortKeys reads every folder's stored key, so a test can assert how many
// rows a single move actually rewrote.
func (h *harness) folderSortKeys(t *testing.T) map[string]string {
	t.Helper()
	rows, err := h.db.Query(`SELECT id, sort_key FROM folders`)
	if err != nil {
		t.Fatalf("read folder sort keys: %v", err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, key string
		if err := rows.Scan(&id, &key); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out[id] = key
	}
	return out
}
