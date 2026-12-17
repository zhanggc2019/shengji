//go:build windows

package meetingwatch

import (
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// TestMeetingApp accepts exact client names and ignores unrelated browser microphone activity.
func TestMeetingApp(t *testing.T) {
	for _, tc := range []struct {
		key      string
		packaged bool
		app      string
	}{
		{`C:#Meetings#WeMeetApp.exe`, false, "腾讯会议"},
		{`C:#Path#FEISHU.EXE`, false, "飞书"},
		{`C:#Teams#ms-teams.exe`, false, "Teams"},
		{"MSTeams_8wekyb3d8bbwe", true, "Teams"},
		{"MicrosoftTeams_8wekyb3d8bbwe", true, "Teams"},
		{"MSTeamsPreview_example", true, ""},
		{"MSTeams_8wekyb3d8bbwe", false, ""},
		{"Shengji.exe", false, ""},
		{"fakewechat.exe", false, ""},
		{"Zoom.exe.bak", false, ""},
		{"chrome.exe", false, ""},
		{"NonPackaged", true, ""},
	} {
		if got := meetingApp(tc.key, tc.packaged); got != tc.app {
			t.Errorf("app for %q = %q, want %q", tc.key, got, tc.app)
		}
	}
}

// TestInUseSinceBoot models synthetic FILETIME records without inspecting the user's registry.
func TestInUseSinceBoot(t *testing.T) {
	boot := time.Unix(1_700_000_000, 0)
	stamp := windows.NsecToFiletime(boot.UnixNano())
	first := uint64(stamp.HighDateTime)<<32 | uint64(stamp.LowDateTime)
	for _, tc := range []struct {
		start, stop uint64
		kind        uint32
		active      bool
	}{
		{first + 1, 0, registry.QWORD, true},
		{first + 1, first + 2, registry.QWORD, false},
		{first - 1, 0, registry.QWORD, false},
		{0, 0, registry.QWORD, false},
		{first + 1, 0, registry.DWORD, false},
	} {
		got, err := inUseSinceBoot(func(name string) (uint64, uint32, error) {
			switch name {
			case "LastUsedTimeStart":
				return tc.start, tc.kind, nil
			case "LastUsedTimeStop":
				return tc.stop, tc.kind, nil
			}
			return 0, 0, registry.ErrNotExist
		}, boot)
		if err != nil || got != tc.active {
			t.Errorf("record %+v: got %v, err %v", tc, got, err)
		}
	}
}
