// Package serve is the boot path shared by `econumo serve` and the desktop
// app: warnings, backend selection, migrations, server.BuildWithServices,
// listeners, the daily deletion job and graceful shutdown.
package serve

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/cli"
	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/clock"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/oauth"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/system"
	"github.com/econumo/econumo/internal/user"
	"github.com/econumo/econumo/internal/web/middleware"
)

type Options struct {
	// OnListening is called once the public listener is bound, from the
	// goroutine that bound it, with the listen address.
	OnListening func(addr string)
}

func Run(ctx context.Context, cfg config.Config, opts Options) error {
	if os.Getenv("ECONUMO_RATE_LIMIT_GLOBAL") != "" {
		slog.Warn("ECONUMO_RATE_LIMIT_GLOBAL is ignored; the cap is now per client IP: use ECONUMO_RATE_LIMIT_IP, " +
			"and ECONUMO_CLIENT_IP_HEADER behind a reverse proxy, or all its users count as one IP")
	}

	// The API ignores ECONUMO_DATA_SALT (it always runs salt-free). If the salt is
	// still set, a database written with it has unreadable emails / mismatched
	// identifiers, so those users cannot authenticate until migrated.
	if cfg.DataSalt != "" {
		slog.Warn("ECONUMO_DATA_SALT is set but ignored by the API; existing salted users " +
			"cannot authenticate until you run `econumo data:remove-salt`, then unset ECONUMO_DATA_SALT")
	}

	// Verification emails through the console transport only reach stdout, so
	// enabling the gate without a real mailer would strand new users.
	if cfg.EmailVerification && cfg.MailProvider == "console" {
		slog.Warn("ECONUMO_EMAIL_VERIFICATION is enabled but MAILER_DSN is the console transport; " +
			"verification codes will only be printed to the server log")
	}

	// Built here rather than inside server.Build so the boot probe below and the
	// request path share one set of clients (and therefore one discovery cache).
	// A config-level error (e.g. a malformed Apple private key) fails boot here.
	oauthProviders, err := oauth.ProvidersFromConfig(cfg, nil)
	if err != nil {
		return err
	}

	// Server-only requirement (the CLI path validated via config.Load does not
	// need it). PORT is never defaulted so the bound port is never an implicit
	// surprise.
	if cfg.Port == "" {
		return errors.New("PORT is required")
	}

	// Select the linked backend for the engine derived from the DATABASE_URL
	// scheme. A miss is fatal with a clear message listing what is actually
	// registered (e.g. if a backend package is not blank-imported).
	be, ok := backend.Get(cfg.DatabaseDriver)
	if !ok {
		return errors.New("no database backend registered for engine " +
			cfg.DatabaseDriver + " (from DATABASE_URL); registered backends: [" +
			strings.Join(backend.Registered(), ", ") +
			"] (is the backend package blank-imported by the command?)")
	}

	// Apply the SQLite busy_timeout from config (no-op for engines without the
	// knob) before opening the connection.
	if c, ok := be.(backend.BusyTimeoutConfigurer); ok {
		c.SetBusyTimeout(cfg.SQLiteBusyTimeout)
	}

	// Open the database.
	db, err := be.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	// Run migrations. The runner imports the legacy versions first so an existing
	// production DB is left intact (those migrations are recognized as already
	// applied), then applies only genuinely new migrations.
	if err := migrate.Run(ctx, db, toMigrateMigrations(be.Migrations()), migrate.WithCommandRunner(cli.MigrationCommandRunner(cfg, db))); err != nil {
		return err
	}
	slog.Info("migrations applied", "backend", be.Name())

	updates := system.NewService(cfg.CheckUpdates, system.DefaultFeedURL)
	built, err := server.BuildWithServices(cfg, db, server.Seams{Updates: updates, OAuthProviders: oauthProviders})
	if err != nil {
		return err
	}
	handler, adminHandler := built.API, built.Admin
	updates.StartPolling(ctx)
	built.Rates.StartPolling(ctx)
	built.Apps.StartPolling(ctx)
	user.NewDeletionJob(built.Users, clock.New()).StartPolling(ctx)

	// The notification worker writes, sends and long-polls: it stops with ctx
	// (or a listener failure) and is awaited before the deferred DB close, so a
	// shutdown never renews a lease or sends on a closing pool. Desktop mode
	// runs it too: without an external channel it still keeps the Inbox
	// low-balance warnings current. The audit event purge, the expired
	// authorization code purge, the import bridge disconnects and the app data
	// deletion dispatcher stop and are awaited the same way.
	workerCtx, stopWorker := context.WithCancel(ctx)
	defer stopWorker()
	notificationsDone := built.Notifications.Start(workerCtx)
	purgeDone := built.AuditPurge.Start(workerCtx)
	codePurgeDone := built.CodePurge.Start(workerCtx)
	bridgesDone := built.Imports.StartEndingBridgeConnections(workerCtx)
	// The dispatcher waits for the public listener: an app confirms a request
	// while it is in flight, and a confirmation refused at boot would cost
	// the request an attempt.
	publicListening := make(chan struct{})
	dataDeletionsDone := make(chan struct{})
	go func() {
		defer close(dataDeletionsDone)
		select {
		case <-publicListening:
			<-built.DataDeletions.StartPolling(workerCtx)
		case <-workerCtx.Done():
		}
	}()

	// The audit event writer outlives ctx so requests still finishing during the
	// shutdown are recorded; it stops after the listeners and drains, bounded,
	// before the deferred DB close.
	recorderCtx, stopRecorder := context.WithCancel(context.Background())
	defer stopRecorder()
	recorderDone := built.Audit.Start(recorderCtx)

	// newServer applies the shared timeouts: a slow or stalled request body must
	// not hold a connection/goroutine indefinitely, and WriteTimeout also bounds
	// slow-client response reads.
	newServer := func(port string, h http.Handler) *http.Server {
		return &http.Server{
			Addr:              addr(port),
			Handler:           h,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      60 * time.Second,
			IdleTimeout:       120 * time.Second,
		}
	}

	publicHandler := handler
	publicAddr := addr(cfg.Port)
	if cfg.Desktop() {
		// The desktop app is reachable by this machine only: bind loopback and
		// refuse any Host header that is not the loopback origin, so a page on
		// another origin cannot reach it through DNS rebinding.
		publicAddr = "127.0.0.1:" + strings.TrimPrefix(cfg.Port, ":")
		publicHandler = middleware.LoopbackHost(strings.TrimPrefix(cfg.Port, ":"))(handler)
	}
	publicSrv := newServer(cfg.Port, publicHandler)
	publicSrv.Addr = publicAddr
	servers := []*http.Server{publicSrv}
	// The admin listener opens only when both variables are configured, so a
	// self-hosted instance never serves those routes at all. config.Load has
	// already rejected a half-configured pair.
	if !cfg.Desktop() && cfg.AdminPort != "" && cfg.AdminToken != "" {
		adminSrv := newServer(cfg.AdminPort, adminHandler)
		adminSrv.Addr = adminAddr(cfg.AdminPort)
		servers = append(servers, adminSrv)
		slog.Info("admin listener enabled", "addr", adminSrv.Addr)
	}

	errCh := make(chan error, len(servers))
	for _, s := range servers {
		go func(s *http.Server) {
			ln, err := net.Listen("tcp", s.Addr)
			if err != nil {
				errCh <- err
				return
			}
			slog.Info("listening", "addr", s.Addr)
			if s == publicSrv {
				close(publicListening)
				if opts.OnListening != nil {
					opts.OnListening(s.Addr)
				}
			}
			if err := s.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
				return
			}
			errCh <- nil
		}(s)
	}

	// Probing in the background, after the listeners are up, keeps an
	// unreachable issuer out of the startup critical path. Deliberately not
	// the shutdown context: a shutdown mid-probe would cancel the fetch and log a failure for
	// a provider that was never actually unreachable.
	go probeProviders(context.WithoutCancel(ctx), oauthProviders)

	var runErr error
	select {
	case <-ctx.Done():
		slog.Info("shutting down")
		// A listener failure that raced the signal still decides the exit code:
		// without this drain, select picking the signal branch would swallow a
		// buffered bind error and report a clean exit for a server that never
		// came up.
		select {
		case runErr = <-errCh:
		default:
		}
	case runErr = <-errCh:
		// One listener failing leaves a half-serving binary, which is worse than
		// exiting: bring the other down too so the supervisor restarts cleanly.
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stopWorker()
	for _, s := range servers {
		_ = s.Shutdown(shutdownCtx)
	}
	// The drain gets its own budget from here, not what the HTTP shutdown left.
	stopRecorder()
	recorderDeadline := time.NewTimer(built.Audit.DrainTimeout() + time.Second)
	defer recorderDeadline.Stop()
	select {
	case <-notificationsDone:
	case <-shutdownCtx.Done():
		slog.Warn("notification worker did not stop before the shutdown deadline")
	}
	select {
	case <-purgeDone:
	case <-shutdownCtx.Done():
		slog.Warn("audit event purge did not stop before the shutdown deadline")
	}
	select {
	case <-codePurgeDone:
	case <-shutdownCtx.Done():
		slog.Warn("oauth code purge did not stop before the shutdown deadline")
	}
	select {
	case <-bridgesDone:
	case <-shutdownCtx.Done():
		slog.Warn("import bridge disconnects did not stop before the shutdown deadline")
	}
	select {
	case <-dataDeletionsDone:
	case <-shutdownCtx.Done():
		slog.Warn("app data deletion dispatcher did not stop before the shutdown deadline")
	}
	select {
	case <-recorderDone:
	case <-recorderDeadline.C:
		slog.Warn("audit event writer did not stop before the shutdown deadline")
	}
	return runErr
}

// addr normalizes the configured port (e.g. "8080" or ":8080") into a listen
// address. The port is required and validated by config.Load, so it is never
// empty here.
func addr(port string) string {
	if strings.HasPrefix(port, ":") {
		return port
	}
	return ":" + port
}

// adminAddr additionally accepts a host-qualified value ("127.0.0.1:9090") so
// the private listener can be pinned to loopback or an internal interface on
// bare-host deployments; a bare port keeps the all-interfaces default that
// container deployments rely on. PORT deliberately does not get this: the
// healthcheck subcommand derives its probe URL from PORT and assumes it is a
// bare port.
func adminAddr(v string) string {
	if strings.Contains(v, ":") && !strings.HasPrefix(v, ":") {
		return v
	}
	return addr(v)
}

// toMigrateMigrations adapts the backend's []backend.Migration (Version/Up) to
// the migrate runner's []migrate.Migration (Version/SQL). The two packages
// define their own Migration type to avoid an import cycle, so the field copy
// happens here at the wiring layer.
func toMigrateMigrations(in []backend.Migration) []migrate.Migration {
	out := make([]migrate.Migration, len(in))
	for i, m := range in {
		out[i] = migrate.Migration{Version: m.Version, SQL: m.Up, Command: m.Command}
	}
	return out
}

// probeProviders fetches each provider's discovery document once, after the
// listener is up, so an unreachable issuer shows in the boot log without
// delaying startup; each provider gets its own timeout so one slow issuer
// cannot make the others report a false failure.
func probeProviders(ctx context.Context, providers []oauth.Provider) {
	for _, p := range providers {
		pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if _, err := p.Client.Discover(pctx); err != nil {
			slog.Warn("oauth provider discovery failed at boot; sign-in through it will fail until it is reachable",
				"provider", p.Client.Issuer().ID, "err", err.Error())
		}
		cancel()
	}
}
