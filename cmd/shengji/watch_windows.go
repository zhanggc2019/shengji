//go:build windows && !server

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"github.com/zhanggc2019/shengji/internal/meetingwatch"
)

type desktopWatch struct {
	ctx     context.Context
	mu      sync.Mutex
	cancel  context.CancelFunc
	restore atomic.Bool
}

// setMeetingWatch starts one poller on opt-in. Closing the workspace to the tray keeps it alive.
func (session *desktopSession) setMeetingWatch(enabled bool) {
	watch := &session.watch
	watch.mu.Lock()
	if enabled == (watch.cancel != nil) {
		watch.mu.Unlock()
		return
	}
	if enabled {
		ctx, cancel := context.WithCancel(watch.ctx)
		watch.cancel = cancel
		watch.mu.Unlock()
		go meetingwatch.Run(ctx, meetingwatch.ActiveApps, session.publishMeetingWatch)
		return
	}
	watch.cancel()
	watch.cancel = nil
	watch.mu.Unlock()
	session.publishMeetingWatch(meetingwatch.Event{Phase: "cancel"})
}

// publishMeetingWatch leaves recording decisions to the user in the main workspace.
func (session *desktopSession) publishMeetingWatch(event meetingwatch.Event) {
	if window := session.window.Load(); window != nil {
		if event.Phase == "cancel" {
			window.Flash(false)
			// Retract a temporary taskbar entry only if the user has not opened it.
			if session.watch.restore.Load() && window.IsMinimised() && session.watch.restore.Swap(false) {
				window.Hide()
			}
		}
		body, _ := json.Marshal(event)
		window.ExecJS(fmt.Sprintf(`if (location.origin === %q && typeof window.receiveMeetingWatch === "function") window.receiveMeetingWatch(%s);`, session.origin, body))
	}
}

// requestMeetingAttention signals a visible suggestion without taking keyboard focus from the call.
func (session *desktopSession) requestMeetingAttention() {
	session.watch.mu.Lock()
	enabled := session.watch.cancel != nil
	session.watch.mu.Unlock()
	window := session.window.Load()
	if window == nil || !enabled {
		return
	}
	application.InvokeSync(func() {
		hwnd := w32.HWND(uintptr(window.NativeWindow()))
		if hwnd == 0 || hwnd == w32.GetForegroundWindow() {
			return
		}
		if !w32.IsWindowVisible(hwnd) {
			// Show only the taskbar entry. Re-enable its hidden WebView when clicked.
			session.watch.restore.Store(true)
			w32.ShowWindow(hwnd, w32.SW_SHOWMINNOACTIVE)
		}
		w32.FlashWindow(hwnd, true)
	})
}
