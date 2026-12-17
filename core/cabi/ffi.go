package main

/*
#include <stdlib.h>
*/
import "C"
import (
	"unsafe"

	"github.com/jt-wang/kotocore/pkg/kotocore"
)

//export kotocore_abi_version
func kotocore_abi_version() *C.char {
	kotocore.InitMobileMemoryBudget()
	return C.CString(kotocore.ABIInfoJSON())
}

//export kotocore_invoke
func kotocore_invoke(method *C.char, reqJSON *C.char) *C.char {
	kotocore.InitMobileMemoryBudget()
	m := ""
	if method != nil {
		m = C.GoString(method)
	}
	r := "{}"
	if reqJSON != nil {
		r = C.GoString(reqJSON)
	}
	return C.CString(kotocore.Invoke(m, r))
}

//export kotocore_free
func kotocore_free(ptr *C.char) {
	if ptr != nil {
		C.free(unsafe.Pointer(ptr))
	}
}

func main() {}
