//go:build !windows

package main

import (
	"errors"
	"os"
	"syscall"
)

func dataDirBase() (string, error) { return os.UserConfigDir() }

func isAddrInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }

func retryShared(op func() error) error { return op() }

func attachConsole() {}

// focusRunningWindow reports whether a second launch is handled and may exit
// 0 silently; only the Windows shell finds the running window.
func focusRunningWindow() bool { return false }
