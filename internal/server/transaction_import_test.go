package server_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	appimports "github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

type importServer struct {
	t     *testing.T
	url   string
	db    *dbtest.DB
	f     *fixture.Builder
	user  string
	token string
}

const importIngestToken = "eco_pat_transaction-import-test-ingest-00000000000"

func newImportServer(t *testing.T, simpleFIN bool) importServer {
	t.Helper()
	return newImportServerWith(t, func(c *config.Config) { c.SimpleFINDisabled = !simpleFIN }, server.Seams{})
}

func newImportServerWith(t *testing.T, mutate func(*config.Config), seams server.Seams) importServer {
	t.Helper()
	db := dbtest.NewSQLite(t)
	f := fixture.New(t, db)
	userID := f.User(fixture.User{})
	exp := time.Now().UTC().Add(24 * time.Hour)
	full := "eco_pat_transaction-import-test-full-0000000000000"
	f.AccessToken(fixture.AccessToken{UserID: userID, Kind: "personal", TokenHash: appuser.HashAccessToken(full), ExpiresAt: &exp})
	f.AccessToken(fixture.AccessToken{UserID: userID, Kind: "personal", Scope: "ingest", TokenHash: appuser.HashAccessToken(importIngestToken), ExpiresAt: &exp})
	s := importServer{t: t, db: db, f: f, user: userID, token: full}
	return s.reopen(mutate, seams)
}

// reopen serves the same database through a handler built from a fresh base
// configuration with mutate applied.
func (s importServer) reopen(mutate func(*config.Config), seams server.Seams) importServer {
	s.t.Helper()
	cfg := baseTestConfig(s.db.Engine)
	if mutate != nil {
		mutate(&cfg)
	}
	if seams.Avatars == nil {
		seams.Avatars = appuser.FixedAvatarPicker(appuser.DefaultAvatar)
	}
	ts := httptest.NewServer(server.BuildAPI(cfg, s.db.Raw, seams))
	s.t.Cleanup(ts.Close)
	s.url = ts.URL
	return s
}

func (s importServer) do(method, path, body string) (int, string) {
	s.t.Helper()
	token := s.token
	if strings.Contains(path, "/ingest-") {
		token = importIngestToken
	}
	return s.doAs(token, method, path, body)
}

func (s importServer) doAs(token, method, path, body string, headers ...string) (int, string) {
	s.t.Helper()
	if len(headers)%2 != 0 {
		s.t.Fatalf("doAs: headers must be key, value pairs: %q", headers)
	}
	req, err := http.NewRequest(method, s.url+path, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// stubPull stands in for a pull provider's client and counts every call, so
// a test can prove a request never reached it.
type stubPull struct {
	claims, lists, syncs int
	accounts             []model.ExternalAccount
	rows                 []model.ExternalTransaction
	err                  error
}

var (
	_ appimports.Provider          = (*stubPull)(nil)
	_ appimports.SetupTokenClaimer = (*stubPull)(nil)
)

func (p *stubPull) externalAccounts() []model.ExternalAccount {
	if p.accounts == nil {
		return []model.ExternalAccount{{ID: "ACT-1", Name: "Checking", Currency: "USD", Balance: "100.00"}}
	}
	return p.accounts
}

func (p *stubPull) ClaimSetupToken(context.Context, string) (string, error) {
	p.claims++
	if p.err != nil {
		return "", p.err
	}
	return "https://user:secret@bridge-a.test:8192/simplefin", nil
}

func (p *stubPull) ListAccounts(context.Context, appimports.Credential) ([]model.ExternalAccount, error) {
	p.lists++
	if p.err != nil {
		return nil, p.err
	}
	return p.externalAccounts(), nil
}

func (p *stubPull) FetchTransactions(context.Context, appimports.Credential, appimports.FetchRequest) (*appimports.FetchResult, error) {
	p.syncs++
	if p.err != nil {
		return nil, p.err
	}
	return &appimports.FetchResult{Accounts: p.externalAccounts(), Transactions: p.rows}, nil
}

func testImportBridge(t *testing.T, name, rawURL string) model.ImportBridge {
	t.Helper()
	id, ok := model.ImportBridgeID(name)
	if !ok {
		t.Fatalf("bridge name %q", name)
	}
	origin, err := model.ParseBridgeOrigin(rawURL)
	if err != nil {
		t.Fatalf("bridge url %q: %v", rawURL, err)
	}
	return model.ImportBridge{ID: id, Name: name, Origin: origin}
}

var (
	sharedImportRoutes = [][2]string{
		{http.MethodGet, "/api/v1/import/get-source-list"},
		{http.MethodGet, "/api/v1/import/get-rule-list"},
		{http.MethodGet, "/api/v1/import/get-queued-event-list"},
	}
	appleWalletRoutes = [][2]string{{http.MethodPost, "/api/v1/import/ingest-apple-wallet-event"}}
	simpleFINRoutes   = [][2]string{
		{http.MethodGet, "/api/v1/import/get-credential-key"},
		{http.MethodPost, "/api/v1/import/set-credential-key"},
		{http.MethodPost, "/api/v1/import/list-external-accounts"},
		{http.MethodPost, "/api/v1/import/sync-source"},
		{http.MethodPost, "/api/v1/import/claim-setup-token"},
	}
)

func TestImportProviders_RoutesFollowTheFlags(t *testing.T) {
	for _, tc := range []struct {
		name        string
		simpleFIN   bool
		appleWallet bool
		bridges     []string
		pull        bool
	}{
		{name: "simplefin off", appleWallet: true},
		{name: "simplefin on", simpleFIN: true, appleWallet: true, pull: true},
		{name: "apple wallet off", simpleFIN: true, pull: true},
		{name: "simplefin off with a bridge", appleWallet: true, bridges: []string{"Monobank=http://bridge-a.test:8192"}, pull: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seams := server.Seams{}
			var bridges []model.ImportBridge
			for _, entry := range tc.bridges {
				name, rawURL, _ := strings.Cut(entry, "=")
				b := testImportBridge(t, name, rawURL)
				bridges = append(bridges, b)
				if seams.ImportProviders == nil {
					seams.ImportProviders = map[string]appimports.Provider{}
				}
				seams.ImportProviders[b.Provider()] = &stubPull{}
			}
			s := newImportServerWith(t, func(c *config.Config) {
				c.SimpleFINDisabled = !tc.simpleFIN
				c.AppleWalletDisabled = !tc.appleWallet
				c.ImportBridges = bridges
			}, seams)
			check := func(routes [][2]string, mounted bool) {
				for _, r := range routes {
					status, _ := s.do(r[0], r[1], "{}")
					if mounted == (status == http.StatusNotFound) {
						t.Errorf("%s %s: status %d, mounted=%v", r[0], r[1], status, mounted)
					}
				}
			}
			check(sharedImportRoutes, true)
			check(appleWalletRoutes, tc.appleWallet)
			check(simpleFINRoutes, tc.pull)
		})
	}
}

func TestImportProviders_SeamCannotEnableDisabledSimpleFIN(t *testing.T) {
	stub := &stubPull{}
	s := newImportServerWith(t, func(c *config.Config) { c.SimpleFINDisabled = true },
		server.Seams{ImportProviders: map[string]appimports.Provider{model.ImportProviderSimpleFIN: stub}})
	srcID := s.f.ImportSource(fixture.ImportSource{UserID: s.user, Provider: model.ImportProviderSimpleFIN, Name: "Old Bank"})

	bodies := map[string]string{
		"/api/v1/import/claim-setup-token":      `{"setupToken":"aHR0cHM6Ly9icmlkZ2UtYS50ZXN0L2NsYWlt"}`,
		"/api/v1/import/list-external-accounts": `{"sourceId":"` + srcID + `","accessUrl":"https://user:secret@bridge-a.test/simplefin"}`,
		"/api/v1/import/sync-source":            `{"sourceId":"` + srcID + `","accessUrl":"https://user:secret@bridge-a.test/simplefin"}`,
	}
	for _, r := range simpleFINRoutes {
		body, ok := bodies[r[1]]
		if !ok {
			body = "{}"
		}
		if status, resp := s.do(r[0], r[1], body); status != http.StatusNotFound {
			t.Errorf("%s %s: %d %s, want 404", r[0], r[1], status, resp)
		}
	}
	status, body := s.do(http.MethodGet, "/api/v1/import/get-source-list", "")
	if status != http.StatusOK || strings.Contains(body, srcID) || strings.Contains(body, "Old Bank") {
		t.Fatalf("a disabled SimpleFIN source must not be listed: %d %s", status, body)
	}
	if stub.claims != 0 || stub.lists != 0 || stub.syncs != 0 {
		t.Fatalf("the injected client was reached: %+v", stub)
	}
}

func TestImportProviders_DisabledProviderSourceIsRefusedAndHidden(t *testing.T) {
	s := newImportServer(t, false)
	srcID := s.f.ImportSource(fixture.ImportSource{UserID: s.user, Provider: "simplefin", Name: "Old Bank"})
	s.f.ImportTransactionLink(fixture.ImportTransactionLink{
		SourceID: srcID, ExternalAccountID: "Checking", ExternalTransactionID: "txn-1", Status: "queued",
		ExternalPayee: "Old Coffee", ExternalAmount: "4.50000000", ExternalCurrency: "USD",
	})

	status, body := s.do(http.MethodPost, "/api/v1/import/create-source", `{"provider":"simplefin","name":"My Bank","credentialCiphertext":"v1:aXY=:Y3Q="}`)
	if status != http.StatusBadRequest || !strings.Contains(body, "This import provider is not supported.") {
		t.Fatalf("create-source for a disabled provider: %d %s", status, body)
	}
	status, body = s.do(http.MethodGet, "/api/v1/import/get-source-list", "")
	if status != http.StatusOK || strings.Contains(body, "Old Bank") {
		t.Fatalf("a disabled provider's source must not be listed: %d %s", status, body)
	}
	status, body = s.do(http.MethodGet, "/api/v1/import/get-queued-event-list", "")
	if status != http.StatusOK || strings.Contains(body, "Old Coffee") {
		t.Fatalf("a disabled provider's queued rows must not be listed: %d %s", status, body)
	}
}

func TestImportRuleSuggestionsRemovedWithAIConfigured(t *testing.T) {
	db := dbtest.NewSQLite(t)
	f := fixture.New(t, db)
	userID := f.User(fixture.User{})
	full := "eco_pat_ai-configured-test-full-0000000000000000"
	exp := time.Now().UTC().Add(24 * time.Hour)
	f.AccessToken(fixture.AccessToken{UserID: userID, Kind: "personal", TokenHash: appuser.HashAccessToken(full), ExpiresAt: &exp})

	var calls atomic.Int64
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer endpoint.Close()
	cfg := baseTestConfig(db.Engine)
	cfg.AIEnabled = true
	cfg.AIDialect = config.AIDialectAnthropic
	cfg.AIChatURL = endpoint.URL + "/anthropic/v1/messages"
	cfg.AIAPIKey = "test-key"
	cfg.AIModel = "claude-sonnet-4-6"
	ts := httptest.NewServer(server.BuildAPI(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)}))
	defer ts.Close()
	s := importServer{t: t, url: ts.URL, db: db, f: f, user: userID, token: full}
	status, body := s.do(http.MethodPost, "/api/v1/import/suggest-rules", `{"scope":"all"}`)
	if status != http.StatusNotFound || calls.Load() != 0 {
		t.Fatalf("removed suggestions endpoint: status=%d body=%s AI calls=%d", status, body, calls.Load())
	}
	status, body = s.do(http.MethodGet, "/api/v1/import/get-rule-list", "")
	if status != http.StatusOK {
		t.Fatalf("rule management must remain available: status=%d body=%s", status, body)
	}
}
