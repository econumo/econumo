//go:build unix

package main

import (
	"errors"
	"testing"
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
