//go:build android

package host

/*
#include <stdint.h>
#include <stdlib.h>
*/
import "C"

import "unsafe"

func nativeAvailable() bool { return true }

//export OnixHostWorkspaceBack
func OnixHostWorkspaceBack() { workspaceBack.Store(true) }

//export OnixHostFrameFlags
func OnixHostFrameFlags() C.int { return C.int(FrameFlags()) }

//export OnixHostCommand
func OnixHostCommand() C.uint64_t { return C.uint64_t(nativeCommand()) }

//export OnixHostCommandText
func OnixHostCommandText(buffer *C.char, capacity C.int) C.int {
	value := []byte(nativeCommandText())
	if buffer != nil && capacity > 0 {
		copy(unsafe.Slice((*byte)(unsafe.Pointer(buffer)), int(capacity)), value)
	}
	return C.int(len(value))
}

//export OnixHostComplete
func OnixHostComplete(sequence C.uint64_t, status C.int, text *C.char, data *C.char, length C.int) {
	nativeComplete(uint64(sequence), int(status), C.GoString(text), C.GoBytes(unsafe.Pointer(data), length))
}
