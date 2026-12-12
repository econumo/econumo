//go:build windows

package main

import (
	"errors"
	"os"
	"runtime"
	"testing"
	"unsafe"

	"github.com/econumo/econumo/internal/version"
	"golang.org/x/sys/windows"
)

var procUnregisterClassW = user32.NewProc("UnregisterClassW")

func TestPackageFamilyName_UnpackagedProcessHasNoPackage(t *testing.T) {
	if family, err := packageFamilyName(); !errors.Is(err, errNoPackage) {
		t.Fatalf("packageFamilyName() = %q, %v; want errNoPackage", family, err)
	}
}

func withChannel(t *testing.T, channel string) {
	t.Helper()
	old := version.Channel
	t.Cleanup(func() { version.Channel = old })
	version.Channel = channel
}

func withFamily(t *testing.T, family func() (string, error)) {
	t.Helper()
	old := lookupPackageFamily
	t.Cleanup(func() { lookupPackageFamily = old })
	lookupPackageFamily = family
}

func TestDataDirBase_MSStoreUsesThePackageFolder(t *testing.T) {
	withChannel(t, version.ChannelMSStore)
	withFamily(t, func() (string, error) { return "Econumo.App_abc", nil })
	t.Setenv("LOCALAPPDATA", testLocalAppData)
	got, err := dataDirBase()
	if err != nil {
		t.Fatal(err)
	}
	if want := packagedDataBase(testLocalAppData, "Econumo.App_abc"); got != want {
		t.Fatalf("dataDirBase() = %q, want %q", got, want)
	}
}

// Review Focus 1: an unpackaged run of a Store build must not reach the direct
// install's %LOCALAPPDATA%\Econumo.
func TestDataDirBase_MSStoreWithoutAPackageFails(t *testing.T) {
	withChannel(t, version.ChannelMSStore)
	withFamily(t, packageFamilyName)
	t.Setenv("LOCALAPPDATA", testLocalAppData)
	if got, err := dataDirBase(); err == nil {
		t.Fatalf("dataDirBase() = %q, want an error", got)
	}
}

func TestDataDirBase_DirectUsesLocalAppData(t *testing.T) {
	withChannel(t, "")
	withFamily(t, func() (string, error) { t.Fatal("the direct build looked up a package"); return "", nil })
	t.Setenv("LOCALAPPDATA", testLocalAppData)
	if got, err := dataDirBase(); err != nil || got != testLocalAppData {
		t.Fatalf("dataDirBase() = %q, %v", got, err)
	}
}

func TestShownExecutable(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCALAPPDATA", testLocalAppData)
	withFamily(t, func() (string, error) { return "Econumo.App_abc", nil })

	withChannel(t, "")
	if got, err := shownExecutable(); err != nil || got != exe {
		t.Errorf("direct: %q, %v; want %q", got, err, exe)
	}
	withChannel(t, version.ChannelMSStore)
	want := packagedAliasPath(testLocalAppData, "Econumo.App_abc")
	if got, err := shownExecutable(); err != nil || got != want {
		t.Errorf("msstore: %q, %v; want %q", got, err, want)
	}
	withFamily(t, packageFamilyName)
	if got, err := shownExecutable(); err == nil {
		t.Errorf("msstore without a package: %q, want an error", got)
	}
}

// Review Focus 3: with both builds installed, a second launch of one must
// never bring the other's window forward.
func TestVisibleAppWindow_FindsOnlyItsOwnClass(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const direct, store = "EconumoWindow", "EconumoStoreWindow"
	if visibleAppWindow(direct) != 0 || visibleAppWindow(store) != 0 {
		// A CI runner starts with no Econumo window, so there it is a failure.
		if os.Getenv("GITHUB_ACTIONS") == "true" {
			t.Fatal("an Econumo window is already open on this desktop")
		}
		t.Skip("an Econumo window is already open on this desktop")
	}
	directHwnd, closeDirect := testWindow(t, direct)
	defer closeDirect()
	storeHwnd, closeStore := testWindow(t, store)
	defer closeStore()
	if got := visibleAppWindow(store); got != storeHwnd {
		t.Errorf("visibleAppWindow(%q) = %#x, want the Store window %#x (direct %#x)", store, got, storeHwnd, directHwnd)
	}
	if got := visibleAppWindow(direct); got != directHwnd {
		t.Errorf("visibleAppWindow(%q) = %#x, want the direct window %#x (Store %#x)", direct, got, directHwnd, storeHwnd)
	}
}

// testWindow opens a visible top-level window of class on the calling
// (locked) thread, since visibleAppWindow skips hidden ones. Its close must
// run on that thread too, so it is returned rather than left to t.Cleanup.
func testWindow(t *testing.T, class string) (uintptr, func()) {
	t.Helper()
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &instance); err != nil {
		t.Fatal(err)
	}
	wc := wndClassEx{
		wndProc:   procDefWindowProcW.Addr(),
		instance:  instance,
		className: utf16(class),
	}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		t.Fatalf("RegisterClassExW(%s): %v", class, err)
	}
	unregister := func() {
		_, _, _ = procUnregisterClassW.Call(uintptr(unsafe.Pointer(utf16(class))), uintptr(instance))
	}
	hwnd, _, err := procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(utf16(class))), uintptr(unsafe.Pointer(utf16(class))),
		wsOverlappedWindow, 0, 0, 200, 200, 0, 0, uintptr(instance), 0)
	if hwnd == 0 {
		unregister()
		t.Fatalf("CreateWindowExW(%s): %v", class, err)
	}
	closeWindow := func() {
		_, _, _ = procDestroyWindow.Call(hwnd)
		unregister()
	}
	const swShowNoActivate = 4
	_, _, _ = procShowWindow.Call(hwnd, swShowNoActivate)
	if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
		closeWindow()
		t.Fatalf("the %s window is not visible", class)
	}
	return hwnd, closeWindow
}
