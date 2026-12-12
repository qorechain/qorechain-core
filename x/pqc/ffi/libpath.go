package ffi

/*
#cgo linux CFLAGS: -D_GNU_SOURCE
#cgo linux LDFLAGS: -ldl
#include <dlfcn.h>
#include "bridge.h"

// qore_pqc_loaded_path names the file the dynamic loader actually mapped for
// libqorepqc, found from the address of one of its exported functions.
static const char* qore_pqc_loaded_path(void) {
	Dl_info info;
	if (dladdr((void*)&qore_pqc_verify, &info) != 0 && info.dli_fname != NULL) {
		return info.dli_fname;
	}
	return "";
}
*/
import "C"

// LibraryPath returns the path of the libqorepqc the process loaded, or "" if
// the loader cannot tell. It is what an operator needs to find a stale or
// substituted library.
func LibraryPath() string {
	return C.GoString(C.qore_pqc_loaded_path())
}
