package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func holdPort(t *testing.T, port string) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func freePort(t *testing.T) string {
	t.Helper()
	l := holdPort(t, "0")
	_, port, _ := net.SplitHostPort(l.Addr().String())
	l.Close()
	return port
}

func TestLocalStarter_KeepsTheSavedPortWhileADatabaseExists(t *testing.T) {
	restoreEnv(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "econumo.sqlite"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	saved := freePort(t)
	writeDataFile(t, dir, "port", saved)
	s := &localStarter{dir: dir, key: "k", crashed: &atomic.Bool{}}

	taken := holdPort(t, saved)
	if _, err := s.start(); !errors.Is(err, errPortTaken) {
		taken.Close()
		t.Fatalf("taken port: %v", err)
	}
	if got, _ := readPort(dir); got != saved {
		t.Fatalf("saved port moved to %q", got)
	}
	taken.Close()

	srv, err := s.start()
	if err != nil {
		t.Fatal(err)
	}
	if srv.URL != windowURL(saved, "k") {
		t.Fatalf("url %q", srv.URL)
	}
	if got, err := readListening(dir); err != nil || got != saved {
		t.Fatalf("listening %q %v", got, err)
	}
	srv.Stop()
	if _, err := readListening(dir); err == nil {
		t.Fatal("Stop returned before the listening file was withdrawn")
	}

	taken = holdPort(t, saved)
	defer taken.Close()
	if _, err := s.start(); !errors.Is(err, errPortTaken) {
		t.Fatalf("taken again: %v", err)
	}
	moved, err := newPort(dir)
	if err != nil {
		t.Fatal(err)
	}
	srv, err = s.start()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	if srv.URL != windowURL(moved, "k") || moved == saved {
		t.Fatalf("new address %q (saved %s)", srv.URL, saved)
	}
	if s.crashed.Load() {
		t.Fatal("a requested stop counted as a crash")
	}
}

func TestLocalStarter_FirstLaunchPicksAFreePort(t *testing.T) {
	restoreEnv(t)
	dir := t.TempDir()
	saved := freePort(t)
	writeDataFile(t, dir, "port", saved)
	taken := holdPort(t, saved)
	defer taken.Close()
	s := &localStarter{dir: dir, key: "k", crashed: &atomic.Bool{}}
	srv, err := s.start()
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	got, _ := readPort(dir)
	if got == saved || srv.URL != windowURL(got, "k") {
		t.Fatalf("port %q url %q", got, srv.URL)
	}
}
