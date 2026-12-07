//go:build windows

package main

import (
	"fmt"
	"runtime"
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

const (
	hrOK          = 0
	hrNoInterface = 0x80004002
	hrPointer     = 0x80004003
)

var (
	iidIUnknown                  = windows.GUID{Data1: 0x00000000, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidNavigationStartingHandler = windows.GUID{Data1: 0x9adbe429, Data2: 0xf36d, Data3: 0x432b, Data4: [8]byte{0x9d, 0xdc, 0xf8, 0x88, 0x1f, 0xbd, 0x76, 0xe3}}
	iidNewWindowRequestedHandler = windows.GUID{Data1: 0xd4c185fe, Data2: 0xc81c, Data3: 0x4989, Data4: [8]byte{0x97, 0xaf, 0x2d, 0x3f, 0xa7, 0xab, 0x56, 0x51}}
)

// comHandler is a COM object with IUnknown plus Invoke(sender, args). It is
// never freed: the handlers live as long as the window, so AddRef and Release
// only report a constant count. token receives the event registration from
// add_*; it lives here, on the pinned heap object, because WebView2 calls
// AddRef (Go) during add_*, which may move the goroutine stack under a local.
type comHandler struct {
	vtbl  *comHandlerVtbl
	iid   windows.GUID
	token int64
}

type comHandlerVtbl struct {
	queryInterface, addRef, release, invoke uintptr
}

var (
	comAddRef  = windows.NewCallback(handlerAddRef)
	comRelease = windows.NewCallback(func(this uintptr) uintptr { return 1 })
	comQI      = windows.NewCallback(handlerQueryInterface)
	// keepHandlers and handlerPins keep the handler objects reachable and at a
	// fixed address for the life of the process: WebView2 holds raw pointers.
	keepHandlers []*comHandler
	handlerPins  runtime.Pinner
)

func handlerAddRef(this uintptr) uintptr { return 1 }

func handlerQueryInterface(this, riid, ppv uintptr) uintptr {
	if ppv == 0 {
		return hrPointer
	}
	out := (*uintptr)(wordPointer(ppv))
	h := (*comHandler)(wordPointer(this))
	iid := *(*windows.GUID)(wordPointer(riid))
	if iid != iidIUnknown && iid != h.iid {
		*out = 0
		return hrNoInterface
	}
	*out = this
	handlerAddRef(this)
	return hrOK
}

func newComHandler(iid windows.GUID, invoke func(sender, args uintptr) uintptr) *comHandler {
	h := &comHandler{iid: iid, vtbl: &comHandlerVtbl{
		queryInterface: comQI,
		addRef:         comAddRef,
		release:        comRelease,
		invoke:         windows.NewCallback(func(this, sender, args uintptr) uintptr { return invoke(sender, args) }),
	}}
	handlerPins.Pin(h)
	handlerPins.Pin(h.vtbl)
	keepHandlers = append(keepHandlers, h)
	return h
}

// comMethod returns the address of method slot of the COM object at obj.
// Callers pass it straight to syscall.SyscallN with any pointer conversions
// written in that argument list, the only place Go keeps their targets alive.
func comMethod(obj uintptr, slot int) uintptr {
	return readWord(readWord(obj) + uintptr(slot)*unsafe.Sizeof(uintptr(0)))
}

// readWord loads the pointer-sized word at addr, memory WebView2 owns.
func readWord(addr uintptr) uintptr {
	return *(*uintptr)(wordPointer(addr))
}

// wordPointer turns an address from a COM call into a pointer without the
// uintptr-to-Pointer conversion vet rejects; the memory is not Go's to move.
func wordPointer(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

func comAddHandler(webview uintptr, slot int, h *comHandler) error {
	hr, _, _ := syscall.SyscallN(comMethod(webview, slot), webview, uintptr(unsafe.Pointer(h)), uintptr(unsafe.Pointer(&h.token)))
	if int32(hr) < 0 {
		return fmt.Errorf("add event handler (slot %d): HRESULT %#x", slot, uint32(hr))
	}
	return nil
}

// comGetURI reads a get_Uri property: a CoTaskMem string the caller frees.
// The out-param is a pinned heap word, not a local, for the same reason as
// comHandler.token.
func comGetURI(args uintptr, slot int) (string, error) {
	p := new(uintptr)
	var pin runtime.Pinner
	pin.Pin(p)
	defer pin.Unpin()
	if hr, _, _ := syscall.SyscallN(comMethod(args, slot), args, uintptr(unsafe.Pointer(p))); int32(hr) < 0 {
		return "", fmt.Errorf("get_Uri (slot %d): HRESULT %#x", slot, uint32(hr))
	}
	if *p == 0 {
		return "", nil
	}
	s := (*uint16)(wordPointer(*p))
	defer windows.CoTaskMemFree(unsafe.Pointer(s))
	return windows.UTF16PtrToString(s), nil
}

func comPutBool(args uintptr, slot int, v bool) error {
	b := uintptr(0)
	if v {
		b = 1
	}
	if hr, _, _ := syscall.SyscallN(comMethod(args, slot), args, b); int32(hr) < 0 {
		return fmt.Errorf("put (slot %d): HRESULT %#x", slot, uint32(hr))
	}
	return nil
}
