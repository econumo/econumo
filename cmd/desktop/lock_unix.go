//go:build unix

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

var errAlreadyRunning = errors.New("econumo is already running")

const (
	lockWait     = time.Second
	lockInterval = 50 * time.Millisecond
)

// acquireLock retries for lockWait because the MCP relay's appRunning probe
// holds a shared lock for an instant, and a launch that hit it must not exit.
func acquireLock(dir string) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, "econumo.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(lockWait)
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return nil, err
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return nil, errAlreadyRunning
		}
		time.Sleep(lockInterval)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// appRunning reports whether the app holds its instance lock, so the relay
// never sends the token to whatever process has taken a stale saved port.
func appRunning(dir string) (bool, error) {
	f, err := os.Open(filepath.Join(dir, "econumo.lock"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if err == nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		return false, nil
	}
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}
