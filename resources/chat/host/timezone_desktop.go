//go:build !android && !ios && !windows

package host

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var localtime struct {
	sync.Mutex
	file os.FileInfo
	zone *time.Location
}

// Go caches time.Local once. On Unix the system can replace /etc/localtime
// while the app is running. TZ may also point to a zone file.
func SystemTimeZone() TimeZone {
	path := "/etc/localtime"
	if tz, set := os.LookupEnv("TZ"); set {
		path = strings.TrimPrefix(tz, ":")
		if !filepath.IsAbs(path) {
			return Location{time.Local}
		}
	}
	localtime.Lock()
	defer localtime.Unlock()
	info, err := os.Stat(path)
	if err != nil {
		return Location{time.Local}
	}
	if prev := localtime.file; prev != nil && os.SameFile(prev, info) && prev.ModTime().Equal(info.ModTime()) {
		return Location{localtime.zone}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Location{time.Local}
	}
	zone, err := time.LoadLocationFromTZData("Local", data)
	if err != nil {
		return Location{time.Local}
	}
	localtime.file, localtime.zone = info, zone
	return Location{zone}
}
