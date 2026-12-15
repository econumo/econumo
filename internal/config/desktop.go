package config

import (
	"errors"
	"fmt"
	"log/slog"
)

const (
	ModeServer  = "server"
	ModeDesktop = "desktop"
)

func (c Config) Desktop() bool { return c.Mode == ModeDesktop }

// ApplyDesktopMode forces the single-user local profile over whatever the
// environment set, so a stray hosted setting can never leak into the app.
func ApplyDesktopMode(c *Config) error {
	if c.DatabaseDriver != "sqlite" {
		return errors.New("ECONUMO_MODE=desktop needs a sqlite DATABASE_URL")
	}
	c.Mode = ModeDesktop

	if c.AIDSN != "" {
		slog.Info("ai dsn ignored in desktop mode")
	}
	c.AIDSN, c.AIEnabled, c.AIDecisionsEnabled = "", false, false
	c.AIDialect, c.AIChatURL, c.AIDecisionsURL, c.AIAPIKey = "", "", "", ""
	c.AIModel, c.AIDecisionModel, c.AIJSON = "", "", false

	c.OAuthGoogleClientID, c.OAuthGoogleClientSecret = "", ""
	c.OAuthAppleClientID, c.OAuthAppleTeamID, c.OAuthAppleKeyID, c.OAuthApplePrivateKey = "", "", "", ""
	c.OAuthAppleTokenKey = nil
	c.OIDCIssuerURL, c.OIDCClientID, c.OIDCClientSecret, c.OIDCName = "", "", "", ""
	c.OIDCScopes, c.OIDCTrustEmail = nil, false

	c.MailerDSN, c.MailProvider, c.MailAPIKey, c.MailFrom, c.MailReplyTo = "", "console", "", "", ""
	c.MailSMTPHost, c.MailSMTPPort, c.MailSMTPUsername, c.MailSMTPPassword = "", "", "", ""
	c.MailSMTPImplicitTLS, c.MailSMTPInsecure = false, false

	c.AppURL, c.BillingURL, c.Affiliates = "", "", nil
	c.Notify.WebPushKey = nil
	c.AdminPort, c.AdminToken = "", ""
	c.TrialDays = 0
	c.EmailVerification = false
	c.AllowRegistration = false
	c.AutoConnect = true
	c.PasswordLoginDisabled = false
	c.AppleWalletDisabled = true
	// Inactivity deletion needs an emailed notice, and a self-service deletion
	// on desktop wipes at once, so nothing waits for an automatic wipe.
	c.InactiveUserMonths, c.UserDeletionDays, c.InactiveUserExclude = 0, 0, nil
	// The CLI and the app share the database file; without a wait a write
	// racing the other process fails at once as SQLITE_BUSY.
	if c.SQLiteBusyTimeout == 0 {
		c.SQLiteBusyTimeout = 5000
	}
	// The login page must not offer a server that could receive the credentials.
	noCustomAPI := false
	c.AllowCustomAPI = &noCustomAPI
	return nil
}

func loadMode(c *Config) error {
	switch m := getEnv("ECONUMO_MODE", ModeServer); m {
	case ModeServer, ModeDesktop:
		c.Mode = m
		return nil
	default:
		return fmt.Errorf("ECONUMO_MODE: invalid value %q (want %s or %s)", m, ModeServer, ModeDesktop)
	}
}
