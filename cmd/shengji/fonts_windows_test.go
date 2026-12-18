//go:build windows && !server

package main

import (
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

// TestSystemFontFamilies exercises the native callback with the actual Windows screen font catalog.
func TestSystemFontFamilies(t *testing.T) {
	names := systemFontFamilies()
	if len(names) == 0 {
		t.Fatal("no screen fonts reported by Windows")
	}
	seen := make(map[string]bool)
	for _, name := range names {
		key := strings.ToLower(name)
		if key == "" || strings.HasPrefix(key, "@") || seen[key] {
			t.Fatalf("unexpected font family %q", name)
		}
		seen[key] = true
	}
	t.Logf("found %d distinct font families", len(names))
}

// TestFontFamilyFilter checks Unicode names, aliases, style duplicates and symbol-only fonts.
func TestFontFamilyFilter(t *testing.T) {
	names := make(map[string]string)
	for _, name := range []string{"宋体", "@宋体", "Example", "EXAMPLE", "Symbols", ""} {
		var font w32.LOGFONT
		if name == "Symbols" {
			font.CharSet = w32.SYMBOL_CHARSET
		}
		u16, err := windows.UTF16FromString(name)
		if err != nil {
			t.Fatal(err)
		}
		copy(font.FaceName[:], u16)
		collectFontFamily(&font, 0, 0, &names)
	}
	if len(names) != 2 || names["宋体"] != "宋体" || names["example"] == "" {
		t.Fatalf("unexpected families %v", names)
	}
}
