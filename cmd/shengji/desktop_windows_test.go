//go:build windows && !server

package main

import (
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// TestUpdatePage keeps privileged updates bound to the workspace rather than other pages.
func TestUpdatePage(t *testing.T) {
	const origin = "http://127.0.0.1:9011"
	for _, tc := range []struct {
		address string
		allowed bool
	}{
		{origin + "/", true},
		{origin + "/?view=workspace", true},
		{origin + "/api/about", false},
		{"http://127.0.0.1:9012/", false},
		{"http://user@127.0.0.1:9011/", false},
		{"https://127.0.0.1:9011/", false},
		{"http://192.168.1.3:9011/", false},
	} {
		if got := updatePage(tc.address, origin); got != tc.allowed {
			t.Errorf("updatePage(%q) = %v, want %v", tc.address, got, tc.allowed)
		}
	}
}

// TestUpdaterCommand checks the NSIS command with spaces in both Windows paths.
func TestUpdaterCommand(t *testing.T) {
	const installer = `C:\Update Cache\Shengji-installer.exe`
	const dir = `D:\Program Files\Shengji`
	cmd, err := updaterCommand(installer, dir)
	if err != nil {
		t.Fatal(err)
	}
	line := cmd.SysProcAttr.CmdLine
	if !strings.HasPrefix(line, `"`+installer+`" /S /SHENGJI_PID=`) || !strings.HasSuffix(line, ` /SHENGJI_RESTART /D=`+dir) {
		t.Fatalf("unexpected NSIS command line: %q", line)
	}
}

// TestDesktopWindowFitsWorkArea checks window defaults for scaled and compact work areas.
func TestDesktopWindowFitsWorkArea(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		workWidth, workHeight int
		width, height         int
		minWidth, minHeight   int
	}{
		{"large", 1920, 1040, 1120, 760, 360, 320},
		{"scaled full HD", 1280, 664, 1120, 640, 360, 320},
		{"scaled laptop", 683, 470, 659, 446, 360, 320},
		{"narrow work area", 600, 900, 576, 760, 360, 320},
		{"below minimum", 340, 300, 316, 276, 316, 276},
	} {
		t.Run(tc.name, func(t *testing.T) {
			screen := &application.Screen{WorkArea: application.Rect{Width: tc.workWidth, Height: tc.workHeight}}
			options := desktopWindowOptions("http://127.0.0.1:9011", screen)
			if options.Windows.Theme != application.Light {
				t.Fatal("the window must start in light mode regardless of the Windows theme")
			}
			if options.Screen != screen || options.Width != tc.width || options.Height != tc.height ||
				options.MinWidth != tc.minWidth || options.MinHeight != tc.minHeight {
				t.Fatalf("got %dx%d, minimum %dx%d, screen %p", options.Width, options.Height, options.MinWidth, options.MinHeight, options.Screen)
			}
		})
	}
}
