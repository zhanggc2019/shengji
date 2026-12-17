//go:build windows && !server

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

type shortcutRegistry interface {
	Register(string, func()) error
	Unregister(string) error
}

type shortcutPreference struct {
	Keys  string `json:"keys"`
	Scope string `json:"scope"`
}

type desktopShortcuts struct {
	mu         sync.Mutex
	path       string
	registry   shortcutRegistry
	open       func()
	current    shortcutPreference
	registered string
	warning    string
}

var liveKeyPattern = regexp.MustCompile(`^(Ctrl\+Alt|Ctrl\+Shift|Alt\+Shift|Ctrl\+Alt\+Shift)\+([A-Z0-9]|F([1-9]|10|11))$`)

// valid limits persisted shortcuts and WebView messages to the combinations offered in the editor.
func (p shortcutPreference) valid() bool {
	return (p.Scope == "global" || p.Scope == "window" || p.Scope == "off") && liveKeyPattern.MatchString(p.Keys)
}

// start restores the library's preference before the main WebView opens, including an explicit opt-out.
func (s *desktopShortcuts) start(registry shortcutRegistry, open func()) {
	s.registry, s.open = registry, open
	s.current = shortcutPreference{Keys: "Ctrl+Alt+R", Scope: "global"}
	raw, err := os.ReadFile(s.path)
	if !errors.Is(err, os.ErrNotExist) {
		var saved shortcutPreference
		if err != nil || json.Unmarshal(raw, &saved) != nil || !saved.valid() {
			s.current.Scope = "off"
			s.warning = "无法读取快捷键设置，已暂停快捷键。请重新设置。"
			return
		}
		s.current = saved
	}
	if s.current.Scope == "global" {
		if err := registry.Register(s.current.Keys, open); err != nil {
			s.warning = s.current.Keys + " 已被占用或无法注册。请更换组合，或释放后重新保存。"
			return
		}
		s.registered = s.current.Keys
	}
}

// persist replaces the file only after the complete configuration has been written and closed.
func (p shortcutPreference) persist(path string) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".shortcuts-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// apply reserves the replacement before releasing the previous key, so a conflict leaves it working.
func (s *desktopShortcuts) apply(next shortcutPreference) string {
	if !next.valid() {
		return "快捷键组合无效，请重新选择。"
	}
	target := ""
	if next.Scope == "global" {
		target = next.Keys
	}
	reserved := target != "" && target != s.registered
	if reserved {
		if err := s.registry.Register(target, s.open); err != nil {
			return target + " 已被占用或无法注册，请换一个组合。原设置已保留。"
		}
	}
	if err := next.persist(s.path); err != nil {
		if reserved {
			_ = s.registry.Unregister(target)
		}
		return "无法写入快捷键设置，请检查会议库目录的写入权限。"
	}
	s.warning = ""
	if s.registered != "" && target != s.registered {
		if err := s.registry.Unregister(s.registered); err != nil {
			s.warning = "旧快捷键未能正常释放，请重启声记。"
		}
	}
	s.current, s.registered = next, target
	return ""
}

// handleShortcut replies only to the main window after the origin and sender checks in handleDesktopMessage.
func (session *desktopSession) handleShortcut(action string) {
	s := &session.shortcuts
	s.mu.Lock()
	defer s.mu.Unlock()
	var failure string
	if raw, ok := strings.CutPrefix(action, "save:"); ok {
		var next shortcutPreference
		if len(raw) > 256 || json.Unmarshal([]byte(raw), &next) != nil {
			failure = "快捷键设置无效。"
		} else {
			failure = s.apply(next)
		}
	} else if action != "status" {
		return
	}
	data, _ := json.Marshal(struct {
		shortcutPreference
		Registered bool   `json:"registered"`
		Saving     bool   `json:"saving"`
		Error      string `json:"error,omitempty"`
		Warning    string `json:"warning,omitempty"`
	}{s.current, s.registered != "", action != "status", failure, s.warning})
	if window := session.window.Load(); window != nil {
		window.ExecJS(fmt.Sprintf(`if (location.origin === %q && typeof receiveShortcutSettings === "function") receiveShortcutSettings(%s);`, session.origin, data))
	}
}
