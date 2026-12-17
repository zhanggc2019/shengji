//go:build windows && !server

package main

import (
	"context"
	"fmt"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/zhanggc2019/shengji/internal/buildinfo"
	"github.com/zhanggc2019/shengji/internal/minutes"
)

// trayStatus avoids exposing meeting titles or content in the notification area.
func trayStatus(v minutes.RecorderStatus) string {
	if v.MeetingID == "" {
		return "声记"
	}
	source := "仅麦克风"
	if v.SystemOnly {
		source = "仅系统"
	} else if v.SystemAudio {
		source = "线上双路"
	}
	if v.MicMuted {
		source = "本地静音"
	}
	state := "录音中"
	if v.State == "paused" {
		state = "已暂停"
	} else if v.State == "error" {
		state = "录音中断"
	} else if v.State == "stopping" {
		state = "正在保存"
	}
	seconds := int(v.Seconds)
	return fmt.Sprintf("%s · %02d:%02d:%02d · %s", state, seconds/3600, seconds/60%60, seconds%60, source)
}

// setupRecorderTray refreshes the elapsed clock independently from the hidden webview.
// The popup captures its own recording ID, even if another meeting starts while it is open.
func (session *desktopSession) setupRecorderTray(ctx context.Context, tray *application.SystemTray, library *minutes.App) {
	menu := session.app.NewMenu()
	session.fillTrayMenu(menu, library, minutes.RecorderStatus{})
	tray.SetMenu(menu)
	tray.OnClick(session.showWindow)
	tray.OnRightClick(func() {
		v := library.RecorderSnapshot()
		menu.Clear()
		session.fillTrayMenu(menu, library, v)
		menu.Update()
		tray.OpenMenu()
	})
	session.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			prior := "声记"
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					label := trayStatus(library.RecorderSnapshot())
					if label != prior && ctx.Err() == nil {
						tray.SetTooltip(label)
						prior = label
					}
				}
			}
		}()
	})
}

// fillTrayMenu offers only commands meaningful for the selected recorder state.
func (session *desktopSession) fillTrayMenu(menu *application.Menu, library *minutes.App, v minutes.RecorderStatus) {
	menu.Add("显示主窗口").OnClick(func(*application.Context) { session.showWindow() })
	if v.MeetingID == "" {
		menu.Add("实时转录").OnClick(func(*application.Context) { session.openLive() })
	} else {
		menu.Add(trayStatus(v)).SetEnabled(false)
		addControl := func(label, action string) {
			menu.Add(label).OnClick(func(*application.Context) {
				go session.controlRecording(library, v.MeetingID, action)
			})
		}
		if v.State == "stopping" {
			menu.Add("停止并保存").SetEnabled(false)
		} else if v.State != "error" {
			if v.State == "paused" {
				addControl("继续录音", "resume")
			} else {
				addControl("暂停录音", "pause")
			}
			addControl("标记重点", "mark")
			menu.Add("打开悬浮窗").OnClick(func(*application.Context) {
				if session.window.Load() != nil && library.RecorderSnapshot().MeetingID == v.MeetingID {
					session.openCaptions()
				}
			})
		}
		if v.State != "stopping" {
			addControl("停止并保存", "stop")
		}
	}
	menu.AddSeparator()
	menu.Add("在浏览器中打开").OnClick(func(*application.Context) { _ = session.app.Browser.OpenURL(session.origin) })
	menu.Add("检查更新 · v" + buildinfo.Version()).OnClick(func(*application.Context) {
		session.showWindow()
		if window := session.window.Load(); window != nil {
			window.ExecJS(fmt.Sprintf(`if (location.origin === %q && typeof openUpdateDialog === "function") openUpdateDialog(true);`, session.origin))
		}
	})
	menu.AddSeparator()
	quit := "退出声记"
	if v.MeetingID != "" {
		quit = "保存录音并退出声记"
	}
	menu.Add(quit).SetEnabled(v.State != "stopping").OnClick(func(*application.Context) {
		if library.RecorderSnapshot().MeetingID == v.MeetingID {
			session.app.Quit()
		}
	})
}

// controlRecording keeps final WAV repair and decoder drain off the native UI thread.
func (session *desktopSession) controlRecording(library *minutes.App, id, action string) {
	if err := library.ControlRecorder(id, action); err != nil {
		session.showWindow()
		if window := session.window.Load(); window != nil {
			window.ExecJS(fmt.Sprintf(`if (location.origin === %q && typeof notify === "function") notify(%q,"error");`, session.origin, err.Error()))
		}
	}
}
