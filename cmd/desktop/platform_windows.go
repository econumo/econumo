//go:build windows

package main

import (
	"errors"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// dataDirBase is the local, not the roaming, AppData: a SQLite database must
// not travel between machines with a roaming profile.
func dataDirBase() (string, error) {
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		return dir, nil
	}
	return os.UserCacheDir()
}

func isAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, windows.WSAEADDRINUSE)
}

var procAttachConsole = windows.NewLazySystemDLL("kernel32.dll").NewProc("AttachConsole")

// ATTACH_PARENT_PROCESS is (DWORD)-1.
const attachParentProcess = ^uintptr(0)

const sharedRetryFor = 500 * time.Millisecond

// retryShared repeats a rename or remove that failed because another process
// (the MCP relay reading the listening file) has the file open for an instant:
// Windows refuses both while a handle without FILE_SHARE_DELETE is open.
func retryShared(op func() error) error {
	deadline := time.Now().Add(sharedRetryFor)
	for {
		err := op()
		if err == nil || !sharingError(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func sharingError(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// attachConsole gives the CLI commands a terminal to print to: the exe is
// linked as a GUI program, so Windows opens no console for it. Handles a
// caller already redirected (the MCP relay's pipes, `> file`) are kept.
func attachConsole() {
	if r, _, _ := procAttachConsole.Call(attachParentProcess); r == 0 {
		return
	}
	reopen := func(std uint32, f **os.File, name string) {
		if h, err := windows.GetStdHandle(std); err == nil && h != 0 && h != windows.InvalidHandle {
			return
		}
		if c, err := os.OpenFile(name, os.O_RDWR, 0); err == nil {
			*f = c
		}
	}
	reopen(windows.STD_OUTPUT_HANDLE, &os.Stdout, "CONOUT$")
	reopen(windows.STD_ERROR_HANDLE, &os.Stderr, "CONOUT$")
	reopen(windows.STD_INPUT_HANDLE, &os.Stdin, "CONIN$")
}
