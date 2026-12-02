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
func runWindow(url string, onQuit func()) error {
	onWillTerminate = onQuit

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		stopWindow()
	}()

	curl := C.CString(url)
	defer C.free(unsafe.Pointer(curl))
	C.econumo_run_window(curl)
	return nil
}

func stopWindow() { C.econumo_terminate() }
