//go:build !windows

package main

import (
	"errors"
	"syscall"
)

func isAddrInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }

func retryShared(op func() error) error { return op() }

func attachConsole() {}

// secondLaunch leaves a launch that found the lock held as already running:
// only the Windows shell finds the running window.
func secondLaunch(string) (func(), error) { return nil, errAlreadyRunning }
