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
	url, _ := startApp(t, binary)
	_, edge := launchEdge(t)
	page, err := edge.NewPage(pw.BrowserNewPageOptions{Viewport: &pw.Size{Width: 360, Height: 640}})
	must(t, err)
	const releaseURL = "https://github.com/zhanggc2019/shengji/releases/tag/v9.9.9"
	var checks atomic.Int32
	must(t, page.Route("**/api/update*", func(route pw.Route) {
		status, body := http.StatusOK, `{"available":true,"version":"9.9.9","release_url":"`+releaseURL+`"}`
		if strings.HasSuffix(route.Request().URL(), "?refresh=1") {
			if checks.Add(1) == 1 {
				status, body = http.StatusBadGateway, `{"error":"无法访问 GitHub。请检查网络连接后重试。"}`
			} else {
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
	menu := page.Locator("#help-menu")
	must(t, menu.Locator("summary").Click())
	must(t, expect(role(menu, "link", "GitHub 项目", true)).ToHaveAttribute("href", "https://github.com/zhanggc2019/shengji"))
	must(t, role(menu, "button", "使用帮助", true).Click())
	help := page.Locator("#help-dialog")
	must(t, expect(help).ToContainText("回听与导出"))
	must(t, expect(role(help, "link", "在线使用指南", true)).ToBeVisible())
	must(t, role(help, "button", "关闭", true).Click())
	must(t, role(page.Locator("#update-notice"), "button", "查看更新", true).Click())
	about := page.Locator("#about-dialog")
	must(t, expect(about.Locator("#about-version")).ToContainText("当前版本 v"))
	must(t, expect(about.Locator("#update-release")).ToHaveAttribute("href", releaseURL))
	check := role(about, "button", "检查更新", true)
	must(t, check.Click())
	must(t, expect(about.Locator("#update-status")).ToContainText("无法访问 GitHub"))
	must(t, check.Click())
	must(t, expect(about.Locator("#update-status")).ToHaveText("当前没有可用更新。"))
	must(t, expect(page.Locator("#update-notice")).ToBeHidden())
}
