package browser

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	pw "github.com/mxschmitt/playwright-go"
)

// TestQuickLiveShortcut intercepts capture and download requests so no microphone or model is needed.
func TestQuickLiveShortcut(t *testing.T) {
	if *binaryPath == "" {
		t.Skip("use -args -binary <path> to enable browser acceptance")
	}
	binary, err := filepath.Abs(*binaryPath)
	must(t, err)
	url, _ := startApp(t, binary, false)
	_, edge := launchEdge(t)
	page, err := edge.NewPage()
	must(t, err)
	_, err = page.Goto(url)
	must(t, err)
	start := page.Locator("#quick-live-start")
	must(t, expect(start).ToBeEnabled())
	must(t, expect(start).ToHaveAttribute("aria-keyshortcuts", "Control+Alt+R"))
	selectValue(t, page.Locator("#quick-source"), "mic")
	var attempts atomic.Int32
	var installed atomic.Bool
	var result atomic.Value
	must(t, page.Route("**/api/audio/live", func(route pw.Route) {
		attempts.Add(1)
		if payload, err := route.Request().PostData(); err != nil || !strings.Contains(payload, `"system_audio":false`) {
			t.Errorf("unexpected recording source: %s, %v", payload, err)
		}
		status, body := http.StatusConflict, `{"code":"sensevoice_required","error":"需要 SenseVoice"}`
		if installed.Load() {
			status, body = http.StatusCreated, result.Load().(string)
		}
		if err := route.Fulfill(pw.RouteFulfillOptions{ContentType: pw.String("application/json"), Status: pw.Int(status), Body: body}); err != nil {
			t.Errorf("quick start: %v", err)
		}
	}))
	must(t, page.Route("**/api/asr/models/sensevoice", func(route pw.Route) {
		body := `{"state":"missing"}`
		if route.Request().Method() == http.MethodPost {
			installed.Store(true)
			body = `{"state":"ready"}`
		}
		if err := route.Fulfill(pw.RouteFulfillOptions{ContentType: pw.String("application/json"), Body: body}); err != nil {
			t.Errorf("model setup: %v", err)
		}
	}))
	const shortcut = "Control+Alt+r"
	must(t, page.Keyboard().Press(shortcut))
	dialog := page.Locator("#quick-live-dialog")
	must(t, expect(dialog).ToBeVisible())
	must(t, expect(page.Locator("#meeting-dialog")).ToBeHidden())
	must(t, page.Keyboard().Press(shortcut))
	response := request(t, http.MethodPost, url+"/api/meetings", map[string]string{"title": "实时转录测试"}, http.StatusCreated)
	var meeting struct{ ID string }
	must(t, json.NewDecoder(response.Body).Decode(&meeting))
	must(t, response.Body.Close())
	result.Store(`{"meeting_id":"` + meeting.ID + `"}`)
	must(t, page.Locator("#quick-live-download").Click())
	must(t, expect(page.Locator("#quick-live-ready")).ToBeVisible())
	if attempts.Load() != 1 {
		t.Fatal("model setup or modal shortcut unexpectedly started recording")
	}
	must(t, page.Locator("#quick-live-ready").Click())
	must(t, expect(page.Locator("#title")).ToHaveText("实时转录测试"))
	must(t, expect(role(page.Locator(".source-choices"), "radio", "仅麦克风", true)).ToBeChecked())
	must(t, start.Click())
	_, err = page.WaitForFunction("() => !state.busy", nil)
	must(t, err)
	if attempts.Load() != 3 {
		t.Fatalf("expected one attempt per action, got %d", attempts.Load())
	}
}

// TestLiveDraftReview checks recovery labels, timestamp navigation and the saved copy after refinement.
func TestLiveDraftReview(t *testing.T) {
	if *binaryPath == "" {
		t.Skip("use -args -binary <path> to enable browser acceptance")
	}
	binary, err := filepath.Abs(*binaryPath)
	must(t, err)
	url, _ := startApp(t, binary, false)
	response := request(t, http.MethodPost, url+"/api/meetings", map[string]string{"title": "初稿校对"}, 201)
	var m map[string]any
	must(t, json.NewDecoder(response.Body).Decode(&m))
	must(t, response.Body.Close())
	m["has_audio"], m["duration"], m["recording"] = true, 2, "recovered"
	m["live_count"], m["live_incomplete"] = 1, true
	line := map[string]any{"source": "system", "speaker": "远端", "start": 1, "end": 1.8, "text": "上一版原文"}
	m["segments"] = []any{line}
	draft, err := json.Marshal(m)
	must(t, err)
	archive, err := json.Marshal(m["segments"])
	must(t, err)
	m["segments"] = []any{map[string]any{"start": 1, "end": 1.8, "text": "正式转录结果"}}
	m["transcription_source"] = map[string]any{"label": "Paraformer"}
	m["restore_job"] = 1
	final, err := json.Marshal(m)
	must(t, err)
	_, edge := launchEdge(t)
	page, err := edge.NewPage()
	must(t, err)
	var refined atomic.Bool
	pattern := "**/api/meetings/" + m["id"].(string)
	must(t, page.Route(pattern, func(route pw.Route) {
		body := draft
		if refined.Load() {
			body = final
		}
		if err := route.Fulfill(pw.RouteFulfillOptions{ContentType: pw.String("application/json"), Body: body}); err != nil {
			t.Error(err)
		}
	}))
	must(t, page.Route(pattern+"/audio", func(route pw.Route) {
		if err := route.Fulfill(pw.RouteFulfillOptions{ContentType: pw.String("audio/wav"), Body: audioFixture().Buffer}); err != nil {
			t.Error(err)
		}
	}))
	must(t, page.Route(pattern+"/live-draft", func(route pw.Route) {
		if err := route.Fulfill(pw.RouteFulfillOptions{ContentType: pw.String("application/json"), Body: archive}); err != nil {
			t.Error(err)
		}
	}))
	_, err = page.Goto(url)
	must(t, err)
	must(t, expect(page.Locator("#draft-status")).ToContainText("实时初稿 · 已保存 1 段"))
	must(t, expect(page.Locator("#draft-status")).ToContainText("字幕可能不完整"))
	must(t, expect(page.Locator("#transcript")).ToContainText("上一版原文"))
	refined.Store(true)
	_, err = page.Reload()
	must(t, err)
	must(t, expect(page.Locator("#transcript")).ToContainText("正式转录结果"))
	must(t, page.Locator("#draft-review").Click())
	must(t, expect(page.Locator("#draft-lines")).ToContainText("远端　上一版原文"))
	must(t, page.Locator("#draft-lines button").Click())
	must(t, expect(page.Locator("#draft-dialog")).ToBeHidden())
	_, err = page.WaitForFunction("() => document.querySelector('#audio-player').currentTime >= 1", nil)
	must(t, err)
	must(t, page.Locator("#transcription-history summary").Click())
	must(t, page.Locator("#restore-transcript").Click())
	must(t, expect(page.Locator("#confirm-action")).ToHaveText("确认恢复"))
}

// TestShortcutManagement changes the browser shortcut without opening the microphone or downloading a model.
func TestShortcutManagement(t *testing.T) {
	if *binaryPath == "" {
		t.Skip("use -args -binary <path> to enable browser acceptance")
	}
	binary, err := filepath.Abs(*binaryPath)
	must(t, err)
	url, _ := startApp(t, binary, false)
	_, edge := launchEdge(t)
	page, err := edge.NewPage()
	must(t, err)
	var calls atomic.Int32
	must(t, page.Route("**/api/audio/live", func(route pw.Route) {
		calls.Add(1)
		if err := route.Fulfill(pw.RouteFulfillOptions{Status: pw.Int(409), ContentType: pw.String("application/json"), Body: `{"error":"测试快捷键"}`}); err != nil {
			t.Errorf("shortcut fixture: %v", err)
		}
	}))
	_, err = page.Goto(url)
	must(t, err)
	start, dialog := page.Locator("#quick-live-start"), page.Locator("#shortcut-dialog")
	settings := openSettings(t, page)
	must(t, role(settings, "button", "快捷键管理", true).Click())
	must(t, expect(dialog).ToBeVisible())
	must(t, page.Keyboard().Press("Control+Alt+k"))
	must(t, expect(dialog.GetByLabel("主键")).ToHaveValue("K"))
	must(t, page.Locator("#shortcut-save").Click())
	must(t, expect(settings).ToBeVisible())
	must(t, role(settings, "button", "取消", true).Click())
	must(t, expect(start).ToHaveAttribute("aria-keyshortcuts", "Control+Alt+K"))
	_, err = page.Reload()
	must(t, err)
	must(t, expect(start).ToBeEnabled())
	must(t, expect(start).ToContainText("Ctrl+Alt+K"))
	must(t, page.Keyboard().Press("Control+Alt+r"))
	must(t, page.Keyboard().Press("Control+Alt+k"))
	must(t, expect(page.Locator("#notice")).ToHaveText("测试快捷键"))
	if calls.Load() != 1 {
		t.Fatalf("expected exactly one call after rebinding, got %d", calls.Load())
	}
	menu := page.Locator("#help-menu")
	must(t, menu.Locator("summary").Click())
	must(t, role(menu, "button", "快捷键管理", true).Click())
	selectValue(t, dialog.GetByLabel("生效范围"), "off")
	must(t, page.Locator("#shortcut-save").Click())
	must(t, expect(start.Locator("kbd")).ToBeHidden())
	must(t, page.Keyboard().Press("Control+Alt+k"))
	must(t, menu.Locator("summary").Click())
	must(t, role(menu, "button", "快捷键管理", true).Click())
	must(t, page.Locator("#shortcut-reset").Click())
	must(t, page.Locator("#shortcut-save").Click())
	must(t, expect(start).ToHaveAttribute("aria-keyshortcuts", "Control+Alt+R"))
	if calls.Load() != 1 {
		t.Fatal("disabled shortcut triggered recording")
	}
}

// checkFontSettings verifies the native Windows list or a deterministic browser permission response.
func checkFontSettings(t *testing.T, page pw.Page, desktop bool) {
	t.Helper()
	if !desktop {
		_, err := page.Evaluate(`() => {
			window.queryLocalFonts = async () => ["Arial", "Arial", "KaiTi"].map(family => ({family}));
		}`)
		must(t, err)
	}
	settings := openSettings(t, page)
	must(t, expect(settings.Locator("#appearance-density")).ToHaveValue("comfort"))
	selectValue(t, settings.Locator("#appearance-density"), "compact")
	must(t, expect(settings.Locator("#reading-preview")).ToHaveAttribute("data-density", "compact"))
	must(t, expect(page.Locator("html")).ToHaveAttribute("data-density", "comfort"))
	editor := page.Locator("#font-dialog")
	list, search := editor.GetByLabel("系统字体", pw.LocatorGetByLabelOptions{Exact: pw.Bool(true)}), editor.GetByLabel("搜索系统字体")
	must(t, role(settings, "button", "字体设置", true).Click())
	must(t, expect(editor.Locator("#font-status")).ToContainText("本机可用字体"))
	if !desktop {
		must(t, expect(list.Locator("option")).ToHaveCount(3))
		must(t, search.Fill("楷体"))
		must(t, expect(list).ToHaveValue("KaiTi"))
	}
	must(t, search.Fill("no-such-font-12345"))
	must(t, expect(editor.Locator("#font-save")).ToBeDisabled())
	must(t, search.Fill("arial"))
	selectValue(t, list, "Arial")
	checkPageCondition(t, page, `() => getComputedStyle(document.querySelector("#font-preview")).fontFamily.startsWith("Arial") &&
		!getComputedStyle(document.body).fontFamily.startsWith("Arial")`)
	must(t, role(editor, "button", "取消", true).Click())
	must(t, expect(settings).ToBeVisible())
	must(t, role(settings, "button", "字体设置", true).Click())
	must(t, expect(list).ToHaveValue(""))
	selectValue(t, list, "Arial")
	must(t, editor.Locator("#font-save").Click())
	must(t, expect(settings.Locator("#appearance-font")).ToContainText("Arial"))
	must(t, role(settings, "button", "保存", true).Click())
	must(t, expect(settings).ToBeHidden())
	_, err := page.Reload()
	must(t, err)
	must(t, expect(page.Locator("#current-font")).ToHaveText("Arial"))
	must(t, expect(page.Locator("html")).ToHaveAttribute("data-density", "compact"))
	must(t, expect(page.Locator(".segment p").First()).ToHaveCSS("line-height", "24px"))
	must(t, expect(page.Locator("#notes")).ToHaveCSS("line-height", "28px"))
	checkPageCondition(t, page, `() => ["body","#notes","#summary","#caption-lines","#float-text"].every(selector =>
		getComputedStyle(document.querySelector(selector)).fontFamily.startsWith("Arial"))`)
	if !desktop {
		_, err = page.Evaluate(`() => { window.queryLocalFonts = async () => []; }`)
		must(t, err)
	}
	menu := page.Locator("#display-menu")
	must(t, menu.Locator("summary").Click())
	must(t, menu.Locator(`[name="density"][value="loose"]`).Check())
	must(t, expect(page.Locator(".segment p").First()).ToHaveCSS("line-height", "28px"))
	must(t, menu.Locator(`[name="density"][value="comfort"]`).Check())
	must(t, expect(page.Locator(".segment p").First()).ToHaveCSS("line-height", "26px"))
	must(t, role(menu, "button", "字体设置", true).Click())
	if !desktop {
		must(t, expect(editor.Locator("#font-status")).ToContainText("允许访问本地字体"))
	}
	must(t, expect(list).ToHaveValue("Arial"))
	must(t, editor.Locator("#font-reset").Click())
	must(t, editor.Locator("#font-save").Click())
	must(t, expect(page.Locator("#current-font")).ToHaveText("默认字体"))
	checkPageCondition(t, page, `() => !localStorage.getItem("shengji.fontFamily") &&
		!getComputedStyle(document.body).fontFamily.startsWith("Arial")`)
}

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
