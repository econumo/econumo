// Package server assembles the full Econumo HTTP API from its modules. The
// wiring lives here (rather than in cmd/econumo) so the production binary AND
// the test harnesses build the IDENTICAL handler from the same code path — the
// engine-comparison suite (internal/test/enginecompare) exercises the real
// production router on both SQLite and PostgreSQL without re-wiring the modules
// (which would silently drift).
package server

import (
	"context"
	"crypto/ecdsa"
	"database/sql"
	"net/http"

	appaudit "github.com/econumo/econumo/internal/audit"
	appauthserver "github.com/econumo/econumo/internal/authserver"
	"github.com/econumo/econumo/internal/config"
	appcurrency "github.com/econumo/econumo/internal/currency"
	appimports "github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/infra/mailer"
	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	appoauth "github.com/econumo/econumo/internal/oauth"
	apponboarding "github.com/econumo/econumo/internal/onboarding"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/vo"
	appsystem "github.com/econumo/econumo/internal/system"
	apptransaction "github.com/econumo/econumo/internal/transaction"
	appuser "github.com/econumo/econumo/internal/user"
	"github.com/econumo/econumo/internal/web/router"
)

// Seams are BuildAPI's injectable sources of nondeterminism. The zero value
// wires production defaults (real clock, random avatar picker); tests override
// them so responses stay byte-stable (golden files, engine comparison).
type Seams struct {
	captureOnboarding func(*apponboarding.Service)
	Clock             port.Clock
	Avatars           appuser.AvatarPicker
	// Updates is the release-check service. serve constructs an enabled one and
	// starts its poller; nil (every test and CLI path) wires a disabled service
	// that never polls, keeping responses deterministic and hermetic.
	Updates *appsystem.Service
	// Mailer overrides the reset-email transport. nil wires the config-derived
	// transport (console default / Resend); tests inject a recording transport to
	// capture the emitted reset code, which is no longer readable from the DB.
	Mailer mailer.Mailer
	// ImportProviders replaces the client of an enabled pull provider, keyed
	// by provider name (simplefin, bridge:<id>); tests inject a stub so no
	// scenario reaches the network. Config alone decides which providers are
	// enabled: an entry for a provider that is not enabled is ignored.
	ImportProviders map[string]appimports.Provider
	// ImportEBridges replaces the services of the bridges added by command,
	// for the same reason.
	ImportEBridges appimports.EBridges
	// OAuthProviders, when non-nil, are the provider clients to mount; serve
	// builds them once (so the boot probe warms the same discovery cache the
	// server uses) and tests inject fakes. nil builds them from cfg.
	OAuthProviders []appoauth.Provider
	// OAuthHTTPClient is the HTTP client for provider discovery/token/JWKS
	// calls when providers are built from cfg (nil = the default 10s client);
	// the apiparity harness maps a fixed literal issuer onto its fake.
	OAuthHTTPClient *http.Client
	// BillingHTTPClient is the client for billing's get-access when
	// ECONUMO_BILLING_URL is set (nil = a client with billing.Timeout); tests
	// answer through a stub transport.
	BillingHTTPClient *http.Client
	// OnboardingDecider, when non-nil, is the AI decision provider onboarding
	// asks (savings, icon suggestions and the import's icon review) instead of
	// the configured one, and OnboardingRunner replaces how its background
	// jobs start; tests use them to observe the jobs inline without a network.
	OnboardingDecider apponboarding.Decider
	OnboardingRunner  apponboarding.Runner
	// OnboardingScheduler replaces the timer that waits for a CSV import's
	// last chunk before its icon review; tests fire it themselves.
	OnboardingScheduler apponboarding.Scheduler
	// ImportsCompleter, ImportsDecider and ImportsJobRunner do the same for the
	// import rule suggestion job (step 1 asks the completer, step 2's payee
	// pick the decider).
	ImportsCompleter appimports.Completer
	ImportsDecider   appimports.Decider
	ImportsJobRunner func(func())
	// TransactionCompleter replaces the AI provider the CSV column guesser asks.
	TransactionCompleter apptransaction.Completer
	// TransactionStatementReader replaces the AI provider that reads statement files.
	TransactionStatementReader apptransaction.StatementCompleter
	// Telegram replaces the Bot API client (nil = the real client when a bot
	// token is configured) and TelegramBot presets the bot getMe would report,
	// so tests can connect a chat without the network or the worker.
	Telegram    telegram.Client
	TelegramBot *telegram.Bot
	// AppManifestFetcher replaces the HTTP fetcher of embedded apps'
	// manifests and logos (nil = the real one).
	AppManifestFetcher appauthserver.ManifestFetcher
	// AppAsker and AppDecider replace the AI provider the app AI routes reach
	// (nil = the configured one); either one also lets ask-ai send schemas.
	AppAsker   appauthserver.AppAsker
	AppDecider appauthserver.AppDecider
	// captureAuth hands tests the user and authorization-server services as
	// Build wires them.
	captureAuth func(*appuser.Service, *appauthserver.Service)
	// captureNotification hands tests the notification service as Build wires
	// it, so they can drive its dispatch by hand.
	captureNotification func(*appnotification.Service)
	// WebPush replaces the push client (nil = the real client when a VAPID
	// key is configured, outside desktop mode) and WebPushKey the VAPID key
	// (nil = the configured one).
	WebPush    webpush.Client
	WebPushKey *ecdsa.PrivateKey
	// NotificationDestinations, when set, wraps the notification destination
	// repository, so a test can fail or pause a write inside the request's
	// own transaction.
	NotificationDestinations func(appnotification.DestinationRepository) appnotification.DestinationRepository
	// AccountLists, when set, wraps every account list read of a feature
	// (feature: "imports": the response after a manual import commits and the
	// background suggestion job), so a test can fail those reads alone, e.g.
	// a failure between COMMIT and the response.
	AccountLists func(feature string, read AccountListRead) AccountListRead
	// CategoryLists, when set, wraps the category list read that builds the
	// category write responses (create-category's item position among them), so
	// a test can fail it after the write commits.
	CategoryLists func(read CategoryListRead) CategoryListRead
}

// AccountListRead is the account list a response embeds.
type AccountListRead func(ctx context.Context, userID vo.Id) ([]model.AccountResult, error)

// CategoryListRead is the category list the category write responses read.
type CategoryListRead func(ctx context.Context, userID string) ([]model.CategoryViewRow, error)

type categoryListOverride struct{ read CategoryListRead }

func (r categoryListOverride) CategoryListView(ctx context.Context, userID string) ([]model.CategoryViewRow, error) {
	return r.read(ctx, userID)
}

type Workers struct {
	Rates         *appcurrency.RateUpdater
	Notifications *appnotification.Worker
	Apps          *appauthserver.ManifestRefresher
	DataDeletions *appauthserver.DataDeletionDispatcher
	CodePurge     *appauthserver.CodePurger
	Audit         *appaudit.Recorder
	AuditPurge    *appaudit.Purger
}

// OnboardingService returns the onboarding service wired exactly as serve wires
// it, for CLI commands that run its AI jobs. Build's handlers, rate updater and
// pollers are discarded and never started.
func OnboardingService(cfg config.Config, db *sql.DB) (*apponboarding.Service, error) {
	var svc *apponboarding.Service
	if _, _, _, err := Build(cfg, db, Seams{captureOnboarding: func(s *apponboarding.Service) { svc = s }}); err != nil {
		return nil, err
	}
	return svc, nil
}

// BuildAPI wires every resource module over the given (already opened+migrated)
// database and returns the full HTTP handler. The caller owns the DB and the
// seams (clock, avatar picker) so tests can inject deterministic ones and point
// at either engine; the engine is read from cfg.DatabaseDriver, which selects
// the per-engine sqlc query adapters in every repository constructor.
func BuildAPI(cfg config.Config, db *sql.DB, seams Seams) http.Handler {
	api, _, _, err := Build(cfg, db, seams)
	if err != nil {
		// Test-only entry: every harness uses the seeded USD base. serve calls
		// Build directly and reports the error.
		panic(err)
	}
	return api
}

// Build wires the service graph once and returns both edges: the public API
// handler and the private admin handler. They share one set of services rather
// than each opening its own, and serve decides whether to listen on the admin
// one (see cfg.AdminPort/AdminToken). The third return holds the background
// workers; serve starts them, BuildAPI and tests discard them, so Build itself
// never starts anything.
func Build(cfg config.Config, db *sql.DB, seams Seams) (http.Handler, http.Handler, Workers, error) {
	b, err := BuildWithServices(cfg, db, seams)
	if err != nil {
		return nil, nil, Workers{}, err
	}
	return b.API, b.Admin, b.Workers(), nil
}

type pinger struct{ db *sql.DB }

var _ router.Pinger = pinger{}

func (p pinger) Ping(ctx context.Context) error { return p.db.PingContext(ctx) }

// MailTransport builds the MAILER_DSN transport; the CLI container shares it.
func MailTransport(cfg config.Config) mailer.Mailer {
	return mailer.New(mailer.Transport{
		Provider: cfg.MailProvider,
		APIKey:   cfg.MailAPIKey,
		SMTP: mailer.SMTPConfig{
			Host:        cfg.MailSMTPHost,
			Port:        cfg.MailSMTPPort,
			Username:    cfg.MailSMTPUsername,
			Password:    cfg.MailSMTPPassword,
			ImplicitTLS: cfg.MailSMTPImplicitTLS,
			Insecure:    cfg.MailSMTPInsecure,
		},
	})
}
