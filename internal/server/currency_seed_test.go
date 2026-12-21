package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

const preSeedVersion = "20261227000001"

type seedEnv struct {
	t     *testing.T
	url   string
	token string
	lang  string
}

func (e *seedEnv) call(method, path string, body any) (int, map[string]any) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = strings.NewReader(string(raw))
	}
	req, err := http.NewRequest(method, e.url+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Content-Type", "application/json")
	if e.lang != "" {
		req.Header.Set("Accept-Language", e.lang)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var env map[string]any
	if err := json.Unmarshal(b, &env); err != nil {
		e.t.Fatalf("%s: %s", path, b)
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, env
	}
	data, _ := env["data"].(map[string]any)
	return resp.StatusCode, data
}

type listedCurrency struct {
	id, scope string
	hidden    bool
}

func (e *seedEnv) currencies(code string) []listedCurrency {
	e.t.Helper()
	status, data := e.call(http.MethodGet, "/api/v1/currency/get-currency-list", nil)
	if status != 200 {
		e.t.Fatalf("get-currency-list %d: %v", status, data)
	}
	var out []listedCurrency
	for _, it := range data["items"].([]any) {
		m := it.(map[string]any)
		if m["code"] == code {
			out = append(out, listedCurrency{id: m["id"].(string), scope: m["scope"].(string), hidden: m["isHidden"] == float64(1)})
		}
	}
	return out
}

func (e *seedEnv) rates() map[string]string {
	e.t.Helper()
	status, data := e.call(http.MethodGet, "/api/v1/currency/get-currency-rate-list", nil)
	if status != 200 {
		e.t.Fatalf("get-currency-rate-list %d: %v", status, data)
	}
	out := map[string]string{}
	for _, it := range data["items"].([]any) {
		m := it.(map[string]any)
		out[m["currencyId"].(string)] = m["rate"].(string)
	}
	return out
}

// A user's custom EUR, created before the seed, keeps working next to the
// seeded global EUR: listed, rated by hand, editable and deletable.
func TestSeededGlobals_CustomCurrencyCreatedBefore(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/rates" || r.URL.Query().Get("base") != "USD" {
			http.NotFound(w, r)
			return
		}
		today := time.Now().UTC().Format("2006-01-02")
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `[{"date":%q,"base":"USD","quote":"EUR","rate":0.92}]`, today)
	}))
	t.Cleanup(provider.Close)

	db := dbtest.NewSQLiteAt(t, preSeedVersion)
	f := fixture.New(t, db)
	user := f.User(fixture.User{Name: "Me"})
	f.DefaultOptions(user)
	custom := f.Currency(fixture.Currency{Code: "EUR", Symbol: "E", Name: "My euro", UserID: user, Rate: "0.90000000"})
	db.MigrateAll(t)

	var globalEUR string
	if err := db.Raw.QueryRow(`SELECT id FROM currencies WHERE code = 'EUR' AND user_id IS NULL`).Scan(&globalEUR); err != nil {
		t.Fatalf("seeded global EUR: %v", err)
	}
	token := "eco_pat_currency-seed-test-token-00000000000000000000"
	exp := time.Now().Add(24 * time.Hour)
	f.AccessToken(fixture.AccessToken{UserID: user, Kind: "personal", TokenHash: appuser.HashAccessToken(token), ExpiresAt: &exp})

	cfg := baseTestConfig(db.Engine)
	cfg.CurrencyProvider = "frankfurter"
	cfg.CurrencyProviderURL = provider.URL
	cfg.CurrencyUpdateIntervalDays = 1
	api, _, workers, err := server.Build(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(api)
	t.Cleanup(ts.Close)
	e := &seedEnv{t: t, url: ts.URL, token: token}

	want := []listedCurrency{{id: custom, scope: "own"}, {id: globalEUR, scope: "global", hidden: true}}
	if got := e.currencies("EUR"); !sameCurrencies(got, want) {
		t.Fatalf("EUR after the seed = %+v, want %+v", got, want)
	}
	if status, data := e.call(http.MethodPost, "/api/v1/currency/show-currency", map[string]any{"id": globalEUR}); status != 200 {
		t.Fatalf("show-currency %d: %v", status, data)
	}
	want[1].hidden = false
	if got := e.currencies("EUR"); !sameCurrencies(got, want) {
		t.Fatalf("EUR after show = %+v, want %+v", got, want)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	workers.Rates.StartPolling(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for e.rates()[globalEUR] == "" {
		if time.Now().After(deadline) {
			t.Fatal("no downloaded rate on the global EUR")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	rates := e.rates()
	if rates[globalEUR] != "0.92" {
		t.Errorf("global EUR rate = %q, want the downloaded 0.92", rates[globalEUR])
	}
	if rates[custom] != "0.9" {
		t.Errorf("custom EUR rate = %q, want its typed 0.9", rates[custom])
	}

	status, data := e.call(http.MethodPost, "/api/v1/currency/update-currency", map[string]any{
		"id": custom, "name": "Old euro", "symbol": "E", "fractionDigits": 2, "rate": "0.95",
	})
	if status != 200 {
		t.Fatalf("update-currency %d: %v", status, data)
	}
	if got := e.rates()[custom]; got != "0.95" {
		t.Errorf("custom EUR rate after edit = %q", got)
	}

	status, data = e.call(http.MethodPost, "/api/v1/currency/create-currency", map[string]any{
		"code": "GBP", "name": "My pound", "symbol": "P", "fractionDigits": 2, "rate": "0.8",
	})
	fields, _ := data["errors"].(map[string]any)
	if status != 400 || fields == nil || fmt.Sprint(fields["code"]) != "[Currency already exists]" {
		t.Fatalf("create-currency GBP %d: %v", status, data)
	}
	// Only a field error carrying currency.already_exists is translated.
	e.lang = "de"
	_, data = e.call(http.MethodPost, "/api/v1/currency/create-currency", map[string]any{
		"code": "GBP", "name": "My pound", "symbol": "P", "fractionDigits": 2, "rate": "0.8",
	})
	e.lang = ""
	if fields, _ := data["errors"].(map[string]any); fmt.Sprint(fields["code"]) != "[Diese Währung existiert bereits]" {
		t.Fatalf("create-currency GBP in German: %v", data)
	}

	if status, data := e.call(http.MethodPost, "/api/v1/currency/delete-currency", map[string]any{"id": custom}); status != 200 {
		t.Fatalf("delete-currency %d: %v", status, data)
	}
	var deleted bool
	if err := db.Raw.QueryRow(`SELECT is_deleted FROM currencies WHERE id = ?`, custom).Scan(&deleted); err != nil || !deleted {
		t.Fatalf("custom EUR not deleted: %v %v", deleted, err)
	}
}

func sameCurrencies(got, want []listedCurrency) bool {
	if len(got) != len(want) {
		return false
	}
	for _, w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}
