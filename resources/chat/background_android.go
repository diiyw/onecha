//go:build android

package chat

import "C"

func init() {
	androidReplies = newReplyEvents()
}

// OnixHostNextReplyEvent blocks only the Android notification thread. The
// caller frees the ID. No prompt or response crosses the notification bridge.
//
//export OnixHostNextReplyEvent
func OnixHostNextReplyEvent() *C.char {
	return C.CString(androidReplies.next())
}
