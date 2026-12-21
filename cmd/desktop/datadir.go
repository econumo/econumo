package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/version"
)

const (
	logRotateBytes = 10 << 20
	backupsKept    = 7
)

func dataDir() (string, error) {
	base, err := dataDirBase()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "Econumo")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func readPort(dir string) (string, error) {
	return readPortFile(filepath.Join(dir, "port"))
}

// readListening reads the port the running app's listener is bound to. Unlike
// port (the choice for the next launch, written before the bind), it exists
// only while the app serves on that port, so it is all the relay may trust.
func readListening(dir string) (string, error) {
	return readPortFile(filepath.Join(dir, "listening"))
}

func publishListening(dir, addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, "listening"), []byte(port+"\n"))
}

func withdrawListening(dir string) {
	path := filepath.Join(dir, "listening")
	if err := retryShared(func() error { return os.Remove(path) }); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("could not remove the listening file", "err", err)
	}
}

func readPortFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	port := strings.TrimSpace(string(b))
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("invalid content %q in %s", port, filepath.Base(path))
	}
	return port, nil
}

// choosePort keeps the port across launches so the browser origin (and with it
// the SPA's IndexedDB and localStorage) stays the same.
func choosePort(dir string) (string, bool, error) {
	if port, err := readPort(dir); err == nil {
		if l, err := net.Listen("tcp", "127.0.0.1:"+port); err == nil {
			_ = l.Close()
			return port, false, nil
		}
	}
	port, err := newPort(dir)
	if err != nil {
		return "", false, err
	}
	return port, true, nil
}

func newPort(dir string) (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	_, port, err := net.SplitHostPort(l.Addr().String())
	_ = l.Close()
	if err != nil {
		return "", err
	}
	if err := writeFileAtomic(filepath.Join(dir, "port"), []byte(port+"\n")); err != nil {
		return "", err
	}
	return port, nil
}

// portTaken spots the bind failure of a port another process took between
// choosePort and serve's bind (the backup and migrations run in between).
func portTaken(err error) bool {
	return isAddrInUse(err)
}

// writeFileAtomic lets the relay read the listening file while the app writes
// it without ever seeing a truncated one.
func writeFileAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	cerr := f.Close()
	if err := errors.Join(werr, cerr, os.Chmod(tmp, 0o600)); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := retryShared(func() error { return os.Rename(tmp, path) }); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func backupDatabase(ctx context.Context, dbPath, dir string, now time.Time, keep, busyTimeoutMS int) error {
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	be, ok := backend.Get("sqlite")
	if !ok {
		return errors.New("sqlite backend is not registered")
	}
	backups := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backups, 0o700); err != nil {
		return err
	}
	// A management command writing at launch must not make VACUUM INTO fail;
	// serve.Run sets the same value on this shared backend right after.
	if c, ok := be.(backend.BusyTimeoutConfigurer); ok {
		c.SetBusyTimeout(busyTimeoutMS)
	}
	db, err := be.Open(ctx, dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	target := filepath.Join(backups, "econumo-"+now.UTC().Format("20060102-150405")+".sqlite")
	if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := db.ExecContext(ctx, "VACUUM INTO '"+strings.ReplaceAll(target, "'", "''")+"'"); err != nil {
		// A partial file would count as the newest backup and push a good one out.
		_ = os.Remove(target)
		return err
	}
	names, err := filepath.Glob(filepath.Join(backups, "econumo-*.sqlite"))
	if err != nil {
		return err
	}
	sort.Strings(names)
	for len(names) > keep {
		if err := os.Remove(names[0]); err != nil {
			return err
		}
		names = names[1:]
	}
	return nil
}

func openLog(dir string) (io.WriteCloser, error) {
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(logs, "econumo.log")
	if fi, err := os.Stat(path); err == nil && fi.Size() > logRotateBytes {
		if err := os.Rename(path, path+".1"); err != nil {
			return nil, err
		}
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}

// logLevel defaults to errors only: a desktop app that runs for weeks must not
// grow a request log nobody reads. ECONUMO_LOG_LEVEL, when the binary is started
// from a terminal, raises it for debugging; it is read before prepareEnv clears it.
// Inspectable test builds log at info, so a smoke launched through
// LaunchServices (which passes no environment) can read the first page's URL.
func logLevel() string {
	if v := os.Getenv("ECONUMO_LOG_LEVEL"); v != "" {
		return v
	}
	if webViewInspectable {
		return "info"
	}
	return "error"
}

func sqliteURL(dir string) string {
	return "sqlite://" + filepath.ToSlash(filepath.Join(dir, "econumo.sqlite"))
}

// hostedEnvVars are the bare names config.Load reads besides ECONUMO_*.
var hostedEnvVars = []string{"DATABASE_URL", "PORT", "MAILER_DSN", "SQLITE_BUSY_TIMEOUT", "OPEN_EXCHANGE_RATES_TOKEN"}

// prepareEnv clears every hosted-server variable: config.Load validates the raw
// environment before desktop mode overrides it, so a stray one must not reach it.
func prepareEnv(dir, port string) {
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "ECONUMO_") {
			os.Unsetenv(name)
		}
	}
	for _, name := range hostedEnvVars {
		os.Unsetenv(name)
	}
	os.Setenv("DATABASE_URL", sqliteURL(dir))
	os.Setenv("PORT", port)
	os.Setenv("ECONUMO_MODE", config.ModeDesktop)
	// The store listings promise no bank connection: SimpleFIN stays off on this computer.
	os.Setenv("ECONUMO_IMPORT_SIMPLEFIN", "false")
}

func desktopConfig(dir, port string) (config.Config, error) {
	prepareEnv(dir, port)
	cfg, err := config.Load()
	if err != nil {
		return config.Config{}, err
	}
	exe, err := shownExecutable()
	if err != nil {
		return config.Config{}, err
	}
	cfg.DesktopExecutable = exe
	cfg.DesktopChannel = version.DesktopChannel()
	if version.StoreBuild() {
		cfg.CheckUpdates = false
	}
	return cfg, nil
}
