//go:build windows

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/econumo/econumo/internal/version"
	"golang.org/x/sys/windows"
)

const versionPrefix = "econumo desktop "

var (
	procAllocConsole                = kernel32.NewProc("AllocConsole")
	procFreeConsole                 = kernel32.NewProc("FreeConsole")
	procReadConsoleOutputCharacterW = kernel32.NewProc("ReadConsoleOutputCharacterW")
)

// smokeExe gates the smoke tests: they drive the installed Econumo.exe and run
// only in the Windows installer workflow, which sets ECONUMO_SMOKE_EXE.
func smokeExe(t *testing.T) string {
	t.Helper()
	exe := os.Getenv("ECONUMO_SMOKE_EXE")
	if exe == "" {
		t.Skip("ECONUMO_SMOKE_EXE does not name an installed Econumo.exe")
	}
	return exe
}

// TestSmoke_CLIPrintsInARealConsole starts the GUI exe the way a terminal
// does, so it has no std handles of its own and must attach to ours.
func TestSmoke_CLIPrintsInARealConsole(t *testing.T) {
	exe := smokeExe(t)
	out := newConsole(t)

	t.Run("plain console", func(t *testing.T) {
		before := strings.Count(screenText(t, out), versionPrefix)
		// Windows may copy our std handle values into the child, where they
		// are stale numbers; with NULLs it starts as it does from cmd.
		withNullStdHandles(t)
		si := windows.StartupInfo{}
		code := runToExit(t, exe, &si, false)
		screen := screenText(t, out)
		if code != 0 || strings.Count(screen, versionPrefix) != before+1 {
			t.Fatalf("exit code %d, screen:\n%s", code, screen)
		}
	})

	t.Run("stdout redirected to a file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "stdout.txt")
		sa := windows.SecurityAttributes{InheritHandle: 1}
		sa.Length = uint32(unsafe.Sizeof(sa))
		file, err := windows.CreateFile(windows.StringToUTF16Ptr(path), windows.GENERIC_WRITE,
			windows.FILE_SHARE_READ, &sa, windows.CREATE_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			t.Fatal(err)
		}
		closeFile := sync.OnceFunc(func() { windows.CloseHandle(file) })
		t.Cleanup(closeFile)
		before := strings.Count(screenText(t, out), versionPrefix)
		si := windows.StartupInfo{Flags: windows.STARTF_USESTDHANDLES, StdOutput: file}
		code := runToExit(t, exe, &si, true)
		closeFile()
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		screen := screenText(t, out)
		if code != 0 || !strings.Contains(string(got), versionPrefix) || strings.Count(screen, versionPrefix) != before {
			t.Fatalf("exit code %d, file %q, screen:\n%s", code, got, screen)
		}
	})
}

// TestSmoke_SecondLaunchWhileStartingExitsZero stands in for a first copy that
// holds the lock but has no window yet: the second launch must wait for the
// window, give up and exit 0 without a word.
func TestSmoke_SecondLaunchWhileStartingExitsZero(t *testing.T) {
	exe := smokeExe(t)
	if appWindow() != 0 {
		t.Fatal("an Econumo window is already open")
	}
	dir := smokeDataDir(t)
	release, err := acquireLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	var stdout, stderr bytes.Buffer
	cmd := exec.Command(exe)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timeout := time.After(20 * time.Second)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case err := <-done:
			if err != nil || stdout.Len() != 0 || stderr.Len() != 0 {
				t.Fatalf("exit: %v, stdout %q, stderr %q", err, stdout.String(), stderr.String())
			}
			if appWindow() != 0 {
				t.Fatal("the second launch opened a window")
			}
			return
		case <-tick.C:
			if appWindow() != 0 {
				_ = cmd.Process.Kill()
				<-done
				t.Fatal("the second launch opened a window")
			}
		case <-timeout:
			_ = cmd.Process.Kill()
			<-done
			t.Fatalf("the second launch did not exit within 20 s; stdout %q, stderr %q", stdout.String(), stderr.String())
		}
	}
}

// smokeDataDir and appWindow default to the direct build's folder and window
// class; the Store smoke names the packaged ones.
func smokeDataDir(t *testing.T) string {
	t.Helper()
	if dir := os.Getenv("ECONUMO_SMOKE_DATA_DIR"); dir != "" {
		return dir
	}
	dir, err := dataDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func appWindow() uintptr {
	class := os.Getenv("ECONUMO_SMOKE_WINDOW_CLASS")
	if class == "" {
		class = windowClassFor(version.ChannelDirect)
	}
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(utf16(class))), 0)
	return hwnd
}

// newConsole gives the test process a fresh console the child can attach to.
// The test's own output keeps going to go test's pipes: os.Stdout and
// os.Stderr hold the handles they were created with.
func newConsole(t *testing.T) windows.Handle {
	t.Helper()
	_, _, _ = procFreeConsole.Call()
	if r, _, err := procAllocConsole.Call(); r == 0 {
		t.Fatalf("AllocConsole: %v", err)
	}
	t.Cleanup(func() { _, _, _ = procFreeConsole.Call() })
	out, err := windows.CreateFile(windows.StringToUTF16Ptr("CONOUT$"),
		windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatalf("open CONOUT$: %v", err)
	}
	t.Cleanup(func() { windows.CloseHandle(out) })
	return out
}

// withNullStdHandles clears the process's std handles until the test ends;
// os.Stdout and os.Stderr keep writing to the handles they hold.
func withNullStdHandles(t *testing.T) {
	t.Helper()
	for _, std := range []uint32{windows.STD_INPUT_HANDLE, windows.STD_OUTPUT_HANDLE, windows.STD_ERROR_HANDLE} {
		h, _ := windows.GetStdHandle(std)
		if err := windows.SetStdHandle(std, 0); err != nil {
			t.Fatalf("SetStdHandle: %v", err)
		}
		t.Cleanup(func() { _ = windows.SetStdHandle(std, h) })
	}
}

// runToExit runs `exe version` and returns its exit code.
func runToExit(t *testing.T, exe string, si *windows.StartupInfo, inherit bool) uint32 {
	t.Helper()
	si.Cb = uint32(unsafe.Sizeof(*si))
	cmdline, err := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{exe, "version"}))
	if err != nil {
		t.Fatal(err)
	}
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(nil, cmdline, nil, nil, inherit, 0, nil, nil, si, &pi); err != nil {
		t.Fatalf("CreateProcess: %v", err)
	}
	defer windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process)
	if ev, err := windows.WaitForSingleObject(pi.Process, 30_000); ev != windows.WAIT_OBJECT_0 {
		_ = windows.TerminateProcess(pi.Process, 1)
		t.Fatalf("`version` did not exit within 30 s (wait %#x, %v)", ev, err)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(pi.Process, &code); err != nil {
		t.Fatal(err)
	}
	return code
}

// screenText reads the console's screen buffer up to the cursor row.
func screenText(t *testing.T, out windows.Handle) string {
	t.Helper()
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(out, &info); err != nil {
		t.Fatalf("GetConsoleScreenBufferInfo: %v", err)
	}
	width := int(info.Size.X)
	buf := make([]uint16, width)
	var lines []string
	for y := int16(0); y <= info.CursorPosition.Y; y++ {
		var n uint32
		// COORD goes by value, packed into one register: X low, Y high.
		pos := uintptr(uint32(uint16(y)) << 16)
		r, _, err := procReadConsoleOutputCharacterW.Call(uintptr(out), uintptr(unsafe.Pointer(&buf[0])),
			uintptr(width), pos, uintptr(unsafe.Pointer(&n)))
		if r == 0 {
			t.Fatalf("ReadConsoleOutputCharacterW: %v", err)
		}
		lines = append(lines, strings.TrimRight(windows.UTF16ToString(buf[:n]), " "))
	}
	return strings.Join(lines, "\n")
}

// TestSmokePair_VisibleWindowOwners runs in the Store smoke with the direct and
// Store builds open at once. ECONUMO_SMOKE_WINDOW_OWNERS lists class=pid pairs
// separated by ";": the window a second launch of each build would bring
// forward must belong to that build's process (Review Focus 3).
func TestSmokePair_VisibleWindowOwners(t *testing.T) {
	pairs := os.Getenv("ECONUMO_SMOKE_WINDOW_OWNERS")
	if pairs == "" {
		t.Skip("ECONUMO_SMOKE_WINDOW_OWNERS is not set")
	}
	for _, pair := range strings.Split(pairs, ";") {
		class, pidText, ok := strings.Cut(pair, "=")
		want, err := strconv.ParseUint(pidText, 10, 32)
		if !ok || class == "" || err != nil {
			t.Fatalf("bad pair %q in ECONUMO_SMOKE_WINDOW_OWNERS", pair)
		}
		hwnd := visibleAppWindow(class)
		if hwnd == 0 {
			t.Errorf("no visible %s window", class)
			continue
		}
		var pid uint32
		if _, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid); err != nil {
			t.Fatalf("GetWindowThreadProcessId(%s): %v", class, err)
		}
		if uint64(pid) != want {
			t.Errorf("the visible %s window belongs to process %d, want %d", class, pid, want)
		}
	}
}
