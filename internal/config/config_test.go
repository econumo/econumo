package config

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
)

func TestDriverFromURL(t *testing.T) {
	cases := []struct {
		url     string
		want    string
		wantErr bool
	}{
		{"sqlite:///var/db/db.sqlite", "sqlite", false},
		{"sqlite://relative.sqlite", "sqlite", false},
		{"postgresql://u:p@localhost:5432/econumo?sslmode=disable", "postgresql", false},
		{"postgres://u:p@localhost/econumo", "postgresql", false},
		{"SQLITE:///x.sqlite", "sqlite", false}, // scheme is case-insensitive
		{"mysql://localhost/db", "", true},      // unsupported engine
		{"/var/db/db.sqlite", "", true},         // no scheme
		{"", "", true},
	}
	for _, tc := range cases {
		got, err := driverFromURL(tc.url)
		if tc.wantErr {
			if err == nil {
				t.Errorf("driverFromURL(%q) = %q, want error", tc.url, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("driverFromURL(%q) unexpected error: %v", tc.url, err)
			continue
		}
		if got != tc.want {
			t.Errorf("driverFromURL(%q) = %q, want %q", tc.url, got, tc.want)
		}
	}
}

func TestParseMailerDSN(t *testing.T) {
	cases := []struct {
		name    string
		dsn     string
		want    mailerDSN
		wantErr bool
	}{
		{name: "empty defaults to console", dsn: "", want: mailerDSN{provider: "console"}},
		{name: "blank defaults to console", dsn: "   ", want: mailerDSN{provider: "console"}},
		{name: "console scheme", dsn: "console://", want: mailerDSN{provider: "console"}},
		{name: "log scheme", dsn: "log://", want: mailerDSN{provider: "console"}},
		{name: "console with envelope", dsn: "console://?from=a@x.test&reply_to=b@x.test", want: mailerDSN{provider: "console", from: "a@x.test", replyTo: "b@x.test"}},
		{name: "resend with key", dsn: "resend://re_Abc_123", want: mailerDSN{provider: "resend", apiKey: "re_Abc_123"}},
		{name: "resend with envelope", dsn: "resend://re_Abc_123?from=a@x.test&reply_to=b@x.test", want: mailerDSN{provider: "resend", apiKey: "re_Abc_123", from: "a@x.test", replyTo: "b@x.test"}},
		{name: "scheme is case-insensitive", dsn: "RESEND://re_Abc_123", want: mailerDSN{provider: "resend", apiKey: "re_Abc_123"}},
		{name: "resend without key errors", dsn: "resend://", wantErr: true},
		{name: "smtp with credentials", dsn: "smtp://user%40x.test:p%40ss%2Fw@mail.x.test:2525?from=a@x.test&reply_to=b@x.test",
			want: mailerDSN{provider: "smtp", from: "a@x.test", replyTo: "b@x.test", smtpHost: "mail.x.test", smtpPort: "2525", smtpUsername: "user@x.test", smtpPassword: "p@ss/w"}},
		{name: "smtp without credentials or port", dsn: "smtp://relay?from=a@x.test",
			want: mailerDSN{provider: "smtp", from: "a@x.test", smtpHost: "relay"}},
		{name: "smtps is implicit TLS", dsn: "smtps://u:p@mail.x.test?from=a@x.test",
			want: mailerDSN{provider: "smtp", from: "a@x.test", smtpHost: "mail.x.test", smtpUsername: "u", smtpPassword: "p", smtpImplicitTLS: true}},
		{name: "smtp insecure", dsn: "smtp://postfix:25?from=a@x.test&insecure=true",
			want: mailerDSN{provider: "smtp", from: "a@x.test", smtpHost: "postfix", smtpPort: "25", smtpInsecure: true}},
		{name: "smtp ipv6 host", dsn: "smtp://[::1]:25?from=a@x.test",
			want: mailerDSN{provider: "smtp", from: "a@x.test", smtpHost: "::1", smtpPort: "25"}},
		{name: "smtp without from errors", dsn: "smtp://mail.x.test", wantErr: true},
		{name: "smtp without host errors", dsn: "smtp://?from=a@x.test", wantErr: true},
		{name: "smtp bad port errors", dsn: "smtp://mail.x.test:0?from=a@x.test", wantErr: true},
		{name: "smtp bad insecure errors", dsn: "smtp://mail.x.test?from=a@x.test&insecure=yes", wantErr: true},
		{name: "unsupported scheme errors", dsn: "mailjet+api://key", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseMailerDSN(tc.dsn)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseMailerDSN(%q) = %+v, want error", tc.dsn, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseMailerDSN(%q) unexpected error: %v", tc.dsn, err)
			}
			if got != tc.want {
				t.Errorf("parseMailerDSN(%q) = %+v, want %+v", tc.dsn, got, tc.want)
			}
		})
	}
}

func TestParseMailerDSN_ErrorsDoNotLeakSecrets(t *testing.T) {
	for _, dsn := range []string{
		"smtp://user:s3cret@mail.x.test",              // missing from
		"smtp://user:s3cret@mail.x.test:99999?from=a", // bad port
		"smtp://user:s3cret@mail.x.test\x7f",          // malformed
		"smtp://user:s3cret@%zz",                      // malformed
		"re-s3cret:x",                                 // key read as the scheme
		"user-s3cret:pass@mail.x.test",                // no "//"
		"smtp://mail.x.test?from=a&insecure=s3cret",   // misplaced value
		"smtp://mail.x.test:93000000?from=a",          // a numeric secret read as the port
	} {
		_, err := parseMailerDSN(dsn)
		if err == nil {
			t.Fatalf("parseMailerDSN(%q) want error", dsn)
		}
		if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("error for %q leaks the password: %v", dsn, err)
		}
	}
}

func TestDriverFromURL_ErrorsDoNotLeakSecrets(t *testing.T) {
	for _, url := range []string{
		"u:s3cret@localhost:5432/econumo", // no scheme
		"pg-s3cret://localhost/econumo",   // unsupported scheme
	} {
		_, err := driverFromURL(url)
		if err == nil {
			t.Fatalf("driverFromURL(%q) want error", url)
		}
		if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("error for %q leaks the secret: %v", url, err)
		}
	}
}

func TestGetStringList(t *testing.T) {
	const key = "ECONUMO_TEST_STRING_LIST"
	def := []string{"d"}

	cases := []struct {
		name string
		set  bool
		val  string
		want []string
	}{
		{"unset returns default", false, "", def},
		{"empty returns default", true, "", def},
		{"all-empty returns default", true, " , , ", def},
		{"simple list", true, "a,b", []string{"a", "b"}},
		{"trims and drops empties", true, " a , ,b ", []string{"a", "b"}},
		{"single value", true, "https://app.example.com", []string{"https://app.example.com"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.set {
				t.Setenv(key, tc.val)
			} else {
				os.Unsetenv(key)
			}
			got := getStringList(key, def)
			if len(got) != len(tc.want) {
				t.Fatalf("getStringList(%q) = %v, want %v", tc.val, got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("getStringList(%q) = %v, want %v", tc.val, got, tc.want)
				}
			}
		})
	}
}

func TestLoad_ClientIP(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")

	t.Setenv("ECONUMO_CLIENT_IP_TRUSTED_PROXIES", "173.245.48.0/20, 2400:cb00::/32, 127.0.0.1")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.ClientIPHeader != "X-Forwarded-For" {
		t.Fatalf("default header = %q", c.ClientIPHeader)
	}
	if len(c.ClientIPTrustedProxies) != 3 || c.ClientIPTrustedProxies[2].String() != "127.0.0.1/32" {
		t.Fatalf("proxies = %v", c.ClientIPTrustedProxies)
	}

	t.Setenv("ECONUMO_CLIENT_IP_HEADER", "CF-Connecting-IP")
	if c, err = Load(); err != nil || c.ClientIPHeader != "CF-Connecting-IP" {
		t.Fatalf("header = %q, err = %v", c.ClientIPHeader, err)
	}

	t.Setenv("ECONUMO_CLIENT_IP_TRUSTED_PROXIES", "")
	if c, err = Load(); err != nil || c.ClientIPHeader != "CF-Connecting-IP" || len(c.ClientIPTrustedProxies) != 0 {
		t.Fatalf("header alone: header = %q, proxies = %v, err = %v", c.ClientIPHeader, c.ClientIPTrustedProxies, err)
	}

	for name, env := range map[string][2]string{
		"bad header": {"not a header", "127.0.0.1"},
		"bad proxy":  {"CF-Connecting-IP", "cloudflare"},
	} {
		t.Setenv("ECONUMO_CLIENT_IP_HEADER", env[0])
		t.Setenv("ECONUMO_CLIENT_IP_TRUSTED_PROXIES", env[1])
		if _, err := Load(); err == nil {
			t.Fatalf("%s must fail at boot", name)
		}
	}
}

func TestParseProxyRange(t *testing.T) {
	for in, want := range map[string]string{
		"173.245.48.7/20":     "173.245.48.0/20",
		"127.0.0.1":           "127.0.0.1/32",
		"2400:cb00::/32":      "2400:cb00::/32",
		"::ffff:127.0.0.1":    "127.0.0.1/32",
		"::ffff:10.0.0.0/104": "10.0.0.0/8",
	} {
		if p, err := parseProxyRange(in); err != nil || p.String() != want {
			t.Errorf("%s = %v, %v, want %s", in, p, err, want)
		}
	}
	for _, in := range []string{"fe80::1%eth0", "::ffff:0:0/90", "cloudflare"} {
		if p, err := parseProxyRange(in); err == nil {
			t.Errorf("%s = %v, want an error", in, p)
		}
	}
}

func TestLoad_RateLimitDefaults(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.RateLimitLogin != 5 || c.RateLimitReset != 5 || c.RateLimitRemind != 3 || c.RateLimitRegister != 5 {
		t.Fatalf("per-endpoint defaults = %d/%d/%d/%d, want 5/5/3/5",
			c.RateLimitLogin, c.RateLimitReset, c.RateLimitRemind, c.RateLimitRegister)
	}
	if c.RateLimitWindow != 15*time.Minute {
		t.Fatalf("window = %v, want 15m", c.RateLimitWindow)
	}
	if c.RateLimitIP != 60 {
		t.Fatalf("ip = %d, want 60", c.RateLimitIP)
	}
	if c.RateLimitIngest != 60 {
		t.Fatalf("ingest = %d, want 60", c.RateLimitIngest)
	}
	if c.RateLimitClaimSetupToken != 5 || c.RateLimitSync != 10 || c.RateLimitPreviewRule != 120 {
		t.Fatalf("claim/sync/preview = %d/%d/%d, want 5/10/120",
			c.RateLimitClaimSetupToken, c.RateLimitSync, c.RateLimitPreviewRule)
	}
	if c.RateLimitBridgeStart != 30 || c.RateLimitBridgeAnswer != 60 || c.RateLimitBridgeSearch != 120 {
		t.Fatalf("bridge start/answer/search = %d/%d/%d, want 30/60/120", c.RateLimitBridgeStart, c.RateLimitBridgeAnswer, c.RateLimitBridgeSearch)
	}
}

func TestLoad_RateLimitOverridesAndDisable(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_RATE_LIMIT_LOGIN", "10")
	t.Setenv("ECONUMO_RATE_LIMIT_RESET", "0") // 0 = disabled
	t.Setenv("ECONUMO_RATE_LIMIT_REMIND", "7")
	t.Setenv("ECONUMO_RATE_LIMIT_REGISTER", "8")
	t.Setenv("ECONUMO_RATE_LIMIT_WINDOW", "1h30m")
	t.Setenv("ECONUMO_RATE_LIMIT_IP", "0")
	t.Setenv("ECONUMO_RATE_LIMIT_INGEST", "0")
	t.Setenv("ECONUMO_RATE_LIMIT_CLAIM_SETUP_TOKEN", "0")
	t.Setenv("ECONUMO_RATE_LIMIT_SYNC", "2")
	t.Setenv("ECONUMO_RATE_LIMIT_BRIDGE_START", "3")
	t.Setenv("ECONUMO_RATE_LIMIT_BRIDGE_ANSWER", "4")
	t.Setenv("ECONUMO_RATE_LIMIT_BRIDGE_SEARCH", "5")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.RateLimitLogin != 10 || c.RateLimitReset != 0 || c.RateLimitRemind != 7 || c.RateLimitRegister != 8 {
		t.Fatalf("overrides not applied: %+v", c)
	}
	if c.RateLimitWindow != 90*time.Minute || c.RateLimitIP != 0 || c.RateLimitIngest != 0 {
		t.Fatalf("window/ip/ingest overrides not applied: %v / %d / %d", c.RateLimitWindow, c.RateLimitIP, c.RateLimitIngest)
	}
	if c.RateLimitClaimSetupToken != 0 || c.RateLimitSync != 2 {
		t.Fatalf("claim/sync overrides not applied: %d / %d", c.RateLimitClaimSetupToken, c.RateLimitSync)
	}
	if c.RateLimitBridgeStart != 3 || c.RateLimitBridgeAnswer != 4 || c.RateLimitBridgeSearch != 5 {
		t.Fatalf("bridge overrides not applied: %d / %d / %d", c.RateLimitBridgeStart, c.RateLimitBridgeAnswer, c.RateLimitBridgeSearch)
	}
}

func TestLoad_RateLimitApp(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.RateLimitApp != 300 {
		t.Fatalf("app ceiling default = %d, want 300", c.RateLimitApp)
	}
	t.Setenv("ECONUMO_RATE_LIMIT_APP", "0")
	if c, err = Load(); err != nil || c.RateLimitApp != 0 {
		t.Fatalf("ECONUMO_RATE_LIMIT_APP=0: %d %v, want 0 (off)", c.RateLimitApp, err)
	}
	t.Setenv("ECONUMO_RATE_LIMIT_APP", "abc")
	if _, err := Load(); err == nil {
		t.Fatal("ECONUMO_RATE_LIMIT_APP=abc must fail boot")
	}
}

func TestLoad_RateLimitBadValuesFailBoot(t *testing.T) {
	cases := []struct {
		name string
		key  string
		bad  string
	}{
		{"LOGIN_non-numeric", "ECONUMO_RATE_LIMIT_LOGIN", "five"},
		{"IP_negative", "ECONUMO_RATE_LIMIT_IP", "-1"},
		{"WINDOW_unparseable", "ECONUMO_RATE_LIMIT_WINDOW", "15minutes"},
		{"WINDOW_zero", "ECONUMO_RATE_LIMIT_WINDOW", "0"},
		{"WINDOW_negative", "ECONUMO_RATE_LIMIT_WINDOW", "-5m"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
			t.Setenv(tc.key, tc.bad)
			if _, err := Load(); err == nil {
				t.Fatalf("Load() with %s=%q succeeded, want boot error", tc.key, tc.bad)
			}
		})
	}
}

func TestLoadLogLevel(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")

	// Default when unset.
	t.Setenv("ECONUMO_LOG_LEVEL", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LogLevel != "info" {
		t.Errorf("default LogLevel = %q, want %q", cfg.LogLevel, "info")
	}

	// Honored when set.
	t.Setenv("ECONUMO_LOG_LEVEL", "debug")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want %q", cfg.LogLevel, "debug")
	}
}

func TestLoad_CheckUpdates(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.CheckUpdates {
		t.Fatal("CheckUpdates default = false, want true")
	}
	t.Setenv("ECONUMO_CHECK_UPDATES", "false")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.CheckUpdates {
		t.Fatal("CheckUpdates with ECONUMO_CHECK_UPDATES=false = true, want false")
	}
}

func TestLoad_Analytics(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.Analytics {
		t.Fatal("Analytics default = false, want true")
	}
	t.Setenv("ECONUMO_ANALYTICS", "false")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Analytics {
		t.Fatal("Analytics with ECONUMO_ANALYTICS=false = true, want false")
	}
	// Strict parse: a typo while trying to disable analytics fails at boot
	// rather than silently leaving it enabled.
	t.Setenv("ECONUMO_ANALYTICS", "flase")
	if _, err = Load(); err == nil {
		t.Fatal("Load with ECONUMO_ANALYTICS=flase: err = nil, want boot error")
	}
}

func TestLoad_Trial(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.TrialDays != 0 {
		t.Fatalf("TrialDays default = %d, want 0", c.TrialDays)
	}
	t.Setenv("ECONUMO_TRIAL", "30")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.TrialDays != 30 {
		t.Fatalf("TrialDays with ECONUMO_TRIAL=30 = %d, want 30", c.TrialDays)
	}
	t.Setenv("ECONUMO_TRIAL", "none")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.TrialDays != 0 {
		t.Fatalf("TrialDays with ECONUMO_TRIAL=none = %d, want 0", c.TrialDays)
	}
	// The removed calendar-span literal now fails at boot.
	t.Setenv("ECONUMO_TRIAL", "end-of-next-month")
	if _, err = Load(); err == nil {
		t.Fatal("Load with ECONUMO_TRIAL=end-of-next-month: err = nil, want boot error")
	}
	// Non-numeric and negative values fail at boot.
	t.Setenv("ECONUMO_TRIAL", "weekly")
	if _, err = Load(); err == nil {
		t.Fatal("Load with ECONUMO_TRIAL=weekly: err = nil, want boot error")
	}
	t.Setenv("ECONUMO_TRIAL", "-5")
	if _, err = Load(); err == nil {
		t.Fatal("Load with ECONUMO_TRIAL=-5: err = nil, want boot error")
	}
}

func TestLoad_SPAOverrides(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.AllowCustomAPI != nil {
		t.Fatal("AllowCustomAPI default != nil, want nil (leave the dist value)")
	}
	t.Setenv("ECONUMO_ALLOW_CUSTOM_API", "false")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.AllowCustomAPI == nil || *c.AllowCustomAPI {
		t.Fatal("AllowCustomAPI = nil or true, want false")
	}
	t.Setenv("ECONUMO_ALLOW_CUSTOM_API", "maybe")
	if _, err = Load(); err == nil {
		t.Fatal("Load with ECONUMO_ALLOW_CUSTOM_API=maybe: err = nil, want boot error")
	}
}

func TestLoad_LiltagAndVersionOverrides(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/econumo-test.sqlite")

	// Unset = empty, so the embedded econumo-config.js defaults stay in place.
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LiltagConfigURL != "" || cfg.LiltagCacheTTL != "" || cfg.Version != "" {
		t.Fatalf("unset: liltag/version overrides should be empty, got url=%q ttl=%q version=%q",
			cfg.LiltagConfigURL, cfg.LiltagCacheTTL, cfg.Version)
	}

	t.Setenv("ECONUMO_LILTAG_CONFIG_URL", "https://cdn.example/liltag.json")
	t.Setenv("ECONUMO_LILTAG_CACHE_TTL", "3600")
	t.Setenv("ECONUMO_VERSION", "demo-42")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LiltagConfigURL != "https://cdn.example/liltag.json" || cfg.LiltagCacheTTL != "3600" || cfg.Version != "demo-42" {
		t.Fatalf("set: got url=%q ttl=%q version=%q", cfg.LiltagConfigURL, cfg.LiltagCacheTTL, cfg.Version)
	}
}

func TestLoad_AdminRequiresBothOrNeither(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_ADMIN_PORT", "9090")
	if _, err := Load(); err == nil {
		t.Fatal("port without token must fail at boot")
	}
}

func TestLoad_AdminTokenMinimumLength(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_ADMIN_PORT", "9090")
	t.Setenv("ECONUMO_ADMIN_TOKEN", "tooshort")
	if _, err := Load(); err == nil {
		t.Fatal("a token under 32 chars must fail at boot")
	}
}

func TestLoad_AdminBothSet(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_ADMIN_PORT", "9090")
	t.Setenv("ECONUMO_ADMIN_TOKEN", strings.Repeat("k", 32))
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.AdminPort != "9090" || len(c.AdminToken) != 32 {
		t.Fatalf("AdminPort=%q AdminToken len=%d", c.AdminPort, len(c.AdminToken))
	}
}

func TestLoad_AdminDefaultsEmpty(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.AdminPort != "" || c.AdminToken != "" || c.BillingURL != "" {
		t.Fatalf("want all empty by default, got %q %q %q", c.AdminPort, c.AdminToken, c.BillingURL)
	}
}

func TestLoad_BillingURLRequiresAdminToken(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_BILLING_URL", "https://pay.example.test/cloud/")
	if _, err := Load(); err == nil {
		t.Fatal("billing URL without an admin token (the HMAC key) must fail at boot")
	}
}

func TestLoad_BillingURLMustBeAbsolute(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_ADMIN_PORT", "9090")
	t.Setenv("ECONUMO_ADMIN_TOKEN", strings.Repeat("k", 32))
	t.Setenv("ECONUMO_BILLING_URL", "/cloud")
	if _, err := Load(); err == nil {
		t.Fatal("a non-absolute billing URL must fail at boot")
	}
}

func TestLoad_BillingURLAccepted(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_ADMIN_PORT", "9090")
	t.Setenv("ECONUMO_ADMIN_TOKEN", strings.Repeat("k", 32))
	t.Setenv("ECONUMO_BILLING_URL", "https://pay.example.test/cloud/")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.BillingURL != "https://pay.example.test/cloud/" {
		t.Fatalf("BillingURL = %q", c.BillingURL)
	}
}

func TestLoad_AppURL(t *testing.T) {
	// Both http and https are accepted (no signed token in an app link, so no
	// https-for-remote-hosts rule), and the value is stored verbatim.
	for _, v := range []string{"https://money.example.test", "http://192.168.1.10:8181"} {
		t.Run(v, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
			t.Setenv("ECONUMO_URL", v)
			c, err := Load()
			if err != nil {
				t.Fatal(err)
			}
			if c.AppURL != v {
				t.Fatalf("AppURL = %q, want %q", c.AppURL, v)
			}
		})
	}

	// Unset leaves it empty (no link appended to emails).
	t.Run("unset", func(t *testing.T) {
		t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
		c, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if c.AppURL != "" {
			t.Fatalf("AppURL = %q, want empty", c.AppURL)
		}
	})

	// A relative or scheme-less value fails at boot.
	for _, v := range []string{"/app", "money.example.test", "ftp://x.test"} {
		t.Run("reject "+v, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
			t.Setenv("ECONUMO_URL", v)
			if _, err := Load(); err == nil {
				t.Fatalf("ECONUMO_URL=%q must fail at boot", v)
			}
		})
	}
}

// The billing URL is followed by users' browsers carrying the signed handoff
// token in the query string; a remote http portal would expose tokens in
// transit. Loopback stays allowed so portal development against a real
// backend works.
func TestLoad_BillingURLRequiresHTTPSForRemoteHosts(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_ADMIN_PORT", "9090")
	t.Setenv("ECONUMO_ADMIN_TOKEN", strings.Repeat("k", 32))
	t.Setenv("ECONUMO_BILLING_URL", "http://pay.example.test/cloud/")
	if _, err := Load(); err == nil {
		t.Fatal("a remote http billing URL must fail at boot")
	}
}

func TestLoad_BillingURLAllowsLoopbackHTTP(t *testing.T) {
	for _, v := range []string{
		"http://localhost:3000/cloud/",
		"http://127.0.0.1:3000/",
		"http://[::1]:3000/",
	} {
		t.Run(v, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
			t.Setenv("ECONUMO_ADMIN_PORT", "9090")
			t.Setenv("ECONUMO_ADMIN_TOKEN", strings.Repeat("k", 32))
			t.Setenv("ECONUMO_BILLING_URL", v)
			c, err := Load()
			if err != nil {
				t.Fatalf("loopback http rejected: %v", err)
			}
			if c.BillingURL != v {
				t.Fatalf("BillingURL = %q", c.BillingURL)
			}
		})
	}
}

func TestLoad_EmailVerification(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/test.sqlite")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.EmailVerification {
		t.Error("EmailVerification should default to false")
	}
	if cfg.RateLimitVerifyEmail != 3 {
		t.Errorf("RateLimitVerifyEmail = %d, want default 3", cfg.RateLimitVerifyEmail)
	}
	if cfg.RateLimitConfirmEmail != 5 {
		t.Errorf("RateLimitConfirmEmail = %d, want default 5", cfg.RateLimitConfirmEmail)
	}

	t.Setenv("ECONUMO_EMAIL_VERIFICATION", "true")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load with flag: %v", err)
	}
	if !cfg.EmailVerification {
		t.Error("EmailVerification should be true")
	}

	t.Setenv("ECONUMO_EMAIL_VERIFICATION", "banana")
	if _, err := Load(); err == nil {
		t.Error("malformed ECONUMO_EMAIL_VERIFICATION must fail at boot")
	}
}

func TestLoad_CurrencyUpdateInterval(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")

	t.Setenv("ECONUMO_CURRENCY_UPDATE_INTERVAL", "")
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.CurrencyUpdateIntervalDays != 1 {
		t.Errorf("default = %d, want 1", c.CurrencyUpdateIntervalDays)
	}

	t.Setenv("ECONUMO_CURRENCY_UPDATE_INTERVAL", "0")
	c, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.CurrencyUpdateIntervalDays != 0 {
		t.Errorf("interval = %d, want 0 (off)", c.CurrencyUpdateIntervalDays)
	}

	// Positive value is parsed.
	t.Setenv("ECONUMO_CURRENCY_UPDATE_INTERVAL", "3")
	c, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.CurrencyUpdateIntervalDays != 3 {
		t.Errorf("interval = %d, want 3", c.CurrencyUpdateIntervalDays)
	}

	// 31 is the maximum accepted value (one month).
	t.Setenv("ECONUMO_CURRENCY_UPDATE_INTERVAL", "31")
	c, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.CurrencyUpdateIntervalDays != 31 {
		t.Errorf("interval = %d, want 31", c.CurrencyUpdateIntervalDays)
	}
}

func TestLoad_CurrencyUpdateIntervalBadValueFailsBoot(t *testing.T) {
	// -1/abc/1.5 are malformed; 32 is just over the 31-day cap; 99999999 is absurd.
	for _, bad := range []string{"-1", "abc", "1.5", "32", "99999999"} {
		t.Run(bad, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
			t.Setenv("ECONUMO_CURRENCY_UPDATE_INTERVAL", bad)
			if _, err := Load(); err == nil {
				t.Fatalf("Load: want error for %q, got nil", bad)
			}
		})
	}
}

func TestLoad_ImportMatcherDefaults(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ImportMatchDays != 3 || cfg.ImportTipDays != 5 || cfg.ImportTipTolerancePct != 20 || cfg.ImportTokenMinLength != 3 {
		t.Errorf("defaults = %d/%d/%d/%d", cfg.ImportMatchDays, cfg.ImportTipDays, cfg.ImportTipTolerancePct, cfg.ImportTokenMinLength)
	}
}

func TestLoad_ImportAllowPrivateHosts(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ImportAllowPrivateHosts {
		t.Error("the SSRF guard must be on by default")
	}

	t.Setenv("ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS", "true")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ImportAllowPrivateHosts {
		t.Error("ImportAllowPrivateHosts should be true")
	}

	t.Setenv("ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS", "banana")
	if _, err := Load(); err == nil {
		t.Error("malformed ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS must fail at boot")
	}
}

func TestLoad_ImportSimpleFIN(t *testing.T) {
	t.Setenv("PORT", "8080")
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_IMPORT_SIMPLEFIN", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SimpleFINDisabled {
		t.Error("SimpleFIN must default on")
	}

	t.Setenv("ECONUMO_IMPORT_SIMPLEFIN", "false")
	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	if !cfg.SimpleFINDisabled {
		t.Error("explicit false must disable SimpleFIN")
	}

	t.Setenv("ECONUMO_IMPORT_SIMPLEFIN", "yes please")
	if _, err := Load(); err == nil {
		t.Error("malformed ECONUMO_IMPORT_SIMPLEFIN must fail at boot")
	}
}

func TestLoad_Feedback(t *testing.T) {
	t.Setenv("PORT", "8080")
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_FEEDBACK", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FeedbackDisabled {
		t.Error("feedback must default on")
	}

	t.Setenv("ECONUMO_FEEDBACK", "false")
	if cfg, err = Load(); err != nil {
		t.Fatal(err)
	}
	if !cfg.FeedbackDisabled {
		t.Error("ECONUMO_FEEDBACK=false must disable feedback")
	}

	t.Setenv("ECONUMO_FEEDBACK", "nope")
	if _, err := Load(); err == nil {
		t.Error("malformed ECONUMO_FEEDBACK must fail at boot")
	}
}

func TestLoad_ImportMatcherBounds(t *testing.T) {
	cases := []struct {
		key, val string
		ok       bool
	}{
		{"ECONUMO_IMPORT_MATCH_DAYS", "0", true},
		{"ECONUMO_IMPORT_MATCH_DAYS", "31", true},
		{"ECONUMO_IMPORT_MATCH_DAYS", "32", false},
		{"ECONUMO_IMPORT_MATCH_DAYS", "-1", false},
		{"ECONUMO_IMPORT_MATCH_DAYS", "three", false},
		{"ECONUMO_IMPORT_TIP_DAYS", "31", true},
		{"ECONUMO_IMPORT_TIP_DAYS", "32", false},
		{"ECONUMO_IMPORT_TIP_TOLERANCE", "100", true},
		{"ECONUMO_IMPORT_TIP_TOLERANCE", "101", false},
		{"ECONUMO_IMPORT_TOKEN_MIN_LENGTH", "1", true},
		{"ECONUMO_IMPORT_TOKEN_MIN_LENGTH", "0", false},
		{"ECONUMO_IMPORT_TOKEN_MIN_LENGTH", "16", true},
		{"ECONUMO_IMPORT_TOKEN_MIN_LENGTH", "17", false},
	}
	for _, tc := range cases {
		t.Run(tc.key+"="+tc.val, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
			t.Setenv(tc.key, tc.val)
			_, err := Load()
			if (err == nil) != tc.ok {
				t.Fatalf("Load() err = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

func TestParseAIDSN(t *testing.T) {
	const decURL = "https://openrouter.ai/api/alpha/decisions"
	cases := []struct {
		name, dsn, wantErr string
		want               AIDSN
	}{
		{name: "empty disables", dsn: ""},
		{name: "openrouter chat and decisions", dsn: "openrouter://k@openrouter.ai?model=openai/gpt-6-luna&decision_model=openai/gpt-6-luna-decisions",
			want: AIDSN{Dialect: "openrouter", ChatURL: "https://openrouter.ai/api/v1/chat/completions", DecisionsURL: decURL, APIKey: "k", Model: "openai/gpt-6-luna", DecisionModel: "openai/gpt-6-luna-decisions", JSONSchema: true}},
		{name: "openrouter decisions only on loopback", dsn: "openrouter://k@localhost:9999?decision_model=d",
			want: AIDSN{Dialect: "openrouter", ChatURL: "http://localhost:9999/api/v1/chat/completions", DecisionsURL: "http://localhost:9999/api/alpha/decisions", APIKey: "k", DecisionModel: "d", JSONSchema: true}},
		{name: "openrouter path replaces the api root", dsn: "openrouter://k@proxy.test/custom?model=m",
			want: AIDSN{Dialect: "openrouter", ChatURL: "https://proxy.test/custom/v1/chat/completions", DecisionsURL: "https://proxy.test/custom/alpha/decisions", APIKey: "k", Model: "m", JSONSchema: true}},
		{name: "openrouter json=0", dsn: "openrouter://k@openrouter.ai?model=m&json=0",
			want: AIDSN{Dialect: "openrouter", ChatURL: "https://openrouter.ai/api/v1/chat/completions", DecisionsURL: decURL, APIKey: "k", Model: "m"}},
		{name: "openrouter scheme is case-insensitive", dsn: "OpenRouter://k@openrouter.ai?model=m",
			want: AIDSN{Dialect: "openrouter", ChatURL: "https://openrouter.ai/api/v1/chat/completions", DecisionsURL: decURL, APIKey: "k", Model: "m", JSONSchema: true}},
		{name: "openrouter needs a key", dsn: "openrouter://openrouter.ai?model=m", wantErr: "API key"},
		{name: "openrouter needs a model", dsn: "openrouter://k@openrouter.ai", wantErr: "model or decision_model"},
		{name: "econumo chat and decisions", dsn: "econumo://billing.econumo.com?model=m&decision_model=d",
			want: AIDSN{Dialect: "econumo", ChatURL: "https://billing.econumo.com/v1/chat/completions", DecisionsURL: "https://billing.econumo.com/v1/decisions", Model: "m", DecisionModel: "d", JSONSchema: true}},
		{name: "econumo loopback", dsn: "econumo://localhost:8290?model=m",
			want: AIDSN{Dialect: "econumo", ChatURL: "http://localhost:8290/v1/chat/completions", DecisionsURL: "http://localhost:8290/v1/decisions", Model: "m", JSONSchema: true}},
		{name: "econumo json=false", dsn: "econumo://gw.example?model=m&json=false",
			want: AIDSN{Dialect: "econumo", ChatURL: "https://gw.example/v1/chat/completions", DecisionsURL: "https://gw.example/v1/decisions", Model: "m"}},
		{name: "econumo refuses a key", dsn: "econumo://k@billing.test?model=m", wantErr: "carries no key"},
		{name: "econumo needs a model", dsn: "econumo://ai.example.com", wantErr: "model or decision_model"},
		{name: "openai with key", dsn: "openai://k@api.openai.com?model=m",
			want: AIDSN{Dialect: "openai", ChatURL: "https://api.openai.com/v1/chat/completions", APIKey: "k", Model: "m"}},
		{name: "openai scheme is case-insensitive", dsn: "OpenAI://sk-abc@api.openai.com?model=m",
			want: AIDSN{Dialect: "openai", ChatURL: "https://api.openai.com/v1/chat/completions", APIKey: "sk-abc", Model: "m"}},
		{name: "keyless loopback is plain http", dsn: "openai://localhost:11434?model=llama3.1",
			want: AIDSN{Dialect: "openai", ChatURL: "http://localhost:11434/v1/chat/completions", Model: "llama3.1"}},
		{name: "127.0.0.1 is plain http", dsn: "openai://127.0.0.1:8000?model=m",
			want: AIDSN{Dialect: "openai", ChatURL: "http://127.0.0.1:8000/v1/chat/completions", Model: "m"}},
		{name: "custom prefix kept, trailing slash trimmed", dsn: "openai://k@gateway.example/openai/v1/?model=m",
			want: AIDSN{Dialect: "openai", ChatURL: "https://gateway.example/openai/v1/chat/completions", APIKey: "k", Model: "m"}},
		{name: "insecure flag forces http on a LAN host", dsn: "openai://10.0.0.5:8080?model=m&insecure=true",
			want: AIDSN{Dialect: "openai", ChatURL: "http://10.0.0.5:8080/v1/chat/completions", Model: "m"}},
		{name: "openai json=1", dsn: "openai://localhost:11434?model=m&json=1",
			want: AIDSN{Dialect: "openai", ChatURL: "http://localhost:11434/v1/chat/completions", Model: "m", JSONSchema: true}},
		{name: "openai refuses decision_model", dsn: "openai://k@api.openai.com?model=m&decision_model=d", wantErr: "decision_model needs openrouter:// or econumo://"},
		{name: "anthropic with key", dsn: "anthropic://k@api.anthropic.com?model=m",
			want: AIDSN{Dialect: "anthropic", ChatURL: "https://api.anthropic.com/v1/messages", APIKey: "k", Model: "m"}},
		{name: "anthropic ipv6 loopback", dsn: "anthropic://[::1]:8000?model=m",
			want: AIDSN{Dialect: "anthropic", ChatURL: "http://[::1]:8000/v1/messages", Model: "m"}},
		{name: "anthropic gateway prefix", dsn: "anthropic://k@gateway.example/anthropic/v1/?model=m",
			want: AIDSN{Dialect: "anthropic", ChatURL: "https://gateway.example/anthropic/v1/messages", APIKey: "k", Model: "m"}},
		{name: "anthropic insecure LAN", dsn: "anthropic://k@10.0.0.5:8080?model=m&insecure=true&json=true",
			want: AIDSN{Dialect: "anthropic", ChatURL: "http://10.0.0.5:8080/v1/messages", APIKey: "k", Model: "m", JSONSchema: true}},
		{name: "anthropic refuses decision_model", dsn: "anthropic://k@api.anthropic.com?decision_model=d", wantErr: "decision_model needs openrouter:// or econumo://"},
		{name: "anthropic missing model", dsn: "anthropic://k@api.anthropic.com", wantErr: "model or decision_model"},
		{name: "anthropic missing host", dsn: "anthropic://k@?model=m", wantErr: "host is required"},
		{name: "unknown scheme", dsn: "unsupported://k@api.example.com?model=m", wantErr: "openrouter://, econumo://, openai://, anthropic://"},
		{name: "missing host", dsn: "openai://k@?model=m", wantErr: "host is required"},
		{name: "not a url", dsn: "::nope", wantErr: "ECONUMO_AI_DSN"},
		{name: "json=yes", dsn: "openai://localhost?model=m&json=yes", wantErr: "json="},
		{name: "json=2", dsn: "openrouter://k@openrouter.ai?model=m&json=2", wantErr: "json="},
		{name: "json=on", dsn: "econumo://gw.example?model=m&json=on", wantErr: "json="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseAIDSN(tc.dsn)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

func TestLoad_AIDSNEconumoNeedsTheAdminToken(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_AI_DSN", "econumo://ai.example.com?model=m")
	t.Setenv("ECONUMO_ADMIN_PORT", "")
	t.Setenv("ECONUMO_ADMIN_TOKEN", "")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "ECONUMO_ADMIN_TOKEN") || !strings.Contains(err.Error(), "ECONUMO_ADMIN_PORT") {
		t.Fatalf("econumo:// without the admin pair must fail boot naming both halves, got %v", err)
	}
	// The safe configuration when only signing is wanted: the admin listener
	// pinned to loopback.
	t.Setenv("ECONUMO_ADMIN_PORT", "127.0.0.1:9090")
	t.Setenv("ECONUMO_ADMIN_TOKEN", strings.Repeat("a", 32))
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.AIDialect != AIDialectEconumo || !c.AIEnabled || c.AIChatURL != "https://ai.example.com/v1/chat/completions" || c.AdminPort != "127.0.0.1:9090" {
		t.Fatalf("ai config = %+v", c)
	}
}

func TestParseAIDSN_ParseErrorsKeepSecretsOut(t *testing.T) {
	for _, dsn := range []string{
		"openai://sk-SECRET@api.openai.com:badport?model=m",
		"anthropic://sk-ant-SECRET@api.anthropic.com:badport?model=m",
		"econumo://k-SECRET@gateway.example:badport?model=m",
		"openrouter://sk-or-SECRET@openrouter.ai:badport?model=m",
		"openrouter://sk-or-SECRET@openrouter.ai",
		"openai://sk-SECRET@api.openai.com?model=m&decision_model=d",
		"openrouter://:sk-or-SECRET?model=m",
		"openrouter://openrouter.ai:sk-or-SECRET?model=m",
		"openrouter://sk-or-SECRET%zz@openrouter.ai?model=m",
		"sk-or-SECRET:model=m",
		"sk-or-SECRET:openrouter.ai?model=m",
		"sk-or-SECRET@openrouter.ai?model=m",
		"openai://api.openai.com?model=m&json=sk-SECRET",
	} {
		_, err := ParseAIDSN(dsn)
		if err == nil {
			t.Fatalf("%q must fail to parse", dsn)
		}
		// url.Parse lowercases the scheme, so a key read as one comes back lowercased.
		if strings.Contains(strings.ToLower(err.Error()), "secret") {
			t.Fatalf("error echoes the DSN secret: %v", err)
		}
	}
}

func TestLoad_AIDSNJSONFlag(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_AI_DSN", "openai://localhost:11434?model=m&json=1")
	if c, err := Load(); err != nil || !c.AIJSON {
		t.Fatalf("json=1: AIJSON = %v, err = %v", c.AIJSON, err)
	}
	t.Setenv("ECONUMO_AI_DSN", "openai://localhost:11434?model=m")
	if c, err := Load(); err != nil || c.AIJSON {
		t.Fatalf("no json: AIJSON = %v, err = %v", c.AIJSON, err)
	}
	t.Setenv("ECONUMO_AI_DSN", "openai://localhost:11434?model=m&json=maybe")
	if _, err := Load(); err == nil {
		t.Fatal("json=maybe must fail at boot")
	}
}

func TestLoad_AIDSN(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_AI_DSN", "openrouter://sk-or@openrouter.ai?model=openai/gpt-6-luna&decision_model=openai/gpt-6-luna-decisions")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.AIEnabled || !c.AIDecisionsEnabled || c.AIDialect != AIDialectOpenRouter || !c.AIJSON ||
		c.AIChatURL != "https://openrouter.ai/api/v1/chat/completions" || c.AIDecisionsURL != "https://openrouter.ai/api/alpha/decisions" ||
		c.AIAPIKey != "sk-or" || c.AIModel != "openai/gpt-6-luna" || c.AIDecisionModel != "openai/gpt-6-luna-decisions" {
		t.Fatalf("ai config = %+v", c)
	}
	t.Setenv("ECONUMO_AI_DSN", "anthropic://sk-ant-abc@api.anthropic.com?model=claude-sonnet-4-6")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.AIEnabled || c.AIDecisionsEnabled || c.AIDialect != AIDialectAnthropic || c.AIChatURL != "https://api.anthropic.com/v1/messages" || c.AIAPIKey != "sk-ant-abc" || c.AIModel != "claude-sonnet-4-6" {
		t.Fatalf("ai config = %+v", c)
	}
	t.Setenv("ECONUMO_AI_DSN", "")
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.AIEnabled || c.AIDecisionsEnabled {
		t.Fatal("empty DSN must disable AI")
	}
	t.Setenv("ECONUMO_AI_DSN", "smtp://x")
	if _, err := Load(); err == nil {
		t.Fatal("bad scheme must fail boot")
	}
}

func TestConfig_AIStatementsEnabled(t *testing.T) {
	for dsn, want := range map[string]bool{
		"openrouter://k@openrouter.ai?model=m":          true,
		"econumo://billing.econumo.com?model=m":         true,
		"openai://k@api.openai.com?model=m":             false,
		"anthropic://k@api.anthropic.com?model=m":       false,
		"openrouter://k@openrouter.ai?decision_model=d": false,
		"": false,
	} {
		t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
		t.Setenv("ECONUMO_ADMIN_PORT", "9090")
		t.Setenv("ECONUMO_ADMIN_TOKEN", "0123456789abcdef0123456789abcdef")
		t.Setenv("ECONUMO_AI_DSN", dsn)
		c, err := Load()
		if err != nil {
			t.Fatalf("%q: %v", dsn, err)
		}
		if c.AIStatementsEnabled != want {
			t.Errorf("%q: AIStatementsEnabled = %v, want %v", dsn, c.AIStatementsEnabled, want)
		}
	}
}

func TestLoad_AIFlags(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_AI_DSN", "openrouter://k@openrouter.ai?decision_model=d")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.AIEnabled || !c.AIDecisionsEnabled {
		t.Fatalf("decisions-only DSN: AIEnabled = %v, AIDecisionsEnabled = %v", c.AIEnabled, c.AIDecisionsEnabled)
	}
}

type recordingHandler struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *recordingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordingHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r.Clone())
	return nil
}

func (h *recordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordingHandler) WithGroup(string) slog.Handler      { return h }

func TestLoad_DeprecatedAIScheme(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	for _, tc := range []struct{ dsn, scheme string }{
		{"openai://sk-SECRET-test@api.openai.com?model=m", "openai"},
		{"anthropic://sk-SECRET-test@api.anthropic.com?model=m", "anthropic"},
		{"openrouter://sk-SECRET-test@openrouter.ai?model=m", ""},
	} {
		h := &recordingHandler{}
		slog.SetDefault(slog.New(h))
		t.Setenv("ECONUMO_AI_DSN", tc.dsn)
		if _, err := Load(); err != nil {
			t.Fatalf("%s: %v", tc.dsn, err)
		}
		var hits []slog.Record
		for _, r := range h.records {
			if r.Message == "ai dsn scheme is deprecated" {
				hits = append(hits, r)
			}
		}
		if tc.scheme == "" {
			if len(hits) != 0 {
				t.Fatalf("%s: unexpected deprecation warning", tc.dsn)
			}
			continue
		}
		if len(hits) != 1 || hits[0].Level != slog.LevelWarn {
			t.Fatalf("%s: deprecation records = %d", tc.dsn, len(hits))
		}
		var scheme string
		full := hits[0].Message
		hits[0].Attrs(func(a slog.Attr) bool {
			if a.Key == "scheme" {
				scheme = a.Value.String()
			}
			full += " " + a.Key + "=" + a.Value.String()
			return true
		})
		if strings.Contains(full, "SECRET") {
			t.Fatalf("%s: record carries the key: %s", tc.dsn, full)
		}
		if scheme != tc.scheme {
			t.Fatalf("%s: scheme attr = %q", tc.dsn, scheme)
		}
	}
}

func TestLoad_OAuthGoogleRequiresBoth(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_URL", "https://money.example.test")
	t.Setenv("ECONUMO_OAUTH_GOOGLE_CLIENT_ID", "abc.apps.googleusercontent.com")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "ECONUMO_OAUTH_GOOGLE_CLIENT_SECRET") {
		t.Fatalf("half-configured google slot must name the missing variable, got %v", err)
	}
}

func TestLoad_OAuthRequiresAppURL(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_OAUTH_GOOGLE_CLIENT_ID", "abc")
	t.Setenv("ECONUMO_OAUTH_GOOGLE_CLIENT_SECRET", "def")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "ECONUMO_URL") {
		t.Fatalf("a provider without ECONUMO_URL must fail naming ECONUMO_URL, got %v", err)
	}
}

func TestLoad_OAuthGoogleEnabled(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_URL", "https://money.example.test")
	t.Setenv("ECONUMO_OAUTH_GOOGLE_CLIENT_ID", "abc")
	t.Setenv("ECONUMO_OAUTH_GOOGLE_CLIENT_SECRET", "def")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.OAuthGoogleEnabled() || c.OAuthAppleEnabled() || c.OIDCEnabled() || !c.OAuthEnabled() {
		t.Fatalf("google=%v apple=%v oidc=%v any=%v", c.OAuthGoogleEnabled(), c.OAuthAppleEnabled(), c.OIDCEnabled(), c.OAuthEnabled())
	}
}

// applePEM is a multi-line stand-in for a real .p8 file.
const applePEM = "-----BEGIN PRIVATE KEY-----\nMIGH\n-----END PRIVATE KEY-----\n"

func appleEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_URL", "https://money.example.test")
	t.Setenv("ECONUMO_OAUTH_APPLE_CLIENT_ID", "com.example.web")
	t.Setenv("ECONUMO_OAUTH_APPLE_TEAM_ID", "TEAM123456")
	t.Setenv("ECONUMO_OAUTH_APPLE_KEY_ID", "KEY1234567")
}

func TestLoad_OAuthApplePrivateKeyFileReadsVerbatim(t *testing.T) {
	appleEnv(t)
	path := filepath.Join(t.TempDir(), "AuthKey.p8")
	if err := os.WriteFile(path, []byte(applePEM), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE", path)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	// Read byte-for-byte: no unescaping, so a real PEM survives intact.
	if c.OAuthApplePrivateKey != applePEM {
		t.Fatalf("key must be read verbatim, got %q", c.OAuthApplePrivateKey)
	}
	if !c.OAuthAppleEnabled() {
		t.Fatal("apple slot should be enabled")
	}
}

func TestLoad_OAuthApplePrivateKeyFileMissingFails(t *testing.T) {
	appleEnv(t)
	t.Setenv("ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE", filepath.Join(t.TempDir(), "absent.p8"))
	if _, err := Load(); err == nil {
		t.Fatal("a missing key file must fail at boot")
	}
}

func TestLoad_OAuthApplePrivateKeyFileEmptyFails(t *testing.T) {
	appleEnv(t)
	path := filepath.Join(t.TempDir(), "empty.p8")
	if err := os.WriteFile(path, []byte("  \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE", path)
	if _, err := Load(); err == nil {
		t.Fatal("an empty key file must fail at boot")
	}
}

// The inline variable silently corrupted the key under systemd, so it is
// rejected outright rather than ignored.
func TestLoad_OAuthApplePrivateKeyInlineRejected(t *testing.T) {
	appleEnv(t)
	t.Setenv("ECONUMO_OAUTH_APPLE_PRIVATE_KEY", applePEM)
	_, err := Load()
	if err == nil {
		t.Fatal("the removed inline variable must fail at boot")
	}
	if !strings.Contains(err.Error(), "ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE") {
		t.Fatalf("error must name the replacement, got %v", err)
	}
}

func TestLoad_OAuthAppleTokenKey(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	key := bytes.Repeat([]byte{7}, 32)
	t.Setenv("ECONUMO_OAUTH_APPLE_TOKEN_KEY", base64.StdEncoding.EncodeToString(key))
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(c.OAuthAppleTokenKey, key) {
		t.Fatalf("key = %x", c.OAuthAppleTokenKey)
	}
	// Not part of the slot's all-or-nothing rule: the key alone enables nothing
	// and fails nothing.
	if c.OAuthAppleEnabled() {
		t.Fatal("the token key must not enable the Apple slot")
	}
}

func TestLoad_OAuthAppleTokenKeyAbsentIsAllowed(t *testing.T) {
	appleEnv(t)
	path := filepath.Join(t.TempDir(), "AuthKey.p8")
	if err := os.WriteFile(path, []byte(applePEM), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE", path)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.OAuthAppleTokenKey != nil {
		t.Fatal("no key configured")
	}
}

func TestLoad_OAuthAppleTokenKeyMalformedFailsWithoutEcho(t *testing.T) {
	for name, v := range map[string]string{
		"not base64": "not-base64-%%%-SECRETVALUE",
		"16 bytes":   base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 16)),
		"url base64": base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{0xfb}, 32)),
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
			t.Setenv("ECONUMO_OAUTH_APPLE_TOKEN_KEY", v)
			_, err := Load()
			if err == nil {
				t.Fatal("a malformed key must fail at boot")
			}
			if !strings.Contains(err.Error(), "ECONUMO_OAUTH_APPLE_TOKEN_KEY") || strings.Contains(err.Error(), v) {
				t.Fatalf("error must name the variable and not echo the value: %v", err)
			}
		})
	}
}

func TestLoad_DesktopIgnoresAMalformedAppleTokenKey(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_MODE", "desktop")
	t.Setenv("ECONUMO_OAUTH_APPLE_TOKEN_KEY", "not-base64-%%%")
	c, err := Load()
	if err != nil {
		t.Fatalf("a leftover key must not fail a desktop boot: %v", err)
	}
	if c.OAuthAppleTokenKey != nil {
		t.Fatal("the key is kept in desktop mode")
	}
}

func TestLoad_OIDCDefaultsAndValidation(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_URL", "https://money.example.test")
	t.Setenv("ECONUMO_OIDC_ISSUER_URL", "https://auth.example.test/application/o/econumo/")
	t.Setenv("ECONUMO_OIDC_CLIENT_ID", "cid")
	t.Setenv("ECONUMO_OIDC_CLIENT_SECRET", "sec")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.OIDCName != "SSO" || strings.Join(c.OIDCScopes, " ") != "openid profile email" || c.OIDCTrustEmail {
		t.Fatalf("defaults: name=%q scopes=%v trust=%v", c.OIDCName, c.OIDCScopes, c.OIDCTrustEmail)
	}

	t.Setenv("ECONUMO_OIDC_SCOPES", "profile,email")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "openid") {
		t.Fatalf("scopes without openid must fail, got %v", err)
	}
	t.Setenv("ECONUMO_OIDC_SCOPES", "openid,email")
	t.Setenv("ECONUMO_OIDC_ISSUER_URL", "http://auth.example.test")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("plain http issuer on a non-loopback host must fail, got %v", err)
	}
	t.Setenv("ECONUMO_OIDC_ISSUER_URL", "http://127.0.0.1:9000")
	if _, err := Load(); err != nil {
		t.Fatalf("loopback http issuer must be accepted: %v", err)
	}
	t.Setenv("ECONUMO_OIDC_TRUST_EMAIL", "maybe")
	if _, err := Load(); err == nil {
		t.Fatal("malformed ECONUMO_OIDC_TRUST_EMAIL must fail")
	}
}

func TestLoad_PasswordLogin(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")

	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.PasswordLoginDisabled {
		t.Error("password login should default to enabled")
	}

	t.Setenv("ECONUMO_PASSWORD_LOGIN", "banana")
	if _, err := Load(); err == nil {
		t.Error("malformed ECONUMO_PASSWORD_LOGIN must fail at boot")
	}

	t.Setenv("ECONUMO_PASSWORD_LOGIN", "false")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "ECONUMO_PASSWORD_LOGIN") {
		t.Fatalf("disabling password login without a provider must fail naming the variable, got %v", err)
	}

	t.Setenv("ECONUMO_URL", "https://money.example.test")
	t.Setenv("ECONUMO_OAUTH_GOOGLE_CLIENT_ID", "abc")
	t.Setenv("ECONUMO_OAUTH_GOOGLE_CLIENT_SECRET", "def")
	c, err = Load()
	if err != nil {
		t.Fatalf("Load with a provider: %v", err)
	}
	if !c.PasswordLoginDisabled {
		t.Error("password login should be disabled")
	}
}

func TestLoad_Affiliates(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_AFFILIATES", "affonso:affonso_referral")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Affiliates) != 1 || c.Affiliates[0] != (model.AffiliateCookie{Program: "affonso", Cookie: "affonso_referral"}) {
		t.Fatalf("Affiliates = %+v", c.Affiliates)
	}
	t.Setenv("ECONUMO_AFFILIATES", "a:x,b:y")
	c, err = Load()
	if err != nil || len(c.Affiliates) != 2 || c.Affiliates[0].Program != "a" || c.Affiliates[1].Program != "b" {
		t.Fatalf("order: %+v %v", c.Affiliates, err)
	}
	for _, bad := range []string{"bad", "A:x", "a:bad name", "a:x,a:y", "a:x,b:x", "a:x,,", ":x", "a:"} {
		t.Setenv("ECONUMO_AFFILIATES", bad)
		if _, err := Load(); err == nil {
			t.Errorf("%q must fail at boot", bad)
		}
	}
}

func TestLoad_UserDeletionDefaults(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.InactiveUserMonths != 0 || c.UserDeletionDays != 0 || c.InactiveUserExclude != nil {
		t.Fatalf("defaults = %d / %d / %#v, want 0 / 0 / nil", c.InactiveUserMonths, c.UserDeletionDays, c.InactiveUserExclude)
	}
	if c.RateLimitRequestUserDeletion != 3 || c.RateLimitConfirmUserDeletion != 5 {
		t.Fatalf("rate limits = %d / %d, want 3 / 5", c.RateLimitRequestUserDeletion, c.RateLimitConfirmUserDeletion)
	}
}

func TestLoad_UserDeletionValues(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_INACTIVE_USER_MONTHS", "600")
	t.Setenv("ECONUMO_USER_DELETION_DAYS", "36500")
	t.Setenv("ECONUMO_INACTIVE_USER_EXCLUDE", " A@x.test ,b@x.test, Tester+*@X.test ,")
	t.Setenv("ECONUMO_RATE_LIMIT_REQUEST_USER_DELETION", "0")
	t.Setenv("ECONUMO_RATE_LIMIT_CONFIRM_USER_DELETION", "9")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.InactiveUserMonths != 600 || c.UserDeletionDays != 36500 {
		t.Fatalf("months / days = %d / %d, want 600 / 36500", c.InactiveUserMonths, c.UserDeletionDays)
	}
	if strings.Join(c.InactiveUserExclude, "|") != "a@x.test|b@x.test|tester+*@x.test" || len(c.InactiveUserExclude) != 3 {
		t.Fatalf("exclude = %#v", c.InactiveUserExclude)
	}
	if c.RateLimitRequestUserDeletion != 0 || c.RateLimitConfirmUserDeletion != 9 {
		t.Fatalf("rate limits = %d / %d, want 0 / 9", c.RateLimitRequestUserDeletion, c.RateLimitConfirmUserDeletion)
	}
}

func TestLoad_UserDeletionBadValuesFailBoot(t *testing.T) {
	for _, tc := range []struct{ key, bad string }{
		{"ECONUMO_INACTIVE_USER_MONTHS", "-1"},
		{"ECONUMO_INACTIVE_USER_MONTHS", "601"},
		{"ECONUMO_INACTIVE_USER_MONTHS", "6.5"},
		{"ECONUMO_USER_DELETION_DAYS", "abc"},
		{"ECONUMO_USER_DELETION_DAYS", "36501"},
		{"ECONUMO_RATE_LIMIT_CONFIRM_USER_DELETION", "-1"},
	} {
		t.Run(tc.key+"="+tc.bad, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
			t.Setenv(tc.key, tc.bad)
			_, err := Load()
			if err == nil {
				t.Fatalf("Load() with %s=%q succeeded, want boot error", tc.key, tc.bad)
			}
			if !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("error %q does not name %s", err, tc.key)
			}
		})
	}
}

func TestLoad_NotifyTelegramToken(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_NOTIFY_TELEGRAM_TOKEN", "123:abc_DEF")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Notify.TelegramToken != "123:abc_DEF" || !c.Notify.Telegram() || c.Notify.WebPush() {
		t.Fatalf("Notify = %+v", c.Notify)
	}
	for _, bad := range []string{"abc", "123:", "SENTINEL.SECRET"} {
		t.Setenv("ECONUMO_NOTIFY_TELEGRAM_TOKEN", bad)
		_, err := Load()
		if err == nil {
			t.Fatalf("%q accepted", bad)
		}
		if !strings.Contains(err.Error(), "ECONUMO_NOTIFY_TELEGRAM_TOKEN") || strings.Contains(err.Error(), bad) {
			t.Fatalf("error = %q", err)
		}
	}
}

func TestLoad_NotifyURLRemoved(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_NOTIFY_URL", "telegram://1:x@telegram")
	_, err := Load()
	if err == nil || err.Error() != "ECONUMO_NOTIFY_URL was replaced by ECONUMO_NOTIFY_TELEGRAM_TOKEN" {
		t.Fatalf("error = %v", err)
	}
	t.Setenv("ECONUMO_NOTIFY_URL", "")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Notify.Telegram() || c.Notify.WebPush() {
		t.Fatalf("Notify = %+v", c.Notify)
	}
}

func testWebPushKey(t *testing.T) (string, *ecdsa.PrivateKey) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 32)
	k.D.FillBytes(b)
	return base64.RawURLEncoding.EncodeToString(b), k
}

func TestLoad_NotifyWebPushKey(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	raw, k := testWebPushKey(t)
	t.Setenv("ECONUMO_NOTIFY_WEBPUSH_KEY", raw)
	t.Setenv("ECONUMO_URL", "https://app.example.test")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.Notify.WebPush() || c.Notify.WebPushKey.X.Cmp(k.X) != 0 || c.Notify.WebPushKey.Y.Cmp(k.Y) != 0 {
		t.Fatal("public point does not match")
	}
	t.Setenv("ECONUMO_URL", "https://app.example.test/")
	if _, err := Load(); err != nil {
		t.Fatalf("trailing slash: %v", err)
	}
	t.Setenv("ECONUMO_NOTIFY_WEBPUSH_KEY", raw+"=")
	if _, err := Load(); err != nil {
		t.Fatalf("padded: %v", err)
	}
	t.Setenv("ECONUMO_NOTIFY_WEBPUSH_KEY", raw)

	for _, u := range []string{"", "http://x", "https://u:p@x", "https://x/app", "https://x?q=1", "::bad"} {
		t.Setenv("ECONUMO_URL", u)
		_, err := Load()
		if err == nil {
			t.Fatalf("ECONUMO_URL=%q accepted", u)
		}
		if !strings.Contains(err.Error(), "ECONUMO_NOTIFY_WEBPUSH_KEY") || !strings.Contains(err.Error(), "ECONUMO_URL") {
			t.Fatalf("ECONUMO_URL=%q: error = %q", u, err)
		}
	}

	t.Setenv("ECONUMO_URL", "https://app.example.test")
	for _, bad := range []string{"zz", base64.RawURLEncoding.EncodeToString(make([]byte, 31)), base64.RawURLEncoding.EncodeToString(make([]byte, 32))} {
		t.Setenv("ECONUMO_NOTIFY_WEBPUSH_KEY", bad)
		_, err := Load()
		if err == nil {
			t.Fatalf("key %q accepted", bad)
		}
		if !strings.Contains(err.Error(), "ECONUMO_NOTIFY_WEBPUSH_KEY") || strings.Contains(err.Error(), bad) {
			t.Fatalf("error = %q", err)
		}
	}
}

// Desktop mode ignores the web push key, so neither the key nor its https
// origin rule fails the boot there; a leftover ECONUMO_NOTIFY_URL still does.
func TestLoad_DesktopIgnoresWebPushKey(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_MODE", "desktop")
	raw, _ := testWebPushKey(t)
	for _, tc := range []struct{ key, appURL string }{
		{raw, ""},
		{raw, "http://localhost:8181"},
		{"zz", ""},
	} {
		t.Setenv("ECONUMO_NOTIFY_WEBPUSH_KEY", tc.key)
		t.Setenv("ECONUMO_URL", tc.appURL)
		c, err := Load()
		if err != nil {
			t.Fatalf("key %q, ECONUMO_URL=%q: %v", tc.key, tc.appURL, err)
		}
		if c.Notify.WebPush() || c.Notify.WebPushKey != nil {
			t.Fatalf("key %q, ECONUMO_URL=%q: web push kept in desktop mode", tc.key, tc.appURL)
		}
	}

	t.Setenv("ECONUMO_NOTIFY_URL", "https://notify.example.test")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "ECONUMO_NOTIFY_TELEGRAM_TOKEN") {
		t.Fatalf("leftover ECONUMO_NOTIFY_URL in desktop mode: err = %v", err)
	}
}

func TestLoad_AppURLErrorIsValueFree(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_URL", "ftp://user:SENTINELSECRET@x")
	_, err := Load()
	if err == nil {
		t.Fatal("ftp URL accepted")
	}
	if strings.Contains(err.Error(), "SENTINELSECRET") {
		t.Fatalf("error leaks the value: %v", err)
	}
}

func TestLoad_NotifyCheckInterval(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		want        time.Duration
		wantErr     bool
	}{
		{name: "default", value: "", want: time.Hour},
		{name: "blank", value: "  ", want: time.Hour},
		{name: "minutes", value: "15m", want: 15 * time.Minute},
		{name: "minimum", value: "1m", want: time.Minute},
		{name: "maximum", value: "1h", want: time.Hour},
		{name: "maximum in minutes", value: "60m", want: time.Hour},
		{name: "below minimum", value: "59s", wantErr: true},
		{name: "zero", value: "0s", wantErr: true},
		{name: "negative", value: "-5m", wantErr: true},
		{name: "above maximum", value: "61m", wantErr: true},
		{name: "a day", value: "24h", wantErr: true},
		{name: "malformed", value: "SENTINEL", wantErr: true},
		{name: "bare number", value: "60", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
			t.Setenv("ECONUMO_NOTIFY_CHECK_INTERVAL", tc.value)
			c, err := Load()
			if !tc.wantErr {
				if err != nil || c.NotifyCheckInterval != tc.want {
					t.Fatalf("interval = %v, err = %v, want %v", c.NotifyCheckInterval, err, tc.want)
				}
				return
			}
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(err.Error(), "ECONUMO_NOTIFY_CHECK_INTERVAL") || strings.Contains(err.Error(), tc.value) {
				t.Fatalf("error = %q, want the variable name and no value", err)
			}
		})
	}
}

func TestLoad_Apps(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/test.sqlite")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AppsDisabled {
		t.Error("embedded apps must default off")
	}
	t.Setenv("ECONUMO_APPS", "true")
	if cfg, err = Load(); err != nil || cfg.AppsDisabled {
		t.Errorf("explicit true must enable them: %v", err)
	}
	t.Setenv("ECONUMO_APPS", "false")
	if cfg, err = Load(); err != nil || !cfg.AppsDisabled {
		t.Errorf("explicit false must disable them: %v", err)
	}
	t.Setenv("ECONUMO_APPS", "maybe")
	if _, err := Load(); err == nil {
		t.Error("malformed ECONUMO_APPS must fail at boot")
	}
}

func TestLoad_AppsUserInstall(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/test.sqlite")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AppsUserInstallDisabled {
		t.Error("installing apps by address must default off")
	}
	t.Setenv("ECONUMO_APPS_USER_INSTALL", "false")
	if cfg, err = Load(); err != nil || !cfg.AppsUserInstallDisabled {
		t.Errorf("explicit false must disable it: %v", err)
	}
	t.Setenv("ECONUMO_APPS_USER_INSTALL", "true")
	if cfg, err = Load(); err != nil || cfg.AppsUserInstallDisabled {
		t.Errorf("explicit true must enable it: %v", err)
	}
	t.Setenv("ECONUMO_APPS_USER_INSTALL", "maybe")
	if _, err := Load(); err == nil {
		t.Error("malformed ECONUMO_APPS_USER_INSTALL must fail at boot")
	}
}

func TestLoad_AppsAllowHTTP(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/test.sqlite")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AppsAllowHTTP {
		t.Error("http apps must default off")
	}
	t.Setenv("ECONUMO_APPS_ALLOW_HTTP", "true")
	if cfg, err = Load(); err != nil || !cfg.AppsAllowHTTP {
		t.Errorf("explicit true must enable it: %v", err)
	}
	t.Setenv("ECONUMO_APPS_ALLOW_HTTP", "false")
	if cfg, err = Load(); err != nil || cfg.AppsAllowHTTP {
		t.Errorf("explicit false must disable it: %v", err)
	}
	t.Setenv("ECONUMO_APPS_ALLOW_HTTP", "yes please")
	if _, err := Load(); err == nil {
		t.Error("malformed ECONUMO_APPS_ALLOW_HTTP must fail at boot")
	}
}

func bridgeEntries(n int) string {
	entries := make([]string, n)
	for i := range entries {
		entries[i] = fmt.Sprintf("B%d=http://b%d.example", i, i)
	}
	return strings.Join(entries, ",")
}

func TestParseImportBridges(t *testing.T) {
	for _, raw := range []string{"", "  "} {
		got, err := parseImportBridges(raw)
		if err != nil || got != nil {
			t.Fatalf("parseImportBridges(%q) = %v, %v; want nil, nil", raw, got, err)
		}
	}

	got, err := parseImportBridges("Monobank=http://localhost:8192,Citybank=http://localhost:8193")
	if err != nil {
		t.Fatal(err)
	}
	want := []model.ImportBridge{
		{ID: "monobank", Name: "Monobank", Origin: model.BridgeOrigin{Scheme: "http", Host: "localhost", Port: 8192}},
		{ID: "citybank", Name: "Citybank", Origin: model.BridgeOrigin{Scheme: "http", Host: "localhost", Port: 8193}},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	got, err = parseImportBridges(" Mono Bank = https://b.example ")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "Mono Bank" || got[0].ID != "mono-bank" ||
		got[0].Origin != (model.BridgeOrigin{Scheme: "https", Host: "b.example", Port: 443}) {
		t.Fatalf("got %+v", got)
	}

	if got, err := parseImportBridges(bridgeEntries(10)); err != nil || len(got) != 10 {
		t.Fatalf("ten entries: %d, %v", len(got), err)
	}

	for _, tc := range []struct{ raw, want string }{
		{"A=http://a,,B=http://b", "entry 2: is empty"},
		{"A=http://a,", "entry 2: is empty"},
		{"A", "entry 1: is not Name=URL"},
		{"=http://a", "entry 1: has an invalid name"},
		{"A=", "entry 1: has an invalid address"},
		{"A_1=http://a", "entry 1: has an invalid name"},
		{"A=http://a/x", "entry 1: has an invalid address"},
		{"A=http://a,a=http://b", "entry 2: repeats a name"},
		{"City Bank=http://a,City-Bank=http://b", "entry 2: repeats a name"},
		{"A=http://my_bridge:8192", "entry 1: has an invalid address"},
		{"A=http://a:80,B=http://A", "entry 2: repeats an address"},
		{bridgeEntries(11), "entry 11: is over the limit of 10"},
	} {
		_, err := parseImportBridges(tc.raw)
		if err == nil || err.Error() != tc.want {
			t.Errorf("parseImportBridges(%q) error = %v, want %q", tc.raw, err, tc.want)
		}
	}
}

func TestParseImportBridges_ErrorNeverContainsURL(t *testing.T) {
	_, err := parseImportBridges("A=http://user:hunter2@secret-host/x")
	if err == nil {
		t.Fatal("want an error")
	}
	for _, s := range []string{"hunter2", "secret-host", "http://"} {
		if strings.Contains(err.Error(), s) {
			t.Fatalf("error %q contains %q", err, s)
		}
	}
}

func TestLoad_ImportBridges(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("PORT", "8181")
	t.Setenv("ECONUMO_IMPORT_BRIDGES", "Monobank=http://localhost:8192")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.ImportBridges) != 1 || c.ImportBridges[0].ID != "monobank" || c.ImportBridges[0].Name != "Monobank" {
		t.Fatalf("ImportBridges = %+v", c.ImportBridges)
	}

	t.Setenv("ECONUMO_IMPORT_BRIDGES", "Mono_bank=http://localhost:8192")
	if _, err := Load(); err == nil || !strings.HasPrefix(err.Error(), "ECONUMO_IMPORT_BRIDGES: entry 1:") {
		t.Fatalf("Load() error = %v", err)
	}
}
