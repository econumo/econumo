package simplefin_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/imports/simplefin"
	"github.com/econumo/econumo/internal/model"
)

const bookedRow = `{"id":"TRN-1","posted":1755900000,"amount":"-12.50","payee":"Blue Bottle","description":"COFFEE"}`

var pendingRows = []string{
	bookedRow,
	`{"id":"P-1","posted":0,"transacted_at":1755899000,"amount":" -4.50 ","payee":" Corner Coffee ","description":"Card payment","pending":true}`,
	`{"id":"P-2","posted":1755900500,"amount":"-62.18","payee":"Green Grocer","description":"Card payment","pending":true}`,
	`{"id":"P-3","posted":0,"amount":"1","pending":true}`,
	`{"id":" P-4 ","posted":"soon","transacted_at":"x","amount":"-1.00","payee":7,"pending":true}`,
	`{"id":"  ","amount":"-1","pending":true}`,
	`{"id":"P-6","amount":"abc","pending":true}`,
	`{"id":"P-7","amount":12,"pending":true}`,
}

func pendingDoc(errorsJSON string, rows ...string) string {
	return `{"errors":` + errorsJSON + `,"accounts":[{"org":{"name":"Big Bank"},"id":"ACT-1","name":"Checking","currency":"USD","balance":"10.00","transactions":[` +
		strings.Join(rows, ",") + `]}]}`
}

func newPendingBridge(t *testing.T, doc string) (*httptest.Server, *[]url.Values) {
	t.Helper()
	var queries []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/simplefin/accounts" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		u, p, ok := r.BasicAuth()
		if !ok || u != "user" || p != "s3cret" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		queries = append(queries, r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(doc))
	}))
	t.Cleanup(srv.Close)
	return srv, &queries
}

func pendingAccessURL(srv *httptest.Server) string {
	return strings.Replace(srv.URL, "http://", "http://user:s3cret@", 1) + "/simplefin"
}

func pendingBridgeClient(t *testing.T, srv *httptest.Server, pending bool) *simplefin.Client {
	t.Helper()
	origin, err := model.ParseBridgeOrigin(srv.URL)
	if err != nil {
		t.Fatalf("origin: %v", err)
	}
	return simplefin.New(simplefin.Options{Origin: &origin, Pending: pending})
}

func fetchPending(t *testing.T, c *simplefin.Client, srv *httptest.Server) *imports.FetchResult {
	t.Helper()
	res, err := c.FetchTransactions(context.Background(), imports.Credential{AccessURL: pendingAccessURL(srv)}, imports.FetchRequest{})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	return res
}

func pendingByID(res *imports.FetchResult) map[string]model.ExternalPendingTransaction {
	out := map[string]model.ExternalPendingTransaction{}
	for _, p := range res.Pending {
		out[p.ID] = p
	}
	return out
}

func assertPending(t *testing.T, got, want model.ExternalPendingTransaction) {
	t.Helper()
	if got.ExternalAccountID != want.ExternalAccountID || got.ID != want.ID || got.Amount != want.Amount ||
		got.Payee != want.Payee || got.Description != want.Description {
		t.Fatalf("pending row = %+v, want %+v", got, want)
	}
	switch {
	case got.At == nil && want.At == nil:
	case got.At == nil || want.At == nil:
		t.Fatalf("pending row %q At = %v, want %v", got.ID, got.At, want.At)
	case !got.At.Equal(*want.At) || got.At.Location() != time.UTC:
		t.Fatalf("pending row %q At = %v, want %v UTC", got.ID, *got.At, *want.At)
	}
}

func TestPending_BridgeAsksOnTransactionFetchOnly(t *testing.T) {
	srv, queries := newPendingBridge(t, pendingDoc(`[]`, bookedRow))
	c := pendingBridgeClient(t, srv, true)
	cred := imports.Credential{AccessURL: pendingAccessURL(srv)}
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if _, err := c.FetchTransactions(context.Background(), cred, imports.FetchRequest{StartDate: start, EndDate: start.AddDate(0, 1, 0)}); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if _, err := c.ListAccounts(context.Background(), cred); err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(*queries) != 2 {
		t.Fatalf("requests = %d, want 2", len(*queries))
	}
	fq := (*queries)[0]
	if fq.Get("pending") != "1" || !fq.Has("start-date") || !fq.Has("end-date") {
		t.Fatalf("transaction fetch query = %v", fq)
	}
	lq := (*queries)[1]
	if lq.Get("balances-only") != "1" || lq.Has("pending") {
		t.Fatalf("account list query = %v", lq)
	}
}

func TestPending_RowsReturnedApart(t *testing.T) {
	srv, _ := newPendingBridge(t, pendingDoc(`[]`, pendingRows...))
	res := fetchPending(t, pendingBridgeClient(t, srv, true), srv)
	if len(res.Transactions) != 1 || res.Transactions[0].ID != "TRN-1" {
		t.Fatalf("transactions = %+v, want only TRN-1", res.Transactions)
	}
	if !res.PendingAsked {
		t.Fatalf("PendingAsked = false")
	}
	at1, at2 := time.Unix(1755899000, 0).UTC(), time.Unix(1755900500, 0).UTC()
	want := []model.ExternalPendingTransaction{
		{ExternalAccountID: "ACT-1", ID: "P-1", Amount: "-4.50", Payee: "Corner Coffee", Description: "Card payment", At: &at1},
		{ExternalAccountID: "ACT-1", ID: "P-2", Amount: "-62.18", Payee: "Green Grocer", Description: "Card payment", At: &at2},
		{ExternalAccountID: "ACT-1", ID: "P-3", Amount: "1"},
		{ExternalAccountID: "ACT-1", ID: "P-4", Amount: "-1.00"},
	}
	if len(res.Pending) != len(want) {
		t.Fatalf("pending = %+v, want %d rows", res.Pending, len(want))
	}
	for i := range want {
		assertPending(t, res.Pending[i], want[i])
	}
}

func TestPending_LongTextIsCut(t *testing.T) {
	long := strings.Repeat("é", 300)
	srv, _ := newPendingBridge(t, pendingDoc(`[]`, `{"id":"P-L","amount":"-1","payee":"`+long+`","description":"`+long+`","pending":true}`))
	res := fetchPending(t, pendingBridgeClient(t, srv, true), srv)
	if len(res.Pending) != 1 {
		t.Fatalf("pending = %+v", res.Pending)
	}
	p := res.Pending[0]
	if n := utf8.RuneCountInString(p.Payee); n != 255 {
		t.Fatalf("payee runes = %d, want 255", n)
	}
	if n := utf8.RuneCountInString(p.Description); n != 255 {
		t.Fatalf("description runes = %d, want 255", n)
	}
}

func TestPending_AmountBeyondMoneyScaleIsDropped(t *testing.T) {
	srv, _ := newPendingBridge(t, pendingDoc(`[]`,
		bookedRow,
		`{"id":"P-8","amount":"-4.12345678","pending":true}`,
		`{"id":"P-9","amount":"-4.123456789","pending":true}`,
	))
	res := fetchPending(t, pendingBridgeClient(t, srv, true), srv)
	if len(res.Transactions) != 1 || len(res.Pending) != 1 {
		t.Fatalf("transactions = %+v, pending = %+v; want the booked row and P-8 only", res.Transactions, res.Pending)
	}
	assertPending(t, res.Pending[0], model.ExternalPendingTransaction{ExternalAccountID: "ACT-1", ID: "P-8", Amount: "-4.12345678"})
}

func TestPending_OverlongIDIsDropped(t *testing.T) {
	srv, _ := newPendingBridge(t, pendingDoc(`[]`,
		bookedRow,
		`{"id":"`+strings.Repeat("a", 255)+`","amount":"-1","pending":true}`,
		`{"id":"`+strings.Repeat("b", 256)+`","amount":"-1","pending":true}`,
	))
	res := fetchPending(t, pendingBridgeClient(t, srv, true), srv)
	if len(res.Transactions) != 1 || len(res.Pending) != 1 || len(res.Pending[0].ID) != 255 {
		t.Fatalf("transactions = %+v, pending = %+v; want the booked row and the 255-byte id only", res.Transactions, res.Pending)
	}
}

func TestPending_HostileValuesDoNotSpoilBookedRows(t *testing.T) {
	srv, _ := newPendingBridge(t, pendingDoc(`[]`,
		bookedRow,
		`{"id":"P\u0000X","amount":"-1","pending":true}`,
		`{"id":"P-N","amount":"-1","payee":"Cor\u0000ner","description":"a\u0000b","pending":true}`,
		`{"id":"P-T","amount":"-1","transacted_at":253402300800,"posted":1755900000,"pending":true}`,
		`{"id":"P-U","amount":"-1","transacted_at":253402300800,"posted":9999999999999,"pending":true}`,
		`{"id":"P-M","amount":"-1","transacted_at":253402300799,"pending":true}`,
	))
	res := fetchPending(t, pendingBridgeClient(t, srv, true), srv)
	if len(res.Transactions) != 1 || res.Transactions[0].ID != "TRN-1" {
		t.Fatalf("transactions = %+v, want only TRN-1", res.Transactions)
	}
	if len(res.Pending) != 4 {
		t.Fatalf("pending = %+v, want 4 rows", res.Pending)
	}
	got := pendingByID(res)
	posted := time.Unix(1755900000, 0).UTC()
	maxTime := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
	for _, w := range []model.ExternalPendingTransaction{
		{ExternalAccountID: "ACT-1", ID: "P-N", Amount: "-1", Payee: "Corner", Description: "ab"},
		{ExternalAccountID: "ACT-1", ID: "P-T", Amount: "-1", At: &posted},
		{ExternalAccountID: "ACT-1", ID: "P-U", Amount: "-1"},
		{ExternalAccountID: "ACT-1", ID: "P-M", Amount: "-1", At: &maxTime},
	} {
		p, ok := got[w.ID]
		if !ok {
			t.Fatalf("pending row %q missing: %+v", w.ID, res.Pending)
		}
		assertPending(t, p, w)
	}
}

func TestPending_ErrorsReported(t *testing.T) {
	for _, tc := range []struct {
		errs     string
		warnings int
		reported bool
	}{
		{`[{"code":1}]`, 0, true},
		{`[]`, 0, false},
		{`["x"]`, 1, true},
	} {
		srv, _ := newPendingBridge(t, pendingDoc(tc.errs, bookedRow))
		res := fetchPending(t, pendingBridgeClient(t, srv, true), srv)
		if len(res.Warnings) != tc.warnings || res.ErrorsReported != tc.reported {
			t.Fatalf("errors %s: warnings = %v, ErrorsReported = %v", tc.errs, res.Warnings, res.ErrorsReported)
		}
	}
}

func TestPending_SimpleFINUnchanged(t *testing.T) {
	rows := append(append([]string{}, pendingRows...), `{"id":"P-9","posted":"soon","amount":"-1.00","pending":true}`)
	srv, queries := newPendingBridge(t, pendingDoc(`[]`, rows...))
	c := simplefin.New(simplefin.Options{AllowHTTP: true, AllowPrivateHosts: true})
	res := fetchPending(t, c, srv)
	if len(*queries) != 1 || (*queries)[0].Has("pending") {
		t.Fatalf("queries = %v, want one without pending", *queries)
	}
	if res.PendingAsked || len(res.Pending) != 0 {
		t.Fatalf("PendingAsked = %v, pending = %+v", res.PendingAsked, res.Pending)
	}
	var booked []string
	var raw []string
	for _, tx := range res.Transactions {
		if tx.ID != "" {
			booked = append(booked, tx.ID)
		} else {
			raw = append(raw, string(tx.Raw))
		}
	}
	if len(booked) != 1 || booked[0] != "TRN-1" {
		t.Fatalf("booked = %v, want [TRN-1]", booked)
	}
	if len(raw) != 3 {
		t.Fatalf("raw rows = %v, want 3", raw)
	}
	for i, id := range []string{"P-4", "P-7", "P-9"} {
		if !strings.Contains(raw[i], id) {
			t.Fatalf("raw row %d = %s, want %s", i, raw[i], id)
		}
	}
}

func TestPending_BridgeWithoutPendingOption(t *testing.T) {
	srv, queries := newPendingBridge(t, pendingDoc(`[]`, pendingRows...))
	res := fetchPending(t, pendingBridgeClient(t, srv, false), srv)
	if len(*queries) != 1 || (*queries)[0].Has("pending") {
		t.Fatalf("queries = %v, want one without pending", *queries)
	}
	if res.PendingAsked || len(res.Pending) != 0 {
		t.Fatalf("PendingAsked = %v, pending = %+v", res.PendingAsked, res.Pending)
	}
	for _, tx := range res.Transactions {
		if strings.HasPrefix(tx.ID, "P-") {
			t.Fatalf("pending row %q among transactions", tx.ID)
		}
	}
}
