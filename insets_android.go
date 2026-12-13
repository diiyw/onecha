package main

import "C"

//export OnixHostSetWindowInsets
func OnixHostSetWindowInsets(top, keyboard C.float) {
	if hostApp == nil {
		return
	}
	_, height := hostApp.GetViewport()
	if err := applyPageInsets(hostApp.World, height, float32(top), float32(keyboard)); err != nil {
		panic(err)
	}
	hostApp.RequestRender()
}
