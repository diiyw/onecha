//go:build android || ios

package chat

import "C"
import "unsafe"

// Both hosts poll immediately after OnixUpdate on the same UI thread.
// Return the menu in WebView-local coordinates, including its corner radius.
//
//export OnixHostWebMenu
func OnixHostWebMenu(out *C.float) C.int {
	if webMenu[2] <= 0 {
		return 0
	}
	copy(unsafe.Slice((*float32)(unsafe.Pointer(out)), len(webMenu)), webMenu[:])
	return 1
}
