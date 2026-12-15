//go:build windows

package main

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The WebView2 events and properties the shell needs, bound by hand.
// go-webview2's edge package does not expose them (or, for the settings'
// get_UserAgent, passes a null out-pointer), and its generated pkg/webview2
// cannot even be imported: its package init registers callbacks Go refuses
// ("argument size is larger than uintptr"). Slot numbers are the methods'
// positions in the WebView2.h vtables (IUnknown takes 0-2).
const (
	slotAddNavigationStarting = 7  // ICoreWebView2::add_NavigationStarting
	slotAddContentLoading     = 9  // ICoreWebView2::add_ContentLoading
	slotAddScriptOnDocument   = 27 // ICoreWebView2::AddScriptToExecuteOnDocumentCreated
	slotExecuteScript         = 29 // ICoreWebView2::ExecuteScript
	slotAddNewWindowRequested = 44 // ICoreWebView2::add_NewWindowRequested
	slotAddDownloadStarting   = 75 // ICoreWebView2_4::add_DownloadStarting

	slotNavStartingGetURI    = 3 // ICoreWebView2NavigationStartingEventArgs::get_Uri
	slotNavStartingPutCancel = 8 // ICoreWebView2NavigationStartingEventArgs::put_Cancel
	slotNavStartingGetID     = 9 // ICoreWebView2NavigationStartingEventArgs::get_NavigationId

	slotNavCompletedGetIsSuccess   = 3 // ICoreWebView2NavigationCompletedEventArgs::get_IsSuccess
	slotNavCompletedGetErrorStatus = 4 // ICoreWebView2NavigationCompletedEventArgs::get_WebErrorStatus
	slotNavCompletedGetID          = 5 // ICoreWebView2NavigationCompletedEventArgs::get_NavigationId
	slotNavCompletedGetHTTPStatus  = 6 // ICoreWebView2NavigationCompletedEventArgs2::get_HttpStatusCode

	slotNewWindowGetURI     = 3 // ICoreWebView2NewWindowRequestedEventArgs::get_Uri
	slotNewWindowPutHandled = 6 // ICoreWebView2NewWindowRequestedEventArgs::put_Handled

	slotContentLoadingGetIsErrorPage = 3 // ICoreWebView2ContentLoadingEventArgs::get_IsErrorPage

	slotDownloadGetOperation = 3 // ICoreWebView2DownloadStartingEventArgs::get_DownloadOperation
	slotDownloadPutCancel    = 5 // ICoreWebView2DownloadStartingEventArgs::put_Cancel
	slotDownloadOpGetURI     = 9 // ICoreWebView2DownloadOperation::get_Uri

	slotSettingsGetUserAgent = 21 // ICoreWebView2Settings2::get_UserAgent
	slotSettingsPutUserAgent = 22 // ICoreWebView2Settings2::put_UserAgent

	slotQueryInterface = 0
	slotRelease        = 2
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
	iidContentLoadingHandler     = windows.GUID{Data1: 0x364471e7, Data2: 0xf2be, Data3: 0x4910, Data4: [8]byte{0xbd, 0xba, 0xd7, 0x20, 0x77, 0xd5, 0x1c, 0x4b}}
	iidDownloadStartingHandler   = windows.GUID{Data1: 0xefedc989, Data2: 0xc396, Data3: 0x41ca, Data4: [8]byte{0x83, 0xf7, 0x07, 0xf8, 0x45, 0xa5, 0x57, 0x24}}
	iidAddScriptCompletedHandler = windows.GUID{Data1: 0xb99369f3, Data2: 0x9b11, Data3: 0x47b5, Data4: [8]byte{0xbc, 0x6f, 0x8e, 0x78, 0x95, 0xfc, 0xea, 0x17}}
	iidCoreWebView2_4            = windows.GUID{Data1: 0x20d02d59, Data2: 0x6df2, Data3: 0x42dc, Data4: [8]byte{0xbd, 0x06, 0xf9, 0x8a, 0x69, 0x4b, 0x13, 0x02}}
	iidNavCompletedArgs2         = windows.GUID{Data1: 0xfdf8b738, Data2: 0xee1e, Data3: 0x4db2, Data4: [8]byte{0xa3, 0x29, 0x8d, 0x7d, 0x7b, 0x74, 0xd7, 0x92}}
	iidSettings2                 = windows.GUID{Data1: 0xee9a0f68, Data2: 0xf46c, Data3: 0x4e32, Data4: [8]byte{0xac, 0x23, 0xef, 0x8c, 0xac, 0x22, 0x4d, 0x2a}}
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
func comGetURI(args uintptr, slot int) (string, error) {
	return comGetString(args, slot)
}

// comGetString reads a string property, which the callee allocates with
// CoTaskMemAlloc. The out-param is a pinned heap word, not a local, for the
// same reason as comHandler.token.
func comGetString(obj uintptr, slot int) (string, error) {
	p, err := comGetWord(obj, slot)
	if err != nil || p == 0 {
		return "", err
	}
	s := (*uint16)(wordPointer(p))
	defer windows.CoTaskMemFree(unsafe.Pointer(s))
	return windows.UTF16PtrToString(s), nil
}

// comGetWord reads a pointer-sized property (an interface pointer, which the
// caller must release, or a string the caller frees).
func comGetWord(obj uintptr, slot int) (uintptr, error) {
	p := new(uintptr)
	var pin runtime.Pinner
	pin.Pin(p)
	defer pin.Unpin()
	if hr, _, _ := syscall.SyscallN(comMethod(obj, slot), obj, uintptr(unsafe.Pointer(p))); int32(hr) < 0 {
		return 0, fmt.Errorf("get (slot %d): HRESULT %#x", slot, uint32(hr))
	}
	return *p, nil
}

// comGetInt32 reads a BOOL, an enum or an int property.
func comGetInt32(obj uintptr, slot int) (int32, error) {
	p := new(int32)
	var pin runtime.Pinner
	pin.Pin(p)
	defer pin.Unpin()
	if hr, _, _ := syscall.SyscallN(comMethod(obj, slot), obj, uintptr(unsafe.Pointer(p))); int32(hr) < 0 {
		return 0, fmt.Errorf("get (slot %d): HRESULT %#x", slot, uint32(hr))
	}
	return *p, nil
}

func comGetUint64(obj uintptr, slot int) (uint64, error) {
	p := new(uint64)
	var pin runtime.Pinner
	pin.Pin(p)
	defer pin.Unpin()
	if hr, _, _ := syscall.SyscallN(comMethod(obj, slot), obj, uintptr(unsafe.Pointer(p))); int32(hr) < 0 {
		return 0, fmt.Errorf("get (slot %d): HRESULT %#x", slot, uint32(hr))
	}
	return *p, nil
}

// comQueryInterface returns obj's iid interface, which the caller releases.
func comQueryInterface(obj uintptr, iid windows.GUID) (uintptr, error) {
	g := new(windows.GUID)
	*g = iid
	p := new(uintptr)
	var pin runtime.Pinner
	pin.Pin(g)
	pin.Pin(p)
	defer pin.Unpin()
	if hr, _, _ := syscall.SyscallN(comMethod(obj, slotQueryInterface), obj, uintptr(unsafe.Pointer(g)), uintptr(unsafe.Pointer(p))); int32(hr) < 0 || *p == 0 {
		return 0, fmt.Errorf("QueryInterface %v: HRESULT %#x", iid, uint32(hr))
	}
	return *p, nil
}

func comReleaseObject(obj uintptr) {
	_, _, _ = syscall.SyscallN(comMethod(obj, slotRelease), obj)
}

// comAddScript calls AddScriptToExecuteOnDocumentCreated with a completion
// handler, which WebView2 invokes on the UI thread once the script is
// registered for every later document.
func comAddScript(webview uintptr, script string, done *comHandler) error {
	s, err := windows.UTF16PtrFromString(script)
	if err != nil {
		return err
	}
	if hr, _, _ := syscall.SyscallN(comMethod(webview, slotAddScriptOnDocument), webview, uintptr(unsafe.Pointer(s)), uintptr(unsafe.Pointer(done))); int32(hr) < 0 {
		return fmt.Errorf("AddScriptToExecuteOnDocumentCreated: HRESULT %#x", uint32(hr))
	}
	return nil
}

func comPutString(obj uintptr, slot int, v string) error {
	s, err := windows.UTF16PtrFromString(v)
	if err != nil {
		return err
	}
	if hr, _, _ := syscall.SyscallN(comMethod(obj, slot), obj, uintptr(unsafe.Pointer(s))); int32(hr) < 0 {
		return fmt.Errorf("put (slot %d): HRESULT %#x", slot, uint32(hr))
	}
	return nil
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
