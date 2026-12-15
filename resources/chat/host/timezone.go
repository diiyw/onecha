package host

import "time"

// TimeZone snapshots are comparable so open views can detect system changes.
type TimeZone interface {
	Local(time.Time) time.Time
}

type Location struct{ *time.Location }

func (zone Location) Local(t time.Time) time.Time { return t.In(zone.Location) }

// Now reads the device clock in the current system time zone.
func Now() time.Time { return SystemTimeZone().Local(time.Now()) }

// Use the full zone rules for historical dates. A custom GMT offset or a
// newer system timezone database can disagree with the bundled rules.
func systemZone(name string, offset int, now time.Time) *time.Location {
	if name != "" && name != "Local" {
		if zone, err := time.LoadLocation(name); err == nil {
			if _, current := now.In(zone).Zone(); current == offset {
				return zone
			}
		}
	}
	return time.FixedZone(name, offset)
}
