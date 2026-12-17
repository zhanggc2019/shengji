package minutes

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"runtime"

	"github.com/zhanggc2019/shengji/internal/buildinfo"
	"github.com/zhanggc2019/shengji/internal/update"
)

// about exposes the build version and the project's documentation and release links.
func about(w http.ResponseWriter, _ *http.Request) {
	respond(w, http.StatusOK, map[string]any{
		"version":        buildinfo.Version(),
		"notes":          update.BundledNotes(buildinfo.Version()),
		"github_url":     buildinfo.ProjectURL,
		"help_url":       buildinfo.HelpURL,
		"releases_url":   "https://github.com/" + buildinfo.ReleaseRepository() + "/releases",
		"update_support": runtime.GOOS == "windows",
	})
}

// checkUpdate reports release metadata without downloading or starting an installer.
func checkUpdate(w http.ResponseWriter, r *http.Request) {
	if runtime.GOOS != "windows" {
		fail(w, http.StatusNotImplemented, "请通过 GitHub Releases 查看可用版本。")
		return
	}
	installer, err := update.Current(r.Context(), r.URL.Query().Get("refresh") == "1")
	var networkError *url.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		fail(w, http.StatusGatewayTimeout, "检查更新超时。请确认网络能访问 GitHub，再重试。")
	case errors.As(err, &networkError):
		fail(w, http.StatusBadGateway, "无法访问 GitHub。请检查网络连接后重试。")
	case err != nil:
		fail(w, http.StatusBadGateway, err.Error())
	case installer == nil:
		respond(w, http.StatusOK, map[string]bool{"available": false})
	default:
		respond(w, http.StatusOK, map[string]any{
			"available":   true,
			"version":     installer.Version,
			"release_url": installer.ReleaseURL,
			"notes":       installer.Notes,
		})
	}
}
