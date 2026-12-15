// Command desktop is the Econumo desktop app: the server on a loopback port
// shown in a native window, with its data in the user's config folder.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/econumo/econumo/internal/cli"
	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/logging"
	"github.com/econumo/econumo/internal/serve"
	"github.com/econumo/econumo/internal/version"
	desktopweb "github.com/econumo/econumo/web/desktop"

	_ "time/tzdata"

	_ "github.com/econumo/econumo/internal/infra/storage/sqlite"
)

// Cocoa requires the window loop on the process's first thread; a Win32
// window's messages are delivered only to the thread that created it.
func init() { runtime.LockOSThread() }

func main() {
	args := os.Args[1:]
	if len(args) == 0 || strings.HasPrefix(args[0], "-psn_") {
		os.Exit(runApp())
	}
	attachConsole()
	switch args[0] {
	case "mcp":
		os.Exit(runMCP())
	case "version", "-version", "--version":
		fmt.Println("econumo desktop " + version.Version)
	case "help", "-h", "--help":
		printUsage()
	default:
		os.Exit(runCommand(args))
	}
}

func printUsage() {
	fmt.Println("Usage: econumo [command] [args]")
	fmt.Println()
	fmt.Printf("  %-40s %s\n", "(no command)", "Start the Econumo desktop app")
	fmt.Printf("  %-40s %s\n", "mcp", "Relay MCP over stdio to the running app")
	fmt.Printf("  %-40s %s\n", "version", "Print the version")
	fmt.Println()
	fmt.Println("Management commands:")
	cli.WriteCommandList(os.Stdout)
}

func runCommand(args []string) int {
	dir, err := dataDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	cmdArgs := cli.ConfigureLogging(args)
	// The rate commands (currency:update-rates, currency:backfill-rates) need
	// the token from the terminal; the app itself never reads it.
	ratesToken, hasRatesToken := os.LookupEnv("OPEN_EXCHANGE_RATES_TOKEN")
	prepareEnv(dir, "0")
	if hasRatesToken {
		os.Setenv("OPEN_EXCHANGE_RATES_TOKEN", ratesToken)
	}
	return cli.Run(cmdArgs)
}

func runApp() int {
	dir, err := dataDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	release, err := acquireLock(dir)
	if errors.Is(err, errAlreadyRunning) {
		// A nil release with no error: the running copy was handled and this
		// launch ends silently.
		if release, err = secondLaunch(dir); err == nil && release == nil {
			return 0
		}
	}
	if err != nil {
		if errors.Is(err, errAlreadyRunning) {
			fmt.Fprintln(os.Stderr, "Econumo is already running")
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		return 1
	}
	defer release()
	// A crash or a kill leaves the file behind; holding the lock proves no
	// other copy is serving on that port.
	withdrawListening(dir)
	defer withdrawListening(dir)

	logFile, err := openLog(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer logFile.Close()
	logging.SetupTo(logFile, logLevel(), nil)

	key, err := newDesktopKey()
	if err != nil {
		slog.Error("desktop key failed", "err", err)
		return 1
	}
	assets, ok := desktopweb.FS()
	if !ok {
		slog.Warn("this build has no location chooser")
		assets = nil
	}
	var crashed atomic.Bool
	starter := &localStarter{dir: dir, key: key, crashed: &crashed}
	c := newController(dir, controllerDeps{
		startLocal:      starter.start,
		newLocalAddress: func() error { _, err := newPort(dir); return err },
		navigate:        navigateWindow,
		eval:            evalInWindow,
		front:           bringWindowToFront,
		title:           setWindowTitle,
		openExternal:    openExternally,
		chooserAssets:   assets,
		channel:         version.DesktopChannel(),
		version:         version.Version,
	})
	url, err := c.initialURL()
	if err != nil {
		slog.Error("location chooser failed", "err", err)
		c.shutdown()
		return 1
	}
	// On macOS Cocoa ends the process from applicationWillTerminate, so runWindow
	// never returns and a crash must set the exit status here.
	quit := func() {
		c.shutdown()
		if crashed.Load() {
			os.Exit(1)
		}
	}
	if err := runWindow(c.windowOptions(url, quit)); err != nil {
		slog.Error("window failed", "err", err)
		quit()
		return 1
	}
	if crashed.Load() {
		return 1
	}
	return 0
}

// localStarter starts the local server. While a database exists it keeps the
// saved port, whose origin holds the SPA's offline data, and reports a taken
// one as errPortTaken; before the first database it picks a port as needed.
type localStarter struct {
	dir, key string
	crashed  *atomic.Bool
	backedUp bool
}

func (s *localStarter) start() (localServer, error) {
	port, keep := s.savedPort()
	if !keep {
		p, changed, err := choosePort(s.dir)
		if err != nil {
			return localServer{}, fmt.Errorf("port selection: %w", err)
		}
		if changed {
			slog.Info("chose a new port", "port", p)
		}
		port = p
	}
	cfg, err := s.config(port)
	if err != nil {
		return localServer{}, err
	}
	// Once per launch: switching back and forth must not prune older backups.
	if !s.backedUp {
		s.backedUp = true
		if err := backupDatabase(context.Background(), filepath.Join(s.dir, "econumo.sqlite"), s.dir, time.Now(), backupsKept, cfg.SQLiteBusyTimeout); err != nil {
			slog.Error("database backup failed", "err", err)
		}
	}

	srv, err := startServer(cfg, s.dir)
	if portTaken(err) {
		if keep {
			return localServer{}, errPortTaken
		}
		if port, err = newPort(s.dir); err != nil {
			return localServer{}, fmt.Errorf("port selection: %w", err)
		}
		slog.Info("port was taken at startup, chose a new port", "port", port)
		if cfg, err = s.config(port); err != nil {
			return localServer{}, err
		}
		srv, err = startServer(cfg, s.dir)
	}
	if err != nil {
		return localServer{}, err
	}
	go func() {
		if err := <-srv.done; srv.ctx.Err() == nil {
			s.crashed.Store(true)
			slog.Error("server stopped unexpectedly", "err", err)
			stopWindow()
		}
	}()
	return localServer{URL: windowURL(port, s.key), Stop: srv.stop}, nil
}

func (s *localStarter) savedPort() (string, bool) {
	if _, err := os.Stat(filepath.Join(s.dir, "econumo.sqlite")); err != nil {
		return "", false
	}
	port, err := readPort(s.dir)
	return port, err == nil
}

func (s *localStarter) config(port string) (config.Config, error) {
	cfg, err := desktopConfig(s.dir, port)
	if err != nil {
		return config.Config{}, fmt.Errorf("configuration: %w", err)
	}
	cfg.DesktopKey = s.key
	return cfg, nil
}

type runningServer struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   <-chan error
	exited <-chan struct{}
	dir    string
}

// stop withdraws the published port before the listener closes, so the relay
// never sends the token to a port the app is giving up, and returns once the
// server goroutine has exited, so its last withdrawal cannot remove the next
// server's listening file.
func (s runningServer) stop() {
	withdrawListening(s.dir)
	s.cancel()
	<-s.exited
}

// startServer returns once the listener is bound, or with the error that
// stopped serve before it was. It publishes the bound port to the relay
// (the listening file) only from serve's bind callback.
func startServer(cfg config.Config, dir string) (runningServer, error) {
	ctx, cancel := context.WithCancel(context.Background())
	listening := make(chan struct{})
	done := make(chan error, 1)
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		err := serve.Run(ctx, cfg, serve.Options{OnListening: func(addr string) {
			if err := publishListening(dir, addr); err != nil {
				slog.Error("could not publish the listening port; AI apps cannot connect", "err", err)
			}
			close(listening)
		}})
		withdrawListening(dir)
		done <- err
	}()
	select {
	case <-listening:
		return runningServer{ctx: ctx, cancel: cancel, done: done, exited: exited, dir: dir}, nil
	case err := <-done:
		cancel()
		return runningServer{}, err
	}
}

// serverQuit is idempotent: the window may report termination after a quit
// has already begun, and a second wait must not stall for the timeout.
func serverQuit(cancel func(), stopped <-chan struct{}, timeout time.Duration) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			select {
			case <-stopped:
			case <-time.After(timeout):
				slog.Warn("server did not stop in time")
			}
		})
	}
}
