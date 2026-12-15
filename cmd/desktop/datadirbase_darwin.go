//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework Foundation
#include <stdlib.h>

char *econumo_app_support_dir(void);
*/
import "C"

import (
	"errors"
	"unsafe"
)

// dataDirBase asks Foundation instead of reading $HOME: under the App Sandbox
// the window sees the container, and a CLI or relay started with no HOME must
// land on the same folder.
func dataDirBase() (string, error) {
	p := C.econumo_app_support_dir()
	if p == nil {
		return "", errors.New("application support directory is not available")
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p), nil
}
