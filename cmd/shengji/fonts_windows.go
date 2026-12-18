//go:build windows && !server

package main

import (
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

var (
	enumFontFamilies   = windows.NewLazySystemDLL("gdi32.dll").NewProc("EnumFontFamiliesExW")
	fontFamilyCallback = syscall.NewCallback(collectFontFamily)
)

// collectFontFamily skips symbol fonts and vertical aliases and merges repeated styles and charsets.
func collectFontFamily(font *w32.LOGFONT, _ uintptr, _ uintptr, names *map[string]string) uintptr {
	name := strings.TrimSpace(windows.UTF16ToString(font.FaceName[:]))
	if name != "" && !strings.HasPrefix(name, "@") && font.CharSet != w32.SYMBOL_CHARSET {
		(*names)[strings.ToLower(name)] = name
	}
	return 1
}

// systemFontFamilies asks Windows for the current user's installed families without reading font files.
func systemFontFamilies() []string {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dc := w32.CreateCompatibleDC(0)
	if dc == 0 {
		return nil
	}
	defer w32.DeleteDC(dc)
	filter := w32.LOGFONT{CharSet: w32.DEFAULT_CHARSET}
	names := make(map[string]string)
	enumFontFamilies.Call(uintptr(dc), uintptr(unsafe.Pointer(&filter)), fontFamilyCallback, uintptr(unsafe.Pointer(&names)), 0)
	families := make([]string, 0, len(names))
	for _, name := range names {
		families = append(families, name)
	}
	slices.Sort(families)
	return families
}

// publishSystemFonts replies only to the desktop workspace, keeping the machine's font list off the LAN API.
func (session *desktopSession) publishSystemFonts() {
	data, _ := json.Marshal(systemFontFamilies())
	if window := session.window.Load(); window != nil {
		window.ExecJS(fmt.Sprintf(`if (location.origin === %q && typeof receiveSystemFonts === "function") receiveSystemFonts(%s);`, session.origin, data))
	}
}
