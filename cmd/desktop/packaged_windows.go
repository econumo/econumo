//go:build windows

package main

import (
	"errors"
	"os"
	"unsafe"

	"github.com/econumo/econumo/internal/version"
	"golang.org/x/sys/windows"
)

const appmodelErrorNoPackage = 15700

var procGetCurrentPackageFamilyName = kernel32.NewProc("GetCurrentPackageFamilyName")

// packageFamilyName returns the MSIX package family of this process. The
// function returns its error code rather than setting the last error.
func packageFamilyName() (string, error) {
	if err := procGetCurrentPackageFamilyName.Find(); err != nil {
		return "", err
	}
	var n uint32
	r, _, _ := procGetCurrentPackageFamilyName.Call(uintptr(unsafe.Pointer(&n)), 0)
	switch windows.Errno(r) {
	case appmodelErrorNoPackage:
		return "", errNoPackage
	case windows.ERROR_INSUFFICIENT_BUFFER:
	case 0:
		return "", errors.New("GetCurrentPackageFamilyName sizing call unexpectedly succeeded")
	default:
		return "", windows.Errno(r)
	}
	if n == 0 {
		return "", errors.New("GetCurrentPackageFamilyName reported an empty name")
	}
	buf := make([]uint16, n)
	r, _, _ = procGetCurrentPackageFamilyName.Call(uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&buf[0])))
	if r != 0 {
		if r == appmodelErrorNoPackage {
			return "", errNoPackage
		}
		return "", windows.Errno(r)
	}
	return windows.UTF16ToString(buf), nil
}

// shownExecutable is the path the app shows for the CLI and the MCP relay. A
// packaged exe's own path (under WindowsApps) cannot be started directly, so
// the Store build shows its per-package execution alias.
func shownExecutable() (string, error) {
	if version.DesktopChannel() != version.ChannelMSStore {
		return os.Executable()
	}
	local := os.Getenv("LOCALAPPDATA")
	fam, err := storePackage(lookupPackageFamily, local)
	if err != nil {
		return "", err
	}
	return packagedAliasPath(local, fam), nil
}
