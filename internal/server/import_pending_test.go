package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	appimports "github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/imports/simplefin"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

const pendingListPath = "/api/v1/import/get-pending-transaction-list"

// pendingBridge is a SimpleFIN-protocol server answering one account ACT-1
// (USD) with the booked rows and, only when asked with pending=1, the holds.
type pendingBridge struct {
	t       *testing.T
	srv     *httptest.Server
	mu      sync.Mutex
	queries []url.Values
	booked  []string
	holds   []string
	// alwaysHolds serves the holds whatever the query asked, as a SimpleFIN
	// server that ignores the parameter would.
	alwaysHolds bool
}

func newPendingBridge(t *testing.T) *pendingBridge {
	t.Helper()
	b := &pendingBridge{t: t}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/simplefin/accounts" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		b.mu.Lock()
		b.queries = append(b.queries, q)
		rows := []string{}
		if q.Get("balances-only") != "1" {
			rows = append(rows, b.booked...)
			if q.Get("pending") == "1" || b.alwaysHolds {
				rows = append(rows, b.holds...)
			}
		}
		b.mu.Unlock()
		fmt.Fprintf(w, `{"errors":[],"accounts":[{"id":"ACT-1","name":"Checking","currency":"USD","balance":"100.00","org":{"name":"Bank"},"transactions":[%s]}]}`, strings.Join(rows, ","))
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *pendingBridge) answer(booked, holds []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.booked, b.holds = booked, holds
}

func (b *pendingBridge) takeQueries() []url.Values {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.queries
	b.queries = nil
	return out
}

func (b *pendingBridge) accessURL() string {
	return strings.Replace(b.srv.URL, "http://", "http://user:secret@", 1) + "/simplefin"
}

func bookedRow(id, amount string, at time.Time) string {
	return fmt.Sprintf(`{"id":%q,"posted":%d,"amount":%q,"payee":"Shop %s","description":"Shop %s","pending":false}`, id, at.Unix(), amount, id, id)
}

func holdRow(id, amount string, at time.Time) string {
	return fmt.Sprintf(`{"id":%q,"amount":%q,"payee":"Corner Coffee","transacted_at":%d,"pending":true}`, id, amount, at.Unix())
}

// newPendingServer runs on the engine DBTEST_ENGINE selects, so the holds
// round-trip through PostgreSQL too in CI.
func newPendingServer(t *testing.T, mutate func(*config.Config), seams server.Seams) importServer {
	t.Helper()
	db := dbtest.New(t)
	f := fixture.New(t, db)
	userID := f.User(fixture.User{})
	exp := time.Now().UTC().Add(24 * time.Hour)
	full := "eco_pat_import-pending-test-full-00000000000000000"
	f.AccessToken(fixture.AccessToken{UserID: userID, Kind: "personal", TokenHash: appuser.HashAccessToken(full), ExpiresAt: &exp})
	s := importServer{t: t, db: db, f: f, user: userID, token: full}
	return s.reopen(mutate, seams)
}

func bridgeServer(t *testing.T, b *pendingBridge) importServer {
	t.Helper()
	bridge := testImportBridge(t, "Example", b.srv.URL)
	return newPendingServer(t, func(c *config.Config) {
		c.SimpleFINDisabled = true
		c.ImportBridges = []model.ImportBridge{bridge}
	}, server.Seams{})
}

type pendingCase struct {
	s       importServer
	b       *pendingBridge
	source  string
	account string
}

// connect creates the bridge source and links ACT-1 to a new owned account.
func connectPending(t *testing.T, provider string, s importServer, b *pendingBridge) pendingCase {
	t.Helper()
	account := s.f.Account(fixture.Account{UserID: s.user, Name: "Card"})
	src := s.createSource(s.token, provider, "Example")
	s.linkAccount(s.token, src, "ACT-1", account)
	return pendingCase{s: s, b: b, source: src, account: account}
}

func (c pendingCase) sync() model.SyncImportSourceResult {
	c.s.t.Helper()
	var res model.SyncImportSourceResult
	start := time.Now().UTC().AddDate(0, 0, -30).Format(model.ImportDateLayout)
	c.s.data(c.s.token, http.MethodPost, "/api/v1/import/sync-source",
		fmt.Sprintf(`{"sourceId":%q,"accessUrl":%q,"startDate":%q}`, c.source, c.b.accessURL(), start), &res)
	return res
}

func (c pendingCase) pending() []model.ImportPendingTransactionResult {
	c.s.t.Helper()
	var res model.GetImportPendingTransactionListResult
	c.s.data(c.s.token, http.MethodGet, pendingListPath, "", &res)
	if res.Items == nil {
		c.s.t.Fatal("items is null")
	}
	return res.Items
}

func (c pendingCase) transactionCount() int {
	c.s.t.Helper()
	var n int
	if err := c.s.db.Raw.QueryRow(c.s.db.Rebind(`SELECT COUNT(*) FROM transactions WHERE account_id = ?`), c.account).Scan(&n); err != nil {
		c.s.t.Fatal(err)
	}
	return n
}

// ledgerView is what a hold must never change: the account's balance and
// revision, and its downloaded transaction list.
func (c pendingCase) ledgerView() string {
	c.s.t.Helper()
	var accounts struct {
		Items []model.AccountResult `json:"items"`
	}
	c.s.data(c.s.token, http.MethodGet, "/api/v1/account/get-account-list", "", &accounts)
	var acct *model.AccountResult
	for i := range accounts.Items {
		if accounts.Items[i].Id == c.account {
			acct = &accounts.Items[i]
		}
	}
	if acct == nil {
		c.s.t.Fatalf("account %s not listed", c.account)
	}
	var txns json.RawMessage
	c.s.data(c.s.token, http.MethodGet, "/api/v1/transaction/get-account-transaction-list?accountIds="+c.account, "", &txns)
	return fmt.Sprintf("balance %s revision %d transactions %s", acct.Balance, acct.TransactionsRevision, txns)
}

func zeroCounters(r model.ImportRunResult) bool {
	return r.ImportedCount == 0 && r.MatchedCount == 0 && r.QueuedCount == 0 && r.SkippedCount == 0 && r.FailedCount == 0 && r.AmountsUpdatedCount == 0
}

func TestImportPending_RealBridgeEndToEnd(t *testing.T) {
	b := newPendingBridge(t)
	now := time.Now().UTC().Truncate(time.Second)
	b.answer([]string{bookedRow("B-1", "-12.50", now.AddDate(0, 0, -1))}, []string{holdRow("P-1", "-4.50", now.Add(-2*time.Hour))})
	c := connectPending(t, "bridge:example", bridgeServer(t, b), b)

	var accounts model.ListExternalAccountsResult
	c.s.data(c.s.token, http.MethodPost, "/api/v1/import/list-external-accounts", fmt.Sprintf(`{"sourceId":%q,"accessUrl":%q}`, c.source, b.accessURL()), &accounts)
	qs := b.takeQueries()
	if len(qs) != 1 || qs[0].Get("balances-only") != "1" || qs[0].Has("pending") {
		t.Fatalf("list-external-accounts queries = %v, want one balances-only without pending", qs)
	}

	res := c.sync()
	qs = b.takeQueries()
	if len(qs) != 1 || qs[0].Get("pending") != "1" || qs[0].Has("balances-only") {
		t.Fatalf("sync queries = %v, want one transaction fetch with pending=1", qs)
	}
	if res.PendingCount != 1 || res.Run.ImportedCount != 1 {
		t.Fatalf("sync = pendingCount %d, run %+v", res.PendingCount, res.Run)
	}
	if n := c.transactionCount(); n != 1 {
		t.Fatalf("transactions = %d, want the booked row once", n)
	}
	items := c.pending()
	if len(items) != 1 || items[0].SourceName != "Example" || items[0].Amount != "-4.50" || items[0].AccountId != c.account ||
		items[0].SourceId != c.source || items[0].Payee != "Corner Coffee" || items[0].Currency != "USD" ||
		items[0].Date != now.Add(-2*time.Hour).Format("2006-01-02 15:04:05") || items[0].CheckedAt == "" {
		t.Fatalf("pending = %+v", items)
	}
}

func TestImportPending_PendingOnlyChangesNothing(t *testing.T) {
	b := newPendingBridge(t)
	now := time.Now().UTC().Truncate(time.Second)
	c := connectPending(t, "bridge:example", bridgeServer(t, b), b)

	settle := func(holdID, bookedID string, wantTxns int) {
		t.Helper()
		b.answer(nil, []string{holdRow(holdID, "-4.50", now.Add(-2*time.Hour))})
		before := c.ledgerView()
		res := c.sync()
		if after := c.ledgerView(); after != before {
			t.Fatalf("a hold changed the ledger:\nbefore %s\nafter  %s", before, after)
		}
		if !zeroCounters(res.Run) || res.PendingCount != 1 {
			t.Fatalf("hold-only sync = pendingCount %d, run %+v", res.PendingCount, res.Run)
		}
		if items := c.pending(); len(items) != 1 || items[0].Amount != "-4.50" {
			t.Fatalf("pending = %+v", items)
		}

		b.answer([]string{bookedRow(bookedID, "-4.50", now.Add(-2*time.Hour))}, nil)
		for range 2 {
			res = c.sync()
			if res.PendingCount != 0 {
				t.Fatalf("settled sync pendingCount = %d", res.PendingCount)
			}
			if n := c.transactionCount(); n != wantTxns {
				t.Fatalf("transactions = %d, want %d", n, wantTxns)
			}
			if items := c.pending(); len(items) != 0 {
				t.Fatalf("pending after settlement = %+v", items)
			}
		}
	}
	settle("P-1", "P-1", 1)
	settle("P-2", "B-2", 2)
}

func TestImportPending_HostileHoldKeepsBookedRow(t *testing.T) {
	b := newPendingBridge(t)
	now := time.Now().UTC().Truncate(time.Second)
	posted := now.AddDate(0, 0, -1)
	b.answer([]string{bookedRow("B-1", "-12.50", now.AddDate(0, 0, -1))}, []string{
		fmt.Sprintf(`{"id":"H-1","amount":"-1.00","payee":"Bad\u0000Payee","description":"x\u0000y","transacted_at":253402300800,"posted":%d,"pending":true}`, posted.Unix()),
		`{"id":"H-2","amount":"-2.00","payee":"No date","transacted_at":253402300800,"pending":true}`,
	})
	c := connectPending(t, "bridge:example", bridgeServer(t, b), b)

	res := c.sync()
	if res.Run.ImportedCount != 1 || res.PendingCount != 2 {
		t.Fatalf("sync = pendingCount %d, run %+v", res.PendingCount, res.Run)
	}
	if n := c.transactionCount(); n != 1 {
		t.Fatalf("transactions = %d, want 1", n)
	}
	items := c.pending()
	if len(items) != 2 {
		t.Fatalf("pending = %+v", items)
	}
	byAmount := map[string]model.ImportPendingTransactionResult{}
	for _, it := range items {
		byAmount[it.Amount] = it
	}
	h1, h2 := byAmount["-1.00"], byAmount["-2.00"]
	if h1.Payee != "BadPayee" || h1.Description != "xy" || h1.Date != posted.Format("2006-01-02 15:04:05") {
		t.Fatalf("H-1 = %+v", h1)
	}
	if h2.Payee != "No date" || h2.Date != "" {
		t.Fatalf("H-2 = %+v", h2)
	}
	if items[0].Date != "" {
		t.Fatalf("undated hold must come first: %+v", items)
	}
}

func TestImportPending_ReconnectClears(t *testing.T) {
	b := newPendingBridge(t)
	now := time.Now().UTC().Truncate(time.Second)
	b.answer(nil, []string{holdRow("P-1", "-4.50", now.Add(-2*time.Hour))})
	c := connectPending(t, "bridge:example", bridgeServer(t, b), b)
	c.sync()
	if items := c.pending(); len(items) != 1 {
		t.Fatalf("pending before reconnect = %+v", items)
	}
	c.s.data(c.s.token, http.MethodPost, "/api/v1/import/create-source",
		`{"provider":"bridge:example","name":"Example","credentialCiphertext":"v1:bmV3:Y3Q="}`, nil)
	if items := c.pending(); len(items) != 0 {
		t.Fatalf("pending after reconnect = %+v", items)
	}
}

func TestImportPending_SimpleFINServerSendsNoPending(t *testing.T) {
	b := newPendingBridge(t)
	b.alwaysHolds = true
	now := time.Now().UTC().Truncate(time.Second)
	b.answer([]string{bookedRow("B-1", "-12.50", now.AddDate(0, 0, -1))}, []string{holdRow("P-1", "-4.50", now.Add(-2*time.Hour))})
	s := newPendingServer(t, func(c *config.Config) { c.SimpleFINDisabled = false }, server.Seams{
		ImportProviders: map[string]appimports.Provider{
			model.ImportProviderSimpleFIN: simplefin.New(simplefin.Options{AllowHTTP: true, AllowPrivateHosts: true}),
		},
	})
	c := connectPending(t, model.ImportProviderSimpleFIN, s, b)

	res := c.sync()
	qs := b.takeQueries()
	if len(qs) == 0 {
		t.Fatal("the SimpleFIN server was never asked")
	}
	for _, q := range qs {
		if q.Has("pending") {
			t.Fatalf("a SimpleFIN request carried pending: %v", q)
		}
	}
	if res.PendingCount != 0 || res.Run.ImportedCount != 1 {
		t.Fatalf("sync = pendingCount %d, run %+v", res.PendingCount, res.Run)
	}
	if items := c.pending(); len(items) != 0 {
		t.Fatalf("pending = %+v", items)
	}
	var stored int
	if err := s.db.Raw.QueryRow(`SELECT COUNT(*) FROM import_pending_transactions`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 0 {
		t.Fatalf("stored holds = %d, want 0", stored)
	}
}
