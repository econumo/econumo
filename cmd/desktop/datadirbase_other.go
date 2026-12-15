//go:build !windows && (!darwin || !cgo)

package main

import "os"

func dataDirBase() (string, error) { return os.UserConfigDir() }
