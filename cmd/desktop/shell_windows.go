//go:build windows

package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/econumo/econumo/internal/version"
	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

const (
	windowTitle     = "Econumo"
	windowWidth     = 1280
	windowHeight    = 800
	windowMinWidth  = 400
	windowMinHeight = 500
	webView2URL     = "https://developer.microsoft.com/microsoft-edge/webview2/"

	windowFailedText = "Econumo could not open its window and will close.\n\n"
	runtimeOldText   = "Econumo needs a newer Microsoft Edge WebView2 Runtime than the one on this PC.\n\nThe download page opens now. Update the runtime, then start Econumo again."

	switchLocationText = "Switch Location\u2026"
	idSwitchLocation   = 1001
)

// errRuntimeTooOld is a WebView2 runtime without an interface the shell needs
// (ICoreWebView2_4 for downloads, ICoreWebView2Settings2 for the user agent).
var errRuntimeTooOld = errors.New("the WebView2 runtime is too old")

// messageGuardScript runs before any page script in every document. The
// library decodes each web message as a string and exits the process when that
// fails, so only strings may reach it; the wrappers are fixed in place where
// the page could otherwise restore the originals.
const messageGuardScript = `(() => {
  const w = window.chrome && window.chrome.webview;
  if (!w || typeof w.postMessage !== "function") return;
  const post = w.postMessage.bind(w);
  const send = function (m) { if (typeof m === "string") post(m); };
  const none = function () {};
  for (const o of [w, Object.getPrototypeOf(w)]) {
    if (!o) continue;
    for (const [k, v] of [["postMessage", send], ["postMessageWithAdditionalObjects", none]]) {
      try { Object.defineProperty(o, k, { value: v, writable: false, configurable: false }); } catch (e) {}
    }
  }
})();`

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
	wmCommand         = 0x0111
	// wmShellWork wakes the UI thread to run what other goroutines queued.
	wmShellWork = 0x8000 + 1 // WM_APP + 1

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
	mfString           = 0x00000000
	mfPopup            = 0x00000010
	seeMaskNoAsync     = 0x00000100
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
	procFindWindowExW                 = user32.NewProc("FindWindowExW")
	procIsWindowVisible               = user32.NewProc("IsWindowVisible")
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
	procCreateMenu                    = user32.NewProc("CreateMenu")
	procCreatePopupMenu               = user32.NewProc("CreatePopupMenu")
	procAppendMenuW                   = user32.NewProc("AppendMenuW")
	procSetWindowTextW                = user32.NewProc("SetWindowTextW")
	procShellExecuteExW               = shell32.NewProc("ShellExecuteExW")
)

// shellExecuteInfo is SHELLEXECUTEINFOW.
type shellExecuteInfo struct {
	size          uint32
	mask          uint32
	hwnd          uintptr
	verb          *uint16
	file          *uint16
	parameters    *uint16
	directory     *uint16
	show          int32
	instApp       uintptr
	idList        uintptr
	class         *uint16
	keyClass      uintptr
	hotKey        uint32
	iconOrMonitor uintptr
	process       uintptr
}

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
	hwnd      atomic.Uintptr
	chromium  *edge.Chromium
	ready     bool
	opts      windowOptions
	onQuit    func()
	quitOnce  sync.Once
	stopEarly atomic.Bool
	// embedding is true while edge.Embed pumps its own message loop: a WM_QUIT
	// then would end that loop before the controller exists and edge would
	// dereference a nil webview, so a close is only recorded in closeRequested.
	embedding      atomic.Bool
	closeRequested atomic.Bool
	fatalStarted   atomic.Bool
	// navigated flips on the first app page; about:blank is only allowed before it.
	navigated atomic.Bool

	workMu sync.Mutex
	work   []func()

	// The rest is owned by the UI thread.
	core uintptr
	// started is set once the first page is requested; queued work waits for
	// it, and closing drops it, since edge exits the process on a failed call.
	started, closing bool
	// gen is the generation of the document on screen (see OnNavigationStarted).
	gen uint64
	// The latest allowed main-frame navigation still loading, for OnLoadFailed.
	pending    bool
	latestNav  uint64
	latestURI  string
	errorPage  bool
	downloaded bool
}

func runWindow(opts windowOptions) error {
	shell.opts = opts
	shell.onQuit = opts.OnQuit

	// A manifest normally declares this; the call covers a build without one.
	_, _, _ = procSetProcessDpiAwarenessContext.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)

	if v, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString(""); err != nil || v == "" {
		messageBox("Econumo needs the Microsoft Edge WebView2 Runtime, which is not installed on this PC.\n\nThe download page opens now. Install the runtime, then start Econumo again.")
		openExternally(webView2URL)
		return fmt.Errorf("webview2 runtime not found: %v", err)
	}

	dir, err := dataDir()
	if err != nil {
		return windowFailed(err)
	}
	shell.embedding.Store(true)
	hwnd, err := createWindow(opts.Title)
	if err != nil {
		return windowFailed(err)
	}
	shell.hwnd.Store(uintptr(hwnd))
	if shell.stopEarly.Load() {
		_, _, _ = procPostMessageW.Call(uintptr(hwnd), wmClose, 0, 0)
	}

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
	c.SetErrorCallback(fatal)
	c.MessageCallback = webMessage
	c.NavigationCompletedCallback = navigationCompleted
	shell.chromium = c
	embedded := c.Embed(uintptr(hwnd))
	shell.embedding.Store(false)
	closed := shell.closeRequested.Load()
	if !embedded && !closed {
		fatal(errors.New("webview2 could not be embedded"))
	}
	shell.ready = !closed
	err = startPage(func() bool { return closed },
		func() error { return guardNavigation(c) },
		func() error { return applySettings(c) },
		func() error { return beginPage(c) })
	if errors.Is(err, errRuntimeTooOld) {
		shell.closing = true
		_, _, _ = procShowWindow.Call(uintptr(hwnd), swHide)
		quitApp()
		messageBox(runtimeOldText)
		openExternally(webView2URL)
		_, _, _ = procDestroyWindow.Call(uintptr(hwnd))
		return err
	}
	if err != nil {
		fatal(err)
	}
	if closed {
		quitApp()
		_, _, _ = procDestroyWindow.Call(uintptr(hwnd))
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
// signal); the window thread does the actual close. stopEarly is stored
// before the HWND is read and runWindow checks it after storing the HWND, so
// a call racing window creation is seen by one side or both (a second
// WM_CLOSE is harmless).
func stopWindow() {
	shell.stopEarly.Store(true)
	if hwnd := shell.hwnd.Load(); hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
	}
}

func quitApp() {
	shell.quitOnce.Do(func() {
		if shell.onQuit != nil {
			shell.onQuit()
		}
	})
}

// fatal is the one exit for a window that cannot be shown or can no longer
// enforce its link rules, and the edge error callback (edge would otherwise
// hang on a failed environment or os.Exit without stopping the server). The
// guard is an atomic flag, not a sync.Once: MessageBoxW pumps messages, and a
// WebView2 callback calling fatal again from there would deadlock on a Once.
func fatal(err error) {
	if !shell.fatalStarted.CompareAndSwap(false, true) {
		return
	}
	slog.Error("window failed", "err", err)
	quitApp()
	if hwnd := shell.hwnd.Load(); hwnd != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swHide)
	}
	messageBox(windowFailedText + err.Error())
	os.Exit(1)
}

// windowFailed tells the user about a window that could not be created and
// returns the error for runApp to log and exit 1; unlike fatal it leaves the
// exit to runApp. The server stops before the box, as in fatal.
func windowFailed(err error) error {
	quitApp()
	messageBox(windowFailedText + err.Error())
	return err
}

// guardNavigation registers the link rules. The page is never loaded without
// both handlers in place.
func guardNavigation(c *edge.Chromium) error {
	ctl := c.GetController()
	if ctl == nil {
		return errors.New("webview2 controller missing")
	}
	wv, err := ctl.GetCoreWebView2()
	if err != nil {
		return err
	}
	if wv == nil {
		return errors.New("webview2 core missing")
	}
	core := uintptr(unsafe.Pointer(wv))
	shell.core = core
	if err := comAddHandler(core, slotAddNavigationStarting, newComHandler(iidNavigationStartingHandler, navigationStarting)); err != nil {
		return err
	}
	if err := comAddHandler(core, slotAddNewWindowRequested, newComHandler(iidNewWindowRequestedHandler, newWindowRequested)); err != nil {
		return err
	}
	if err := comAddHandler(core, slotAddContentLoading, newComHandler(iidContentLoadingHandler, contentLoading)); err != nil {
		return err
	}
	core4, err := comQueryInterface(core, iidCoreWebView2_4)
	if err != nil {
		return fmt.Errorf("%w: %v", errRuntimeTooOld, err)
	}
	defer comReleaseObject(core4)
	if err := comAddHandler(core4, slotAddDownloadStarting, newComHandler(iidDownloadStartingHandler, downloadStarting)); err != nil {
		return err
	}
	return nil
}

// applyUserAgent appends the desktop marker to the runtime's own user agent.
func applyUserAgent(c *edge.Chromium, suffix string) error {
	settings, err := c.GetSettings()
	if err != nil {
		return err
	}
	s2, err := comQueryInterface(uintptr(unsafe.Pointer(settings)), iidSettings2)
	if err != nil {
		return fmt.Errorf("%w: %v", errRuntimeTooOld, err)
	}
	defer comReleaseObject(s2)
	ua, err := comGetString(s2, slotSettingsGetUserAgent)
	if err != nil {
		return err
	}
	return comPutString(s2, slotSettingsPutUserAgent, ua+" "+suffix)
}

// beginPage registers the message guard and, once WebView2 confirms it is in
// place for every later document, requests the first page. It returns at once:
// the confirmation arrives through the message loop.
func beginPage(c *edge.Chromium) error {
	done := newComHandler(iidAddScriptCompletedHandler, func(hr, _ uintptr) uintptr {
		if int32(hr) < 0 {
			fatal(fmt.Errorf("register the message guard: HRESULT %#x", uint32(hr)))
			return 0
		}
		if shell.closing || shell.started {
			return 0
		}
		applyOptionalSettings(c)
		c.Resize()
		// Switch Location… chosen while WebView2 was starting has moved the
		// pin: the start URL would be refused and handed to the system browser
		// (with the desktop key in its fragment), and the switch's own
		// navigation is already queued for drainWork.
		if shell.opts.KeepsInWindow(shell.opts.URL, true) {
			c.Navigate(shell.opts.URL)
		}
		c.Focus()
		shell.started = true
		drainWork()
		return 0
	})
	return comAddScript(shell.core, messageGuardScript, done)
}

// applySettings is what the page needs before it loads: DevTools only in
// inspectable builds, the runtime's error page (a failed navigation is told
// from a download by the error page it commits) and the desktop marker.
func applySettings(c *edge.Chromium) error {
	settings, err := c.GetSettings()
	if err != nil {
		return err
	}
	if err := settings.PutAreDevToolsEnabled(webViewInspectable); err != nil {
		return fmt.Errorf("set DevTools: %w", err)
	}
	if err := settings.PutIsBuiltInErrorPageEnabled(true); err != nil {
		return fmt.Errorf("turn on the error page: %w", err)
	}
	if err := applyUserAgent(c, shell.opts.UserAgentSuffix); err != nil {
		return fmt.Errorf("set the user agent: %w", err)
	}
	return nil
}

func applyOptionalSettings(c *edge.Chromium) {
	if settings, err := c.GetSettings(); err != nil {
		slog.Warn("webview2 settings unavailable", "err", err)
	} else if err := settings.PutIsStatusBarEnabled(false); err != nil {
		slog.Warn("webview2 status bar setting failed", "err", err)
	}
	// edge turns detection off for its raw-pixel bounds; with it on, the page
	// re-rasterizes when the window moves to a monitor with another scale.
	if ctl := c.GetController(); ctl != nil {
		if ctl3 := ctl.GetICoreWebView2Controller3(); ctl3 != nil {
			if err := ctl3.PutShouldDetectMonitorScaleChanges(true); err != nil {
				slog.Warn("webview2 monitor scale setting failed", "err", err)
			}
		}
	}
}

// navigationStarting records only the navigations it allows, so a cancelled
// one never becomes the latest. A redirect starts again with the same id.
func navigationStarting(_, args uintptr) uintptr {
	uri, err := comGetURI(args, slotNavStartingGetURI)
	if err == nil && shell.opts.KeepsInWindow(uri, !shell.navigated.Load()) {
		if uri != "about:blank" {
			shell.navigated.Store(true)
		}
		if id, err := comGetUint64(args, slotNavStartingGetID); err == nil {
			if !shell.pending || id != shell.latestNav {
				shell.errorPage, shell.downloaded = false, false
			}
			shell.pending, shell.latestNav, shell.latestURI = true, id, uri
		}
		return 0
	}
	if err := comPutBool(args, slotNavStartingPutCancel, true); err != nil {
		fatal(fmt.Errorf("cancel navigation: %w", err))
		return 0
	}
	if !isLoopbackURL(uri) {
		go openExternally(uri)
	}
	return 0
}

// contentLoading fires once a main-frame navigation commits: the new document
// replaces the old one. A 204, a download or a cancelled navigation never gets
// here, so a reply meant for the page on screen is not dropped. A failed
// navigation commits the runtime's error page, which is how a load failure is
// told from a download.
func contentLoading(_, args uintptr) uintptr {
	shell.gen = shell.opts.OnNavigationStarted()
	if isError, err := comGetInt32(args, slotContentLoadingGetIsErrorPage); err == nil && isError != 0 && shell.pending {
		shell.errorPage = true
	}
	return 0
}

func navigationCompleted(_ *edge.ICoreWebView2, a *edge.ICoreWebView2NavigationCompletedEventArgs) {
	args := uintptr(unsafe.Pointer(a))
	id, err := comGetUint64(args, slotNavCompletedGetID)
	if err != nil || !shell.pending || id != shell.latestNav {
		return
	}
	shell.pending = false
	success, _ := comGetInt32(args, slotNavCompletedGetIsSuccess)
	status, _ := comGetInt32(args, slotNavCompletedGetErrorStatus)
	var httpStatus int32
	if a2, err := comQueryInterface(args, iidNavCompletedArgs2); err == nil {
		httpStatus, _ = comGetInt32(a2, slotNavCompletedGetHTTPStatus)
		comReleaseObject(a2)
	}
	if success != 0 && httpStatus < 400 {
		return
	}
	failed := navigationFailed(success != 0, status, httpStatus, shell.errorPage, shell.downloaded)
	slog.Info("main-frame navigation ended without a page", "navigation_id", id, "web_error_status", status,
		"http_status", httpStatus, "error_page", shell.errorPage, "downloaded", shell.downloaded, "load_failed", failed)
	if failed {
		shell.opts.OnLoadFailed(shell.latestURI)
	}
}

// downloadStarting saves only what AllowsDownload accepts; the operation's URI
// is the final one, after redirects.
func downloadStarting(_, args uintptr) uintptr {
	var uri string
	op, err := comGetWord(args, slotDownloadGetOperation)
	if err == nil && op != 0 {
		uri, err = comGetURI(op, slotDownloadOpGetURI)
		comReleaseObject(op)
	}
	if err == nil && shell.pending && uri == shell.latestURI {
		shell.downloaded = true
	}
	if err == nil && op != 0 && shell.opts.AllowsDownload(uri) {
		return 0
	}
	if err := comPutBool(args, slotDownloadPutCancel, true); err != nil {
		fatal(fmt.Errorf("cancel download: %w", err))
	}
	return 0
}

// webMessage receives top-level messages only: go-webview2 subscribes to the
// core WebMessageReceived event, which child frames do not raise.
func webMessage(message string, _ *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
	source, err := args.GetSource()
	if err != nil {
		return
	}
	if origin, ok := originOf(source); ok {
		shell.opts.OnMessage(origin, message)
	}
}

// newWindowRequested sends every new tab (target=_blank, window.open) to the
// default browser, as the macOS shell does, even one pointing at the app.
func newWindowRequested(_, args uintptr) uintptr {
	uri, err := comGetURI(args, slotNewWindowGetURI)
	if err := comPutBool(args, slotNewWindowPutHandled, true); err != nil {
		fatal(fmt.Errorf("handle new window: %w", err))
		return 0
	}
	if err == nil {
		go openExternally(uri)
	}
	return 0
}

// openExternally reports whether the shell opened the URL. It may be called
// from any goroutine, the controller's worker included, and never touches the
// UI thread, so a quit that waits for the worker cannot deadlock on it.
func openExternally(raw string) bool {
	if !isWebURL(raw) {
		return false
	}
	done := make(chan bool, 1)
	go func() { done <- shellOpen(raw) }()
	return <-done
}

// shellOpen runs on an OS thread of its own with COM initialised, as
// ShellExecuteEx requires. That thread has no message loop and goes back to
// the scheduler right after, hence SEE_MASK_NOASYNC.
func shellOpen(raw string) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err == nil || err == syscall.Errno(1) { // S_FALSE
		defer windows.CoUninitialize()
	}
	info := shellExecuteInfo{mask: seeMaskNoAsync, verb: utf16("open"), file: utf16(raw), show: swShowNormal}
	info.size = uint32(unsafe.Sizeof(info))
	r, _, _ := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info)))
	return r != 0 && info.instApp > 32
}

// The controller's window calls run on the UI thread, in order; they may be
// called from any goroutine and never wait.
func navigateWindow(url string) {
	postWork(func() { shell.chromium.Navigate(url) })
}

func evalInWindow(js string, generation uint64) {
	postWork(func() {
		if generation == shell.gen {
			executeScript(js)
		}
	})
}

func bringWindowToFront() {
	postWork(func() {
		hwnd := shell.hwnd.Load()
		if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
			_, _, _ = procShowWindow.Call(hwnd, swRestore)
		}
		_, _, _ = procSetForegroundWindow.Call(hwnd)
	})
}

func setWindowTitle(title string) {
	postWork(func() {
		_, _, _ = procSetWindowTextW.Call(shell.hwnd.Load(), uintptr(unsafe.Pointer(utf16(title))))
	})
}

// postWork queues f for the UI thread. Work queued before the window exists
// waits for the first page.
func postWork(f func()) {
	shell.workMu.Lock()
	shell.work = append(shell.work, f)
	shell.workMu.Unlock()
	if hwnd := shell.hwnd.Load(); hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmShellWork, 0, 0)
	}
}

func drainWork() {
	for shell.started && !shell.closing && !shell.fatalStarted.Load() {
		shell.workMu.Lock()
		work := shell.work
		shell.work = nil
		shell.workMu.Unlock()
		if len(work) == 0 {
			return
		}
		for _, f := range work {
			if shell.closing {
				return
			}
			f()
		}
	}
}

// executeScript runs js in the main frame. Unlike edge's Eval, a refusal is
// logged rather than ending the process: a lost reply only fails one request.
func executeScript(js string) {
	s, err := windows.UTF16PtrFromString(js)
	if err != nil || shell.core == 0 {
		return
	}
	if hr, _, _ := syscall.SyscallN(comMethod(shell.core, slotExecuteScript), shell.core, uintptr(unsafe.Pointer(s)), 0); int32(hr) < 0 {
		slog.Warn("webview2 script refused", "hresult", fmt.Sprintf("%#x", uint32(hr)))
	}
}

func messageBox(text string) {
	_, _, _ = procMessageBoxW.Call(0, uintptr(unsafe.Pointer(utf16(text))), uintptr(unsafe.Pointer(utf16(windowTitle))), mbOK|mbIconError)
}

func createWindow(title string) (windows.HWND, error) {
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
		className:  utf16(windowClassFor(version.DesktopChannel())),
	}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return 0, fmt.Errorf("RegisterClassExW: %w", err)
	}
	x, y, w, h := initialBounds()
	hwnd, _, err := procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(utf16(windowClassFor(version.DesktopChannel())))), uintptr(unsafe.Pointer(utf16(title))),
		wsOverlappedWindow, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, createMenu(), uintptr(instance), 0)
	if hwnd == 0 {
		return 0, fmt.Errorf("CreateWindowExW: %w", err)
	}
	_, _, _ = procShowWindow.Call(hwnd, swShowNormal)
	_, _, _ = procUpdateWindow.Call(hwnd)
	return windows.HWND(hwnd), nil
}

// createMenu builds File > Switch Location…; 0 (no menu) if Windows refuses.
func createMenu() uintptr {
	bar, _, _ := procCreateMenu.Call()
	file, _, _ := procCreatePopupMenu.Call()
	if bar == 0 || file == 0 {
		return 0
	}
	_, _, _ = procAppendMenuW.Call(file, mfString, idSwitchLocation, uintptr(unsafe.Pointer(utf16(switchLocationText))))
	_, _, _ = procAppendMenuW.Call(bar, mfPopup, file, uintptr(unsafe.Pointer(utf16("&File"))))
	return bar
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
	case wmShellWork:
		drainWork()
		return 0
	case wmCommand:
		if wParam&0xffff == idSwitchLocation {
			shell.opts.OnSwitch()
			return 0
		}
	case wmClose:
		// Hidden first so the close feels instant while the server drains.
		_, _, _ = procShowWindow.Call(hwnd, swHide)
		if !closeAction(shell.embedding.Load()) {
			shell.closeRequested.Store(true)
			return 0
		}
		shell.closing = true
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

// secondLaunch handles a launch (from the Start menu) while another copy
// holds the lock: see waitForRunningCopy. Windows may refuse the foreground.
func secondLaunch(dir string) (func(), error) {
	var hwnd uintptr
	return waitForRunningCopy(
		func() bool { hwnd = visibleAppWindow(windowClassFor(version.DesktopChannel())); return hwnd != 0 },
		func() {
			if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
				_, _, _ = procShowWindow.Call(hwnd, swRestore)
			}
			_, _, _ = procSetForegroundWindow.Call(hwnd)
		},
		func() (func(), error) { return acquireLockWithin(dir, 0) },
		time.Now, time.Sleep, secondLaunchWait, secondLaunchEvery)
}

// visibleAppWindow skips the hidden window of a copy that is quitting, which
// may come before a running copy's in the window list.
func visibleAppWindow(class string) uintptr {
	var hwnd uintptr
	for {
		hwnd, _, _ = procFindWindowExW.Call(0, hwnd, uintptr(unsafe.Pointer(utf16(class))), 0)
		if hwnd == 0 {
			return 0
		}
		if visible, _, _ := procIsWindowVisible.Call(hwnd); visible != 0 {
			return hwnd
		}
	}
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
