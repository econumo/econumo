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

	port, changed, err := choosePort(dir)
	if err != nil {
		slog.Error("port selection failed", "err", err)
		return 1
	}
	if changed {
		slog.Info("chose a new port", "port", port)
	}
	key, err := newDesktopKey()
	if err != nil {
		slog.Error("desktop key failed", "err", err)
		return 1
	}
	cfg, err := desktopConfig(dir, port)
	if err != nil {
		slog.Error("configuration failed", "err", err)
		return 1
	}
	cfg.DesktopKey = key
	if err := backupDatabase(context.Background(), filepath.Join(dir, "econumo.sqlite"), dir, time.Now(), backupsKept, cfg.SQLiteBusyTimeout); err != nil {
		slog.Error("database backup failed", "err", err)
	}

	srv, err := startServer(cfg, dir)
	if portTaken(err) {
		if port, err = newPort(dir); err != nil {
			slog.Error("port selection failed", "err", err)
			return 1
		}
		slog.Info("saved port was taken at startup, chose a new port", "port", port)
		if cfg, err = desktopConfig(dir, port); err != nil {
			slog.Error("configuration failed", "err", err)
			return 1
		}
		cfg.DesktopKey = key
		srv, err = startServer(cfg, dir)
	}
	if err != nil {
		slog.Error("server stopped before listening", "err", err)
		return 1
	}
	defer srv.stop()

	stopped := make(chan struct{})
	var crashed atomic.Bool
	go func() {
		if err := <-srv.done; srv.ctx.Err() == nil {
			crashed.Store(true)
			slog.Error("server stopped unexpectedly", "err", err)
			stopWindow()
		}
		close(stopped)
	}()
	stopServer := serverQuit(srv.stop, stopped, 10*time.Second)
	// On macOS Cocoa ends the process from applicationWillTerminate, so runWindow
	// never returns and a crash must set the exit status here.
	quit := func() {
		stopServer()
		if crashed.Load() {
			os.Exit(1)
		}
	}
	if err := runWindow(windowURL(port, key), quit); err != nil {
		slog.Error("window failed", "err", err)
		quit()
		return 1
	}
	if crashed.Load() {
		return 1
	}
	return 0
}

type runningServer struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   <-chan error
	dir    string
}

// stop withdraws the published port before the listener closes, so the relay
// never sends the token to a port the app is giving up.
func (s runningServer) stop() {
	withdrawListening(s.dir)
	s.cancel()
}

// startServer returns once the listener is bound, or with the error that
// stopped serve before it was. It publishes the bound port to the relay
// (the listening file) only from serve's bind callback.
func startServer(cfg config.Config, dir string) (runningServer, error) {
	ctx, cancel := context.WithCancel(context.Background())
	listening := make(chan struct{})
	done := make(chan error, 1)
	go func() {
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
		return runningServer{ctx: ctx, cancel: cancel, done: done, dir: dir}, nil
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
