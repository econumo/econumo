//go:build windows

package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/pkg/webview2"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

const (
	windowClass     = "EconumoWindow"
	windowTitle     = "Econumo"
	windowWidth     = 1280
	windowHeight    = 800
	windowMinWidth  = 400
	windowMinHeight = 500
	webView2URL     = "https://developer.microsoft.com/microsoft-edge/webview2/"
)

// CW_USEDEFAULT, typed so it passes through the int32 bounds.
const cwUseDefault int32 = -0x80000000

const (
	wmDestroy         = 0x0002
	wmSize            = 0x0005
	wmMove            = 0x0003
	wmSetFocus        = 0x0007
	wmClose           = 0x0010
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wmGetMinMaxInfo   = 0x0024
	wmDPIChanged      = 0x02E0

	wsOverlappedWindow = 0x00CF0000
	swHide             = 0
	swShowNormal       = 1
	swRestore          = 9
	spiGetWorkArea     = 0x0030
	swpNoZOrder        = 0x0004
	swpNoActivate      = 0x0010
	mbOK               = 0x00000000
	mbIconError        = 0x00000010
	idcArrow           = 32512
	colorWindow        = 5
	imageIcon          = 1
	lrDefaultSize      = 0x00000040
	lrShared           = 0x00008000
)

var (
	user32  = windows.NewLazySystemDLL("user32.dll")
	shell32 = windows.NewLazySystemDLL("shell32.dll")

	procRegisterClassExW              = user32.NewProc("RegisterClassExW")
	procCreateWindowExW               = user32.NewProc("CreateWindowExW")
	procDefWindowProcW                = user32.NewProc("DefWindowProcW")
	procDestroyWindow                 = user32.NewProc("DestroyWindow")
	procShowWindow                    = user32.NewProc("ShowWindow")
	procUpdateWindow                  = user32.NewProc("UpdateWindow")
	procGetMessageW                   = user32.NewProc("GetMessageW")
	procTranslateMessage              = user32.NewProc("TranslateMessage")
	procDispatchMessageW              = user32.NewProc("DispatchMessageW")
	procPostMessageW                  = user32.NewProc("PostMessageW")
	procPostQuitMessage               = user32.NewProc("PostQuitMessage")
	procFindWindowW                   = user32.NewProc("FindWindowW")
	procIsIconic                      = user32.NewProc("IsIconic")
	procSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	procSetWindowPos                  = user32.NewProc("SetWindowPos")
	procLoadCursorW                   = user32.NewProc("LoadCursorW")
	procLoadImageW                    = user32.NewProc("LoadImageW")
	procMessageBoxW                   = user32.NewProc("MessageBoxW")
	procSystemParametersInfoW         = user32.NewProc("SystemParametersInfoW")
	procGetDpiForSystem               = user32.NewProc("GetDpiForSystem")
	procGetDpiForWindow               = user32.NewProc("GetDpiForWindow")
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procShellExecuteW                 = shell32.NewProc("ShellExecuteW")
)

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	iconSm     windows.Handle
}

type point struct{ x, y int32 }

type rect struct{ left, top, right, bottom int32 }

type msg struct {
	hwnd    windows.HWND
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
	private uint32
}

type minMaxInfo struct {
	reserved, maxSize, maxPosition, minTrackSize, maxTrackSize point
}

// shell is the one window of the process; the Win32 window procedure is a
// plain callback, so it reaches the state through this variable.
var shell struct {
	hwnd     atomic.Uintptr
	chromium *edge.Chromium
	ready    bool
	appPort  string
	onQuit   func()
	quitOnce sync.Once
	// The COM event handlers must outlive every call into WebView2.
	navStarting *webview2.ICoreWebView2NavigationStartingEventHandler
	newWindow   *webview2.ICoreWebView2NewWindowRequestedEventHandler
	stopEarly   atomic.Bool
}

func runWindow(appURL string, onQuit func()) error {
	u, err := url.Parse(appURL)
	if err != nil {
		return err
	}
	shell.appPort = u.Port()
	shell.onQuit = onQuit

	// A manifest normally declares this; the call covers a build without one.
	_, _, _ = procSetProcessDpiAwarenessContext.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)

	if v, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString(""); err != nil || v == "" {
		messageBox("Econumo needs the Microsoft Edge WebView2 Runtime, which is not installed on this PC.\n\nThe download page opens now. Install the runtime, then start Econumo again.")
		openExternally(webView2URL)
		return fmt.Errorf("webview2 runtime not found: %v", err)
	}

	dir, err := dataDir()
	if err != nil {
		return err
	}
	hwnd, err := createWindow()
	if err != nil {
		return err
	}
	shell.hwnd.Store(uintptr(hwnd))

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	go func() {
		if _, ok := <-sig; ok {
			stopWindow()
		}
	}()

	c := edge.NewChromium()
	c.DataPath = filepath.Join(dir, "WebView2")
	c.SetErrorCallback(func(err error) { slog.Error("webview2 failed", "err", err) })
	shell.chromium = c
	if !c.Embed(uintptr(hwnd)) {
		return errors.New("webview2 could not be embedded")
	}
	shell.ready = true
	if err := configureWebView(c); err != nil {
		slog.Error("webview2 settings failed", "err", err)
	}
	c.Resize()
	c.Navigate(appURL)
	c.Focus()
	if shell.stopEarly.Load() {
		stopWindow()
	}

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	quitApp()
	return nil
}

// stopWindow may be called from any goroutine (the server crash path, a
// signal); the window thread does the actual close.
func stopWindow() {
	hwnd := shell.hwnd.Load()
	if hwnd == 0 {
		shell.stopEarly.Store(true)
		return
	}
	_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
}

func quitApp() {
	shell.quitOnce.Do(func() {
		if shell.onQuit != nil {
			shell.onQuit()
		}
	})
}

func configureWebView(c *edge.Chromium) error {
	settings, err := c.GetSettings()
	if err != nil {
		return err
	}
	if err := settings.PutAreDevToolsEnabled(webViewInspectable); err != nil {
		return err
	}
	if err := settings.PutIsStatusBarEnabled(false); err != nil {
		return err
	}
	if ctl := c.GetController(); ctl != nil {
		// edge turns detection off for its raw-pixel bounds; with it on, the page
		// re-rasterizes when the window moves to a monitor with another scale.
		if ctl3 := ctl.GetICoreWebView2Controller3(); ctl3 != nil {
			_ = ctl3.PutShouldDetectMonitorScaleChanges(true)
		}
		wv, err := ctl.GetCoreWebView2()
		if err != nil {
			return err
		}
		// edge and webview2 bind the same COM object; only webview2 has the
		// navigation events.
		core := (*webview2.ICoreWebView2)(unsafe.Pointer(wv))
		shell.navStarting = webview2.NewICoreWebView2NavigationStartingEventHandler(navHandler{})
		if _, err := core.AddNavigationStarting(shell.navStarting); err != nil {
			return err
		}
		shell.newWindow = webview2.NewICoreWebView2NewWindowRequestedEventHandler(navHandler{})
		if _, err := core.AddNewWindowRequested(shell.newWindow); err != nil {
			return err
		}
	}
	return nil
}

type navHandler struct{}

func (navHandler) QueryInterface(_, _ uintptr) uintptr { return 0 }
func (navHandler) AddRef() uintptr                     { return 1 }
func (navHandler) Release() uintptr                    { return 1 }

func (navHandler) NavigationStarting(_ *webview2.ICoreWebView2, args *webview2.ICoreWebView2NavigationStartingEventArgs) uintptr {
	uri, err := args.GetUri()
	if err != nil {
		return 0
	}
	if opensExternally(uri, shell.appPort) {
		_ = args.PutCancel(true)
		openExternally(uri)
	}
	return 0
}

// NewWindowRequested sends every new tab (target=_blank, window.open) to the
// default browser, as the macOS shell does, even one pointing at the app.
func (navHandler) NewWindowRequested(_ *webview2.ICoreWebView2, args *webview2.ICoreWebView2NewWindowRequestedEventArgs) uintptr {
	uri, err := args.GetUri()
	_ = args.PutHandled(true)
	if err == nil {
		openExternally(uri)
	}
	return 0
}

func openExternally(raw string) {
	if !isWebURL(raw) {
		return
	}
	_, _, _ = procShellExecuteW.Call(0, uintptr(unsafe.Pointer(utf16("open"))), uintptr(unsafe.Pointer(utf16(raw))), 0, 0, swShowNormal)
}

func messageBox(text string) {
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(utf16(text))), uintptr(unsafe.Pointer(utf16(windowTitle))), mbOK|mbIconError)
}

func createWindow() (windows.HWND, error) {
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &instance); err != nil {
		return 0, err
	}
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	// go-winres names the icon group APP (deploy/desktop/windows/winres.json).
	icon, _, _ := procLoadImageW.Call(uintptr(instance), uintptr(unsafe.Pointer(utf16("APP"))), imageIcon, 0, 0, lrDefaultSize|lrShared)
	wc := wndClassEx{
		wndProc:    windows.NewCallback(wndProc),
		instance:   instance,
		icon:       windows.Handle(icon),
		iconSm:     windows.Handle(icon),
		cursor:     windows.Handle(cursor),
		background: windows.Handle(colorWindow + 1),
		className:  utf16(windowClass),
	}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return 0, fmt.Errorf("RegisterClassExW: %w", err)
	}
	x, y, w, h := initialBounds()
	hwnd, _, err := procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(utf16(windowClass))), uintptr(unsafe.Pointer(utf16(windowTitle))),
		wsOverlappedWindow, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, uintptr(instance), 0)
	if hwnd == 0 {
		return 0, fmt.Errorf("CreateWindowExW: %w", err)
	}
	_, _, _ = procShowWindow.Call(hwnd, swShowNormal)
	_, _, _ = procUpdateWindow.Call(hwnd)
	return windows.HWND(hwnd), nil
}

// initialBounds centres a 1280x800 (at 100% scale) window in the work area,
// shrunk to fit a smaller screen.
func initialBounds() (x, y, w, h int32) {
	scale := func(v int32) int32 { return v * int32(systemDPI()) / 96 }
	w, h = scale(windowWidth), scale(windowHeight)
	var area rect
	if r, _, _ := procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&area)), 0); r == 0 {
		return cwUseDefault, cwUseDefault, w, h
	}
	aw, ah := area.right-area.left, area.bottom-area.top
	w, h = min(w, aw), min(h, ah)
	return area.left + (aw-w)/2, area.top + (ah-h)/2, w, h
}

func systemDPI() uint32 {
	if procGetDpiForSystem.Find() != nil {
		return 96
	}
	dpi, _, _ := procGetDpiForSystem.Call()
	if dpi == 0 {
		return 96
	}
	return uint32(dpi)
}

func windowDPI(hwnd uintptr) int32 {
	if procGetDpiForWindow.Find() != nil {
		return 96
	}
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	if dpi == 0 {
		return 96
	}
	return int32(dpi)
}

func wndProc(hwnd, message, wParam, lParam uintptr) uintptr {
	switch message {
	case wmSize:
		if shell.ready {
			shell.chromium.Resize()
		}
		return 0
	case wmMove:
		if shell.ready {
			_ = shell.chromium.NotifyParentWindowPositionChanged()
		}
	case wmSetFocus:
		if shell.ready {
			shell.chromium.Focus()
		}
	case wmGetMinMaxInfo:
		info := (*minMaxInfo)(lParamPointer(&lParam))
		dpi := windowDPI(hwnd)
		info.minTrackSize = point{windowMinWidth * dpi / 96, windowMinHeight * dpi / 96}
		return 0
	case wmDPIChanged:
		r := (*rect)(lParamPointer(&lParam))
		_, _, _ = procSetWindowPos.Call(hwnd, 0, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), swpNoZOrder|swpNoActivate)
		return 0
	case wmClose:
		// Hidden first so the close feels instant while the server drains.
		_, _, _ = procShowWindow.Call(hwnd, swHide)
		if shell.chromium != nil {
			shell.chromium.ShuttingDown()
		}
		quitApp()
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmQueryEndSession:
		return 1
	case wmEndSession:
		// Windows may end the process as soon as this returns.
		if wParam != 0 {
			quitApp()
		}
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, message, wParam, lParam)
	return r
}

// focusRunningWindow brings the running copy forward (a second launch from
// the Start menu); the caller then exits.
func focusRunningWindow() bool {
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(utf16(windowClass))), 0)
	if hwnd == 0 {
		return false
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	}
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	return true
}

// lParamPointer reads a message's lParam as the pointer Windows put there.
func lParamPointer(lParam *uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(lParam))
}

func utf16(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		p, _ = windows.UTF16PtrFromString("")
	}
	return p
}
