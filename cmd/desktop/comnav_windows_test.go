//go:build windows

package main

import (
	"runtime"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

const hrFail = 0x80004005

var procCoTaskMemAlloc = windows.NewLazySystemDLL("ole32.dll").NewProc("CoTaskMemAlloc")

// fakeCOM is a COM object whose methods are Go callbacks: its first word
// points at the vtable, as a real object's does.
type fakeCOM struct {
	vtbl *[80]uintptr
}

// newFakeCOM pins the object and its vtable for the test: the code under test
// sees them only as addresses, and the callbacks write through out-params
// while Go is re-entered.
func newFakeCOM(t *testing.T, slots map[int]uintptr) uintptr {
	t.Helper()
	f := &fakeCOM{vtbl: new([80]uintptr)}
	for slot, fn := range slots {
		f.vtbl[slot] = fn
	}
	var pin runtime.Pinner
	pin.Pin(f)
	pin.Pin(f.vtbl)
	t.Cleanup(pin.Unpin)
	return uintptr(unsafe.Pointer(f))
}

const fakeURI = "http://127.0.0.1:1/x"

var (
	getURIOK = windows.NewCallback(func(this, out uintptr) uintptr {
		s, _ := windows.UTF16FromString(fakeURI)
		mem, _, _ := procCoTaskMemAlloc.Call(uintptr(len(s) * 2))
		if mem == 0 {
			return hrFail
		}
		copy(unsafe.Slice((*uint16)(wordPointer(mem)), len(s)), s)
		*(*uintptr)(wordPointer(out)) = mem
		return hrOK
	})
	getURIFail = windows.NewCallback(func(this, out uintptr) uintptr { return hrFail })
	addOK      = windows.NewCallback(func(this, handler, token uintptr) uintptr {
		*(*int64)(wordPointer(token)) = 42
		return hrOK
	})
	addFail = windows.NewCallback(func(this, handler, token uintptr) uintptr { return hrFail })
)

func TestComHandler_QueryInterface(t *testing.T) {
	h := newComHandler(iidNavigationStartingHandler, func(sender, args uintptr) uintptr { return 0 })
	this := uintptr(unsafe.Pointer(h))
	other := &windows.GUID{Data1: 0x12345678, Data2: 0x9abc, Data3: 0xdef0, Data4: [8]byte{1, 2, 3, 4, 5, 6, 7, 8}}
	unknown, own := new(windows.GUID), new(windows.GUID)
	*unknown, *own = iidIUnknown, iidNavigationStartingHandler
	out := new(uintptr)
	var pin runtime.Pinner
	pin.Pin(other)
	pin.Pin(unknown)
	pin.Pin(own)
	pin.Pin(out)
	defer pin.Unpin()

	cases := []struct {
		name    string
		iid     *windows.GUID
		wantHR  uint32
		wantOut uintptr
	}{
		{"IUnknown", unknown, hrOK, this},
		{"own IID", own, hrOK, this},
		{"other IID", other, hrNoInterface, 0},
	}
	for _, tc := range cases {
		*out = 0xdead
		hr, _, _ := syscall.SyscallN(h.vtbl.queryInterface, this, uintptr(unsafe.Pointer(tc.iid)), uintptr(unsafe.Pointer(out)))
		if uint32(hr) != tc.wantHR || *out != tc.wantOut {
			t.Errorf("%s: HRESULT %#x, *ppv %#x; want %#x, %#x", tc.name, uint32(hr), *out, tc.wantHR, tc.wantOut)
		}
	}
	if hr, _, _ := syscall.SyscallN(h.vtbl.queryInterface, this, uintptr(unsafe.Pointer(unknown)), 0); uint32(hr) != hrPointer {
		t.Errorf("null ppv: HRESULT %#x, want %#x", uint32(hr), uint32(hrPointer))
	}
}

func TestComGetURI_ReadsTheString(t *testing.T) {
	ok := newFakeCOM(t, map[int]uintptr{slotNavStartingGetURI: getURIOK})
	got, err := comGetURI(ok, slotNavStartingGetURI)
	if err != nil || got != fakeURI {
		t.Fatalf("comGetURI = %q, %v; want %q", got, err, fakeURI)
	}

	failing := newFakeCOM(t, map[int]uintptr{slotNavStartingGetURI: getURIFail})
	if _, err := comGetURI(failing, slotNavStartingGetURI); err == nil {
		t.Fatal("a failed get_Uri was not reported")
	}
}

func TestComAddHandler_ReportsFailure(t *testing.T) {
	h := newComHandler(iidNewWindowRequestedHandler, func(sender, args uintptr) uintptr { return 0 })

	ok := newFakeCOM(t, map[int]uintptr{3: addOK})
	if err := comAddHandler(ok, 3, h); err != nil {
		t.Fatalf("a successful add reported %v", err)
	}
	if h.token != 42 {
		t.Fatalf("token = %d, want the one the add wrote", h.token)
	}

	failing := newFakeCOM(t, map[int]uintptr{3: addFail})
	if err := comAddHandler(failing, 3, h); err == nil {
		t.Fatal("a failed add was not reported")
	}
}

var (
	getInt32OK  = windows.NewCallback(func(this, out uintptr) uintptr { *(*int32)(wordPointer(out)) = -7; return hrOK })
	getUint64OK = windows.NewCallback(func(this, out uintptr) uintptr {
		*(*uint64)(wordPointer(out)) = 1<<40 + 3
		return hrOK
	})
	getFail = windows.NewCallback(func(this, out uintptr) uintptr { return hrFail })
	// queryOnly answers QueryInterface for iidCoreWebView2_4 only, with itself.
	queryOnly = windows.NewCallback(func(this, riid, ppv uintptr) uintptr {
		if *(*windows.GUID)(wordPointer(riid)) != iidCoreWebView2_4 {
			*(*uintptr)(wordPointer(ppv)) = 0
			return hrNoInterface
		}
		*(*uintptr)(wordPointer(ppv)) = this
		return hrOK
	})
	addedScript string
	addScript   = windows.NewCallback(func(this, script, handler uintptr) uintptr {
		addedScript = windows.UTF16PtrToString((*uint16)(wordPointer(script)))
		return hrOK
	})
)

func TestComGetters_ReadValuesAndReportFailures(t *testing.T) {
	obj := newFakeCOM(t, map[int]uintptr{3: getInt32OK, 4: getUint64OK, 5: getFail})
	if v, err := comGetInt32(obj, 3); err != nil || v != -7 {
		t.Fatalf("comGetInt32 = %d, %v", v, err)
	}
	if v, err := comGetUint64(obj, 4); err != nil || v != 1<<40+3 {
		t.Fatalf("comGetUint64 = %d, %v", v, err)
	}
	if _, err := comGetInt32(obj, 5); err == nil {
		t.Fatal("a failed int getter was not reported")
	}
	if _, err := comGetUint64(obj, 5); err == nil {
		t.Fatal("a failed uint64 getter was not reported")
	}
	if _, err := comGetString(obj, 5); err == nil {
		t.Fatal("a failed string getter was not reported")
	}
}

func TestComQueryInterface(t *testing.T) {
	obj := newFakeCOM(t, map[int]uintptr{slotQueryInterface: queryOnly})
	if got, err := comQueryInterface(obj, iidCoreWebView2_4); err != nil || got != obj {
		t.Fatalf("comQueryInterface = %#x, %v; want %#x", got, err, obj)
	}
	if _, err := comQueryInterface(obj, iidNavCompletedArgs2); err == nil {
		t.Fatal("a missing interface was not reported")
	}
}

func TestComAddScript_PassesTheScript(t *testing.T) {
	obj := newFakeCOM(t, map[int]uintptr{slotAddScriptOnDocument: addScript})
	h := newComHandler(iidAddScriptCompletedHandler, func(hr, id uintptr) uintptr { return 0 })
	if err := comAddScript(obj, messageGuardScript, h); err != nil {
		t.Fatal(err)
	}
	if addedScript != messageGuardScript {
		t.Fatalf("registered %q", addedScript)
	}
}
