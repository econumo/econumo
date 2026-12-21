package config

import (
	"log/slog"
	"strings"
	"testing"
)

type currencyResolveCase struct {
	name    string
	token   string
	dsn     string
	base    string
	baseSet bool

	provider, url, key, resolvedBase string
	warn                             bool
}

func TestResolveCurrencyProvider(t *testing.T) {
	cases := []currencyResolveCase{
		{name: "unset everything", provider: "frankfurter", url: "https://api.frankfurter.dev", resolvedBase: "USD"},
		{name: "unset dsn with base", base: "GBP", baseSet: true, provider: "frankfurter", url: "https://api.frankfurter.dev", resolvedBase: "GBP"},
		{name: "blank dsn counts as unset", dsn: "  ", provider: "frankfurter", url: "https://api.frankfurter.dev", resolvedBase: "USD"},

		{name: "token, no dsn", token: "tok", provider: "openexchangerates", url: "https://openexchangerates.org", key: "tok", resolvedBase: "USD"},
		{name: "token, base set", token: "tok", base: "EUR", baseSet: true, provider: "openexchangerates", url: "https://openexchangerates.org", key: "tok", resolvedBase: "EUR"},
		{name: "token wins over ecb dsn", token: "tok", dsn: "ecb://", provider: "openexchangerates", url: "https://openexchangerates.org", key: "tok", resolvedBase: "USD", warn: true},
		{name: "token ignores malformed dsn", token: "tok", dsn: "ftp://x", provider: "openexchangerates", url: "https://openexchangerates.org", key: "tok", resolvedBase: "USD", warn: true},
		{name: "token ignores unparsable dsn", token: "tok", dsn: "openexchangerates://secretkey@%zz", provider: "openexchangerates", url: "https://openexchangerates.org", key: "tok", resolvedBase: "USD", warn: true},

		{name: "frankfurter default", dsn: "frankfurter://", provider: "frankfurter", url: "https://api.frankfurter.dev", resolvedBase: "USD"},
		{name: "frankfurter dsn base", dsn: "frankfurter://?base=GBP", provider: "frankfurter", url: "https://api.frankfurter.dev", resolvedBase: "GBP"},
		{name: "frankfurter dsn base equals env base", dsn: "frankfurter://?base=GBP", base: "GBP", baseSet: true, provider: "frankfurter", url: "https://api.frankfurter.dev", resolvedBase: "GBP"},
		{name: "frankfurter env base", dsn: "frankfurter://rates.example.test", base: "CHF", baseSet: true, provider: "frankfurter", url: "https://rates.example.test", resolvedBase: "CHF"},
		{name: "frankfurter insecure mirror", dsn: "frankfurter://localhost:8080?insecure=true", provider: "frankfurter", url: "http://localhost:8080", resolvedBase: "USD"},
		{name: "frankfurter insecure false", dsn: "frankfurter://localhost:8080?insecure=false", provider: "frankfurter", url: "https://localhost:8080", resolvedBase: "USD"},
		{name: "four-letter base", dsn: "frankfurter://?base=DOGE", provider: "frankfurter", url: "https://api.frankfurter.dev", resolvedBase: "DOGE"},
		{name: "four-letter env base", base: "DOGE", baseSet: true, provider: "frankfurter", url: "https://api.frankfurter.dev", resolvedBase: "DOGE"},

		{name: "oer default host", dsn: "openexchangerates://abc@", provider: "openexchangerates", url: "https://openexchangerates.org", key: "abc", resolvedBase: "USD"},
		{name: "oer dsn base", dsn: "openexchangerates://abc@oer.example.test?base=EUR", provider: "openexchangerates", url: "https://oer.example.test", key: "abc", resolvedBase: "EUR"},
		{name: "oer env base", dsn: "openexchangerates://abc@", base: "EUR", baseSet: true, provider: "openexchangerates", url: "https://openexchangerates.org", key: "abc", resolvedBase: "EUR"},

		{name: "ecb default", dsn: "ecb://", provider: "ecb", url: "https://www.ecb.europa.eu", resolvedBase: "EUR"},
		{name: "ecb dsn base EUR", dsn: "ecb://?base=EUR", provider: "ecb", url: "https://www.ecb.europa.eu", resolvedBase: "EUR"},
		{name: "ecb env base EUR", dsn: "ecb://mirror.example.test", base: "EUR", baseSet: true, provider: "ecb", url: "https://mirror.example.test", resolvedBase: "EUR"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider, url, key, base, warn, err := resolveCurrencyProvider(tc.token, tc.dsn, tc.base, tc.baseSet)
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if provider != tc.provider || url != tc.url || key != tc.key || base != tc.resolvedBase {
				t.Errorf("got (%q, %q, %q, %q), want (%q, %q, %q, %q)", provider, url, key, base, tc.provider, tc.url, tc.key, tc.resolvedBase)
			}
			if tc.warn {
				if !strings.Contains(warn, "ECONUMO_CURRENCY_DSN") {
					t.Errorf("warn = %q, want it to name ECONUMO_CURRENCY_DSN", warn)
				}
				if strings.Contains(warn, "secretkey") || strings.Contains(warn, tc.dsn) {
					t.Errorf("warn quotes the DSN: %q", warn)
				}
			} else if warn != "" {
				t.Errorf("unexpected warn %q", warn)
			}
		})
	}
}

func TestResolveCurrencyProviderErrors(t *testing.T) {
	cases := []struct {
		dsn     string
		base    string
		baseSet bool
	}{
		{dsn: "ftp://x"},
		{dsn: "secretkey"},
		{dsn: "frankfurter:secretkey"},
		{dsn: "frankfurter://secretkey@host"},
		{dsn: "ecb://secretkey@host"},
		{dsn: "openexchangerates://host"},
		{dsn: "openexchangerates://user:secretkey@host"},
		{dsn: "openexchangerates://secretkey@%zz"},
		{dsn: "openexchangerates://:secretkey"},
		{dsn: "openexchangerates://host:secretkey"},
		{dsn: "frankfurter://host:secretkey"},
		{dsn: "openexchangerates://secretkey%zz@host"},
		{dsn: "openexchangerates://secret%zzkey@host"},
		{dsn: "frankfurter://?base=U1"},
		{dsn: "frankfurter://?base=usd"},
		{dsn: "frankfurter://?base=USDTX"},
		{dsn: "frankfurter://?base="},
		{dsn: "frankfurter://?base=USD&base=EUR"},
		{dsn: "frankfurter://?base=%zz"},
		{dsn: "frankfurter://?bse=USD"},
		{dsn: "frankfurter://host/path"},
		{dsn: "frankfurter://host#x"},
		{dsn: "frankfurter://?insecure=maybe"},
		{dsn: "frankfurter://:8080"},
		{dsn: "ecb://?base=USD"},
		{dsn: "ecb://", base: "GBP", baseSet: true},
		{dsn: "ecb://?base=EUR", base: "GBP", baseSet: true},
		{dsn: "frankfurter://?base=EUR", base: "GBP", baseSet: true},
		{dsn: "openexchangerates://secretkey@?base=EUR", base: "GBP", baseSet: true},
		{base: "usd", baseSet: true},
		{dsn: "frankfurter://", base: "U1", baseSet: true},
	}
	for _, tc := range cases {
		t.Run(tc.dsn+"|"+tc.base, func(t *testing.T) {
			_, _, _, _, _, err := resolveCurrencyProvider("", tc.dsn, tc.base, tc.baseSet)
			if err == nil {
				t.Fatal("want error, got nil")
			}
			msg := err.Error()
			if strings.Contains(msg, "secretkey") {
				t.Errorf("error leaks the key: %q", msg)
			}
			if tc.dsn != "" && !strings.HasSuffix(tc.dsn, "://") && strings.Contains(msg, tc.dsn) {
				t.Errorf("error quotes the DSN: %q", msg)
			}
		})
	}
}

func TestLoad_CurrencyProviderDefault(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("OPEN_EXCHANGE_RATES_TOKEN", "")
	t.Setenv("ECONUMO_CURRENCY_DSN", "")
	t.Setenv("ECONUMO_CURRENCY_BASE", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.CurrencyProvider != "frankfurter" || c.CurrencyProviderURL != "https://api.frankfurter.dev" || c.CurrencyAPIKey != "" || c.CurrencyBase != "USD" {
		t.Fatalf("got (%q, %q, %q, %q)", c.CurrencyProvider, c.CurrencyProviderURL, c.CurrencyAPIKey, c.CurrencyBase)
	}
}

func TestLoad_CurrencyTokenKeepsOpenExchangeRates(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("OPEN_EXCHANGE_RATES_TOKEN", "tok")
	t.Setenv("ECONUMO_CURRENCY_DSN", "openexchangerates://secretkey@%zz")
	t.Setenv("ECONUMO_CURRENCY_BASE", "EUR")
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	h := &recordingHandler{}
	slog.SetDefault(slog.New(h))
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.CurrencyProvider != "openexchangerates" || c.CurrencyAPIKey != "tok" || c.OpenExchangeRatesToken != "tok" || c.CurrencyBase != "EUR" {
		t.Fatalf("got (%q, %q, %q, %q)", c.CurrencyProvider, c.CurrencyAPIKey, c.OpenExchangeRatesToken, c.CurrencyBase)
	}
	var warned bool
	for _, r := range h.records {
		text := r.Message
		r.Attrs(func(a slog.Attr) bool {
			text += " " + a.Key + "=" + a.Value.String()
			return true
		})
		if strings.Contains(text, "secretkey") {
			t.Fatalf("log record leaks the DSN: %q", text)
		}
		if r.Level == slog.LevelWarn && strings.Contains(text, "ECONUMO_CURRENCY_DSN") {
			warned = true
		}
	}
	if !warned {
		t.Fatal("want a WARN naming ECONUMO_CURRENCY_DSN")
	}
}

func TestLoad_CurrencyDSNErrorFailsBoot(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("OPEN_EXCHANGE_RATES_TOKEN", "")
	t.Setenv("ECONUMO_CURRENCY_DSN", "frankfurter://secretkey@host")
	_, err := Load()
	if err == nil || strings.Contains(err.Error(), "secretkey") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoad_DesktopCurrencyDefaults(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("PORT", "0")
	t.Setenv("ECONUMO_MODE", "desktop")
	t.Setenv("OPEN_EXCHANGE_RATES_TOKEN", "")
	t.Setenv("ECONUMO_CURRENCY_DSN", "")
	t.Setenv("ECONUMO_CURRENCY_BASE", "")
	t.Setenv("ECONUMO_CURRENCY_UPDATE_INTERVAL", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.CurrencyProvider != "frankfurter" || c.CurrencyBase != "USD" || c.CurrencyUpdateIntervalDays != 1 {
		t.Fatalf("got (%q, %q, %d)", c.CurrencyProvider, c.CurrencyBase, c.CurrencyUpdateIntervalDays)
	}
}

func TestLoad_CurrencyBaseWhitespace(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("OPEN_EXCHANGE_RATES_TOKEN", "")
	t.Setenv("ECONUMO_CURRENCY_DSN", "")
	for raw, want := range map[string]string{" EUR ": "EUR", "   ": "USD"} {
		t.Setenv("ECONUMO_CURRENCY_BASE", raw)
		c, err := Load()
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if c.CurrencyBase != want {
			t.Errorf("%q: CurrencyBase = %q, want %q", raw, c.CurrencyBase, want)
		}
	}
}

func TestResolveCurrencyInterval(t *testing.T) {
	cases := []struct {
		name, token, dsn, env string
		want                  int
	}{
		{name: "neither", want: 1},
		{name: "no dsn, env", env: "3", want: 3},
		{name: "env off", env: "0", want: 0},
		{name: "blank env counts as unset", env: "  ", want: 1},
		{name: "dsn without interval", dsn: "ecb://", want: 1},
		{name: "dsn only", dsn: "frankfurter://?interval=7", want: 7},
		{name: "dsn off", dsn: "ecb://?interval=0", want: 0},
		{name: "dsn max", dsn: "frankfurter://?base=GBP&interval=31", want: 31},
		{name: "oer dsn", dsn: "openexchangerates://secretkey@?interval=2", want: 2},
		{name: "env only next to a dsn", dsn: "ecb://", env: "5", want: 5},
		{name: "both equal", dsn: "ecb://?interval=3", env: "3", want: 3},
		{name: "token ignores the dsn interval", token: "tok", dsn: "frankfurter://?interval=9", want: 1},
		{name: "token keeps the env", token: "tok", dsn: "frankfurter://?interval=9", env: "4", want: 4},
		{name: "token ignores a bad dsn interval", token: "tok", dsn: "frankfurter://?interval=x", want: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveCurrencyInterval(tc.token, tc.dsn, tc.env)
			if err != nil || got != tc.want {
				t.Fatalf("got %d, %v; want %d", got, err, tc.want)
			}
		})
	}
}

func TestResolveCurrencyIntervalErrors(t *testing.T) {
	cases := []struct {
		name, dsn, env, mention string
	}{
		{name: "differ", dsn: "openexchangerates://secretkey@?interval=2", env: "3", mention: "ECONUMO_CURRENCY_UPDATE_INTERVAL"},
		{name: "not a number", dsn: "openexchangerates://secretkey@?interval=daily"},
		{name: "negative", dsn: "frankfurter://?interval=-1"},
		{name: "plus sign", dsn: "frankfurter://?interval=+1"},
		{name: "fraction", dsn: "frankfurter://?interval=1.5"},
		{name: "over 31", dsn: "frankfurter://?interval=32"},
		{name: "empty", dsn: "frankfurter://?interval="},
		{name: "repeated", dsn: "frankfurter://?interval=1&interval=1"},
		{name: "bad env", env: "abc", mention: "ECONUMO_CURRENCY_UPDATE_INTERVAL"},
		{name: "env over 31", env: "32", mention: "ECONUMO_CURRENCY_UPDATE_INTERVAL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveCurrencyInterval("", tc.dsn, tc.env)
			if err == nil && tc.dsn != "" {
				// a malformed interval may be refused by the provider resolution instead
				_, _, _, _, _, err = resolveCurrencyProvider("", tc.dsn, "", false)
			}
			if err == nil {
				t.Fatal("want error, got nil")
			}
			msg := err.Error()
			if strings.Contains(msg, "secretkey") || (tc.dsn != "" && strings.Contains(msg, tc.dsn)) {
				t.Errorf("error quotes the DSN: %q", msg)
			}
			if tc.mention != "" && !strings.Contains(msg, tc.mention) {
				t.Errorf("error %q does not name %s", msg, tc.mention)
			}
			if tc.name == "differ" && !strings.Contains(msg, "ECONUMO_CURRENCY_DSN") {
				t.Errorf("error %q does not name ECONUMO_CURRENCY_DSN", msg)
			}
		})
	}
}

func TestLoad_CurrencyIntervalFromDSN(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("OPEN_EXCHANGE_RATES_TOKEN", "")
	t.Setenv("ECONUMO_CURRENCY_BASE", "")
	t.Setenv("ECONUMO_CURRENCY_UPDATE_INTERVAL", "")
	for dsn, want := range map[string]int{
		"": 1, "ecb://": 1, "ecb://?interval=0": 0, "frankfurter://?interval=7": 7,
		// the .env.example lines, with a key in place of <app-id>
		"frankfurter://?base=USD&interval=1": 1, "ecb://?interval=1": 1,
		"openexchangerates://abc123@?base=USD&interval=1": 1,
	} {
		t.Setenv("ECONUMO_CURRENCY_DSN", dsn)
		c, err := Load()
		if err != nil {
			t.Fatalf("%q: %v", dsn, err)
		}
		if c.CurrencyUpdateIntervalDays != want {
			t.Errorf("%q: interval = %d, want %d", dsn, c.CurrencyUpdateIntervalDays, want)
		}
	}
	t.Setenv("ECONUMO_CURRENCY_DSN", "frankfurter://?interval=7")
	t.Setenv("ECONUMO_CURRENCY_UPDATE_INTERVAL", "2")
	if _, err := Load(); err == nil {
		t.Fatal("a DSN interval differing from ECONUMO_CURRENCY_UPDATE_INTERVAL booted")
	}
}

func TestRatesProvider(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{"frankfurter", Config{CurrencyUpdateIntervalDays: 1, CurrencyProvider: CurrencyProviderFrankfurter}, "frankfurter"},
		{"ecb", Config{CurrencyUpdateIntervalDays: 7, CurrencyProvider: CurrencyProviderECB}, "ecb"},
		{"openexchangerates", Config{CurrencyUpdateIntervalDays: 1, CurrencyProvider: CurrencyProviderOpenExchangeRates, CurrencyAPIKey: "k"}, "openexchangerates"},
		{"openexchangerates without key", Config{CurrencyUpdateIntervalDays: 1, CurrencyProvider: CurrencyProviderOpenExchangeRates}, ""},
		{"zero config with token", Config{CurrencyUpdateIntervalDays: 1, OpenExchangeRatesToken: "t"}, "openexchangerates"},
		{"zero config without token", Config{CurrencyUpdateIntervalDays: 1}, ""},
		{"updates off, cron still downloads", Config{CurrencyProvider: CurrencyProviderECB}, "ecb"},
	}
	for _, c := range cases {
		if got := c.cfg.RatesProvider(); got != c.want {
			t.Errorf("%s: RatesProvider() = %q, want %q", c.name, got, c.want)
		}
	}
}
