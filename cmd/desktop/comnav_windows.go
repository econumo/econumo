//go:build windows

package main

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The two WebView2 events the shell needs (NavigationStarting and
// NewWindowRequested), bound by hand. go-webview2's edge package does not
// expose them, and its generated pkg/webview2 cannot even be imported: its
// package init registers callbacks Go refuses ("argument size is larger than
// uintptr"). Slot numbers are the methods' positions in the WebView2 IDL
// vtables (IUnknown takes 0-2).
const (
	slotAddNavigationStarting = 7  // ICoreWebView2::add_NavigationStarting
	slotAddNewWindowRequested = 44 // ICoreWebView2::add_NewWindowRequested

	slotNavStartingGetURI    = 3 // ICoreWebView2NavigationStartingEventArgs::get_Uri
	slotNavStartingPutCancel = 8 // ICoreWebView2NavigationStartingEventArgs::put_Cancel

	slotNewWindowGetURI     = 3 // ICoreWebView2NewWindowRequestedEventArgs::get_Uri
	slotNewWindowPutHandled = 6 // ICoreWebView2NewWindowRequestedEventArgs::put_Handled
)

// comHandler is a COM object with IUnknown plus Invoke(sender, args). It is
// never freed: the handlers live as long as the window, so AddRef and Release
// only report a constant count.
type comHandler struct {
	vtbl *comHandlerVtbl
}

type comHandlerVtbl struct {
	queryInterface, addRef, release, invoke uintptr
}

var (
	comAddRef  = windows.NewCallback(func(this uintptr) uintptr { return 1 })
	comRelease = windows.NewCallback(func(this uintptr) uintptr { return 1 })
	comQI      = windows.NewCallback(func(this, iid, out uintptr) uintptr {
		// E_NOINTERFACE: WebView2 only ever calls Invoke on an event handler.
		return 0x80004002
	})
	// keepHandlers pins the handler objects for the life of the process.
	keepHandlers []*comHandler
)

func newComHandler(invoke func(sender, args uintptr) uintptr) *comHandler {
	h := &comHandler{vtbl: &comHandlerVtbl{
		queryInterface: comQI,
		addRef:         comAddRef,
		release:        comRelease,
		invoke:         windows.NewCallback(func(this, sender, args uintptr) uintptr { return invoke(sender, args) }),
	}}
	keepHandlers = append(keepHandlers, h)
	return h
}

// comCall calls method slot of the COM object at obj.
func comCall(obj uintptr, slot int, args ...uintptr) uintptr {
	vtbl := readWord(obj)
	fn := readWord(vtbl + uintptr(slot)*unsafe.Sizeof(uintptr(0)))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}

// readWord loads the pointer-sized word at addr, memory WebView2 owns.
func readWord(addr uintptr) uintptr {
	return *(*uintptr)(*(*unsafe.Pointer)(unsafe.Pointer(&addr)))
}

func comAddHandler(webview uintptr, slot int, h *comHandler) error {
	var token int64
	if hr := comCall(webview, slot, uintptr(unsafe.Pointer(h)), uintptr(unsafe.Pointer(&token))); int32(hr) < 0 {
		return fmt.Errorf("add event handler (slot %d): HRESULT %#x", slot, uint32(hr))
	}
	return nil
}

// comGetURI reads a get_Uri property: a CoTaskMem string the caller frees.
func comGetURI(args uintptr, slot int) (string, error) {
	var p *uint16
	if hr := comCall(args, slot, uintptr(unsafe.Pointer(&p))); int32(hr) < 0 {
		return "", fmt.Errorf("get_Uri: HRESULT %#x", uint32(hr))
	}
	if p == nil {
		return "", nil
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(p))
	return windows.UTF16PtrToString(p), nil
}

func comPutBool(args uintptr, slot int, v bool) {
	b := uintptr(0)
	if v {
		b = 1
	}
	comCall(args, slot, b)
}
