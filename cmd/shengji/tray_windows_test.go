//go:build windows && !server

package main

import (
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/zhanggc2019/shengji/internal/minutes"
)

// TestRecorderTrayMenu builds native menu items for each state without using a Windows audio device.
func TestRecorderTrayMenu(t *testing.T) {
	var session desktopSession
	for _, state := range []string{"idle", "recording", "paused", "stopping", "error"} {
		v := minutes.RecorderStatus{MeetingID: "fixture", State: state, Seconds: 3661.8, SystemAudio: true}
		if state == "idle" {
			v.MeetingID = ""
		}
		menu := application.NewMenu()
		session.fillTrayMenu(menu, nil, v)
		for label, want := range map[string]bool{
			"实时转录":  state == "idle",
			"暂停录音":  state == "recording",
			"继续录音":  state == "paused",
			"标记重点":  state == "recording" || state == "paused",
			"打开悬浮窗": state == "recording" || state == "paused",
			"停止并保存": state != "idle" && state != "stopping",
		} {
			item := menu.FindByLabel(label)
			if (item != nil && item.Enabled()) != want {
				t.Fatalf("state %s: %s enabled should be %v", state, label, want)
			}
		}
		if state == "recording" && menu.FindByLabel("录音中 · 01:01:01 · 线上双路") == nil {
			t.Fatal("tray clock does not match recording")
		}
		menu.Destroy()
	}
}
