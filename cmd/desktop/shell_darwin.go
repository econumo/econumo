//go:build darwin

package main

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>

void econumo_run_window(const char *url, const char *title, const char *uaSuffix, int inspectable);
void econumo_terminate(void);
void econumo_navigate(const char *url);
void econumo_eval(const char *js, unsigned long long generation);
void econumo_front(void);
void econumo_set_title(const char *title);
int econumo_open_externally(const char *url);
*/
import "C"

import (
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"unsafe"
)

// shellOpts is set once before the Cocoa loop starts; the exported callbacks
// below run on the main thread and only read it.
var shellOpts windowOptions

//export goDesktopWillTerminate
func goDesktopWillTerminate() {
	if shellOpts.OnQuit != nil {
		shellOpts.OnQuit()
	}
}

//export goDesktopKeepsInWindow
func goDesktopKeepsInWindow(url *C.char, bootstrapping C.int) C.int {
	if shellOpts.KeepsInWindow != nil && shellOpts.KeepsInWindow(C.GoString(url), bootstrapping != 0) {
		return 1
	}
	return 0
}

//export goDesktopAllowsDownload
func goDesktopAllowsDownload(url *C.char) C.int {
	if shellOpts.AllowsDownload != nil && shellOpts.AllowsDownload(C.GoString(url)) {
		return 1
	}
	return 0
}

//export goDesktopMessage
func goDesktopMessage(origin, body *C.char) {
	if shellOpts.OnMessage != nil {
		shellOpts.OnMessage(C.GoString(origin), C.GoString(body))
	}
}

//export goDesktopNavigationCommitted
func goDesktopNavigationCommitted() C.ulonglong {
	if shellOpts.OnNavigationStarted == nil {
		return 0
	}
	return C.ulonglong(shellOpts.OnNavigationStarted())
}

//export goDesktopLoadFailed
func goDesktopLoadFailed(url *C.char) {
	if shellOpts.OnLoadFailed != nil {
		shellOpts.OnLoadFailed(C.GoString(url))
	}
}

//export goDesktopSwitch
func goDesktopSwitch() {
	if shellOpts.OnSwitch != nil {
		shellOpts.OnSwitch()
	}
}

// runWindow runs the Cocoa event loop on the main thread (main.go locks it in
// init). It returns only if Cocoa does; a normal quit ends the process right
// after applicationWillTerminate has called onQuit.
func runWindow(opts windowOptions) error {
	shellOpts = opts
	if webViewInspectable {
		// The smoke reads the first page from here; the fragment is cut so the
		// local app's desktop key never reaches the log.
		first, _, _ := strings.Cut(opts.URL, "#")
		slog.Info("desktop window opens", "url", first)
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		stopWindow()
	}()

	curl := C.CString(opts.URL)
	defer C.free(unsafe.Pointer(curl))
	ctitle := C.CString(opts.Title)
	defer C.free(unsafe.Pointer(ctitle))
	csuffix := C.CString(opts.UserAgentSuffix)
	defer C.free(unsafe.Pointer(csuffix))
	inspectable := C.int(0)
	if webViewInspectable {
		inspectable = 1
	}
	C.econumo_run_window(curl, ctitle, csuffix, inspectable)
	return nil
}

func stopWindow() { C.econumo_terminate() }

func navigateWindow(url string) {
	c := C.CString(url)
	defer C.free(unsafe.Pointer(c))
	C.econumo_navigate(c)
}

func evalInWindow(js string, generation uint64) {
	c := C.CString(js)
	defer C.free(unsafe.Pointer(c))
	C.econumo_eval(c, C.ulonglong(generation))
}

func bringWindowToFront() { C.econumo_front() }

func setWindowTitle(title string) {
	c := C.CString(title)
	defer C.free(unsafe.Pointer(c))
	C.econumo_set_title(c)
}

func openExternally(url string) bool {
	c := C.CString(url)
	defer C.free(unsafe.Pointer(c))
	return C.econumo_open_externally(c) != 0
}
