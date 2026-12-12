package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/econumo/econumo/internal/version"
)

var errNoPackage = errors.New("the process has no package identity")

// lookupPackageFamily is replaced by tests: a test process has no package.
var lookupPackageFamily = packageFamilyName

// The Windows paths below are built with literal backslashes so the tests
// that pin them run on any OS.

func packagedDataBase(localAppData, family string) string {
	return strings.TrimRight(localAppData, `\`) + `\Packages\` + family + `\LocalState`
}

func packagedAliasPath(localAppData, family string) string {
	return strings.TrimRight(localAppData, `\`) + `\Microsoft\WindowsApps\` + family + `\econumo.exe`
}

// windowClassFor keeps the Store and direct builds apart when both are
// installed: a second launch looks for its own class only.
func windowClassFor(channel string) string {
	if channel == version.ChannelMSStore {
		return "EconumoStoreWindow"
	}
	return "EconumoWindow"
}

// resolveStoreBase gives a Store build its package folder. A packaged process
// writing to %LOCALAPPDATA%\Econumo reaches the direct install's real folder
// when it exists, so a Store build that cannot name its package must fail
// rather than fall back to that path.
func resolveStoreBase(channel string, family func() (string, error), localAppData string) (string, bool, error) {
	if channel != version.ChannelMSStore {
		return "", false, nil
	}
	fam, err := storePackage(family, localAppData)
	if err != nil {
		return "", true, err
	}
	return packagedDataBase(localAppData, fam), true, nil
}

func storePackage(family func() (string, error), localAppData string) (string, error) {
	if localAppData == "" {
		return "", errors.New("store build: LOCALAPPDATA is not set")
	}
	fam, err := family()
	if err != nil {
		return "", fmt.Errorf("store build: package family: %w", err)
	}
	if fam == "" {
		return "", errors.New("store build: empty package family")
	}
	return fam, nil
}
