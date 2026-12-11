package main

import "C"

//export OnixHostSetKeyboardOverlap
func OnixHostSetKeyboardOverlap(fraction C.float) {
	if hostApp == nil {
		return
	}
	_, height := hostApp.GetViewport()
	if err := resizePageForKeyboard(hostApp.World, height, float32(fraction)); err != nil {
		panic(err)
	}
	hostApp.RequestRender()
}
