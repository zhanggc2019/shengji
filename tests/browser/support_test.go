package browser

import (
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	pw "github.com/mxschmitt/playwright-go"
)

// TestHelpAndUpdates verifies the help menu and release notices with deterministic update responses.
func TestHelpAndUpdates(t *testing.T) {
	if *binaryPath == "" {
		t.Skip("use -args -binary <path> to enable browser acceptance")
	}
	binary, err := filepath.Abs(*binaryPath)
	must(t, err)
	url, _ := startApp(t, binary, false)
	_, edge := launchEdge(t)
	page, err := edge.NewPage(pw.BrowserNewPageOptions{Viewport: &pw.Size{Width: 360, Height: 640}})
	must(t, err)
	const releaseURL = "https://github.com/zhanggc2019/shengji/releases/tag/v9.9.9"
	var checks atomic.Int32
	must(t, page.Route("**/api/update*", func(route pw.Route) {
		status, body := http.StatusOK, `{"available":true,"version":"9.9.9","release_url":"`+releaseURL+`","notes":["支持分轨回听","优化字幕预览","<em>纯文本</em>"]}`
		if strings.HasSuffix(route.Request().URL(), "?refresh=1") {
			switch checks.Add(1) {
			case 1:
				status, body = http.StatusBadGateway, `{"error":"无法访问 GitHub。请检查网络连接后重试。"}`
			case 2:
				status, body = http.StatusBadGateway, `{"error":"GitHub 返回 HTTP 403"}`
			case 3:
				body = `{"available":true,"version":"9.9.10","release_url":"https://github.com/zhanggc2019/shengji/releases/tag/v9.9.10"}`
			default:
				body = `{"available":false}`
			}
		}
		if err := route.Fulfill(pw.RouteFulfillOptions{Status: pw.Int(status), ContentType: pw.String("application/json"), Body: body}); err != nil {
			t.Errorf("update fixture: %v", err)
		}
	}))
	_, err = page.Goto(url)
	must(t, err)
	must(t, expect(page.Locator("#update-announcement")).ToHaveText("发现新版本 v9.9.9"))
	version := page.Locator("#sidebar-version")
	dot := version.Locator("#version-dot")
	about := page.Locator("#about-dialog")
	must(t, page.Locator("#library-toggle").Click())
	must(t, expect(dot).ToBeVisible())
	must(t, expect(version).ToHaveAttribute("title", "发现新版本 v9.9.9"))
	must(t, version.Click())
	must(t, expect(about).ToBeVisible())
	installed, err := about.Locator("#about-version").TextContent()
	must(t, err)
	must(t, expect(version).ToHaveText(strings.TrimPrefix(installed, "当前版本 ")))
	must(t, role(about, "button", "关闭", true).Click())
	menu := page.Locator("#help-menu")
	must(t, menu.Locator("summary").Click())
	must(t, expect(role(menu, "link", "GitHub 项目", true)).ToHaveAttribute("href", "https://github.com/zhanggc2019/shengji"))
	must(t, role(menu, "button", "使用帮助", true).Click())
	help := page.Locator("#help-dialog")
	must(t, expect(help).ToContainText("回听与导出"))
	must(t, expect(role(help, "link", "在线使用指南", true)).ToBeVisible())
	must(t, role(help, "button", "关闭", true).Click())
	must(t, role(page.Locator("#update-notice"), "button", "查看更新", true).Click())
	must(t, expect(about.Locator("#about-version")).ToContainText("当前版本 v"))
	must(t, expect(about.Locator("#update-release")).ToHaveAttribute("href", releaseURL))
	notes := about.Locator("#update-notes")
	must(t, expect(notes.Locator("li")).ToHaveText([]string{"支持分轨回听", "优化字幕预览", "<em>纯文本</em>"}))
	must(t, expect(notes.Locator("em")).ToHaveCount(0))
	must(t, expect(role(about, "link", "前往发布页下载", true)).ToBeVisible())
	must(t, expect(about.Locator("#install-update")).ToBeHidden())
	checkDesktopUpdateScreen(t, page, about)
	check := role(about, "button", "检查更新", true)
	must(t, check.Click())
	must(t, expect(about.Locator("#update-status")).ToContainText("无法访问 GitHub"))
	must(t, expect(notes).ToBeHidden())
	must(t, check.Click())
	must(t, expect(about.Locator("#update-status")).ToContainText("版本历史"))
	must(t, expect(about.Locator("#update-error p")).ToBeHidden())
	must(t, about.Locator("#update-error summary").Click())
	must(t, expect(about.Locator("#update-error p")).ToHaveText("GitHub 返回 HTTP 403"))
	must(t, check.Click())
	must(t, expect(about.Locator("#update-status")).ToContainText("v9.9.10"))
	must(t, expect(notes).ToBeHidden())
	must(t, expect(about.Locator("#update-release")).ToBeVisible())
	must(t, check.Click())
	must(t, expect(about.Locator("#update-status")).ToHaveText("当前没有可用更新。"))
	must(t, expect(about.Locator("#update-error")).ToBeHidden())
	must(t, expect(page.Locator("#update-notice")).ToBeHidden())
	_, err = page.Evaluate(`() => {
		appUpdate.currentNotes = ["本机更新说明"];
		appUpdate.error = "无法访问 GitHub";
		renderAppUpdate();
	}`)
	must(t, err)
	must(t, expect(notes.Locator("h4")).ToHaveText("当前版本更新内容"))
	must(t, expect(notes.Locator("li")).ToHaveText("本机更新说明"))
	must(t, role(about, "button", "关闭", true).Click())
	must(t, page.SetViewportSize(980, 680))
	must(t, expect(version).ToBeVisible())
	must(t, expect(dot).ToBeHidden())
	must(t, expect(version).ToHaveAttribute("title", "关于与更新"))
	must(t, version.Press("Enter"))
	must(t, expect(about).ToBeVisible())
}

// checkDesktopUpdateScreen verifies progress, restart protection and the one-click handoff.
func checkDesktopUpdateScreen(t *testing.T, page pw.Page, about pw.Locator) {
	t.Helper()
	_, err := page.WaitForFunction("() => state.online && state.initialized && !state.busy", nil)
	must(t, err)
	_, err = page.Evaluate(`() => {
		window.updateRequests = [];
		window.chrome.webview = {postMessage(message) { window.updateRequests.push(message); }};
		receiveDesktopUpdate({revision: 1, can_install: true, phase: "idle"});
	}`)
	must(t, err)
	install := role(about, "button", "立即更新", true)
	must(t, expect(role(about, "link", "完整发布说明", true)).ToBeVisible())
	must(t, expect(about.Locator("#update-notes")).ToBeVisible())
	must(t, install.Click())
	checkPageCondition(t, page, `window.updateRequests.at(-1) === "shengji:update:download"`)
	_, err = page.Evaluate(`receiveDesktopUpdate({revision: 2, can_install: true, phase: "downloading", version: "9.9.9", received: 50, total: 100})`)
	must(t, err)
	must(t, expect(about.Locator("#update-progress")).ToHaveAttribute("value", "50"))
	must(t, expect(about.Locator("#update-notes")).ToBeVisible())
	_, err = page.Evaluate(`() => {
		state.noteDrafts.set("fixture", "未保存笔记");
		receiveDesktopUpdate({revision: 3, can_install: true, phase: "ready", version: "9.9.9"});
	}`)
	must(t, err)
	restart := role(about, "button", "重启并更新", true)
	must(t, expect(restart).ToBeDisabled())
	must(t, expect(about.Locator("#update-status")).ToContainText("请先保存正在编辑的笔记"))
	checkPageCondition(t, page, `!window.updateRequests.includes("shengji:update:install")`)
	_, err = page.Evaluate(`() => { state.noteDrafts.delete("fixture"); renderControls(); }`)
	must(t, err)
	must(t, restart.Click())
	checkPageCondition(t, page, `window.updateRequests.at(-1) === "shengji:update:install"`)
	_, err = page.Evaluate(`receiveDesktopUpdate({revision: 4, can_install: true, phase: "failed", error: "下载更新失败。"})`)
	must(t, err)
	must(t, role(about, "button", "重试更新", true).Click())
	_, err = page.Evaluate(`receiveDesktopUpdate({revision: 5, can_install: true, phase: "ready", version: "9.9.9"})`)
	must(t, err)
	checkPageCondition(t, page, `window.updateRequests.slice(-2).join() === "shengji:update:download,shengji:update:install"`)
	must(t, page.SetViewportSize(360, 300))
	checkPageCondition(t, page, `(() => {
		const dialog = document.querySelector('#about-dialog');
		const bounds = dialog.getBoundingClientRect();
		const bar = document.querySelector('.topbar');
		return bounds.left >= 0 && bounds.right <= innerWidth && bounds.top >= 0 && bounds.bottom <= innerHeight && bar.scrollWidth <= bar.clientWidth;
	})()`)
	_, err = page.Evaluate(`receiveDesktopUpdate({revision: 6, can_install: false, phase: "idle"})`)
	must(t, err)
}
