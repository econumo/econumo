//go:build !unix && !windows

package main

import "errors"

var errAlreadyRunning = errors.New("econumo is already running")

// The desktop app targets macOS and Windows; elsewhere only the build has to work.
func acquireLock(string) (func(), error) { return func() {}, nil }

func appRunning(string) (bool, error) { return true, nil }
