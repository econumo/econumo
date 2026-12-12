//go:build !windows

package main

import "os"

func packageFamilyName() (string, error) { return "", errNoPackage }

func shownExecutable() (string, error) { return os.Executable() }
