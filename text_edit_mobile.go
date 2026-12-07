//go:build android || ios

package main

/*
#include <stdint.h>
*/
import "C"

import (
	"unicode/utf16"
	"unsafe"

	"github.com/onix-engine/onix/ecs"
	"github.com/onix-engine/onix/scene"
	"github.com/onix-engine/onix/ui"
	"github.com/onix-engine/onix/ui/html"
)

func focusedTextField() (*ui.TextField, ecs.Entity) {
	world := textEditingWorld
	if world == nil {
		return nil, 0
	}
	focus, ok := world.GetResource[*scene.InputFocus]()
	if !ok || focus == nil {
		return nil, 0
	}
	field := world.GetRef[ui.TextField](focus.Keyboard)
	if field == nil || !field.Focused {
		return nil, 0
	}
	return field, focus.Keyboard
}

//export OnixHostTextEditFlags
func OnixHostTextEditFlags() C.int {
	field, entity := focusedTextField()
	if field == nil {
		return 0
	}
	const pressed, password = 1, 2
	var flags int
	if field.Password {
		flags |= password
	}
	capture, ok := textEditingWorld.GetResource[*scene.InputCapture2D]()
	if ok && capture != nil && capture.Receiver != 0 {
		owner, _ := textEditingWorld.Get[html.FocusOwner](capture.Receiver)
		if capture.Receiver == entity || owner.Entity == entity {
			flags |= pressed
		}
	}
	return C.int(flags)
}

//export OnixHostTextEditValue
func OnixHostTextEditValue(buffer *C.uint16_t, capacity C.int) C.int {
	field, _ := focusedTextField()
	if field == nil {
		return 0
	}
	value := field.Text().String()
	if buffer != nil && capacity > 0 {
		units := unsafe.Slice((*uint16)(unsafe.Pointer(buffer)), int(capacity))
		return C.int(copy(units, utf16.Encode([]rune(value))))
	}
	length := 0
	for _, scalar := range value {
		length += utf16.RuneLen(scalar)
	}
	return C.int(length)
}
