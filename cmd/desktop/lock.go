//go:build unix || windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

var errAlreadyRunning = errors.New("econumo is already running")

// errLockHeld is what tryLock returns when another handle holds a conflicting lock.
var errLockHeld = errors.New("lock held")

const (
	lockWait     = time.Second
	lockInterval = 50 * time.Millisecond
)

// acquireLock retries for lockWait because the MCP relay's appRunning probe
// holds a shared lock for an instant, and a launch that hit it must not exit.
func acquireLock(dir string) (func(), error) { return acquireLockWithin(dir, lockWait) }

// acquireLockWithin tries once when wait is 0.
func acquireLockWithin(dir string, wait time.Duration) (func(), error) {
	f, err := os.OpenFile(filepath.Join(dir, "econumo.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		err = tryLock(f, true)
		if err == nil {
			break
		}
		if !errors.Is(err, errLockHeld) {
			_ = f.Close()
			return nil, err
		}
		if !time.Now().Before(deadline) {
			_ = f.Close()
			return nil, errAlreadyRunning
		}
		time.Sleep(lockInterval)
	}
	return func() {
		_ = unlock(f)
		_ = f.Close()
	}, nil
}

// appRunning reports whether the app holds its instance lock. It is not proof
// that the app is serving yet: see appEndpoint.
func appRunning(dir string) (bool, error) {
	f, err := os.Open(filepath.Join(dir, "econumo.lock"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	err = tryLock(f, false)
	if err == nil {
		_ = unlock(f)
		return false, nil
	}
	if errors.Is(err, errLockHeld) {
		return true, nil
	}
	return false, err
}
