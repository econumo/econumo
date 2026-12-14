package config

import (
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
)

func TestLoad_ModeDefaultsToServer(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != ModeServer || c.Desktop() {
		t.Fatalf("Mode = %q, Desktop() = %v", c.Mode, c.Desktop())
	}
}

func TestLoad_ModeRejectsUnknownValue(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_MODE", "desk")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "ECONUMO_MODE") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoad_DesktopRefusesPostgres(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://u:p@h/db")
	t.Setenv("ECONUMO_MODE", "desktop")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "desktop") || !strings.Contains(err.Error(), "sqlite") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoad_DesktopAppliesProfile(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_MODE", "desktop")
	t.Setenv("ECONUMO_AI_DSN", "openrouter://k@openrouter.ai?model=m")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.Desktop() || c.AIEnabled || !c.AppleWalletDisabled {
		t.Fatalf("Desktop=%v AIEnabled=%v AppleWalletDisabled=%v", c.Desktop(), c.AIEnabled, c.AppleWalletDisabled)
	}
}

func TestApplyDesktopMode_ForcesProfile(t *testing.T) {
	c := Config{
		DatabaseDriver:        "sqlite",
		AIDSN:                 "openrouter://k@openrouter.ai?model=m",
		AIEnabled:             true,
		AIDecisionsEnabled:    true,
		AIModel:               "m",
		AIDecisionModel:       "d",
		MailProvider:          "resend",
		AppURL:                "https://x.test",
		OAuthGoogleClientID:   "g",
		OAuthAppleTokenKey:    make([]byte, 32),
		OIDCIssuerURL:         "https://i.test",
		BillingURL:            "https://b.test",
		Affiliates:            []model.AffiliateCookie{{Program: "p", Cookie: "c"}},
		AdminPort:             "9090",
		AdminToken:            strings.Repeat("a", 32),
		TrialDays:             14,
		EmailVerification:     true,
		AllowRegistration:     false,
		PasswordLoginDisabled: true,
		CheckUpdates:          true,
	}
	if err := ApplyDesktopMode(&c); err != nil {
		t.Fatal(err)
	}
	if c.Mode != ModeDesktop || !c.Desktop() {
		t.Errorf("Mode = %q", c.Mode)
	}
	if c.AIEnabled || c.AIDecisionsEnabled || c.AIModel != "" || c.AIDecisionModel != "" {
		t.Error("AI must be off")
	}
	if c.MailProvider != "console" {
		t.Errorf("MailProvider = %q", c.MailProvider)
	}
	if c.AppURL != "" || c.OAuthEnabled() || c.OAuthAppleTokenKey != nil || c.BillingURL != "" || len(c.Affiliates) != 0 {
		t.Error("hosted surfaces must be cleared")
	}
	if c.AdminPort != "" || c.AdminToken != "" {
		t.Error("admin listener must be cleared")
	}
	if c.TrialDays != 0 || c.EmailVerification || c.AllowRegistration || c.PasswordLoginDisabled {
		t.Error("account profile not forced")
	}
	if !c.CheckUpdates {
		t.Error("update check must stay on: its notice links to the release notes with the download")
	}
	if !c.AppleWalletDisabled {
		t.Error("Apple Wallet must be disabled")
	}
	if c.SQLiteBusyTimeout != 5000 {
		t.Errorf("SQLiteBusyTimeout = %d", c.SQLiteBusyTimeout)
	}
	if c.AllowCustomAPI == nil || *c.AllowCustomAPI {
		t.Error("custom API must be off")
	}

	pg := Config{DatabaseDriver: "postgresql"}
	if err := ApplyDesktopMode(&pg); err == nil {
		t.Error("postgresql must be refused")
	}
}

func TestApplyDesktopMode_ForcesAutoConnectAndNoRegistration(t *testing.T) {
	c := Config{DatabaseDriver: "sqlite", AllowRegistration: true}
	if err := ApplyDesktopMode(&c); err != nil {
		t.Fatal(err)
	}
	if !c.AutoConnect || c.AllowRegistration {
		t.Fatalf("AutoConnect=%v AllowRegistration=%v", c.AutoConnect, c.AllowRegistration)
	}
}

func TestLoad_DesktopForcesDeletionSettingsOverEnvironment(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("ECONUMO_MODE", "desktop")
	t.Setenv("ECONUMO_INACTIVE_USER_MONTHS", "12")
	t.Setenv("ECONUMO_USER_DELETION_DAYS", "30")
	t.Setenv("ECONUMO_INACTIVE_USER_EXCLUDE", "kept@example.test")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.InactiveUserMonths != 0 || c.UserDeletionDays != 0 || len(c.InactiveUserExclude) != 0 {
		t.Fatalf("InactiveUserMonths=%d UserDeletionDays=%d InactiveUserExclude=%v", c.InactiveUserMonths, c.UserDeletionDays, c.InactiveUserExclude)
	}
}

func TestApplyDesktopMode_ForcesNoAutomaticDeletion(t *testing.T) {
	c := Config{DatabaseDriver: "sqlite", InactiveUserMonths: 12, UserDeletionDays: 30, InactiveUserExclude: []string{"kept@example.test"}}
	if err := ApplyDesktopMode(&c); err != nil {
		t.Fatal(err)
	}
	if c.InactiveUserMonths != 0 || c.UserDeletionDays != 0 || len(c.InactiveUserExclude) != 0 {
		t.Fatalf("InactiveUserMonths=%d UserDeletionDays=%d InactiveUserExclude=%v", c.InactiveUserMonths, c.UserDeletionDays, c.InactiveUserExclude)
	}
}

func TestLoad_AutoConnectDefaultsOffAndParsesStrictly(t *testing.T) {
	t.Setenv("DATABASE_URL", "sqlite:///tmp/x.sqlite")
	t.Setenv("PORT", "8181")
	c, err := Load()
	if err != nil || c.AutoConnect {
		t.Fatalf("unset: AutoConnect=%v err=%v", c.AutoConnect, err)
	}
	t.Setenv("ECONUMO_AUTO_CONNECT", "true")
	if c, err = Load(); err != nil || !c.AutoConnect {
		t.Fatalf("true: AutoConnect=%v err=%v", c.AutoConnect, err)
	}
	t.Setenv("ECONUMO_AUTO_CONNECT", "maybe")
	if _, err = Load(); err == nil || !strings.Contains(err.Error(), "ECONUMO_AUTO_CONNECT") {
		t.Fatalf("maybe: err=%v", err)
	}
}

func TestApplyDesktopMode_ClearsWebPush(t *testing.T) {
	_, k := testWebPushKey(t)
	c := Config{DatabaseDriver: "sqlite", Notify: Notify{TelegramToken: "1:x", WebPushKey: k}}
	if err := ApplyDesktopMode(&c); err != nil {
		t.Fatal(err)
	}
	if c.Notify.WebPushKey != nil || c.Notify.WebPush() {
		t.Fatal("desktop mode kept the web push key")
	}
}
