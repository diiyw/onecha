//go:build android || ios

package host

import "C"

import (
	"sync/atomic"
	"time"
	_ "time/tzdata" // iOS and some Android builds lack Go-readable zone files.
)

// Go defaults to UTC on mobile. Publish the host's zone to the UI without
// changing the process-wide time.Local.
var mobileZone atomic.Pointer[time.Location]

func SystemTimeZone() TimeZone {
	if zone := mobileZone.Load(); zone != nil {
		return Location{zone}
	}
	return Location{time.Local}
}

//export OnixHostSetTimeZone
func OnixHostSetTimeZone(identifier *C.char, offsetSeconds C.int) {
	name, offset := C.GoString(identifier), int(offsetSeconds)
	now := time.Now()
	if zone := mobileZone.Load(); zone != nil && zone.String() == name {
		if _, current := now.In(zone).Zone(); current == offset {
			return
		}
	}
	mobileZone.Store(systemZone(name, offset, now))
}
