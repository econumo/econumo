//go:build windows

package main

import (
	"errors"
	"os"
	"syscall"
	"time"

	"github.com/econumo/econumo/internal/version"
	"golang.org/x/sys/windows"
)

// dataDirBase is the local, not the roaming, AppData: a SQLite database must
// not travel between machines with a roaming profile. The Store build uses its
// package folder (see resolveStoreBase).
func dataDirBase() (string, error) {
	base, store, err := resolveStoreBase(version.DesktopChannel(), lookupPackageFamily, os.Getenv("LOCALAPPDATA"))
	if err != nil {
		return "", err
	}
	if store {
		return base, nil
	}
	if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
		return dir, nil
	}
	return os.UserCacheDir()
}

func isAddrInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, windows.WSAEADDRINUSE)
}

var (
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	procAttachConsole = kernel32.NewProc("AttachConsole")
)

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

// replacedStd keeps the files attachConsole swapped out reachable: their
// finalizers would otherwise close handle numbers Windows may since have
// reused for the console.
var replacedStd []*os.File

// attachConsole gives the CLI commands a terminal to print to: the exe is
// linked as a GUI program, so Windows opens no console for it and os.Stdin,
// os.Stdout and os.Stderr wrap NULL handles even after a later attach. Usable
// handles a caller passed (the MCP relay's pipes, `> file`) are never touched.
func attachConsole() {
	stds := [3]uint32{windows.STD_INPUT_HANDLE, windows.STD_OUTPUT_HANDLE, windows.STD_ERROR_HANDLE}
	var before [3]windows.Handle
	var usable, console [3]bool
	for i, std := range stds {
		before[i], _ = windows.GetStdHandle(std)
		usable[i] = usableHandle(before[i])
		console[i] = usable[i] && isConsoleHandle(before[i])
	}
	rebind := streamsToRebind(usable)
	if rebind == ([3]bool{}) {
		return
	}
	if r, _, err := procAttachConsole.Call(attachParentProcess); !consoleAttached(r, err) {
		return
	}
	files := [3]**os.File{&os.Stdin, &os.Stdout, &os.Stderr}
	names := [3]string{"/dev/stdin", "/dev/stdout", "/dev/stderr"}
	devices := [3]string{"CONIN$", "CONOUT$", "CONOUT$"}
	for i, std := range stds {
		after, _ := windows.GetStdHandle(std)
		if !rebind[i] && !consoleChanged(console[i], before[i], after) {
			continue
		}
		var f *os.File
		if usableHandle(after) {
			f = os.NewFile(uintptr(after), names[i])
		} else if c, err := os.OpenFile(devices[i], os.O_RDWR, 0); err == nil {
			f = c
		}
		if f == nil {
			continue
		}
		if *files[i] != nil {
			replacedStd = append(replacedStd, *files[i])
		}
		*files[i] = f
	}
}

// consoleAttached reads AttachConsole's result. ERROR_ACCESS_DENIED means the
// process already has a console, which the missing streams can still use.
func consoleAttached(r uintptr, err error) bool {
	return r != 0 || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

// streamsToRebind picks, in stdin/stdout/stderr order, the streams that need
// the console after an attach: those the process started without.
func streamsToRebind(usable [3]bool) [3]bool {
	return [3]bool{!usable[0], !usable[1], !usable[2]}
}

// consoleChanged reports a stream that already wrote to a console whose
// handle the attach replaced: the old one no longer reaches the terminal.
func consoleChanged(wasConsole bool, before, after windows.Handle) bool {
	return wasConsole && after != before
}

func usableHandle(h windows.Handle) bool {
	if h == 0 || h == windows.InvalidHandle {
		return false
	}
	t, _ := windows.GetFileType(h)
	return t != windows.FILE_TYPE_UNKNOWN
}

// isConsoleHandle asks for the console mode rather than FILE_TYPE_CHAR, which
// NUL shares: `> NUL` must stay redirected.
func isConsoleHandle(h windows.Handle) bool {
	var mode uint32
	return windows.GetConsoleMode(h, &mode) == nil
}
