//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>

void econumo_run_window(const char *url);
void econumo_terminate(void);
*/
import "C"

import (
	"os"
	"os/signal"
	"syscall"
	"unsafe"
)

var onWillTerminate func()

//export goDesktopWillTerminate
func goDesktopWillTerminate() {
	if onWillTerminate != nil {
		onWillTerminate()
	}
}

// runWindow runs the Cocoa event loop on the main thread (main.go locks it in
// init). It returns only if Cocoa does; a normal quit ends the process right
// after applicationWillTerminate has called onQuit.
func runWindow(opts windowOptions) error {
	onWillTerminate = opts.OnQuit

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		stopWindow()
	}()

	curl := C.CString(opts.URL)
	defer C.free(unsafe.Pointer(curl))
	C.econumo_run_window(curl)
	return nil
}

func stopWindow() { C.econumo_terminate() }

// The controller's window calls; Task 8 wires them to WebKit.
func navigateWindow(string) {}

func evalInWindow(string, uint64) {}

func bringWindowToFront() {}

func setWindowTitle(string) {}

func openExternally(string) bool { return false }
