//go:build windows && !server

package main

import (
	"strings"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"golang.org/x/sys/windows"
)

const (
	captionWidth        = 560
	captionHeight       = 144
	captionBarHeight    = 64
	captionScreenMargin = 12
)

type captionWindow struct {
	openMu sync.Mutex
	window atomic.Pointer[application.WebviewWindow]
}

// captionWindowOptions places the floating controls above the taskbar on the workspace display.
func captionWindowOptions(origin string, screen *application.Screen) application.WebviewWindowOptions {
	options := application.WebviewWindowOptions{
		Title: "声记 · 悬浮字幕", URL: origin + "/?overlay=1",
		Width: captionWidth, Height: captionHeight,
		AlwaysOnTop: true, Frameless: true, DisableResize: true,
		Windows: application.WindowsWindow{Theme: application.Light, HiddenOnTaskbar: true},
	}
	if screen != nil && screen.WorkArea.Width > 0 && screen.WorkArea.Height > 0 {
		area := screen.WorkArea
		options.Screen = screen
		options.InitialPosition = application.WindowXY
		options.Width = min(options.Width, max(1, area.Width-2*captionScreenMargin))
		options.Height = min(options.Height, area.Height)
		options.X = (area.Width - options.Width) / 2
		options.Y = max(0, area.Height-options.Height-2*captionScreenMargin)
	}
	return options
}

// openCaptions creates the companion only on request, reusing it across repeated clicks.
func (session *desktopSession) openCaptions() {
	captions := &session.captions
	captions.openMu.Lock()
	defer captions.openMu.Unlock()
	if window := captions.window.Load(); window != nil {
		if window.IsMinimised() {
			window.UnMinimise()
		}
		window.Show()
		window.Focus()
		return
	}
	screen, err := session.window.Load().GetScreen()
	if err != nil || screen == nil {
		screen = session.app.Screen.GetPrimary()
	}
	window := session.app.Window.NewWithOptions(captionWindowOptions(session.origin, screen))
	captions.window.Store(window)
	window.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
		captions.window.CompareAndSwap(window, nil)
	})
}

// handleCaptionMessage restricts the companion to its own display and returning to the workspace.
func (session *desktopSession) handleCaptionMessage(window *application.WebviewWindow, message string) {
	switch message {
	case "shengji:theme:light", "shengji:theme:dark", "shengji:theme:contrast":
		setWindowTheme(windows.HWND(uintptr(window.NativeWindow())), strings.TrimPrefix(message, "shengji:theme:"))
	case "shengji:captions:close":
		window.Close()
	case "shengji:captions:main":
		session.showWindow()
	case "shengji:captions:collapse", "shengji:captions:expand":
		screen, _ := window.GetScreen()
		window.SetBounds(captionBounds(window.Bounds(), screen, message == "shengji:captions:collapse"))
	}
}

// captionBounds keeps the controls under the pointer and the full bar on-screen when expanded.
func captionBounds(bounds application.Rect, screen *application.Screen, collapsed bool) application.Rect {
	bounds.Height = captionHeight
	if collapsed {
		bounds.Height = captionBarHeight
	}
	if screen != nil && screen.WorkArea.Width > 0 && screen.WorkArea.Height > 0 {
		area := screen.WorkArea
		bounds.Width = min(bounds.Width, area.Width)
		bounds.Height = min(bounds.Height, area.Height)
		bounds.X = max(area.X, min(bounds.X, area.X+area.Width-bounds.Width))
		bounds.Y = max(area.Y, min(bounds.Y, area.Y+area.Height-bounds.Height))
	}
	return bounds
}
