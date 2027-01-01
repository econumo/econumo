package cli

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"

	appaccount "github.com/econumo/econumo/internal/account"
	accountrepo "github.com/econumo/econumo/internal/account/repo"
	appauthserver "github.com/econumo/econumo/internal/authserver"
	authserverrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/config"
	connectionrepo "github.com/econumo/econumo/internal/connection/repo"
	appcurrency "github.com/econumo/econumo/internal/currency"
	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/infra/auth"
	"github.com/econumo/econumo/internal/infra/clock"
	"github.com/econumo/econumo/internal/infra/mailer"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	appnotification "github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	appoauth "github.com/econumo/econumo/internal/oauth"
	oauthrepo "github.com/econumo/econumo/internal/oauth/repo"
	"github.com/econumo/econumo/internal/server"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
	"github.com/econumo/econumo/internal/version"
)

// container is the CLI composition root: an opened DB plus the services the
// commands use. It mirrors the constructors server.BuildAPI uses so CLI behavior
// matches the HTTP API exactly. Unlike the server it does NOT run migrations: the
// CLI assumes an already-migrated database (the server migrates on boot).
type container struct {
	db       *sql.DB
	owned    bool // true when this container opened db itself (newContainer, not newContainerFor)
	cfg      config.Config
	clk      clock.Real
	user     *appuser.Service
	currency *appcurrency.WriteService
	loader   appcurrency.RateLoader
	// loaderErr is reported by the rate commands only, so a bad provider
	// never stops the other commands.
	loaderErr error
	account   *appaccount.Service
	apps      *appauthserver.Service
	full      *appuser.Service
	users     *userrepo.Repo
	links     *connectionrepo.Repo
	bridges   bridgeStore
	tx        *backend.TxManager
}

// newContainer loads config, opens the database, and wires the container's
// services over it. The database backends are registered by cmd/econumo's
// blank imports.
func newContainer(ctx context.Context) (*container, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}

	be, ok := backend.Get(cfg.DatabaseDriver)
	if !ok {
		return nil, errors.New("no database backend registered for engine " + cfg.DatabaseDriver +
			" (registered: [" + strings.Join(backend.Registered(), ", ") + "])")
	}
	if c, ok := be.(backend.BusyTimeoutConfigurer); ok {
		c.SetBusyTimeout(cfg.SQLiteBusyTimeout)
	}
	db, err := be.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	slog.Debug("cli: database opened", "driver", cfg.DatabaseDriver)

	c := newContainerFor(cfg, db)
	c.owned = true
	return c, nil
}

// newContainerFor wires the services over an already-open database. Used by
// newContainer and by the migration command runner, which shares serve's
// connection and must not close it.
func newContainerFor(cfg config.Config, db *sql.DB) *container {
	txm := backend.NewTxManager(db)
	// Salt-free, like the API: every CLI user command runs in plaintext mode so a
	// CLI-created/edited user is readable by the running server. Only data:remove-salt
	// consumes cfg.DataSalt, and it builds its own salted encoder from it.
	encodeSvc := auth.NewEncodeService("")
	hasher := auth.NewPasswordHasher()
	clk := clock.New()

	// User service. currencyLookup + budgetExistence are required by the
	// constructor but are only exercised by the read/profile paths, not the
	// admin mutators. The access-token repo IS needed: password changes and
	// deactivation revoke stored tokens.
	userRepo := userrepo.NewRepo(cfg.DatabaseDriver, txm)
	accessTokens := userrepo.NewAccessTokenRepo(cfg.DatabaseDriver, txm)
	currencyLookup := currencyrepo.New(cfg.DatabaseDriver, txm)
	budgetExistence := server.NewUserBudgetAccess(cfg.DatabaseDriver, txm)
	passwordReqRepo := userrepo.NewPasswordRequestRepo(cfg.DatabaseDriver, txm)
	emailVerificationRepo := userrepo.NewEmailVerificationRepo(cfg.DatabaseDriver, txm)
	emailChangeRepo := userrepo.NewEmailChangeRequestRepo(cfg.DatabaseDriver, txm)
	mailTransport := server.MailTransport(cfg)
	resetMailer := mailer.NewResetSender(mailTransport, cfg.MailFrom, cfg.MailReplyTo, cfg.AppURL)
	userSvc := appuser.NewService(
		userRepo, txm, encodeSvc, hasher, accessTokens, server.NewUserCurrencyLookup(currencyLookup), budgetExistence,
		passwordReqRepo, resetMailer, emailVerificationRepo, nil,
		emailChangeRepo, nil,
		appuser.NewRandomAvatarPicker(), clk, nil, cfg.AllowRegistration, cfg.TrialDays, cfg.EmailVerification,
	)

	if cfg.AutoConnect {
		userSvc.EnableAutoConnect(server.NewUserAutoConnector(cfg.DatabaseDriver, txm))
	}

	// The oauth side of an account reclaim: user:change-password evicts whoever
	// holds the account, which includes their linked identities and pending
	// grants. No providers are needed to sweep those — the CLI never starts a
	// sign-in flow — so the slot is empty and the rate limiter nil.
	oauthSvc := appoauth.NewService(nil, server.NewOAuthUsers(userSvc),
		oauthrepo.NewIdentityRepo(cfg.DatabaseDriver, txm), oauthrepo.NewStateRepo(cfg.DatabaseDriver, txm),
		oauthrepo.NewHandoffRepo(cfg.DatabaseDriver, txm), txm, clk, nil, cfg.AppURL, cfg.AllowRegistration)
	userSvc.SetOAuthReclaimer(server.NewOAuthReclaimer(oauthSvc))
	// The CLI never serves /oauth/register, so no rate limiter.
	apps := appauthserver.NewService(authserverrepo.NewRepo(cfg.DatabaseDriver, txm), userSvc, txm, clk, nil, cfg.AppURL)
	userSvc.SetMCPGrantRevoker(apps)
	apps.SetUserInstall(!cfg.AppsUserInstallDisabled)
	apps.SetAppsAllowHTTP(cfg.AppsAllowHTTP)
	apps.SetAppsEnabled(!cfg.AppsDisabled)
	apps.SetAppOrderStore(userSvc)
	apps.SetManifestFetcher(appauthserver.NewHTTPManifestFetcher(nil))

	// user:change-password and user:deactivate revoke the Telegram link too,
	// with or without a bot token configured; every app command deletes the
	// app's notifications with its approvals.
	notifications := appnotification.NewService(appnotification.Deps{
		Repo:         notificationrepo.NewRepo(cfg.DatabaseDriver, txm),
		Destinations: notificationrepo.NewDestinationRepo(cfg.DatabaseDriver, txm),
		Apps:         server.NewNotificationApps(apps),
		Tx:           txm,
		Clock:        clk,
	})
	userSvc.SetNotificationChannels(notifications)
	apps.SetAppNotifications(server.NewAuthServerNotifications(notifications))
	userSvc.SetAppVersion(version.Version)

	currencyWriteRepo := currencyrepo.NewWriteRepo(cfg.DatabaseDriver, txm)
	currencySvc := appcurrency.NewWriteService(currencyWriteRepo, txm, clk)
	loader, loaderErr := server.RateLoader(cfg, clk.Now)

	// Account service, mirroring server.BuildAPI's wiring (internal/server/server.go).
	// Needed for the migration:* commands (e.g. zero-deleted-accounts); no CLI
	// account:* commands exist yet.
	accountRepo := accountrepo.NewRepo(cfg.DatabaseDriver, txm)
	folderRepo := accountrepo.NewFolderRepo(cfg.DatabaseDriver, txm)
	accountAccessRepo := accountrepo.NewAccessRepo(cfg.DatabaseDriver, txm)
	accountAccessResolver := connectionrepo.NewAccountAccessResolver(connectionrepo.NewRepo(cfg.DatabaseDriver, txm))
	accountSvc := appaccount.NewService(
		accountRepo, folderRepo, accountAccessRepo, server.NewAccountCurrencyLookup(currencyLookup), server.NewUserOwnerLookup(userRepo),
		accountAccessResolver, txm, clk,
	)
	apps.SetAppPlacer(server.NewAppPlacer(accountSvc, userRepo))

	userSvc.SetDeletion(
		userrepo.NewDeletionRepo(cfg.DatabaseDriver, txm), userrepo.NewAuditRepo(cfg.DatabaseDriver, txm),
		userrepo.NewDeletionRequestRepo(cfg.DatabaseDriver, txm), server.DeletionConfig(cfg),
	)
	userSvc.SetDeletionSender(mailer.NewDeletionSender(mailTransport, cfg.MailFrom, cfg.MailReplyTo, cfg.AppURL))

	return &container{
		db:        db,
		cfg:       cfg,
		clk:       clk,
		user:      userSvc,
		currency:  currencySvc,
		loader:    loader,
		loaderErr: loaderErr,
		account:   accountSvc,
		apps:      apps,
		users:     userRepo,
		links:     connectionrepo.NewRepo(cfg.DatabaseDriver, txm),
		bridges:   importsrepo.NewRepo(cfg.DatabaseDriver, txm),
		tx:        txm,
	}
}

// fullUser is the user service wired like the server's, data wiper included,
// built on first use: only a wipe needs the whole service graph.
func (c *container) fullUser() (*appuser.Service, error) {
	if c.full != nil {
		return c.full, nil
	}
	built, err := server.BuildWithServices(c.cfg, c.db, server.Seams{})
	if err != nil {
		return nil, err
	}
	c.full = built.Users
	return c.full, nil
}

// Close releases the database connection this container opened. A no-op for a
// container built by newContainerFor over a caller-owned db (e.g. the
// migration command runner sharing serve's connection): that db outlives the
// container and must not be closed here.
func (c *container) Close() {
	if c.owned && c.db != nil {
		_ = c.db.Close()
	}
}
