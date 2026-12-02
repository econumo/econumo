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
	"time"

	"github.com/econumo/econumo/internal/cli"
	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/logging"
	"github.com/econumo/econumo/internal/serve"
	"github.com/econumo/econumo/internal/version"

	_ "time/tzdata"

	_ "github.com/econumo/econumo/internal/infra/storage/sqlite"
)

// Cocoa requires the window loop on the process's first thread.
func init() { runtime.LockOSThread() }

func main() {
	args := os.Args[1:]
	if len(args) == 0 || strings.HasPrefix(args[0], "-psn_") {
		os.Exit(runApp())
	}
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
	prepareEnv(dir, "0")
	return cli.Run(cmdArgs)
}

func runApp() int {
	dir, err := dataDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	release, err := acquireLock(dir)
	if err != nil {
		if errors.Is(err, errAlreadyRunning) {
			fmt.Fprintln(os.Stderr, "Econumo is already running")
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		return 1
	}
	defer release()

	logFile, err := openLog(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer logFile.Close()
	logging.SetupTo(logFile, "info", nil)

	port, changed, err := choosePort(dir)
	if err != nil {
		slog.Error("port selection failed", "err", err)
		return 1
	}
	if changed {
		slog.Info("chose a new port", "port", port)
	}
	cfg, err := desktopConfig(dir, port)
	if err != nil {
		slog.Error("configuration failed", "err", err)
		return 1
	}
	if err := backupDatabase(context.Background(), filepath.Join(dir, "econumo.sqlite"), dir, time.Now(), backupsKept, cfg.SQLiteBusyTimeout); err != nil {
		slog.Warn("database backup failed", "err", err)
	}

	srv, err := startServer(cfg)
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
		srv, err = startServer(cfg)
	}
	if err != nil {
		slog.Error("server stopped before listening", "err", err)
		return 1
	}
	defer srv.cancel()

	stopped := make(chan struct{})
	go func() {
		if err := <-srv.done; srv.ctx.Err() == nil {
			slog.Error("server stopped unexpectedly", "err", err)
			stopWindow()
		}
		close(stopped)
	}()
	quit := serverQuit(srv.cancel, stopped, 10*time.Second)
	if err := runWindow("http://127.0.0.1:"+port+"/", quit); err != nil {
		slog.Error("window failed", "err", err)
		quit()
		return 1
	}
	return 0
}

type runningServer struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   <-chan error
}

// startServer returns once the listener is bound, or with the error that
// stopped serve before it was.
func startServer(cfg config.Config) (runningServer, error) {
	ctx, cancel := context.WithCancel(context.Background())
	listening := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- serve.Run(ctx, cfg, serve.Options{OnListening: func(string) { close(listening) }})
	}()
	select {
	case <-listening:
		return runningServer{ctx: ctx, cancel: cancel, done: done}, nil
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
