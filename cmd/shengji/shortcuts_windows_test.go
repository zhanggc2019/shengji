//go:build windows && !server

package main

import (
	"errors"
	"path/filepath"
	"testing"
)

type testRegistry map[string]func()

// Register simulates another program owning a combination without touching the user's keyboard.
func (r testRegistry) Register(key string, callback func()) error {
	if _, taken := r[key]; taken {
		return errors.New("in use")
	}
	r[key] = callback
	return nil
}

// Unregister detects double releases in the replacement and rollback paths.
func (r testRegistry) Unregister(key string) error {
	if _, ok := r[key]; !ok {
		return errors.New("not registered")
	}
	delete(r, key)
	return nil
}

// TestShortcutPreferences verifies conflict handling, rollback, persistence and opt-out across restarts.
func TestShortcutPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shortcuts.json")
	s := desktopShortcuts{path: path}
	keys := testRegistry{"Ctrl+Shift+K": nil}
	s.start(keys, func() {})
	if keys["Ctrl+Alt+R"] == nil || s.warning != "" {
		t.Fatal("default key not registered")
	}
	for _, next := range []shortcutPreference{
		{"Ctrl+Shift+K", "global"}, {"Ctrl+R", "global"}, {"Ctrl+Alt+K", "unknown"},
	} {
		if s.apply(next) == "" || keys["Ctrl+Alt+R"] == nil {
			t.Fatalf("lost old binding after rejected change: %+v", next)
		}
	}
	next := shortcutPreference{"Ctrl+Alt+Shift+F10", "global"}
	s.path = filepath.Join(t.TempDir(), "missing", "shortcuts.json")
	if s.apply(next) == "" || keys[next.Keys] != nil || keys["Ctrl+Alt+R"] == nil {
		t.Fatal("failed write did not roll back")
	}
	s.path = path
	if s.apply(next) != "" || keys[next.Keys] == nil || keys["Ctrl+Alt+R"] != nil {
		t.Fatal("replacement did not take effect")
	}
	reopened := desktopShortcuts{path: path}
	reopened.start(testRegistry{next.Keys: nil}, func() {})
	if reopened.current != next || reopened.warning == "" || reopened.registered != "" {
		t.Fatal("startup conflict not reported")
	}
	for _, scope := range []string{"window", "off", "global"} {
		next.Scope = scope
		if message := s.apply(next); message != "" {
			t.Fatal(message)
		}
		restored := desktopShortcuts{path: path}
		restored.start(testRegistry{}, func() {})
		if restored.current != next || (restored.registered != "") != (scope == "global") || (keys[next.Keys] != nil) != (scope == "global") {
			t.Fatalf("incorrect shortcut after restart: %+v", next)
		}
	}
}
