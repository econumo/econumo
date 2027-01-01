package server_test

import (
	"encoding/json"
	"fmt"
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
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

const (
	monobankEntry      = "Monobank=http://bridge-a.test:8192"
	citybankEntry      = "Citybank=http://bridge-b.test:8193"
	bridgeAccessURL    = "https://user:secret@bridge-a.test:8192/simplefin"
	unsupportedMessage = "This import provider is not supported."
)

// bridgeSetup builds the configuration mutation and the seams for a server
// with SimpleFIN on or off and the given bridge entries; stubs are injected
// by provider name, and a stub for a provider that is not enabled is ignored.
func bridgeSetup(t *testing.T, simpleFIN bool, entries []string, stubs map[string]*stubPull) (func(*config.Config), server.Seams) {
	t.Helper()
	var bridges []model.ImportBridge
	for _, entry := range entries {
		name, rawURL, _ := strings.Cut(entry, "=")
		bridges = append(bridges, testImportBridge(t, name, rawURL))
	}
	seams := server.Seams{ImportProviders: map[string]appimports.Provider{}}
	for name, stub := range stubs {
		seams.ImportProviders[name] = stub
	}
	return func(c *config.Config) {
		c.SimpleFINDisabled = !simpleFIN
		c.ImportBridges = bridges
	}, seams
}

func newBridgeServer(t *testing.T, simpleFIN bool, entries []string, stubs map[string]*stubPull) importServer {
	t.Helper()
	mutate, seams := bridgeSetup(t, simpleFIN, entries, stubs)
	return newImportServerWith(t, mutate, seams)
}

func (s importServer) reopenBridges(simpleFIN bool, entries []string, stubs map[string]*stubPull) importServer {
	s.t.Helper()
	mutate, seams := bridgeSetup(s.t, simpleFIN, entries, stubs)
	return s.reopen(mutate, seams)
}

// data decodes a 200 envelope's data into out.
func (s importServer) data(token, method, path, body string, out any) {
	s.t.Helper()
	status, resp := s.doAs(token, method, path, body)
	if status != http.StatusOK {
		s.t.Fatalf("%s %s: %d %s", method, path, status, resp)
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(resp), &env); err != nil {
		s.t.Fatalf("%s %s: %v in %s", method, path, err, resp)
	}
	if out != nil {
		if err := json.Unmarshal(env.Data, out); err != nil {
			s.t.Fatalf("%s %s data: %v in %s", method, path, err, resp)
		}
	}
}

func (s importServer) createSource(token, provider, name string) string {
	s.t.Helper()
	var res model.CreateImportSourceResult
	s.data(token, http.MethodPost, "/api/v1/import/create-source",
		fmt.Sprintf(`{"provider":%q,"name":%q,"credentialCiphertext":"v1:aXY=:Y3Q="}`, provider, name), &res)
	return res.Item.Id
}

func (s importServer) linkAccount(token, sourceID, external, accountID string) {
	s.t.Helper()
	s.data(token, http.MethodPost, "/api/v1/import/link-account",
		fmt.Sprintf(`{"sourceId":%q,"externalAccountId":%q,"accountId":%q}`, sourceID, external, accountID), nil)
}

func syncBody(sourceID string) string {
	day := func(offset int) string { return time.Now().UTC().AddDate(0, 0, offset).Format(model.ImportDateLayout) }
	return fmt.Sprintf(`{"sourceId":%q,"accessUrl":%q,"startDate":%q,"endDate":%q}`, sourceID, bridgeAccessURL, day(-30), day(0))
}

func (s importServer) syncSource(token, sourceID string) {
	s.t.Helper()
	s.data(token, http.MethodPost, "/api/v1/import/sync-source", syncBody(sourceID), nil)
}

func (s importServer) sourceList(token string) []model.ImportSourceResult {
	s.t.Helper()
	var res model.GetImportSourceListResult
	s.data(token, http.MethodGet, "/api/v1/import/get-source-list", "", &res)
	return res.Items
}

func findSource(items []model.ImportSourceResult, id string) (model.ImportSourceResult, bool) {
	for _, it := range items {
		if it.Id == id {
			return it, true
		}
	}
	return model.ImportSourceResult{}, false
}

type storedLink struct{ id, status, transactionID string }

func (s importServer) links(sourceID string) []storedLink {
	s.t.Helper()
	rows, err := s.db.Raw.Query(s.db.Rebind(`SELECT id, status, COALESCE(transaction_id, '') FROM import_transaction_links WHERE source_id = ? ORDER BY external_transaction_id`), sourceID)
	if err != nil {
		s.t.Fatal(err)
	}
	defer rows.Close()
	var out []storedLink
	for rows.Next() {
		var l storedLink
		if err := rows.Scan(&l.id, &l.status, &l.transactionID); err != nil {
			s.t.Fatal(err)
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s importServer) rowExists(table, id string) bool {
	s.t.Helper()
	var n int
	if err := s.db.Raw.QueryRow(s.db.Rebind(`SELECT COUNT(*) FROM `+table+` WHERE id = ?`), id).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n == 1
}

// pullRow is one settled row as the SimpleFIN parser reads it from Raw.
func pullRow(account, id, amount string, daysAgo int) model.ExternalTransaction {
	posted := time.Now().UTC().AddDate(0, 0, -daysAgo).Unix()
	payee := "Shop " + id
	raw, _ := json.Marshal(map[string]any{"id": id, "posted": posted, "amount": amount, "payee": payee, "description": payee, "pending": false})
	return model.ExternalTransaction{ExternalAccountID: account, ID: id, Amount: amount, Posted: posted, Payee: payee, Description: payee, Raw: raw}
}

func pullRows(accounts ...string) []model.ExternalTransaction {
	var out []model.ExternalTransaction
	for _, a := range accounts {
		for i := 1; i <= 2; i++ {
			out = append(out, pullRow(a, fmt.Sprintf("%s-txn-%d", a, i), fmt.Sprintf("-%d.50", 10*i), 2))
		}
	}
	return out
}

func twoAccountStub() *stubPull {
	return &stubPull{
		accounts: []model.ExternalAccount{
			{ID: "ACT-1", Name: "Checking", Currency: "USD", Balance: "100.00"},
			{ID: "ACT-2", Name: "Savings", Currency: "USD", Balance: "50.00"},
		},
		rows: pullRows("ACT-1", "ACT-2"),
	}
}

func wantUnsupported(t *testing.T, op string, status int, body string) {
	t.Helper()
	if status != http.StatusBadRequest || !strings.Contains(body, unsupportedMessage) {
		t.Errorf("%s: %d %s, want 400 %q", op, status, body, unsupportedMessage)
	}
}

func TestImportBridges_FourSetups(t *testing.T) {
	bridges := []string{monobankEntry, citybankEntry}
	for _, tc := range []struct {
		name      string
		simpleFIN bool
		bridges   []string
	}{
		{name: "neither"},
		{name: "simplefin only", simpleFIN: true},
		{name: "bridges only", bridges: bridges},
		{name: "both", simpleFIN: true, bridges: bridges},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sf, mono, city := &stubPull{}, &stubPull{}, &stubPull{}
			s := newBridgeServer(t, tc.simpleFIN, tc.bridges, map[string]*stubPull{
				model.ImportProviderSimpleFIN: sf, "bridge:monobank": mono, "bridge:citybank": city})
			pull := tc.simpleFIN || len(tc.bridges) > 0
			for _, r := range simpleFINRoutes {
				status, body := s.do(r[0], r[1], "{}")
				if pull == (status == http.StatusNotFound) {
					t.Errorf("%s %s: %d %s, mounted=%v", r[0], r[1], status, body, pull)
				}
			}

			status, body := s.do(http.MethodGet, "/api/v1/import/get-bridge-list", "")
			wantItems := `"items":[]`
			if len(tc.bridges) > 0 {
				wantItems = `"items":[{"provider":"bridge:monobank","name":"Monobank"},{"provider":"bridge:citybank","name":"Citybank"}]`
			}
			if status != http.StatusOK || !strings.Contains(body, `"data":{`+wantItems+`}`) {
				t.Fatalf("get-bridge-list: %d %s, want data {%s}", status, body, wantItems)
			}
			for _, address := range []string{"bridge-a", "bridge-b", "8192", "8193", "http"} {
				if strings.Contains(body, address) {
					t.Errorf("get-bridge-list leaks %q: %s", address, body)
				}
			}

			switch tc.name {
			case "bridges only":
				status, body = s.do(http.MethodPost, "/api/v1/import/claim-setup-token", `{"setupToken":"tok"}`)
				wantUnsupported(t, "claim-setup-token without provider", status, body)
				srcID := s.f.ImportSource(fixture.ImportSource{UserID: s.user, Provider: model.ImportProviderSimpleFIN, Name: "Old Bank", CredentialCiphertext: "v1:x"})
				if _, listed := findSource(s.sourceList(s.token), srcID); listed {
					t.Error("a simplefin source is listed with SimpleFIN off")
				}
				status, body = s.do(http.MethodPost, "/api/v1/import/sync-source", syncBody(srcID))
				wantUnsupported(t, "sync-source of the simplefin source", status, body)
				if sf.claims+sf.lists+sf.syncs != 0 {
					t.Errorf("the SimpleFIN stub was reached: %+v", sf)
				}
			case "both":
				s.data(s.token, http.MethodPost, "/api/v1/import/claim-setup-token", `{"setupToken":"tok"}`, nil)
				if sf.claims != 1 || mono.claims != 0 || city.claims != 0 {
					t.Errorf("claim without provider: simplefin %d, monobank %d, citybank %d; want 1/0/0", sf.claims, mono.claims, city.claims)
				}
				s.data(s.token, http.MethodPost, "/api/v1/import/claim-setup-token", `{"setupToken":"tok","provider":"bridge:monobank"}`, nil)
				if sf.claims != 1 || mono.claims != 1 || city.claims != 0 {
					t.Errorf("claim for bridge:monobank: simplefin %d, monobank %d, citybank %d; want 1/1/0", sf.claims, mono.claims, city.claims)
				}
			}
		})
	}
}

func TestImportBridges_RemovedBridge(t *testing.T) {
	mono, city := twoAccountStub(), &stubPull{}
	stubs := map[string]*stubPull{"bridge:monobank": mono, "bridge:citybank": city}
	s := newBridgeServer(t, false, []string{monobankEntry, citybankEntry}, stubs)
	account := s.f.Account(fixture.Account{UserID: s.user, Name: "Card"})

	srcID := s.createSource(s.token, "bridge:monobank", "Monobank")
	s.linkAccount(s.token, srcID, "ACT-1", account)
	s.syncSource(s.token, srcID)

	var imported []storedLink
	for _, l := range s.links(srcID) {
		if l.status != model.ImportLinkStatusLinked || l.transactionID == "" {
			t.Fatalf("after sync: %+v, want imported rows of the mapped account only", l)
		}
		imported = append(imported, l)
	}
	if len(imported) != 2 {
		t.Fatalf("after sync: %d imported links, want 2", len(imported))
	}
	s.data(s.token, http.MethodPost, "/api/v1/transaction/delete-transaction", fmt.Sprintf(`{"id":%q}`, imported[0].transactionID), nil)
	tomb := imported[0].id
	for _, l := range s.links(srcID) {
		if l.id == tomb && (l.status != model.ImportLinkStatusLinked || l.transactionID != "") {
			t.Fatalf("the deleted transaction's link is not a tombstone: %+v", l)
		}
	}
	event := s.f.ImportEvent(fixture.ImportEvent{SourceID: srcID, Payload: `{}`, Status: model.ImportEventStatusFailed, ParseError: "boom"})
	queuedLink := s.f.ImportTransactionLink(fixture.ImportTransactionLink{
		SourceID: srcID, EventID: s.f.ImportEvent(fixture.ImportEvent{SourceID: srcID, Payload: `{"id":"Q-1"}`, PayloadHash: "q-1"}),
		ExternalAccountID: "ACT-2", ExternalTransactionID: "Q-1", Status: model.ImportLinkStatusQueued,
		ExternalPayee: "Shop", ExternalAmount: "10.50000000", ExternalCurrency: "USD", ExternalPostedAt: time.Now().UTC(),
	})
	before := [3]int{mono.claims, mono.lists, mono.syncs}

	removed := s.reopenBridges(false, []string{citybankEntry}, stubs)
	if _, listed := findSource(removed.sourceList(s.token), srcID); listed {
		t.Error("a removed bridge's source is listed")
	}
	if status, body := removed.do(http.MethodGet, "/api/v1/import/get-queued-event-list", ""); status != http.StatusOK || strings.Contains(body, srcID) {
		t.Errorf("get-queued-event-list shows the removed bridge's rows: %d %s", status, body)
	}
	txBody := fmt.Sprintf(`{"linkId":%q,"transaction":{"type":"expense","amount":"10.5","accountId":%q,"date":%q}}`,
		queuedLink, account, time.Now().UTC().Format("2006-01-02 15:04:05"))
	for _, c := range []struct{ path, body string }{
		{"/api/v1/import/claim-setup-token", `{"setupToken":"tok","provider":"bridge:monobank"}`},
		{"/api/v1/import/list-external-accounts", fmt.Sprintf(`{"sourceId":%q,"accessUrl":%q}`, srcID, bridgeAccessURL)},
		{"/api/v1/import/sync-source", syncBody(srcID)},
		{"/api/v1/import/retry-event", fmt.Sprintf(`{"eventId":%q}`, event)},
		{"/api/v1/import/reimport-link", fmt.Sprintf(`{"linkId":%q}`, tomb)},
		{"/api/v1/import/import-queued-event", txBody},
		{"/api/v1/import/link-account", fmt.Sprintf(`{"sourceId":%q,"externalAccountId":"ACT-2","accountId":%q}`, srcID, account)},
	} {
		status, body := removed.do(http.MethodPost, c.path, c.body)
		wantUnsupported(t, c.path, status, body)
	}
	if after := [3]int{mono.claims, mono.lists, mono.syncs}; after != before {
		t.Errorf("the removed bridge's client was reached: claims/lists/syncs %v, was %v", after, before)
	}
	for _, r := range []struct{ table, id string }{
		{"import_sources", srcID}, {"import_events", event},
		{"import_transaction_links", queuedLink}, {"import_transaction_links", tomb},
	} {
		if !s.rowExists(r.table, r.id) {
			t.Errorf("%s row %s is gone", r.table, r.id)
		}
	}

	back := s.reopenBridges(false, []string{monobankEntry, citybankEntry}, stubs)
	item, listed := findSource(back.sourceList(s.token), srcID)
	if !listed || item.LastRunStatus == "" {
		t.Fatalf("the source is not listed again with its run: %+v (listed %v)", item, listed)
	}
	mapped := false
	for _, c := range item.Cards {
		if c.ExternalAccountId == "ACT-1" && c.AccountId == account {
			mapped = true
		}
	}
	if !mapped {
		t.Errorf("the ACT-1 mapping is lost: %+v", item.Cards)
	}
	for _, c := range []struct{ path, body string }{
		{"/api/v1/import/retry-event", fmt.Sprintf(`{"eventId":%q}`, event)},
		{"/api/v1/import/reimport-link", fmt.Sprintf(`{"linkId":%q}`, tomb)},
		{"/api/v1/import/import-queued-event", txBody},
	} {
		if status, body := back.do(http.MethodPost, c.path, c.body); status != http.StatusOK || strings.Contains(body, unsupportedMessage) {
			t.Errorf("%s with the bridge back: %d %s, want 200", c.path, status, body)
		}
	}
}

func TestImportBridges_DisplayNameFollowsTheSetting(t *testing.T) {
	stub := &stubPull{rows: pullRows("ACT-1")[:1]}
	stubs := map[string]*stubPull{"bridge:mono-bank": stub}
	s := newBridgeServer(t, false, []string{"Mono Bank=http://bridge-a.test:8192"}, stubs)
	account := s.f.Account(fixture.Account{UserID: s.user, Name: "Card"})
	srcID := s.createSource(s.token, "bridge:mono-bank", "Mono Bank")
	s.linkAccount(s.token, srcID, "ACT-1", account)
	s.syncSource(s.token, srcID)
	links := s.links(srcID)
	if len(links) != 1 || links[0].transactionID == "" {
		t.Fatalf("links = %+v, want one imported transaction", links)
	}

	renamed := s.reopenBridges(false, []string{"Mono-Bank=http://bridge-a.test:8192"}, stubs)
	if item, ok := findSource(renamed.sourceList(s.token), srcID); !ok || item.Name != "Mono-Bank" {
		t.Errorf("get-source-list item = %+v (listed %v), want name Mono-Bank", item, ok)
	}
	var prov model.GetTransactionImportListResult
	renamed.data(s.token, http.MethodGet, "/api/v1/import/get-transaction-import-list?transactionId="+links[0].transactionID, "", &prov)
	if len(prov.Items) != 1 || prov.Items[0].SourceName != "Mono-Bank" {
		t.Errorf("provenance = %+v, want sourceName Mono-Bank", prov.Items)
	}
	var list model.GetImportBridgeListResult
	renamed.data(s.token, http.MethodGet, "/api/v1/import/get-bridge-list", "", &list)
	if len(list.Items) != 1 || list.Items[0] != (model.ImportBridgeResult{Provider: "bridge:mono-bank", Name: "Mono-Bank"}) {
		t.Errorf("get-bridge-list = %+v", list.Items)
	}
}

func TestImportBridges_AccessMatrix(t *testing.T) {
	const (
		mcpToken  = "eco_oat_import-bridges-mcp-token-00000000000000000000"
		readToken = "eco_oat_import-bridges-read-token-0000000000000000000"
	)
	mutate, seams := bridgeSetup(t, false, []string{monobankEntry}, map[string]*stubPull{"bridge:monobank": {}})
	s := newImportServerWith(t, func(c *config.Config) {
		mutate(c)
		c.AppURL = "https://app.example.test"
	}, seams)
	expires := time.Now().Add(time.Hour)
	s.f.AccessToken(fixture.AccessToken{UserID: s.user, Kind: model.TokenKindOAuth, TokenHash: appuser.HashAccessToken(mcpToken),
		Name: "Claude", Scope: string(model.TokenScopeMCP), ExpiresAt: &expires})
	s.f.AccessToken(fixture.AccessToken{UserID: s.user, Kind: model.TokenKindOAuth, TokenHash: appuser.HashAccessToken(readToken),
		Name: "Reports", Scope: string(model.TokenScopeRead), ExpiresAt: &expires})
	const list = "/api/v1/import/get-bridge-list"

	if status, body := s.doAs(s.token, http.MethodGet, list, ""); status != http.StatusOK {
		t.Errorf("full PAT: %d %s", status, body)
	}
	for _, c := range []struct{ name, token, message string }{
		{"no header", "", "Access token not found"},
		{"ingest PAT", importIngestToken, "Invalid access token"},
		{"mcp token", mcpToken, "Invalid access token"},
		{"read token", readToken, "Invalid access token"},
	} {
		if status, body := s.doAs(c.token, http.MethodGet, list, ""); status != http.StatusUnauthorized || !strings.Contains(body, `"message":"`+c.message+`"`) {
			t.Errorf("%s: %d %s, want 401 %q", c.name, status, body, c.message)
		}
	}
	if status, body := s.doAs(readToken, http.MethodGet, "/api/v1/currency/get-currency-list", ""); status != http.StatusOK {
		t.Errorf("the read token is not valid where read is allowed: %d %s", status, body)
	}

	s.db.Exec(t, `UPDATE users SET access_level = 'readonly' WHERE id = ?`, s.user)
	if status, body := s.doAs(s.token, http.MethodGet, list, ""); status != http.StatusOK {
		t.Errorf("readonly: %d %s", status, body)
	}
	for _, path := range []string{"claim-setup-token", "set-credential-key", "list-external-accounts", "sync-source"} {
		if status, body := s.doAs(s.token, http.MethodPost, "/api/v1/import/"+path, "{}"); status != http.StatusPaymentRequired {
			t.Errorf("readonly %s: %d %s, want 402", path, status, body)
		}
	}
	if status, body := s.doAs(s.token, http.MethodGet, "/api/v1/import/get-credential-key", ""); status != http.StatusOK {
		t.Errorf("readonly get-credential-key: %d %s", status, body)
	}
}

func TestImportBridges_TwoUsersOneBridge(t *testing.T) {
	stub := &stubPull{rows: pullRows("ACT-1")}
	s := newBridgeServer(t, false, []string{monobankEntry}, map[string]*stubPull{"bridge:monobank": stub})
	other := s.f.User(fixture.User{Email: "other@example.test"})
	otherToken := "eco_pat_import-bridges-other-user-full-0000000000000"
	exp := time.Now().UTC().Add(24 * time.Hour)
	s.f.AccessToken(fixture.AccessToken{UserID: other, Kind: "personal", TokenHash: appuser.HashAccessToken(otherToken), ExpiresAt: &exp})

	mine := s.createSource(s.token, "bridge:monobank", "Monobank")
	theirs := s.createSource(otherToken, "bridge:monobank", "Monobank")
	if mine == theirs {
		t.Fatal("two users share one source")
	}
	s.linkAccount(s.token, mine, "ACT-1", s.f.Account(fixture.Account{UserID: s.user, Name: "Card"}))
	s.linkAccount(otherToken, theirs, "ACT-1", s.f.Account(fixture.Account{UserID: other, Name: "Card"}))
	s.syncSource(otherToken, theirs)
	theirLinks := s.links(theirs)
	if len(theirLinks) != 2 {
		t.Fatalf("their links = %+v, want 2", theirLinks)
	}

	stub.rows = append(pullRows("ACT-1"), pullRow("ACT-1", "ACT-1-txn-3", "-1.00", 1))
	s.syncSource(s.token, mine)
	if got := s.links(mine); len(got) != 3 {
		t.Errorf("my links = %+v, want 3", got)
	}
	if got := s.links(theirs); fmt.Sprint(got) != fmt.Sprint(theirLinks) {
		t.Errorf("my sync changed their links: %+v, was %+v", got, theirLinks)
	}

	s.data(s.token, http.MethodPost, "/api/v1/import/delete-source", fmt.Sprintf(`{"id":%q}`, mine), nil)
	if got := s.links(theirs); fmt.Sprint(got) != fmt.Sprint(theirLinks) {
		t.Errorf("my disconnect changed their links: %+v, was %+v", got, theirLinks)
	}
	if _, ok := findSource(s.sourceList(otherToken), theirs); !ok {
		t.Error("their source is gone after my disconnect")
	}
}

func TestImportBridges_OneUserTwoBridges(t *testing.T) {
	mono, city := &stubPull{}, &stubPull{}
	s := newBridgeServer(t, false, []string{monobankEntry, citybankEntry}, map[string]*stubPull{"bridge:monobank": mono, "bridge:citybank": city})
	monoSrc := s.createSource(s.token, "bridge:monobank", "Monobank")
	citySrc := s.createSource(s.token, "bridge:citybank", "Citybank")
	if monoSrc == citySrc {
		t.Fatal("two bridges share one source")
	}
	s.syncSource(s.token, monoSrc)
	if mono.syncs != 1 || city.syncs != 0 {
		t.Errorf("monobank sync: monobank %d, citybank %d; want 1/0", mono.syncs, city.syncs)
	}
	s.syncSource(s.token, citySrc)
	if mono.syncs != 1 || city.syncs != 1 {
		t.Errorf("citybank sync: monobank %d, citybank %d; want 1/1", mono.syncs, city.syncs)
	}
	items := s.sourceList(s.token)
	a, okA := findSource(items, monoSrc)
	b, okB := findSource(items, citySrc)
	if !okA || !okB || a.Name != "Monobank" || b.Name != "Citybank" {
		t.Errorf("get-source-list = %+v, want both sources", items)
	}
}

func TestImportBridges_BridgeNamedSimpleFIN(t *testing.T) {
	sf, br := &stubPull{}, &stubPull{}
	stubs := map[string]*stubPull{model.ImportProviderSimpleFIN: sf, "bridge:simplefin": br}
	entries := []string{"SimpleFIN=http://bridge-a.test:8192"}
	s := newBridgeServer(t, true, entries, stubs)

	status, body := s.do(http.MethodGet, "/api/v1/import/get-bridge-list", "")
	if status != http.StatusOK || !strings.Contains(body, `"data":{"items":[{"provider":"bridge:simplefin","name":"SimpleFIN"}]}`) {
		t.Fatalf("get-bridge-list: %d %s", status, body)
	}
	sfSrc := s.createSource(s.token, model.ImportProviderSimpleFIN, "My SimpleFIN")
	brSrc := s.createSource(s.token, "bridge:simplefin", "SimpleFIN")
	if sfSrc == brSrc {
		t.Fatal("SimpleFIN and the bridge named SimpleFIN share one source")
	}

	s.data(s.token, http.MethodPost, "/api/v1/import/claim-setup-token", `{"setupToken":"tok"}`, nil)
	if sf.claims != 1 || br.claims != 0 {
		t.Errorf("SimpleFIN claim: simplefin %d, bridge %d; want 1/0", sf.claims, br.claims)
	}
	s.data(s.token, http.MethodPost, "/api/v1/import/claim-setup-token", `{"setupToken":"tok","provider":"bridge:simplefin"}`, nil)
	if sf.claims != 1 || br.claims != 1 {
		t.Errorf("bridge claim: simplefin %d, bridge %d; want 1/1", sf.claims, br.claims)
	}
	s.syncSource(s.token, sfSrc)
	if sf.syncs != 1 || br.syncs != 0 {
		t.Errorf("SimpleFIN sync: simplefin %d, bridge %d; want 1/0", sf.syncs, br.syncs)
	}
	s.syncSource(s.token, brSrc)
	if sf.syncs != 1 || br.syncs != 1 {
		t.Errorf("bridge sync: simplefin %d, bridge %d; want 1/1", sf.syncs, br.syncs)
	}

	off := s.reopenBridges(false, entries, stubs)
	items := off.sourceList(s.token)
	if _, listed := findSource(items, sfSrc); listed {
		t.Error("the SimpleFIN source is listed with SimpleFIN off")
	}
	if _, listed := findSource(items, brSrc); !listed {
		t.Error("the bridge's source is hidden with SimpleFIN off")
	}
}

func TestImportBridges_DesktopMode(t *testing.T) {
	stub := &stubPull{}
	mutate, seams := bridgeSetup(t, false, []string{monobankEntry}, map[string]*stubPull{"bridge:monobank": stub})
	s := newImportServerWith(t, func(c *config.Config) {
		mutate(c)
		if err := config.ApplyDesktopMode(c); err != nil {
			t.Fatal(err)
		}
	}, seams)
	wallet := s.f.ImportSource(fixture.ImportSource{UserID: s.user, Provider: model.ImportProviderAppleWallet, Name: "iPhone"})
	event := s.f.ImportEvent(fixture.ImportEvent{SourceID: wallet, Payload: `{}`, Status: model.ImportEventStatusFailed, ParseError: "boom"})

	if _, listed := findSource(s.sourceList(s.token), wallet); listed {
		t.Error("the apple-wallet source is listed in desktop mode")
	}
	status, body := s.do(http.MethodPost, "/api/v1/import/retry-event", fmt.Sprintf(`{"eventId":%q}`, event))
	wantUnsupported(t, "retry-event of the wallet event", status, body)

	s.data(s.token, http.MethodPost, "/api/v1/import/claim-setup-token", `{"setupToken":"tok","provider":"bridge:monobank"}`, nil)
	src := s.createSource(s.token, "bridge:monobank", "Monobank")
	s.syncSource(s.token, src)
	if stub.claims != 1 || stub.syncs != 1 {
		t.Errorf("bridge stub = %+v, want one claim and one sync", stub)
	}
}

func TestImportBridges_RealClientIsPinned(t *testing.T) {
	var bridgeHits, otherHits atomic.Int64
	var accountsPath atomic.Value
	var bridge *httptest.Server
	bridge = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bridgeHits.Add(1)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/claim/bridge-token-0123456789abcdefghijklmnop":
			fmt.Fprint(w, strings.Replace(bridge.URL, "http://", "http://user:secret@", 1)+"/simplefin")
		case r.Method == http.MethodGet && r.URL.Path == "/simplefin/accounts":
			accountsPath.Store(r.URL.Path)
			fmt.Fprint(w, `{"errors":[],"accounts":[{"id":"ACT-1","name":"Checking","currency":"USD","balance":"100.00","org":{"name":"Bank"},"transactions":[]}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer bridge.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
		http.NotFound(w, r)
	}))
	defer other.Close()

	s := newBridgeServer(t, false, []string{"Example=" + bridge.URL}, nil)
	var claimed model.ClaimSetupTokenResult
	s.data(s.token, http.MethodPost, "/api/v1/import/claim-setup-token", `{"setupToken":"bridge-token-0123456789abcdefghijklmnop","provider":"bridge:example"}`, &claimed)
	if !strings.HasPrefix(claimed.AccessUrl, "http://user:secret@127.0.0.1:") {
		t.Fatalf("claimed access URL = %q", claimed.AccessUrl)
	}
	src := s.createSource(s.token, "bridge:example", "Example")

	var accounts model.ListExternalAccountsResult
	s.data(s.token, http.MethodPost, "/api/v1/import/list-external-accounts", fmt.Sprintf(`{"sourceId":%q,"accessUrl":%q}`, src, claimed.AccessUrl), &accounts)
	if accountsPath.Load() != "/simplefin/accounts" || len(accounts.Items) != 1 || accounts.Items[0].ExternalAccountId != "ACT-1" {
		t.Fatalf("accounts = %+v, bridge path %v", accounts.Items, accountsPath.Load())
	}

	offOrigin := strings.Replace(other.URL, "http://", "http://user:secret@", 1) + "/simplefin"
	hits := bridgeHits.Load()
	status, body := s.do(http.MethodPost, "/api/v1/import/list-external-accounts", fmt.Sprintf(`{"sourceId":%q,"accessUrl":%q}`, src, offOrigin))
	want := "The saved Example connection is not valid. Reconnect Example with a new setup token."
	if status != http.StatusBadRequest || !strings.Contains(body, want) {
		t.Errorf("off-origin access URL: %d %s, want 400 %q", status, body, want)
	}
	if otherHits.Load() != 0 || bridgeHits.Load() != hits {
		t.Errorf("an off-origin access URL reached a server: other %d, bridge +%d", otherHits.Load(), bridgeHits.Load()-hits)
	}
}
