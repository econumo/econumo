//go:build windows

package main

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func TestStreamsToRebind(t *testing.T) {
	cases := []struct {
		usable, want [3]bool
	}{
		{[3]bool{true, true, true}, [3]bool{false, false, false}},
		{[3]bool{false, false, false}, [3]bool{true, true, true}},
		{[3]bool{false, true, false}, [3]bool{true, false, true}},
		{[3]bool{true, false, true}, [3]bool{false, true, false}},
	}
	for _, c := range cases {
		if got := streamsToRebind(c.usable); got != c.want {
			t.Errorf("streamsToRebind(%v) = %v, want %v", c.usable, got, c.want)
		}
	}
}

func TestConsoleAttached(t *testing.T) {
	if !consoleAttached(1, windows.ERROR_SUCCESS) {
		t.Error("a successful attach is attached")
	}
	if !consoleAttached(0, windows.ERROR_ACCESS_DENIED) {
		t.Error("a process that already has a console is attached")
	}
	if consoleAttached(0, windows.ERROR_INVALID_HANDLE) {
		t.Error("a parent without a console is not attached")
	}
}

func TestConsoleChanged(t *testing.T) {
	if !consoleChanged(true, 0x40, 0x44) {
		t.Error("a console handle the attach replaced must be rebound")
	}
	if consoleChanged(true, 0x40, 0x40) {
		t.Error("an unchanged console handle must be kept")
	}
	if consoleChanged(false, 0x40, 0x44) {
		t.Error("a pipe or file must never be rebound")
	}
}

func TestUsableHandle(t *testing.T) {
	if usableHandle(0) {
		t.Error("a NULL handle is not usable")
	}
	if usableHandle(windows.InvalidHandle) {
		t.Error("INVALID_HANDLE_VALUE is not usable")
	}

	var r, w windows.Handle
	if err := windows.CreatePipe(&r, &w, nil, 0); err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(r)
	defer windows.CloseHandle(w)
	if !usableHandle(r) || !usableHandle(w) {
		t.Error("a pipe is usable")
	}
	if isConsoleHandle(w) {
		t.Error("a pipe is not a console")
	}

	f, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if !usableHandle(windows.Handle(f.Fd())) {
		t.Error("a regular file is usable")
	}
	if isConsoleHandle(windows.Handle(f.Fd())) {
		t.Error("a regular file is not a console")
	}

	null, err := windows.CreateFile(windows.StringToUTF16Ptr("NUL"),
		windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(null)
	if !usableHandle(null) {
		t.Error("NUL is usable")
	}
	if isConsoleHandle(null) {
		t.Error("NUL is not a console")
	}

	console, err := windows.CreateFile(windows.StringToUTF16Ptr("CONOUT$"),
		windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Skipf("no console to open (%v): the console case runs where the tests have one", err)
	}
	defer windows.CloseHandle(console)
	if !usableHandle(console) {
		t.Error("a console handle is usable")
	}
	if !isConsoleHandle(console) {
		t.Error("CONOUT$ is not recognised as a console")
	}
}
