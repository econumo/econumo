//go:build !unix

package main

import "errors"

var errAlreadyRunning = errors.New("econumo is already running")

// The desktop app targets macOS; elsewhere only the build has to work.
func acquireLock(string) (func(), error) { return func() {}, nil }

func appRunning(string) (bool, error) { return true, nil }
