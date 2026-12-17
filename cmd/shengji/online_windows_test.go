//go:build windows && !server

package main

import (
	"context"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// TestCaptionWindow checks secondary monitors, constrained work areas, and taskbar isolation.
func TestCaptionWindow(t *testing.T) {
	const origin = "http://127.0.0.1:9011"
	for _, tc := range []struct {
		area                application.Rect
		width, height, x, y int
	}{
		{application.Rect{X: -1920, Y: 80, Width: 1920, Height: 1040}, 560, 144, 680, 872},
		{application.Rect{X: 500, Width: 420, Height: 620}, 396, 144, 12, 452},
		{application.Rect{Width: 340, Height: 100}, 316, 100, 12, 0},
	} {
		screen := &application.Screen{WorkArea: tc.area}
		opts := captionWindowOptions(origin, screen)
		if opts.URL != origin+"/?overlay=1" || !opts.AlwaysOnTop || !opts.Frameless ||
			!opts.Windows.HiddenOnTaskbar || opts.Windows.Theme != application.Light {
			t.Fatal("floating bar must be an independent topmost window with a fixed initial theme")
		}
		if opts.Screen != screen || opts.InitialPosition != application.WindowXY ||
			opts.Width != tc.width || opts.Height != tc.height || opts.X != tc.x || opts.Y != tc.y {
			t.Errorf("area %+v: got %dx%d at (%d,%d)", tc.area, opts.Width, opts.Height, opts.X, opts.Y)
		}
	}
}

// TestCaptionResize keeps the bar reachable after a drag to a different monitor or display edge.
func TestCaptionResize(t *testing.T) {
	screen := &application.Screen{WorkArea: application.Rect{X: -1280, Y: 20, Width: 1280, Height: 680}}
	bounds := application.Rect{X: -680, Y: 100, Width: 560, Height: 144}
	collapsed := captionBounds(bounds, screen, true)
	if collapsed.Height != 64 || collapsed.X != bounds.X || collapsed.Y != bounds.Y {
		t.Fatalf("collapse unexpectedly moved the controls: %+v", collapsed)
	}
	collapsed.X, collapsed.Y = -440, 636
	got := captionBounds(collapsed, screen, false)
	want := application.Rect{X: -560, Y: 556, Width: 560, Height: 144}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// TestWatchRequiresWorkspace verifies that only the current workspace can opt into monitoring.
func TestWatchRequiresWorkspace(t *testing.T) {
	const origin = "http://127.0.0.1:9011"
	main, overlay := &application.WebviewWindow{}, &application.WebviewWindow{}
	session := &desktopSession{origin: origin}
	session.window.Store(main)
	session.captions.window.Store(overlay)
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // The real registry reader must never run in this test.
	session.watch.ctx = ctx
	valid := &application.OriginInfo{Origin: origin + "/", TopOrigin: origin}
	for _, tc := range []struct {
		window *application.WebviewWindow
		source *application.OriginInfo
	}{
		{main, nil},
		{main, &application.OriginInfo{Origin: origin, TopOrigin: "https://example.com/"}},
		{main, &application.OriginInfo{Origin: origin + "/api/health", TopOrigin: origin}},
		{overlay, valid},
		{&application.WebviewWindow{}, valid},
	} {
		session.handleDesktopMessage(tc.window, "shengji:watch:on", tc.source)
		if session.watch.cancel != nil {
			t.Fatalf("unexpected watch start from %v", tc.source)
		}
	}
	session.handleDesktopMessage(main, "shengji:watch:on", valid)
	if session.watch.cancel == nil {
		t.Fatal("workspace could not enable the watcher")
	}
	session.handleDesktopMessage(main, "shengji:watch:off", valid)
	if session.watch.cancel != nil {
		t.Fatal("workspace did not release the watcher")
	}
}
