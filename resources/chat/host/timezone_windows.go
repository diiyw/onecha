package host

import (
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	getZone  = kernel32.NewProc("GetDynamicTimeZoneInformation")
	toLocal  = kernel32.NewProc("SystemTimeToTzSpecificLocalTimeEx")
)

// DYNAMIC_TIME_ZONE_INFORMATION includes the key for historical DST rules.
type windowsZone struct {
	syscall.Timezoneinformation
	key              [128]uint16
	daylightDisabled byte
}

func SystemTimeZone() TimeZone {
	var zone windowsZone
	status, _, _ := getZone.Call(uintptr(unsafe.Pointer(&zone)))
	if uint32(status) == 0xffffffff {
		return Location{time.Local}
	}
	return zone
}

func (zone windowsZone) Local(t time.Time) time.Time {
	utc := t.UTC()
	in := syscall.Systemtime{
		Year: uint16(utc.Year()), Month: uint16(utc.Month()), Day: uint16(utc.Day()),
		Hour: uint16(utc.Hour()), Minute: uint16(utc.Minute()), Second: uint16(utc.Second()),
	}
	var out syscall.Systemtime
	ok, _, _ := toLocal.Call(uintptr(unsafe.Pointer(&zone)), uintptr(unsafe.Pointer(&in)), uintptr(unsafe.Pointer(&out)))
	if ok == 0 {
		return t.Local()
	}
	// Keep the original instant and subsecond precision.
	wall := time.Date(int(out.Year), time.Month(out.Month), int(out.Day),
		int(out.Hour), int(out.Minute), int(out.Second), utc.Nanosecond(), time.UTC)
	return t.In(time.FixedZone("", int(wall.Sub(utc)/time.Second)))
}
