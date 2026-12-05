//go:build unix || windows

package main

import (
	"errors"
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

func TestAcquireLockWithin_ZeroTriesOnce(t *testing.T) {
	dir := t.TempDir()
	release, err := acquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := acquireLockWithin(dir, 0); !errors.Is(err, errAlreadyRunning) {
		t.Fatalf("got %v", err)
	}
	if waited := time.Since(start); waited >= lockInterval {
		t.Fatalf("a zero wait retried for %v", waited)
	}
	release()
	release2, err := acquireLockWithin(dir, 0)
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
