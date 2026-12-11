//go:build windows && !server

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/zhanggc2019/shengji/internal/update"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type desktopUpdater struct {
	ctx       context.Context
	directory string
	mu        sync.Mutex
	view      updateView
	path      string
}

type updateView struct {
	Revision   uint64 `json:"revision"`
	CanInstall bool   `json:"can_install"`
	Phase      string `json:"phase"`
	Version    string `json:"version,omitempty"`
	Received   int64  `json:"received,omitempty"`
	Total      int64  `json:"total,omitempty"`
	Error      string `json:"error,omitempty"`
}

// registeredInstallDir ensures a silent upgrade replaces the running installation.
func registeredInstallDir() string {
	executable, err := os.Executable()
	if err != nil || !strings.EqualFold(filepath.Base(executable), "Shengji.exe") {
		return ""
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\OddMeta\Shengji`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return ""
	}
	defer key.Close()
	dir := filepath.Dir(executable)
	saved, _, err := key.GetStringValue("InstallDir")
	if err != nil || !strings.EqualFold(filepath.Clean(saved), dir) {
		return ""
	}
	return dir
}

// updatePage checks the full origin and the workspace entry point for privileged WebView messages.
func updatePage(source, origin string) bool {
	page, err := url.Parse(source)
	return err == nil && page.User == nil && page.Scheme+"://"+page.Host == origin && (page.Path == "/" || page.Path == "")
}

// handleUpdateMessage accepts updater commands from the app's WebView, never from the shared HTTP service.
func (session *desktopSession) handleUpdateMessage(window application.Window, message string, source *application.OriginInfo) {
	if window != session.window.Load() || source == nil || !updatePage(source.Origin, session.origin) || !updatePage(source.TopOrigin, session.origin) {
		return
	}
	switch message {
	case "shengji:update:status":
		session.publishUpdate()
	case "shengji:update:download":
		session.downloadUpdate()
	case "shengji:update:install":
		session.installUpdate()
	}
}

// publishUpdate sends a snapshot to the active workspace after navigation or a state change.
func (session *desktopSession) publishUpdate() {
	updater := &session.updater
	updater.mu.Lock()
	view := updater.view
	updater.mu.Unlock()
	if window := session.window.Load(); window != nil {
		body, _ := json.Marshal(view)
		window.ExecJS(fmt.Sprintf(`if (location.origin === %q && typeof receiveDesktopUpdate === "function") receiveDesktopUpdate(%s);`, session.origin, body))
	}
}

// downloadUpdate stages an asset for this build and reports progress to the workspace.
func (session *desktopSession) downloadUpdate() {
	u := &session.updater
	u.mu.Lock()
	if !u.view.CanInstall || u.ctx.Err() != nil || u.path != "" || u.view.Phase == "downloading" || u.view.Phase == "installing" {
		u.mu.Unlock()
		return
	}
	u.view = updateView{Revision: u.view.Revision + 1, CanInstall: true, Phase: "downloading"}
	u.mu.Unlock()
	session.publishUpdate()
	installer, err := update.Current(u.ctx, false)
	var path string
	if err == nil && installer == nil {
		err = errors.New("当前没有可用更新，请重新检查。")
	}
	if err == nil {
		ctx, cancel := context.WithTimeout(u.ctx, 10*time.Minute)
		defer cancel()
		path, err = installer.Download(ctx, func(received, total int64) {
			u.mu.Lock()
			u.view.Revision++
			u.view.Version, u.view.Received, u.view.Total = installer.Version, received, total
			u.mu.Unlock()
			session.publishUpdate()
		})
	}
	u.mu.Lock()
	if u.ctx.Err() != nil {
		u.mu.Unlock()
		if path != "" {
			update.Remove(path)
		}
		return
	}
	u.view.Revision++
	if err != nil {
		log.Printf("下载声记更新失败: %v", err)
		u.view.Phase, u.view.Error = "failed", "下载或校验更新失败，请检查网络和磁盘空间后重试。"
	} else {
		u.path = path
		u.view.Phase, u.view.Version = "ready", installer.Version
	}
	u.mu.Unlock()
	session.publishUpdate()
}

// installUpdate starts one verified installer and then lets the app flush the library and exit.
func (session *desktopSession) installUpdate() {
	u := &session.updater
	u.mu.Lock()
	if u.ctx.Err() != nil || u.view.Phase != "ready" || u.path == "" {
		u.mu.Unlock()
		return
	}
	u.view.Revision++
	u.view.Phase, u.view.Error = "installing", ""
	cmd, err := updaterCommand(u.path, u.directory)
	if err == nil {
		err = cmd.Start()
	}
	if err == nil {
		_ = cmd.Process.Release()
		u.path = ""
	} else {
		log.Printf("启动声记更新失败: %v", err)
		u.view.Phase, u.view.Error = "ready", "无法启动安装程序，请重试或前往发布页下载安装包。"
	}
	u.mu.Unlock()
	session.publishUpdate()
	if err == nil {
		session.app.Quit()
	}
}

// updaterCommand preserves the installed location and the original start options on restart.
func updaterCommand(installer, directory string) (*exec.Cmd, error) {
	args := windows.ComposeCommandLine(os.Args[1:])
	workingDir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	// NSIS stores environment values in fixed-size strings.
	launchLine := `"` + filepath.Join(directory, "Shengji.exe") + `" ` + args
	if units, _ := windows.UTF16FromString(launchLine); len(units) > 1024 {
		return nil, errors.New("重启命令超过安装程序支持的长度")
	}
	if units, _ := windows.UTF16FromString(workingDir); len(units) > 1024 {
		return nil, errors.New("工作目录超过安装程序支持的长度")
	}
	cmd := exec.Command(installer)
	cmd.Env = append(os.Environ(), "SHENGJI_UPDATE_ARGS="+args, "SHENGJI_UPDATE_CWD="+workingDir)
	// NSIS requires /D to be last and unquoted, including when the directory contains spaces.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CmdLine: windows.ComposeCommandLine([]string{
		installer, "/S", "/SHENGJI_PID=" + strconv.Itoa(os.Getpid()), "/SHENGJI_RESTART",
	}) + " /D=" + directory}
	return cmd, nil
}

// closeUpdate removes an installer that was downloaded but never handed off to Windows.
func (session *desktopSession) closeUpdate() {
	u := &session.updater
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.path != "" {
		update.Remove(u.path)
		u.path = ""
	}
}
