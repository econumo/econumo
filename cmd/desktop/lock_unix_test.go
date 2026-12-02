//go:build unix

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestAcquireLock_SecondHolderFails(t *testing.T) {
	dir := t.TempDir()
	release, err := acquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquireLock(dir); !errors.Is(err, errAlreadyRunning) {
		t.Fatalf("got %v", err)
	}
	release()
	release2, err := acquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	release2()
}

func TestAppRunning_FalseWithoutHolder(t *testing.T) {
	dir := t.TempDir()
	if running, err := appRunning(dir); err != nil || running {
		t.Fatalf("no lock file: running=%v err=%v", running, err)
	}
	release, err := acquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if running, err := appRunning(dir); err != nil || running {
		t.Fatalf("released lock: running=%v err=%v", running, err)
	}
}

func TestAppRunning_TrueWhileAppHoldsLock(t *testing.T) {
	dir := t.TempDir()
	release, err := acquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if running, err := appRunning(dir); err != nil || !running {
		t.Fatalf("running=%v err=%v", running, err)
	}
}

func TestAcquireLock_WaitsOutAShortProbe(t *testing.T) {
	dir := t.TempDir()
	f, err := os.OpenFile(filepath.Join(dir, "econumo.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	}()
	release, err := acquireLock(dir)
	if err != nil {
		t.Fatalf("a probe held for 150 ms made the app give up: %v", err)
	}
	release()
}
