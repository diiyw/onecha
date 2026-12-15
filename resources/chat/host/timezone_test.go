package host

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func TestSystemZone(t *testing.T) {
	winter := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	summer := winter.AddDate(0, 6, 0)
	for _, tc := range []struct {
		name        string
		offset      int
		summerClock string
	}{
		{"America/New_York", -5 * 3600, "08:00"},
		{"Asia/Kathmandu", 20700, "17:45"},
		{"GMT-03:30", -12600, "08:30"},
		{"", 3600, "13:00"},
		{"UTC", 7200, "14:00"}, // Device offset takes precedence over inconsistent rules.
	} {
		zone := systemZone(tc.name, tc.offset, winter)
		if got := summer.In(zone).Format("15:04"); got != tc.summerClock {
			t.Errorf("%q: got %s, want %s", tc.name, got, tc.summerClock)
		}
	}
}
