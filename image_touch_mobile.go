//go:build android || ios

package main

import "C"

import "github.com/diiyw/oneach/resources/chat/host"

//export OnixHostImageTouch
func OnixHostImageTouch(start, count C.int, x, y, x2, y2 C.float) C.int {
	if hostApp == nil || hostApp.Context == nil {
		return 0
	}
	// Native view points and HTML layout units differ with the viewport and DPI.
	ax, ay := hostApp.GetLogicalXY(float64(x), float64(y))
	bx, by := hostApp.GetLogicalXY(float64(x2), float64(y2))
	if host.PostImageTouch(start != 0, host.ImageTouch{Count: int(count), X: float32(ax), Y: float32(ay), X2: float32(bx), Y2: float32(by)}) {
		hostApp.RequestRender()
		return 1
	}
	return 0
}
