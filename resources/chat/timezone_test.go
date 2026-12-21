package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	_ "time/tzdata"

	"github.com/diiyw/oneach/resources/chat/host"
)

func TestHistoryUsesSystemCalendar(t *testing.T) {
	parse := func(s string) time.Time {
		t.Helper()
		at, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	for _, tc := range []struct {
		zone, now, updated, group, label string
	}{
		{"Asia/Shanghai", "2026-12-31T16:10:00Z", "2026-12-31T15:55:00Z", "yesterday", "Yesterday 23:55"},
		{"America/Los_Angeles", "2026-12-31T16:10:00Z", "2026-12-31T15:55:00Z", "today", "07:55"},
		{"Asia/Kathmandu", "2026-12-31T19:00:00Z", "2026-12-31T10:30:00-08:00", "today", "00:15"},
		{"America/New_York", "2026-03-09T04:30:00Z", "2026-03-08T04:45:00Z", "earlier", "Mar 7"},
		{"America/New_York", "2026-11-02T05:15:00Z", "2026-11-01T04:05:00Z", "yesterday", "Yesterday 00:05"},
		{"America/Sao_Paulo", "2018-11-05T02:30:00Z", "2018-11-04T20:30:00Z", "yesterday", "Yesterday 18:30"},
		{"Asia/Shanghai", "2027-01-02T05:00:00Z", "2026-12-31T15:00:00Z", "earlier", "Dec 31, 2026"},
	} {
		zone, err := time.LoadLocation(tc.zone)
		if err != nil {
			t.Fatal(err)
		}
		group, label := historyDate(parse(tc.updated).In(zone), calendarDay(parse(tc.now).In(zone)), english)
		if group != tc.group || label != tc.label {
			t.Errorf("%s at %s: got %s %q, want %s %q", tc.zone, tc.now, group, label, tc.group, tc.label)
		}
	}
}

func TestWorkspaceDetailsUseSystemZone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 31, 18, 30, 0, 0, time.UTC)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	for offset, want := range map[int]string{20700: "2027-01-01 00:15", -28800: "2026-12-31 10:30"} {
		if got := workspaceDetails(info, host.Location{Location: time.FixedZone("", offset)}); !strings.HasSuffix(got, want) {
			t.Errorf("offset %d: got %q, want suffix %q", offset, got, want)
		}
	}
}

func TestOpenHistoryFollowsSystemZone(t *testing.T) {
	// Simulate a Unix system replacing its localtime file without changing
	// the machine's clock.
	m, _ := newStreamingChat(t)
	path := filepath.Join(t.TempDir(), "localtime")
	setZone := func(t *testing.T, name string) {
		t.Helper()
		source := filepath.Join("/usr/share/zoneinfo", name)
		if _, err := os.Stat(source); err != nil {
			t.Skip("requires system zoneinfo files")
		}
		if err := os.Symlink(source, path+".new"); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".new", path); err != nil {
			t.Fatal(err)
		}
	}
	setZone(t, "UTC")
	t.Setenv("TZ", path)
	synctest.Test(t, func(t *testing.T) {
		// Start at midnight UTC. An hour ago was yesterday in UTC and
		// still today in Honolulu. Ten hours later Honolulu crosses midnight.
		m.chats = []*conversation{{id: "sample", Updated: time.Now().Add(-time.Hour)}}
		m.setDrawerPage(drawerHistory)
		if _, ok := m.node("history-yesterday-list").FindByID("chat-sample"); !ok {
			t.Fatal("expected yesterday in UTC")
		}
		setZone(t, "Pacific/Honolulu")
		m.refreshHistoryDate()
		if _, ok := m.node("history-today-list").FindByID("chat-sample"); !ok {
			t.Fatal("expected today after changing zones")
		}
		time.Sleep(10 * time.Hour)
		m.refreshHistoryDate()
		if _, ok := m.node("history-yesterday-list").FindByID("chat-sample"); !ok {
			t.Fatal("expected yesterday after crossing local midnight")
		}
	})
}
