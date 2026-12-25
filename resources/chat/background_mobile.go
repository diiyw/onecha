//go:build android || ios

package chat

// #include <stdint.h>
import "C"

import "sync/atomic"

// Native services may start late or be refused altogether. Only a waiter for
// this particular trip to the background should wait for the current replies.
type replyGrant struct {
	id        uint64
	completed <-chan string
}

var grantID uint64 // native main thread only
var currentGrant atomic.Pointer[replyGrant]

//export OnixHostSetBackground
func OnixHostSetBackground(background C.int) C.uint64_t {
	m := mobileChat
	if m == nil {
		return 0
	}
	if background != 0 {
		if completed := m.enterBackground(); completed != nil {
			grantID++
			currentGrant.Store(&replyGrant{grantID, completed})
			return C.uint64_t(grantID)
		}
	} else {
		currentGrant.Store(nil)
		m.stopBackground()
		if m.wake != nil {
			m.wake()
		}
	}
	return 0
}

// OnixHostNextReply blocks off the main thread until one chat finishes or the
// grant ends. The caller frees the returned ID. No prompt or response crosses
// the notification bridge.
//
//export OnixHostNextReply
func OnixHostNextReply(token C.uint64_t) *C.char {
	grant := currentGrant.Load()
	if grant == nil || grant.id != uint64(token) {
		return nil
	}
	for id := range grant.completed {
		if currentGrant.Load() != grant {
			return nil
		}
		if validReplyID(id) {
			return C.CString(id)
		}
	}
	return nil
}

//export OnixHostOpenReply
func OnixHostOpenReply(id *C.char) {
	requestedReply = C.GoString(id)
	if m := mobileChat; m != nil && m.wake != nil && m.background.Load() == nil {
		m.wake()
	}
}
