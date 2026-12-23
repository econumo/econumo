package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/version"
)

func TestChoosePort_PersistsAndReuses(t *testing.T) {
	dir := t.TempDir()
	p1, changed, err := choosePort(dir)
	if err != nil || !changed {
		t.Fatalf("first: %v changed=%v", err, changed)
	}
	if got, err := readPort(dir); err != nil || got != p1 {
		t.Fatalf("file: %q %v", got, err)
	}
	p2, changed, err := choosePort(dir)
	if err != nil || changed || p2 != p1 {
		t.Fatalf("second: %q changed=%v err=%v want %q", p2, changed, err, p1)
	}
}

func TestChoosePort_ReplacesTakenPort(t *testing.T) {
	dir := t.TempDir()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, taken, _ := net.SplitHostPort(l.Addr().String())
	if err := os.WriteFile(filepath.Join(dir, "port"), []byte(taken), 0o600); err != nil {
		t.Fatal(err)
	}
	p, changed, err := choosePort(dir)
	if err != nil || !changed || p == taken {
		t.Fatalf("got %q changed=%v err=%v", p, changed, err)
	}
	if got, _ := readPort(dir); got != p {
		t.Fatalf("file not updated: %q", got)
	}
}

func TestReadPort_MissingIsError(t *testing.T) {
	if _, err := readPort(t.TempDir()); err == nil {
		t.Fatal("want error")
	}
}

func TestBackupDatabase_KeepsNewestSeven(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "econumo.sqlite")
	be, _ := backend.Get("sqlite")
	db, err := be.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE t (x INTEGER)"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 9; i++ {
		if err := backupDatabase(context.Background(), dbPath, dir, base.Add(time.Duration(i)*time.Hour), 7, 0); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "backups", "econumo-*.sqlite"))
	if len(files) != 7 {
		t.Fatalf("got %d backups: %v", len(files), files)
	}
	for _, gone := range []string{"20261201-100000", "20261201-110000"} {
		if _, err := os.Stat(filepath.Join(dir, "backups", "econumo-"+gone+".sqlite")); err == nil {
			t.Errorf("%s should be deleted", gone)
		}
	}
}

func TestBackupDatabase_WaitsForAWriter(t *testing.T) {
	be, _ := backend.Get("sqlite")
	bt := be.(backend.BusyTimeoutConfigurer)
	bt.SetBusyTimeout(0)
	t.Cleanup(func() { bt.SetBusyTimeout(0) })
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "econumo.sqlite")
	writer, err := be.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.Exec("CREATE TABLE t (x INTEGER)"); err != nil {
		t.Fatal(err)
	}
	conn, err := writer.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// EXCLUSIVE keeps readers out, as a CLI write does while it commits.
	if _, err := conn.ExecContext(context.Background(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), "INSERT INTO t VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		_, _ = conn.ExecContext(context.Background(), "COMMIT")
	}()
	if err := backupDatabase(context.Background(), dbPath, dir, time.Now(), 7, 5000); err != nil {
		t.Fatalf("backup gave up on a writer: %v", err)
	}
}

func TestBackupDatabase_FirstRunNoop(t *testing.T) {
	dir := t.TempDir()
	if err := backupDatabase(context.Background(), filepath.Join(dir, "econumo.sqlite"), dir, time.Now(), 7, 0); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("unexpected entries: %v", entries)
	}
}

func TestOpenLog_RotatesOver10MB(t *testing.T) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logs, "econumo.log"), []byte(strings.Repeat("x", 10<<20+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := openLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("fresh\n"))
	w.Close()
	old, err := os.Stat(filepath.Join(logs, "econumo.log.1"))
	if err != nil || old.Size() <= 10<<20 {
		t.Fatalf("rotated file: %v %v", old, err)
	}
	cur, _ := os.ReadFile(filepath.Join(logs, "econumo.log"))
	if string(cur) != "fresh\n" {
		t.Fatalf("current log: %q", cur)
	}
}

// restoreEnv makes t.Setenv remember every variable prepareEnv rewrites, so the
// package's other tests get their environment back.
func restoreEnv(t *testing.T) {
	t.Helper()
	names := append([]string{"ECONUMO_MODE"}, hostedEnvVars...)
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "ECONUMO_") {
			names = append(names, name)
		}
	}
	for _, name := range names {
		t.Setenv(name, os.Getenv(name))
	}
}

func TestDesktopConfig_SQLiteURLAndDesktopMode(t *testing.T) {
	restoreEnv(t)
	dir := t.TempDir()
	t.Setenv("ECONUMO_AI_DSN", "bogus://")
	t.Setenv("MAILER_DSN", "bogus://")
	cfg, err := desktopConfig(dir, "12345")
	if err != nil {
		t.Fatal(err)
	}
	want := "sqlite://" + filepath.ToSlash(filepath.Join(dir, "econumo.sqlite"))
	if cfg.DatabaseURL != want || !cfg.Desktop() || cfg.Port != "12345" || cfg.DatabaseDriver != "sqlite" || cfg.DesktopExecutable == "" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestDesktopConfig_SimpleFINOffEvenWhenTheEnvironmentTurnsItOn(t *testing.T) {
	restoreEnv(t)
	t.Setenv("ECONUMO_IMPORT_SIMPLEFIN", "true")
	cfg, err := desktopConfig(t.TempDir(), "12345")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.SimpleFINDisabled {
		t.Fatal("SimpleFIN is on in the desktop app")
	}
}

func TestPortTaken_OnlyForAnAddressInUseBind(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, bindErr := net.Listen("tcp", l.Addr().String())
	if bindErr == nil {
		t.Fatal("second bind succeeded")
	}
	if !portTaken(bindErr) || !portTaken(fmt.Errorf("serve: %w", bindErr)) {
		t.Fatalf("bind error not recognised: %v", bindErr)
	}
	for _, err := range []error{nil, errors.New("address already in use"), os.ErrPermission} {
		if portTaken(err) {
			t.Fatalf("%v classified as a taken port", err)
		}
	}
}

func TestNewPort_ReplacesTheSavedPort(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "port"), []byte("1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := newPort(dir)
	if err != nil || p == "1" {
		t.Fatalf("got %q %v", p, err)
	}
	if got, _ := readPort(dir); got != p {
		t.Fatalf("file holds %q, want %q", got, p)
	}
}

func TestStartServer_RetriesOnANewPortAfterATakenOne(t *testing.T) {
	restoreEnv(t)
	dir := t.TempDir()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, taken, _ := net.SplitHostPort(l.Addr().String())
	cfg, err := desktopConfig(dir, taken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := startServer(cfg, dir); !portTaken(err) {
		t.Fatalf("first start: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "listening")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a failed start published a port: %v", err)
	}
	port, err := newPort(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err = desktopConfig(dir, port); err != nil {
		t.Fatal(err)
	}
	srv, err := startServer(cfg, dir)
	if err != nil {
		t.Fatalf("second start: %v", err)
	}
	if got, err := readListening(dir); err != nil || got != port {
		t.Fatalf("listening holds %q (%v), want %q", got, err, port)
	}
	// Windows has no Unix permission bits; the file sits in the user's own AppData.
	if fi, err := os.Stat(filepath.Join(dir, "listening")); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		srv.stop()
		t.Fatalf("listening mode: %v %v", fi, err)
	}
	srv.stop()
	if _, err := os.Stat(filepath.Join(dir, "listening")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("listening outlived the quit: %v", err)
	}
	select {
	case <-srv.done:
	case <-time.After(15 * time.Second):
		t.Fatal("server did not stop")
	}
}

func TestListening_PublishReadWithdraw(t *testing.T) {
	dir := t.TempDir()
	if _, err := readListening(dir); err == nil {
		t.Fatal("want error before publishing")
	}
	if err := publishListening(dir, "127.0.0.1:43123"); err != nil {
		t.Fatal(err)
	}
	if got, err := readListening(dir); err != nil || got != "43123" {
		t.Fatalf("got %q %v", got, err)
	}
	withdrawListening(dir)
	withdrawListening(dir)
	if _, err := readListening(dir); err == nil {
		t.Fatal("want error after withdrawing")
	}
	if err := publishListening(dir, "not-an-address"); err == nil {
		t.Fatal("want error for a bad address")
	}
}

func TestBackupDatabase_NameUsesUTC(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "econumo.sqlite")
	be, _ := backend.Get("sqlite")
	db, err := be.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE t (x INTEGER)"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	west := time.FixedZone("west", -8*3600)
	now := time.Date(2026, 12, 1, 2, 0, 0, 0, west)
	if err := backupDatabase(context.Background(), dbPath, dir, now, 7, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "backups", "econumo-20261201-100000.sqlite")); err != nil {
		t.Fatalf("backup is not named by the UTC instant: %v", err)
	}
}

func TestLogLevel_DefaultsToErrorsOnly(t *testing.T) {
	t.Setenv("ECONUMO_LOG_LEVEL", "")
	want := "error"
	if webViewInspectable {
		want = "info"
	}
	if got := logLevel(); got != want {
		t.Fatalf("logLevel() = %q, want %q", got, want)
	}
	t.Setenv("ECONUMO_LOG_LEVEL", "debug")
	if got := logLevel(); got != "debug" {
		t.Fatalf("logLevel() = %q, want %q", got, "debug")
	}
}

func TestDesktopConfig_StoreChannelTurnsUpdateChecksOff(t *testing.T) {
	for _, stamp := range []string{"mas", "msstore"} {
		t.Run(stamp, func(t *testing.T) {
			restoreEnv(t)
			old := version.Channel
			t.Cleanup(func() { version.Channel = old })
			version.Channel = stamp
			// A test process has no package identity.
			oldLookup := lookupPackageFamily
			t.Cleanup(func() { lookupPackageFamily = oldLookup })
			lookupPackageFamily = func() (string, error) { return "Econumo.App_abc", nil }
			t.Setenv("LOCALAPPDATA", testLocalAppData)
			t.Setenv("ECONUMO_CHECK_UPDATES", "true")
			cfg, err := desktopConfig(t.TempDir(), "12345")
			if err != nil {
				t.Fatal(err)
			}
			if cfg.CheckUpdates || cfg.DesktopChannel != stamp {
				t.Fatalf("CheckUpdates=%v DesktopChannel=%q", cfg.CheckUpdates, cfg.DesktopChannel)
			}
			want, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS == "windows" && stamp == "msstore" {
				want = packagedAliasPath(testLocalAppData, "Econumo.App_abc")
			}
			if cfg.DesktopExecutable != want {
				t.Fatalf("DesktopExecutable = %q, want %q", cfg.DesktopExecutable, want)
			}
		})
	}
	t.Run("direct", func(t *testing.T) {
		restoreEnv(t)
		old := version.Channel
		t.Cleanup(func() { version.Channel = old })
		version.Channel = ""
		t.Setenv("ECONUMO_CHECK_UPDATES", "true")
		cfg, err := desktopConfig(t.TempDir(), "12345")
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.CheckUpdates || cfg.DesktopChannel != "direct" {
			t.Fatalf("CheckUpdates=%v DesktopChannel=%q", cfg.CheckUpdates, cfg.DesktopChannel)
		}
	})
}

// A terminal's rate DSN or base must not reach a desktop command: rates the
// command writes have to match the app's base.
func TestPrepareEnv_DropsCurrencyDSNAndBase(t *testing.T) {
	restoreEnv(t)
	t.Setenv("ECONUMO_CURRENCY_DSN", "ecb://")
	t.Setenv("ECONUMO_CURRENCY_BASE", "EUR")
	t.Setenv("OPEN_EXCHANGE_RATES_TOKEN", "")
	prepareEnv(t.TempDir(), "0")
	if _, ok := os.LookupEnv("ECONUMO_CURRENCY_DSN"); ok {
		t.Fatal("ECONUMO_CURRENCY_DSN survived prepareEnv")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CurrencyProvider != config.CurrencyProviderFrankfurter || cfg.CurrencyBase != "USD" {
		t.Fatalf("provider %q base %q, want frankfurter USD", cfg.CurrencyProvider, cfg.CurrencyBase)
	}
}
