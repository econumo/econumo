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
	"fmt"
	"log/slog"
	"net/http"
	"time"

	appaccount "github.com/econumo/econumo/internal/account"
	handleraccount "github.com/econumo/econumo/internal/account/api"
	accountmcp "github.com/econumo/econumo/internal/account/mcp"
	accountrepo "github.com/econumo/econumo/internal/account/repo"
	appadmin "github.com/econumo/econumo/internal/admin"
	handleradmin "github.com/econumo/econumo/internal/admin/api"
	appauthserver "github.com/econumo/econumo/internal/authserver"
	handlerauthserver "github.com/econumo/econumo/internal/authserver/api"
	"github.com/econumo/econumo/internal/authserver/oauthhttp"
	authserverrepo "github.com/econumo/econumo/internal/authserver/repo"
	appbudget "github.com/econumo/econumo/internal/budget"
	handlerbudget "github.com/econumo/econumo/internal/budget/api"
	budgetmcp "github.com/econumo/econumo/internal/budget/mcp"
	budgetrepo "github.com/econumo/econumo/internal/budget/repo"
	appcategory "github.com/econumo/econumo/internal/category"
	handlercategory "github.com/econumo/econumo/internal/category/api"
	categorymcp "github.com/econumo/econumo/internal/category/mcp"
	categoryrepo "github.com/econumo/econumo/internal/category/repo"
	"github.com/econumo/econumo/internal/config"
	appconnection "github.com/econumo/econumo/internal/connection"
	handlerconnection "github.com/econumo/econumo/internal/connection/api"
	connectionmcp "github.com/econumo/econumo/internal/connection/mcp"
	connectionrepo "github.com/econumo/econumo/internal/connection/repo"
	appcurrency "github.com/econumo/econumo/internal/currency"
	handlercurrency "github.com/econumo/econumo/internal/currency/api"
	currencymcp "github.com/econumo/econumo/internal/currency/mcp"
	currencyrepo "github.com/econumo/econumo/internal/currency/repo"
	appdebt "github.com/econumo/econumo/internal/debt"
	handlerdebt "github.com/econumo/econumo/internal/debt/api"
	debtrepo "github.com/econumo/econumo/internal/debt/repo"
	handlerdesktop "github.com/econumo/econumo/internal/desktop/api"
	appimports "github.com/econumo/econumo/internal/imports"
	handlerimports "github.com/econumo/econumo/internal/imports/api"
	"github.com/econumo/econumo/internal/imports/applewallet"
	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/imports/simplefin"
	"github.com/econumo/econumo/internal/infra/ai"
	"github.com/econumo/econumo/internal/infra/auth"
	"github.com/econumo/econumo/internal/infra/clock"
	"github.com/econumo/econumo/internal/infra/handoff"
	"github.com/econumo/econumo/internal/infra/i18n"
	"github.com/econumo/econumo/internal/infra/idempotency"
	"github.com/econumo/econumo/internal/infra/instance"
	"github.com/econumo/econumo/internal/infra/mailer"
	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/infra/webpush"
	applabel "github.com/econumo/econumo/internal/label"
	handlerlabel "github.com/econumo/econumo/internal/label/api"
	labelmcp "github.com/econumo/econumo/internal/label/mcp"
	labelrepo "github.com/econumo/econumo/internal/label/repo"
	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	handlernotification "github.com/econumo/econumo/internal/notification/api"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	appoauth "github.com/econumo/econumo/internal/oauth"
	handleroauth "github.com/econumo/econumo/internal/oauth/api"
	oauthrepo "github.com/econumo/econumo/internal/oauth/repo"
	apponboarding "github.com/econumo/econumo/internal/onboarding"
	handleronboarding "github.com/econumo/econumo/internal/onboarding/api"
	apppayee "github.com/econumo/econumo/internal/payee"
	handlerpayee "github.com/econumo/econumo/internal/payee/api"
	payeemcp "github.com/econumo/econumo/internal/payee/mcp"
	payeerepo "github.com/econumo/econumo/internal/payee/repo"
	apprecurring "github.com/econumo/econumo/internal/recurring"
	handlerrecurring "github.com/econumo/econumo/internal/recurring/api"
	recurringrepo "github.com/econumo/econumo/internal/recurring/repo"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/vo"
	appsystem "github.com/econumo/econumo/internal/system"
	handlersystem "github.com/econumo/econumo/internal/system/api"
	apptag "github.com/econumo/econumo/internal/tag"
	handlertag "github.com/econumo/econumo/internal/tag/api"
	tagmcp "github.com/econumo/econumo/internal/tag/mcp"
	tagrepo "github.com/econumo/econumo/internal/tag/repo"
	apptransaction "github.com/econumo/econumo/internal/transaction"
	handlertransaction "github.com/econumo/econumo/internal/transaction/api"
	transactionmcp "github.com/econumo/econumo/internal/transaction/mcp"
	transactionrepo "github.com/econumo/econumo/internal/transaction/repo"
	appuser "github.com/econumo/econumo/internal/user"
	handleruser "github.com/econumo/econumo/internal/user/api"
	usermcp "github.com/econumo/econumo/internal/user/mcp"
	userrepo "github.com/econumo/econumo/internal/user/repo"
	"github.com/econumo/econumo/internal/version"
	"github.com/econumo/econumo/internal/web/apidoc"
	webmcp "github.com/econumo/econumo/internal/web/mcp"
	"github.com/econumo/econumo/internal/web/middleware"
	"github.com/econumo/econumo/internal/web/router"
	"github.com/econumo/econumo/web"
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
	// ImportProviders overrides the pull-import providers keyed by
	// model.ImportProvider* name. nil registers the real SimpleFIN client;
	// tests inject a stub so no scenario reaches the network.
	ImportProviders map[string]appimports.Provider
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
	Activity      *appauthserver.ActivityRecorder
	ActivityPurge *appauthserver.ActivityPurger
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
	clk := seams.Clock
	if clk == nil {
		clk = clock.New()
	}
	avatars := seams.Avatars
	if avatars == nil {
		avatars = appuser.NewRandomAvatarPicker()
	}
	txm := backend.NewTxManager(db)

	// The API ignores ECONUMO_DATA_SALT: it always runs salt-free (plaintext email,
	// looked up by its normalized form). The salt is consumed only by the data:remove-salt
	// migration, so a still-salted database must be migrated before its users can log in.
	encodeSvc := auth.NewEncodeService("")
	hasher := auth.NewPasswordHasher()

	userRepo := userrepo.NewRepo(cfg.DatabaseDriver, txm)
	userReadRepo := userrepo.NewReadRepo(cfg.DatabaseDriver, txm)
	accessTokens := userrepo.NewAccessTokenRepo(cfg.DatabaseDriver, txm)
	currencyLookup := currencyrepo.New(cfg.DatabaseDriver, txm)

	// The base currency is resolved exactly once: every stored rate is
	// denominated "X per 1 base unit", so consumers get the resolved row, not
	// a code to re-look-up. A bad code refuses to boot instead of failing at
	// runtime as lookup errors.
	baseID, err := currencyLookup.GetIDByCode(context.Background(), cfg.CurrencyBase)
	if err != nil {
		return nil, nil, Workers{}, fmt.Errorf("ECONUMO_CURRENCY_BASE=%q does not match any global currency; add it first with currency:add", cfg.CurrencyBase)
	}
	base := model.BaseCurrency{ID: baseID, Code: cfg.CurrencyBase}

	budgetAccess := NewUserBudgetAccess(cfg.DatabaseDriver, txm)

	passwordReqRepo := userrepo.NewPasswordRequestRepo(cfg.DatabaseDriver, txm)
	emailVerificationRepo := userrepo.NewEmailVerificationRepo(cfg.DatabaseDriver, txm)
	emailChangeRepo := userrepo.NewEmailChangeRequestRepo(cfg.DatabaseDriver, txm)
	mailTransport := seams.Mailer
	if mailTransport == nil {
		mailTransport = MailTransport(cfg)
	}
	resetMailer := mailer.NewResetSender(mailTransport, cfg.MailFrom, cfg.MailReplyTo, cfg.AppURL)
	verifyMailer := mailer.NewVerifySender(mailTransport, cfg.MailFrom, cfg.MailReplyTo, cfg.AppURL)
	changeMailer := mailer.NewChangeEmailSender(mailTransport, cfg.MailFrom, cfg.MailReplyTo, cfg.AppURL)
	identityMailer := mailer.NewIdentitySender(mailTransport, cfg.MailFrom, cfg.MailReplyTo, cfg.AppURL)
	limiterLimits := map[string]int{
		appuser.RateScopeLogin:              cfg.RateLimitLogin,
		appuser.RateScopeReset:              cfg.RateLimitReset,
		appuser.RateScopeRemind:             cfg.RateLimitRemind,
		appuser.RateScopeRegister:           cfg.RateLimitRegister,
		appuser.RateScopeVerifyEmail:        cfg.RateLimitVerifyEmail,
		appuser.RateScopeConfirmEmail:       cfg.RateLimitConfirmEmail,
		appuser.RateScopeRequestEmailChange: cfg.RateLimitRequestEmailChange,
		appuser.RateScopeConfirmEmailChange: cfg.RateLimitConfirmEmailChange,
		appuser.RateScopeOpenProfile:        cfg.RateLimitLogin,
		appconnection.RateScopeAcceptInvite: cfg.RateLimitAccept,
		appimports.RateScopeIngest:          cfg.RateLimitIngest,
		appimports.RateScopeClaimSetupToken: cfg.RateLimitClaimSetupToken,
		appimports.RateScopeSync:            cfg.RateLimitSync,
		appimports.RateScopePreviewRule:     cfg.RateLimitPreviewRule,
		// A background AI round trip per import batch; the job is skipped over the cap.
		appimports.RateScopeSuggest: 30,
		// One file-import classification (all its chunks share a run) asks
		// the AI a few times; a handful of files per window is plenty.
		appimports.RateScopeClassify: 20,
		// Each onboarding classification is a paid AI round trip; Day 0 needs a handful.
		apponboarding.RateScopeClassify: 20,
		// The new category and account forms ask while the user types (after a
		// pause, and only for names not answered before), and items saved still
		// on the placeholder ask once more; 60 covers a long Day 0.
		apponboarding.RateScopeSuggestIcon: 60,
		// One icon review per CSV import, apart from the savings job's allowance.
		apponboarding.RateScopeIcons: 20,
		// The CSV import wizard asks once per parsed file.
		apptransaction.RateScopeImportColumns:   20,
		apptransaction.RateScopeImportStatement: 10,
		// Each test notification is a message to the user's own phone or chat.
		appnotification.RateScopeTest: 10,
		// No per-key cap: the caller of start-login/start-link is anonymous
		// until the provider answers. The per-IP per-minute cap applies.
		appoauth.RateScopeOAuthStart: 0,
		// No per-key cap: dynamic client registration is anonymous. Only
		// the per-IP per-minute cap applies.
		appauthserver.RateScopeRegister: 0,
		// Each preview, install by address or update fetches the app's address.
		appauthserver.RateScopeAppInstall: 20,
		appauthserver.RateScopeAppCode:    120,
		// Keyed by user and app.
		appauthserver.RateScopeAppLauncher: 120,
	}
	limiterIPExempt := map[string]bool{
		// One user's own limit could fill the cap for a household behind one IP, and
		// their effects stay inside the caller's account.
		appimports.RateScopeIngest:              true,
		appimports.RateScopePreviewRule:         true,
		appimports.RateScopeSuggest:             true,
		apponboarding.RateScopeClassify:         true,
		apponboarding.RateScopeIcons:            true,
		apponboarding.RateScopeSuggestIcon:      true,
		apptransaction.RateScopeImportColumns:   true,
		appauthserver.RateScopeAppInstall:       true,
		appauthserver.RateScopeAppCode:          true,
		appauthserver.RateScopeAppLauncher:      true,
		appimports.RateScopeClassify:            true,
		apptransaction.RateScopeImportStatement: true,
		appnotification.RateScopeTest:           true,
	}
	// Ceilings per email address across all client IPs, above the per-address-and-IP
	// limits. Reset and confirm-email take a 6-digit code, so their guess budget stays
	// close to the plain limit; the others can afford one that takes many IPs to reach.
	for scope, factor := range map[string]int{
		appuser.RateScopeLogin:        10,
		appuser.RateScopeRemind:       10,
		appuser.RateScopeRegister:     10,
		appuser.RateScopeVerifyEmail:  10,
		appuser.RateScopeReset:        2,
		appuser.RateScopeConfirmEmail: 2,
	} {
		for _, suffix := range []string{appuser.EmailCeilingScopeSuffix, appuser.UnknownEmailCeilingScopeSuffix} {
			limiterLimits[scope+suffix] = factor * limiterLimits[scope]
			limiterIPExempt[scope+suffix] = true // allowEmailAttempt counts it under its base scope
		}
	}
	authLimiter := ratelimit.New(ratelimit.Config{
		Limits: limiterLimits,
		Window: cfg.RateLimitWindow,
		IP:     cfg.RateLimitIP,
		// Guess counters a spray of invented keys must not evict. Their keys are real
		// accounts only: user ids, and addresses via countUnknownEmailAttempt.
		Pinned: map[string]bool{
			appuser.RateScopeLogin + appuser.EmailCeilingScopeSuffix:        true,
			appuser.RateScopeReset + appuser.EmailCeilingScopeSuffix:        true,
			appuser.RateScopeConfirmEmail + appuser.EmailCeilingScopeSuffix: true,
			appuser.RateScopeConfirmEmailChange:                             true,
			appuser.RateScopeOpenProfile:                                    true,
			appconnection.RateScopeAcceptInvite:                             true,
		},
		IPExempt: limiterIPExempt,
	}, clk)
	userSvc := appuser.NewService(
		userRepo, txm, encodeSvc, hasher, accessTokens, NewUserCurrencyLookup(currencyLookup), budgetAccess,
		passwordReqRepo, resetMailer, emailVerificationRepo, verifyMailer,
		emailChangeRepo, changeMailer,
		avatars, clk, authLimiter, cfg.AllowRegistration, cfg.TrialDays, cfg.EmailVerification,
	)
	if cfg.PasswordLoginDisabled {
		userSvc.DisablePasswordLogin()
	}
	if cfg.AutoConnect {
		userSvc.EnableAutoConnect(NewUserAutoConnector(cfg.DatabaseDriver, txm))
	}
	userReadSvc := appuser.NewReadService(userReadRepo, encodeSvc, clk)
	billingSvc := appuser.NewBillingService(cfg.BillingURL, handoff.NewSigner(cfg.AdminToken), clk)
	billingAccessSvc, err := newBillingAccessService(cfg, userRepo, connectionrepo.NewRepo(cfg.DatabaseDriver, txm), clk, seams.BillingHTTPClient)
	if err != nil {
		return nil, nil, Workers{}, err
	}
	userHandlers := handleruser.NewHandlers(userSvc, userReadSvc, clk, billingSvc, billingAccessSvc)

	oauthProviders := seams.OAuthProviders
	if oauthProviders == nil {
		oauthProviders, err = appoauth.ProvidersFromConfig(cfg, seams.OAuthHTTPClient)
		if err != nil {
			return nil, nil, Workers{}, err
		}
	}
	oauthSvc := appoauth.NewService(oauthProviders, NewOAuthUsers(userSvc),
		oauthrepo.NewIdentityRepo(cfg.DatabaseDriver, txm), oauthrepo.NewStateRepo(cfg.DatabaseDriver, txm),
		oauthrepo.NewHandoffRepo(cfg.DatabaseDriver, txm), txm, clk, authLimiter, cfg.AppURL, cfg.AllowRegistration)
	if cfg.PasswordLoginDisabled {
		oauthSvc.DisablePasswordLogin()
	}
	userSvc.SetAppVersion(version.Version)
	userSvc.SetLogoutURLBuilder(oauthLogoutURLs{oauth: oauthSvc})
	userSvc.SetOAuthReclaimer(NewOAuthReclaimer(oauthSvc))
	userSvc.SetIdentityEmailLister(NewIdentityEmailLister(oauthSvc))
	oauthSvc.SetNotifier(NewOAuthNotifier(userSvc, identityMailer, oauthSvc))
	oauthHandlers := handleroauth.NewHandlers(oauthSvc)

	authSrv := appauthserver.NewService(authserverrepo.NewRepo(cfg.DatabaseDriver, txm), userSvc, txm, clk, authLimiter, cfg.AppURL)
	userSvc.SetMCPGrantRevoker(authSrv)
	authSrv.SetUserInstall(!cfg.AppsUserInstallDisabled)
	authSrv.SetAppOrderStore(userSvc)
	if seams.AppManifestFetcher != nil {
		authSrv.SetManifestFetcher(seams.AppManifestFetcher)
	} else {
		authSrv.SetManifestFetcher(appauthserver.NewHTTPManifestFetcher(nil))
	}
	if seams.captureAuth != nil {
		seams.captureAuth(userSvc, authSrv)
	}
	if cfg.AppURL != "" && !authSrv.Enabled() {
		slog.Warn("mcp oauth disabled: ECONUMO_URL must be an https origin with no path (plain http only on a loopback host)")
	}

	// Shared-account access resolver (account owner + connected-user grant role),
	// used by the category/tag create-for-account paths.
	accountAccessResolver := connectionrepo.NewAccountAccessResolver(connectionrepo.NewRepo(cfg.DatabaseDriver, txm))

	// budgetRepo is built here rather than beside budgetSvc below because the
	// classification services take a merger over it; budgetSvc itself still needs
	// the later dependencies.
	budgetRepo := budgetrepo.NewRepo(cfg.DatabaseDriver, txm)
	classificationMerger := classificationBudgetMerger{svc: appbudget.NewMergeService(budgetRepo, budgetRepo, budgetRepo, clk)}

	categoryRepo := categoryrepo.NewRepo(cfg.DatabaseDriver, txm)
	categoryReadRepo := categoryrepo.NewReadRepo(cfg.DatabaseDriver, txm)
	var categoryWriteRead appcategory.ReadModel = categoryReadRepo
	if seams.CategoryLists != nil {
		categoryWriteRead = categoryListOverride{read: seams.CategoryLists(categoryReadRepo.CategoryListView)}
	}
	categorySvc := appcategory.NewService(categoryRepo, txm, clk, categoryWriteRead, accountAccessResolver, classificationMerger)
	categoryReadSvc := appcategory.NewReadService(categoryReadRepo)
	categoryHandlers := handlercategory.NewHandlers(categorySvc, categoryReadSvc)

	tagRepo := tagrepo.NewRepo(cfg.DatabaseDriver, txm)
	tagReadRepo := tagrepo.NewReadRepo(cfg.DatabaseDriver, txm)
	tagSvc := apptag.NewService(tagRepo, txm, clk, tagReadRepo, accountAccessResolver, classificationMerger)
	tagReadSvc := apptag.NewReadService(tagReadRepo)
	tagHandlers := handlertag.NewHandlers(tagSvc, tagReadSvc)

	labelRepo := labelrepo.NewRepo(cfg.DatabaseDriver, txm)
	labelReadRepo := labelrepo.NewReadRepo(cfg.DatabaseDriver, txm)
	labelSvc := applabel.NewService(labelRepo, txm, clk, labelReadRepo, accountAccessResolver)
	labelReadSvc := applabel.NewReadService(labelReadRepo)
	labelHandlers := handlerlabel.NewHandlers(labelSvc, labelReadSvc)

	// Both classification kinds share one user-facing name namespace.
	WireClassificationNames(tagSvc, labelSvc)

	payeeRepo := payeerepo.NewRepo(cfg.DatabaseDriver, txm)
	payeeReadRepo := payeerepo.NewReadRepo(cfg.DatabaseDriver, txm)
	payeeSvc := apppayee.NewService(payeeRepo, txm, clk, payeeReadRepo, accountAccessResolver)
	payeeReadSvc := apppayee.NewReadService(payeeReadRepo)
	payeeHandlers := handlerpayee.NewHandlers(payeeSvc, payeeReadSvc)

	currencyReadRepo := currencyrepo.NewReadRepo(cfg.DatabaseDriver, txm)
	currencyReadSvc := appcurrency.NewReadService(currencyReadRepo, base)
	currencyManageRepo := currencyrepo.NewManageRepo(cfg.DatabaseDriver, txm)
	currencyManageSvc := appcurrency.NewManageService(currencyManageRepo, txm, clk,
		NewCurrencyProfileCurrency(userRepo), base)
	currencyHandlers := handlercurrency.NewHandlers(currencyReadSvc, currencyManageSvc)

	// In-process exchange-rate updater. Enabled only when a cadence is set AND an
	// OER token is present; serve starts its poller (Build's third return),
	// BuildAPI and tests discard it (a disabled updater never polls).
	currencyWriteRepo := currencyrepo.NewWriteRepo(cfg.DatabaseDriver, txm)
	// An admin MAY change the base; old rate rows stay untouched and inert
	// (they carry their own base_currency_id). This WARN is the only
	// acknowledgment of such a change.
	if latestBase, ok, lbErr := currencyWriteRepo.LatestRateBase(context.Background()); lbErr == nil && ok && latestBase != base.ID {
		slog.Warn("stored rates were written against a different base currency; conversions will use only rates written against the current base",
			"configured_base", base.Code, "stored_base_currency_id", latestBase)
	}
	currencyWriteSvc := appcurrency.NewWriteService(currencyWriteRepo, txm, clk)
	rateLoader := currencyrepo.NewLoader(cfg.OpenExchangeRatesToken, clk.Now)
	rateUpdaterEnabled := cfg.CurrencyUpdateIntervalDays > 0 && cfg.OpenExchangeRatesToken != ""
	if cfg.CurrencyUpdateIntervalDays > 0 && cfg.OpenExchangeRatesToken == "" {
		slog.Warn("ECONUMO_CURRENCY_UPDATE_INTERVAL is set but OPEN_EXCHANGE_RATES_TOKEN is empty; in-process rate updates are disabled")
	}
	rateUpdater := appcurrency.NewRateUpdater(
		rateUpdaterEnabled, cfg.CurrencyUpdateIntervalDays, cfg.CurrencyBase,
		rateLoader, currencyWriteSvc, clk,
	)

	updates := seams.Updates
	if updates == nil {
		updates = appsystem.NewService(false, appsystem.DefaultFeedURL)
	}
	systemHandlers := handlersystem.NewHandlers(updates)

	accountRepo := accountrepo.NewRepo(cfg.DatabaseDriver, txm)
	folderRepo := accountrepo.NewFolderRepo(cfg.DatabaseDriver, txm)
	accountCurrencyLookup := NewAccountCurrencyLookup(currencyLookup)
	userOwnerLookup := NewUserOwnerLookup(userRepo)

	// Account service is built before connection: delete-connection's unwind
	// needs it (via ConnectionAccountAccessRevoker), and account is otherwise
	// self-sufficient — it no longer references connection.
	accountAccessRepo := accountrepo.NewAccessRepo(cfg.DatabaseDriver, txm)
	accountSvc := appaccount.NewService(
		accountRepo, folderRepo, accountAccessRepo, accountCurrencyLookup, userOwnerLookup, accountAccessResolver, txm, clk,
	)
	// One AI client shared by every feature that declares a Completer or a
	// Decider port. It is handed out as a Completer only when the DSN names a
	// chat model (cfg.AIEnabled) and as a Decider only when it names a decision
	// model (cfg.AIDecisionsEnabled); nil (no ECONUMO_AI_DSN) leaves every
	// feature without AI.
	var aiClient *ai.Client
	if cfg.AIEnabled || cfg.AIDecisionsEnabled {
		aiCfg := ai.Config{
			Dialect: cfg.AIDialect, ChatURL: cfg.AIChatURL, DecisionsURL: cfg.AIDecisionsURL,
			APIKey: cfg.AIAPIKey, Model: cfg.AIModel, DecisionModel: cfg.AIDecisionModel, JSONSchema: cfg.AIJSON,
		}
		if cfg.AIDialect == config.AIDialectEconumo {
			// An econumo AI gateway: each call carries a short-lived
			// token naming the user, signed with the admin token both sides share.
			aiSigner := handoff.NewSigner(cfg.AdminToken)
			aiCfg.Sign = func(uid string) (string, error) { return aiSigner.SignAI(uid, clk.Now()) }
		}
		aiClient = ai.New(aiCfg)
	}
	accountHandlers := handleraccount.NewHandlers(accountSvc)

	// Budget service is built before connection: delete-connection's unwind
	// removes budget memberships (access + seeded records) via RemoveMember.
	budgetReadRepo := budgetrepo.NewReadRepo(cfg.DatabaseDriver, txm)
	rateProvider := currencyrepo.NewRateProvider(cfg.DatabaseDriver, txm, currencyLookup, base.ID)
	convertor := appcurrency.NewConvertor(rateProvider)
	budgetSvc := appbudget.NewService(
		budgetRepo, budgetReadRepo, convertor, rateProvider,
		NewBudgetUserLookup(userRepo, clk),
		NewBudgetAccountLookup(accountRepo),
		NewBudgetCurrencyLookup(currencyLookup),
		budgetrepo.NewMetadataLookup(NewBudgetCategoryMetadataLookup(categoryRepo), NewBudgetTagMetadataLookup(tagRepo), NewBudgetPayeeMetadataLookup(payeeRepo)),
		accountAccessResolver,
		txm, clk,
	)
	shiftedRates := rateProvider.Windowed()
	budgetSvc.SetShiftedPeriodRates(appcurrency.NewConvertor(shiftedRates), shiftedRates)
	budgetHandlers := handlerbudget.NewHandlers(budgetSvc)

	onboardingSvc := apponboarding.NewService(budgetSvc, NewOnboardingAccountReader(accountRepo, accountCurrencyLookup), NewOnboardingUserFacts(userRepo, clk))
	onboardingSvc.SetSteps(apponboarding.Steps{
		Tx: txm, Clock: clk,
		Users:      userSvc,
		Categories: NewOnboardingCategories(categorySvc, categoryReadSvc),
		Accounts:   NewOnboardingAccounts(accountSvc, accountRepo, accountCurrencyLookup, clk),
		Currencies: NewOnboardingCurrencies(currencyManageSvc, accountCurrencyLookup),
		Budgets:    budgetSvc,
	})
	onboardingSvc.SetIconUsage(NewOnboardingIconUsage(categoryRepo))
	if seams.OnboardingDecider != nil {
		onboardingSvc.SetDecider(seams.OnboardingDecider, authLimiter)
	} else if cfg.AIDecisionsEnabled {
		onboardingSvc.SetDecider(aiClient, authLimiter)
	}
	if seams.OnboardingRunner != nil {
		onboardingSvc.SetRunner(seams.OnboardingRunner)
	}
	if seams.OnboardingScheduler != nil {
		onboardingSvc.SetScheduler(seams.OnboardingScheduler)
	}
	if seams.captureOnboarding != nil {
		seams.captureOnboarding(onboardingSvc)
	}
	onboardingHandlers := handleronboarding.NewHandlers(onboardingSvc)
	createdIcons := NewCreatedIcons(txm, onboardingSvc)
	categorySvc.SetCreatedIcons(createdIcons)
	accountSvc.SetCreatedIcons(createdIcons)
	budgetSvc.SetCreatedIcons(createdIcons)

	connectionRepo := connectionrepo.NewRepo(cfg.DatabaseDriver, txm)
	connectionInviteRepo := connectionrepo.NewInviteRepo(cfg.DatabaseDriver, txm)
	connectionBudgetRevoker := NewConnectionBudgetRevoker(budgetRepo, budgetSvc)
	connectionSvc := appconnection.NewService(
		connectionRepo, connectionInviteRepo, userOwnerLookup,
		NewConnectionAccountAccessRevoker(accountSvc), connectionBudgetRevoker, authLimiter, txm, clk,
	)

	transactionRepo := transactionrepo.NewRepo(cfg.DatabaseDriver, txm)

	// The budget's transaction rows join category/payee/tag only; reporting
	// labels are many-per-transaction and come from this batch lookup. Wired
	// here because transactionRepo is built after the budget service.
	budgetSvc.SetReportLabels(labelReadRepo)
	budgetSvc.SetTransactionLabels(transactionRepo)

	txExportLookup := transactionrepo.NewExportLookup(transactionRepo, NewTransactionCategoryNameLookup(categoryRepo), NewTransactionTagNameLookup(tagRepo), NewTransactionPayeeNameLookup(payeeRepo), NewTransactionLabelNameLookup(labelRepo))
	txImportAccounts := NewTransactionImportAccounts(accountSvc, accountRepo, folderRepo, currencyLookup, cfg.CurrencyBase)
	txImportCategories := NewTransactionImportCategories(categorySvc, categoryRepo)
	txImportTags := NewTransactionImportTags(tagSvc, tagRepo)
	txImportPayees := NewTransactionImportPayees(payeeSvc, payeeRepo)
	txImportLabels := NewTransactionImportLabels(labelSvc, labelRepo)
	txImportLookup := transactionrepo.NewImportLookup(
		txImportAccounts, accountAccessResolver, txImportCategories, txImportPayees, txImportTags, txImportLabels,
		transactionRepo,
	)
	// One label-ownership adapter, reused across every feature that validates
	// labelIds against the label repository (same pattern as userOwnerLookup
	// above): transaction and recurring both just want "who owns this label".
	labelOwnership := NewTransactionLabelOwnership(labelRepo)
	transactionSvc := apptransaction.NewService(
		transactionRepo, accountSvc, accountAccessResolver, accountSvc, userOwnerLookup, txExportLookup, txImportLookup,
		labelOwnership, NewTransactionAccountZeroer(accountSvc), txm, clk,
	)
	transactionSvc.SetImportIconReviewer(onboardingSvc)
	if seams.TransactionCompleter != nil {
		transactionSvc.SetColumnAdvisor(seams.TransactionCompleter, NewTransactionAIFacts(userRepo, clk), authLimiter)
	} else if cfg.AIEnabled {
		transactionSvc.SetColumnAdvisor(aiClient, NewTransactionAIFacts(userRepo, clk), authLimiter)
	}
	if seams.TransactionStatementReader != nil {
		transactionSvc.SetStatementReader(seams.TransactionStatementReader, NewTransactionAIFacts(userRepo, clk), authLimiter)
	} else if cfg.AIStatementsEnabled {
		transactionSvc.SetStatementReader(aiClient, NewTransactionAIFacts(userRepo, clk), authLimiter)
	}
	transactionHandlers := handlertransaction.NewHandlers(transactionSvc)

	importsRepo := importsrepo.NewRepo(cfg.DatabaseDriver, txm)
	transactionSvc.SetHandEditListener(NewTransactionHandEditedImports(importsRepo))
	var importsAccounts appimports.AccountReader = NewImportsAccountReader(accountSvc, accountAccessResolver, currencyLookup)
	if seams.AccountLists != nil {
		importsAccounts = importsAccountListOverride{AccountReader: importsAccounts, read: seams.AccountLists("imports", importsAccounts.AccountListForUser)}
	}
	importsSvc := appimports.NewService(
		importsRepo,
		importsAccounts,
		NewImportsCurrencyConverter(currencyLookup, rateProvider, convertor),
		NewImportsTransactionWriter(transactionSvc),
		NewImportsTransactionLister(transactionRepo),
		NewImportsClassificationLister(txImportCategories.CategoriesByOwner, txImportPayees.PayeesByOwner, txImportTags.TagsByOwner, txImportLabels.LabelsByOwner),
		authLimiter, txm, clk,
		appimports.MatcherConfig{
			MatchDays:       cfg.ImportMatchDays,
			TipDays:         cfg.ImportTipDays,
			TipTolerancePct: cfg.ImportTipTolerancePct,
			TokenMinLength:  cfg.ImportTokenMinLength,
		},
	)
	if cfg.SimpleFINDisabled {
		importsSvc.DisableProvider(model.ImportProviderSimpleFIN)
	}
	if cfg.AppleWalletDisabled {
		importsSvc.DisableProvider(model.ImportProviderAppleWallet)
	} else {
		importsSvc.RegisterParser(model.ImportProviderAppleWallet, applewallet.Parser{})
	}
	importsSvc.RegisterParser(model.ImportProviderSimpleFIN, simplefin.Parser{})
	if seams.ImportProviders == nil {
		importsSvc.RegisterProvider(model.ImportProviderSimpleFIN, simplefin.New(simplefin.Options{AllowPrivateHosts: cfg.ImportAllowPrivateHosts}))
	}
	for name, p := range seams.ImportProviders {
		importsSvc.RegisterProvider(name, p)
	}
	// The AI client is injected here, never imported by the feature:
	// internal/imports declares the Completer and Decider interfaces and
	// nothing more.
	if seams.ImportsCompleter != nil {
		importsSvc.SetSuggester(seams.ImportsCompleter, NewImportsOwnerFacts(userRepo, clk))
	} else if cfg.AIEnabled {
		importsSvc.SetSuggester(aiClient, NewImportsOwnerFacts(userRepo, clk))
	}
	if seams.ImportsDecider != nil {
		importsSvc.SetDecider(seams.ImportsDecider)
	} else if cfg.AIDecisionsEnabled {
		importsSvc.SetDecider(aiClient)
	}
	if seams.ImportsJobRunner != nil {
		importsSvc.SetJobRunner(seams.ImportsJobRunner)
	}
	importsSvc.SetPayeeCreator(txImportPayees)
	userSvc.SetAISuggestionClearer(importsSvc)
	importsHandlers := handlerimports.NewHandlers(importsSvc)

	recurringRepo := recurringrepo.NewRepo(cfg.DatabaseDriver, txm)
	recurringSvc := apprecurring.NewService(recurringRepo, accountSvc, accountAccessResolver, accountSvc, transactionSvc, labelOwnership, txImportCategories, txm, clk)
	budgetSvc.SetRecurring(NewBudgetRecurringSource(recurringRepo, accountSvc, accountAccessResolver))
	recurringHandlers := handlerrecurring.NewHandlers(recurringSvc)

	connectionHandlers := handlerconnection.NewHandlers(connectionSvc)

	debtSvc := appdebt.NewService(
		debtrepo.NewRepo(cfg.DatabaseDriver, txm), txm, clk,
		NewDebtCategories(categoryRepo),
		NewDebtRates(rateProvider, convertor),
		NewDebtUsers(userRepo),
	)
	categorySvc.SetDebtUsage(NewDebtUsage(debtSvc))
	budgetSvc.SetDebts(debtSvc)
	debtSvc.SetBudgets(NewDebtBudgets(budgetSvc))
	debtSvc.SetElements(NewDebtElements(budgetSvc))
	debtHandlers := handlerdebt.NewHandlers(debtSvc)

	telegramClient := seams.Telegram
	if telegramClient == nil && cfg.Notify.Telegram() {
		telegramClient = telegram.New(cfg.Notify.TelegramToken, nil, "")
	}
	webPushKey := seams.WebPushKey
	if webPushKey == nil {
		webPushKey = cfg.Notify.WebPushKey
	}
	webPushClient := seams.WebPush
	// ECONUMO_URL is the VAPID subject; config requires it with a key.
	if webPushClient == nil && cfg.Notify.WebPush() && !cfg.Desktop() && cfg.AppURL != "" {
		webPushClient = webpush.New(webpush.NewSigner(webPushKey, cfg.AppURL, clk.Now), clk.Now)
	}
	notificationNames := NewNotificationNames(payeeRepo, categoryRepo, accountRepo, accountSvc)
	var notificationDestinations appnotification.DestinationRepository = notificationrepo.NewDestinationRepo(cfg.DatabaseDriver, txm)
	if seams.NotificationDestinations != nil {
		notificationDestinations = seams.NotificationDestinations(notificationDestinations)
	}
	// Its own limiter with a one-minute sliding window (not the configurable
	// cfg.RateLimitWindow), keyed by user and app: every grant
	// of one user for one app shares the budget. Pinned like the grant
	// ceiling: the keys name real users and clients, so they stay bounded.
	appNotifyLimiter := ratelimit.New(ratelimit.Config{
		Limits: map[string]int{appnotification.RateScopeAppNotifySend: 20, appnotification.RateScopeAppNotifyClear: 120},
		Window: time.Minute,
		Pinned: map[string]bool{appnotification.RateScopeAppNotifySend: true, appnotification.RateScopeAppNotifyClear: true},
	}, clk)
	notificationSvc := appnotification.NewService(appnotification.Deps{
		Repo:              notificationrepo.NewRepo(cfg.DatabaseDriver, txm),
		Destinations:      notificationDestinations,
		Users:             NewNotificationUsers(userSvc, userRepo),
		Accounts:          NewNotificationAccounts(accountRepo, accountSvc, currencyLookup),
		Transactions:      NewNotificationTransactions(transactionRepo, notificationNames),
		Recurring:         NewNotificationRecurring(recurringRepo, accountRepo, notificationNames),
		Apps:              NewNotificationApps(authSrv),
		Tx:                txm,
		Clock:             clk,
		TelegramAvailable: telegramClient != nil,
		TelegramClient:    telegramClient,
		WebPush:           webPushClient,
		WebPushKey:        webPushKey,
		Desktop:           cfg.Desktop(),
		AppURL:            cfg.AppURL,
		Limiter:           authLimiter,
		AppLimiter:        appNotifyLimiter,
	})
	authSrv.SetAppNotifications(NewAuthServerNotifications(notificationSvc))
	if seams.captureNotification != nil {
		seams.captureNotification(notificationSvc)
	}
	if seams.TelegramBot != nil {
		notificationSvc.SetBot(*seams.TelegramBot)
	}
	userSvc.SetNotificationChannels(notificationSvc)
	recurringSvc.SetPostedListener(NewRecurringPostedListener(notificationSvc))
	notificationHandlers := handlernotification.NewHandlers(notificationSvc)
	var notificationPoller *appnotification.Poller
	if telegramClient != nil {
		notificationPoller = appnotification.NewPoller(notificationSvc)
	}
	notificationWorker := appnotification.NewWorker(notificationSvc,
		notificationrepo.NewLease(cfg.DatabaseDriver, txm), notificationPoller, clk, vo.NewId().String())

	notificationWorker.SetCheckInterval(cfg.NotifyCheckInterval)

	// Its own limiter: a grant id is never counted per IP. The scope is pinned so
	// a spray of other keys cannot evict a grant's counter; that is safe because
	// grant ids cannot be invented, so the pinned keys stay bounded.
	var ceiling GrantLimiter
	if cfg.RateLimitApp > 0 {
		ceiling = ratelimit.New(ratelimit.Config{
			Limits: map[string]int{GrantCeilingScope: cfg.RateLimitApp},
			Window: time.Minute,
			Pinned: map[string]bool{GrantCeilingScope: true},
		}, clk)
	}
	authn := NewOAuthScopeGate(NewTimezoneTrackingAuthenticator(userSvc, userSvc, idempotency.NewStore(cfg.DatabaseDriver, txm, clk)), authSrv.Enabled(), authSrv, ceiling)

	// Disabled means unrouted: with SimpleFIN off its credential and sync
	// routes 404.
	importsAPI := handlerimports.RegisterAPI(importsHandlers, authn, handlerimports.Providers{
		SimpleFIN:   !cfg.SimpleFINDisabled,
		AppleWallet: !cfg.AppleWalletDisabled,
	})

	// Desktop mode only: on a server the whole /api/v1/desktop/ prefix is
	// unrouted, whatever key is configured.
	var desktopAPI router.RegisterAPI
	if cfg.Desktop() {
		desktopAPI = handlerdesktop.RegisterAPI(handlerdesktop.NewHandlers(userSvc), authn, cfg.DesktopKey)
	}

	registerAPI := router.Compose(
		handleruser.RegisterAPI(userHandlers, authn),
		handleroauth.RegisterAPI(oauthHandlers, authn),
		handlerauthserver.RegisterAPI(handlerauthserver.NewHandlers(authSrv), authn),
		handlercategory.RegisterAPI(categoryHandlers, authn),
		handlertag.RegisterAPI(tagHandlers, authn),
		handlerlabel.RegisterAPI(labelHandlers, authn),
		handlerpayee.RegisterAPI(payeeHandlers, authn),
		handlercurrency.RegisterAPI(currencyHandlers, authn),
		handleraccount.RegisterAPI(accountHandlers, authn),
		handlertransaction.RegisterAPI(transactionHandlers, authn),
		handlerrecurring.RegisterAPI(recurringHandlers, authn),
		handlerconnection.RegisterAPI(connectionHandlers, authn),
		handlerbudget.RegisterAPI(budgetHandlers, authn),
		handlerdebt.RegisterAPI(debtHandlers, authn),
		handleronboarding.RegisterAPI(onboardingHandlers, authn),
		handlernotification.RegisterAPI(notificationHandlers, authn),
		handlerbudget.RegisterReportAPI(budgetHandlers, authn),
		importsAPI,
		handlersystem.RegisterAPI(systemHandlers, authn),
		desktopAPI,
		apidoc.RegisterAPI(),
	)

	adminSvc := appadmin.NewService(NewAdminUserAccess(userSvc), connectionRepo, userRepo, userRepo, clk)
	adminMux := http.NewServeMux()
	handleradmin.RegisterAdmin(handleradmin.NewHandlers(adminSvc))(adminMux)
	// No CORS (never browser-reached) and no timezone/language (nothing here is
	// user-facing; datetimes are frozen UTC).
	adminHandler := middleware.Chain(
		middleware.RequestID,
		middleware.AccessLog,
		middleware.Recover,
		middleware.AdminAuth(cfg.AdminToken),
	)(adminMux)

	mcpRegister := webmcp.Compose(
		categorymcp.Register(categoryReadSvc, categorySvc),
		tagmcp.Register(tagReadSvc, tagSvc),
		payeemcp.Register(payeeReadSvc, payeeSvc),
		accountmcp.Register(accountSvc),
		currencymcp.Register(currencyReadSvc),
		budgetmcp.Register(budgetSvc),
		usermcp.Register(userReadSvc),
		connectionmcp.Register(connectionSvc),
		transactionmcp.Register(transactionSvc),
		labelmcp.Register(labelReadSvc, labelSvc),
	)
	activityRepo := authserverrepo.NewActivityRepo(cfg.DatabaseDriver, txm)
	activityRecorder := appauthserver.NewActivityRecorder(activityRepo, clk, appauthserver.ActivityRecorderOptions{})
	authSrv.SetActivity(activityRepo, NewAuthServerAccountVisibility(accountSvc))
	mcpHandler := middleware.Chain(
		middleware.AuthWith(authn, middleware.AuthOptions{Challenge: oauthhttp.Challenge(authSrv), AllowMCPScope: authSrv.Enabled()}),
		timezoneFallback(userSvc),
	)(webmcp.NewHandler(mcpRegister, activityRecorder))

	// The SPA is always embedded in the binary. The served econumo-config.js
	// reports the running binary's version as VERSION; ECONUMO_VERSION only
	// relabels what the UI DISPLAYS (VERSION_LABEL, handy for demo/staging
	// environments), so a relabelled instance still reports its real version
	// to analytics and the update check.
	spaFS, _ := web.DistFS()
	// Failure here must not stop the server: analytics are not load-bearing.
	instanceID, err := instance.ID(context.Background(), db)
	if err != nil {
		slog.Warn("instance id unavailable", "err", err)
		instanceID = ""
	}
	mcpURL := ""
	var appOrigins middleware.OriginSet
	if authSrv.Enabled() {
		mcpURL = authSrv.ResourceURL()
		originCache := appauthserver.NewAppOriginCache(authSrv, clk)
		authSrv.SetAppOriginsChanged(originCache.Invalidate)
		appOrigins = originCache
	}
	return router.New(router.Deps{
		Cfg:                cfg,
		MCPURL:             mcpURL,
		AppsEnabled:        authSrv.Enabled(),
		DB:                 pinger{db},
		RegisterAPI:        registerAPI,
		SupportedLanguages: i18n.Supported,
		MCP:                mcpHandler,
		OAuthServer:        oauthhttp.Handler(authSrv),
		SPA:                spaFS,
		SPAVersion:         version.Version,
		SPAVersionLabel:    cfg.Version,
		SPAVersionRef:      version.Ref(),
		SPAAnalytics:       version.AnalyticsEnabled(),
		InstanceID:         instanceID,
		AppOrigins:         appOrigins,
		Activity:           activityRecorder,
	}), adminHandler, Workers{Rates: rateUpdater, Notifications: notificationWorker, Apps: appauthserver.NewManifestRefresher(authSrv), Activity: activityRecorder, ActivityPurge: appauthserver.NewActivityPurger(activityRepo, clk)}, nil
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
