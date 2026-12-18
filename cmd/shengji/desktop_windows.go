//go:build windows && !server

package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"github.com/zhanggc2019/shengji/internal/minutes"
	"golang.org/x/sys/windows"
)

type desktopSession struct {
	app       *application.App
	window    atomic.Pointer[application.WebviewWindow]
	updater   desktopUpdater
	watch     desktopWatch
	captions  captionWindow
	shortcuts desktopShortcuts
	origin    string
}

// newDesktopSession registers reactivation before opening the listener or SQLite library.
func newDesktopSession(dataDir string) (*desktopSession, error) {
	root, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	key := sha256.Sum256([]byte(strings.ToLower(root)))
	session := &desktopSession{}
	session.shortcuts.path = filepath.Join(root, "shortcuts.json")
	session.app = application.New(application.Options{
		Name: "声记", Description: "本地会议录音与纪要",
		RawMessageHandler: session.handleDesktopMessage,
		Windows: application.WindowsOptions{
			WebviewUserDataPath:   filepath.Join(root, "webview"),
			AdditionalBrowserArgs: webviewTestArguments(),
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: fmt.Sprintf("io.github.zhanggc2019.shengji.%x", key[:16]),
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				session.showWindow()
			},
		},
	})
	return session, nil
}

// desktopWindowOptions fits the reading workspace to each available screen dimension.
func desktopWindowOptions(url string, screen *application.Screen) application.WebviewWindowOptions {
	const defaultWidth, defaultHeight = 1120, 760
	options := application.WebviewWindowOptions{
		Title: "声记", URL: url, Width: defaultWidth, Height: defaultHeight, MinWidth: 360, MinHeight: 320,
		Windows: application.WindowsWindow{Theme: application.Light},
	}
	if screen != nil && screen.WorkArea.Width > 0 && screen.WorkArea.Height > 0 {
		const screenMargin = 12
		options.Screen = screen
		options.Width = min(options.Width, max(1, screen.WorkArea.Width-2*screenMargin))
		options.Height = min(options.Height, max(1, screen.WorkArea.Height-2*screenMargin))
		options.MinWidth = min(options.MinWidth, options.Width)
		options.MinHeight = min(options.MinHeight, options.Height)
	}
	return options
}

// handleDesktopMessage accepts native commands only from this session's workspace.
func (session *desktopSession) handleDesktopMessage(window application.Window, message string, source *application.OriginInfo) {
	if source == nil || !updatePage(source.Origin, session.origin) || !updatePage(source.TopOrigin, session.origin) {
		return
	}
	if window != session.window.Load() {
		if overlay := session.captions.window.Load(); overlay != nil && window == overlay {
			session.handleCaptionMessage(overlay, message)
		}
		return
	}
	if action, ok := strings.CutPrefix(message, "shengji:shortcut:"); ok {
		session.handleShortcut(action)
		return
	}
	switch message {
	case "shengji:fonts:list":
		go session.publishSystemFonts()
	case "shengji:theme:light", "shengji:theme:dark", "shengji:theme:contrast":
		setWindowTheme(windows.HWND(uintptr(window.NativeWindow())), strings.TrimPrefix(message, "shengji:theme:"))
	case "shengji:captions:open":
		session.openCaptions()
	case "shengji:captions:close":
		if overlay := session.captions.window.Load(); overlay != nil {
			overlay.Close()
		}
	case "shengji:watch:on", "shengji:watch:off":
		session.setMeetingWatch(message == "shengji:watch:on")
	case "shengji:watch:attention":
		session.requestMeetingAttention()
	case "shengji:update:status":
		session.publishUpdate()
	case "shengji:update:download":
		session.downloadUpdate()
	case "shengji:update:install":
		session.installUpdate()
	}
}

// setWindowTheme matches the native frame to the workspace using Windows COLORREF values (BGR).
func setWindowTheme(hwnd windows.HWND, theme string) {
	if hwnd == 0 {
		return
	}
	var dark, caption, text, border uint32 = 0, 0xffffff, 0x301f20, 0xeee5e5
	switch theme {
	case "dark":
		dark, caption, text, border = 1, 0x242020, 0xfcf3f4, 0x473c3c
	case "contrast":
		// Let Windows honor accessibility colors in forced-colors mode.
		const systemDefault = 0xffffffff
		caption, text, border = systemDefault, systemDefault, systemDefault
	}
	// Older Windows builds may support dark captions but not custom frame colors.
	for _, option := range []struct{ attribute, value uint32 }{
		{windows.DWMWA_USE_IMMERSIVE_DARK_MODE, dark},
		{windows.DWMWA_CAPTION_COLOR, caption},
		{windows.DWMWA_TEXT_COLOR, text},
		{windows.DWMWA_BORDER_COLOR, border},
	} {
		_ = windows.DwmSetWindowAttribute(hwnd, option.attribute, unsafe.Pointer(&option.value), uint32(unsafe.Sizeof(option.value)))
	}
}

// showWindow brings the existing workspace to the front.
func (session *desktopSession) showWindow() {
	if window := session.window.Load(); window != nil {
		if window.IsMinimised() {
			window.UnMinimise()
		}
		window.Show()
		window.Focus()
	}
}

// openLive brings the main workspace into view before requesting the same action as its live button.
func (session *desktopSession) openLive() {
	session.showWindow()
	if window := session.window.Load(); window != nil {
		window.ExecJS(fmt.Sprintf(`if (location.origin === %q && typeof triggerQuickLive === "function") triggerQuickLive();`, session.origin))
	}
}

// applyWindowIcons sets both sizes because Windows can choose either icon for the taskbar.
func applyWindowIcons(window *application.WebviewWindow, small, large w32.HICON) {
	hwnd := w32.HWND(uintptr(window.NativeWindow()))
	if hwnd == 0 {
		return
	}
	if small != 0 {
		w32.SendMessage(hwnd, w32.WM_SETICON, w32.ICON_SMALL, uintptr(small))
	}
	if large != 0 {
		w32.SendMessage(hwnd, w32.WM_SETICON, w32.ICON_BIG, uintptr(large))
	}
}

// run keeps the shared local server alive while the native window is hidden.
func (session *desktopSession) run(ctx context.Context, address string, icon []byte, library *minutes.App) error {
	app := session.app
	var small, large w32.HICON
	if len(icon) > 0 {
		app.SetIcon(icon)
		small, _ = w32.CreateSmallHIconFromImage(icon)
		large, _ = w32.CreateLargeHIconFromImage(icon)
		if small != 0 {
			defer w32.DestroyIcon(small)
		}
		if large != 0 {
			defer w32.DestroyIcon(large)
		}
	}
	session.origin = address
	desktopCtx, cancelDesktop := context.WithCancel(ctx)
	defer func() {
		cancelDesktop()
		session.closeUpdate()
	}()
	session.updater.ctx = desktopCtx
	session.watch.ctx = desktopCtx
	session.updater.directory = registeredInstallDir()
	session.updater.view = updateView{CanInstall: session.updater.directory != "", Phase: "idle"}
	// Wails populates the DPI-adjusted screen work areas before this event.
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		session.shortcuts.start(app.GlobalShortcut, session.openLive)
		window := app.Window.NewWithOptions(desktopWindowOptions(address, app.Screen.GetPrimary()))
		window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
			e.Cancel()
			session.watch.restore.Store(false)
			window.Hide()
		})
		window.OnWindowEvent(events.Common.WindowUnMinimise, func(*application.WindowEvent) {
			if session.watch.restore.Swap(false) {
				window.Show()
			}
		})
		session.window.Store(window)
		window.OnWindowEvent(events.Common.WindowShow, func(*application.WindowEvent) {
			applyWindowIcons(window, small, large)
		})
		window.OnWindowEvent(events.Windows.WebViewNavigationCompleted, func(*application.WindowEvent) {
			applyWindowIcons(window, small, large)
			session.publishUpdate()
		})
	})
	tray := app.SystemTray.New()
	if len(icon) > 0 {
		tray.SetIcon(icon)
	}
	tray.SetTooltip("声记")
	session.setupRecorderTray(desktopCtx, tray, library)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			app.Quit()
		case <-done:
		}
	}()
	return app.Run()
}

// startupError displays the failure if a packaged executable has no console.
func startupError(err error) {
	title, _ := syscall.UTF16PtrFromString("声记")
	message, conversionErr := syscall.UTF16PtrFromString(err.Error())
	if conversionErr == nil {
		syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), 0x10)
	}
}
