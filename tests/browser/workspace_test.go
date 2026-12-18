package browser

import (
	"net/http"
	"os"
	"strings"
	"testing"

	pw "github.com/mxschmitt/playwright-go"
)

const fixtureMeeting = "浏览器验收会议"

// configureProviders selects the local doubles through the same dialog used by operators.
func configureProviders(t *testing.T, page pw.Page, providerURL string) {
	dialog := openSettings(t, page)
	must(t, role(dialog, "button", "录音与会后处理", true).Click())
	processing := dialog.GetByLabel("会后自动处理")
	must(t, expect(processing).ToHaveValue(""))
	selectValue(t, processing, "summary")
	must(t, role(dialog, "button", "转录模型", true).Click())
	provider := dialog.GetByLabel("转录服务", pw.LocatorGetByLabelOptions{Exact: pw.Bool(true)})
	selectValue(t, provider, "sherpa")
	must(t, expect(dialog.GetByLabel("模型保存位置")).ToBeVisible())
	must(t, expect(dialog.GetByLabel("转录 API Key")).ToBeHidden())
	must(t, expect(dialog.GetByLabel("转录模型", pw.LocatorGetByLabelOptions{Exact: pw.Bool(true)})).ToHaveValue("sensevoice"))
	selectValue(t, provider, "openai")
	must(t, expect(dialog.Locator("#after-recording-hint")).ToContainText("录音将自动发送"))
	must(t, dialog.GetByLabel("转录服务地址").Fill(providerURL))
	must(t, dialog.GetByLabel("转录模型", pw.LocatorGetByLabelOptions{Exact: pw.Bool(true)}).Fill("whisper-1"))
	must(t, dialog.GetByLabel("转录 API Key").Fill(fixtureASRKey))
	must(t, role(dialog, "button", "AI 纪要", true).Click())
	must(t, dialog.GetByLabel("摘要服务地址").Fill(providerURL))
	must(t, dialog.GetByLabel("摘要 API Key").Fill(fixtureSummaryKey))
	must(t, role(dialog, "button", "保存", true).Click())
	must(t, expect(dialog).ToBeHidden())
	dialog = openSettings(t, page)
	must(t, expect(dialog.GetByLabel("会后自动处理")).ToHaveValue("summary"))
	must(t, page.Keyboard().Press("Escape"))
}

// checkSharedWorkspace verifies cross-client settings, ASR, editing, summary, downloads, and search.
func checkSharedWorkspace(t *testing.T, page, peer pw.Page, url, providerURL string, audio pw.InputFile) {
	for _, tab := range []pw.Page{page, peer} {
		target := url
		if tab == peer && *desktopRun {
			target = peer.URL()
		}
		_, err := tab.Goto(target, pw.PageGotoOptions{WaitUntil: pw.WaitUntilStateDomcontentloaded})
		must(t, err)
		must(t, expect(tab.Locator("#connection")).ToContainText("已连接"))
		must(t, expect(tab.Locator("#active-asr")).ToHaveText("离线 · SenseVoice （待下载）"))
		must(t, expect(tab.Locator("#active-asr .asr-pending")).ToHaveCSS("white-space", "nowrap"))
	}
	root, dialog := page.Locator("body"), page.Locator("#import-dialog")
	must(t, role(root, "button", "导入音视频", true).Click())
	must(t, expect(dialog.GetByLabel("导入后自动转录")).ToBeDisabled())
	must(t, dialog.GetByLabel("记录名称").Fill(fixtureMeeting))
	must(t, dialog.GetByLabel("音频或视频文件").SetInputFiles(audio))
	must(t, role(dialog, "button", "导入", true).Click())
	must(t, expect(role(root, "heading", fixtureMeeting, true)).ToBeVisible())
	must(t, expect(page.Locator("#player")).ToBeVisible())
	must(t, role(peer.Locator("#meeting-list"), "button", fixtureMeeting).Click())
	must(t, expect(peer.Locator("#player")).ToBeVisible())
	must(t, expect(role(root, "button", "生成转录", true)).ToBeHidden())
	must(t, expect(page.Locator("#transcript-export")).ToBeHidden())
	speakerHint := page.Locator("#transcribe-speaker-hint")
	must(t, expect(speakerHint).ToBeVisible())
	must(t, expect(speakerHint).ToContainText("发言人需手动标注"))
	must(t, page.Locator("#export-menu summary").Click())
	must(t, expect(role(root, "link", "下载音频", true)).ToBeVisible())
	must(t, expect(role(root, "button", "JSON", true)).ToBeVisible())
	must(t, expect(role(root, "button", "Markdown", true)).ToBeHidden())
	must(t, page.Keyboard().Press("Escape"))
	must(t, role(root, "button", "配置转录模型", true).Click())
	must(t, expect(page.Locator("#settings-dialog").GetByLabel("转录模型", pw.LocatorGetByLabelOptions{Exact: pw.Bool(true)})).ToBeFocused())
	must(t, expect(role(page.Locator("#settings-dialog"), "button", "保存", true)).ToBeInViewport())
	must(t, page.Keyboard().Press("Escape"))
	configureProviders(t, page, providerURL)
	must(t, expect(peer.Locator("#active-asr")).ToContainText("OpenAI 兼容 · whisper-1"))
	must(t, expect(speakerHint).ToBeHidden())

	_, err := page.WaitForFunction("() => !state.busy", nil)
	must(t, err)
	job, err := page.ExpectResponse("**/jobs/transcription", func() error {
		return role(root, "button", "生成转录", true).Click()
	})
	must(t, err)
	if job.Status() != http.StatusAccepted {
		t.Fatalf("transcription request returned %d", job.Status())
	}
	checkTimedTextLayout(t, page)
	checkPlaybackControls(t, page)
	details := page.Locator("#transcription-history summary")
	must(t, details.Click())
	must(t, expect(page.Locator("#transcription-metrics")).ToBeVisible())
	must(t, expect(page.Locator("#transcription-metrics")).ToContainText("转录耗时"))
	must(t, details.Click())
	must(t, expect(role(peer.Locator("body"), "button", "发布", true)).ToBeVisible())
	must(t, role(root, "button", "编辑转录片段 1", true).Click())
	must(t, expect(role(root, "dialog", "编辑转录片段", true)).ToBeVisible())
	must(t, page.Locator("#segment-dialog").GetByLabel("文本", pw.LocatorGetByLabelOptions{Exact: pw.Bool(true)}).Fill("下周发布，李工负责"))
	must(t, role(page.Locator("#segment-dialog"), "button", "保存", true).Click())
	must(t, expect(root.GetByText("下周发布，李工负责", pw.LocatorGetByTextOptions{Exact: pw.Bool(true)})).ToBeVisible())

	must(t, role(root, "tab", "AI 纪要", true).Click())
	must(t, expect(page.Locator("#summary-export")).ToBeHidden())
	must(t, role(root, "button", "生成纪要", true).Click())
	checkSummaryMarkdown(t, page)
	must(t, role(peer.Locator("body"), "tab", "AI 纪要", true).Click())
	checkSummaryMarkdown(t, peer)
	export := page.Locator("#export-menu summary")
	markdown := role(page.Locator("#full-export"), "button", "Markdown", true)
	must(t, export.Click())
	must(t, expect(markdown).ToBeVisible())
	must(t, page.Keyboard().Press("Escape"))
	must(t, expect(markdown).ToBeHidden())
	must(t, export.Click())
	download, err := page.ExpectDownload(func() error { return markdown.Click() })
	must(t, err)
	if !strings.Contains(download.SuggestedFilename(), fixtureMeeting) {
		t.Fatalf("unexpected download name: %q", download.SuggestedFilename())
	}
	path, err := download.Path()
	must(t, err)
	data, err := os.ReadFile(path)
	must(t, err)
	if !strings.Contains(string(data), "下周发布，李工负责") {
		t.Fatalf("download omitted the edited transcript: %s", data)
	}
	if !strings.Contains(string(data), fixtureSummaryMarkdown) {
		t.Fatal("download omitted the original summary Markdown")
	}
	checkSectionDownloads(t, page)
	search := root.GetByRole("searchbox")
	must(t, search.Fill("李工负责"))
	must(t, expect(role(page.Locator("#meeting-list"), "button", fixtureMeeting)).ToBeVisible())
	must(t, search.Fill("没有匹配"))
	must(t, expect(root.GetByText("没有匹配的会议")).ToBeVisible())
	must(t, search.Clear())
	must(t, expect(role(page.Locator("#meeting-list"), "button", fixtureMeeting)).ToBeVisible())
}

// checkSectionDownloads verifies both sections of the shared export menu and their attachment names.
func checkSectionDownloads(t *testing.T, page pw.Page) {
	t.Helper()
	for _, section := range []struct{ tab, menu, filename string }{
		{"AI 纪要", "#summary-export", "AI 纪要"},
		{"转录", "#transcript-export", "转录原文"},
	} {
		must(t, role(page.Locator("body"), "tab", section.tab, true).Click())
		menu := page.Locator(section.menu)
		for _, format := range []struct{ label, extension string }{
			{"Markdown", "md"}, {"HTML", "html"}, {"Word (.docx)", "docx"},
		} {
			must(t, page.Locator("#export-menu summary").Click())
			button := role(menu, "button", format.label, true)
			download, err := page.ExpectDownload(func() error { return button.Click() })
			must(t, err)
			want := fixtureMeeting + " - " + section.filename + "." + format.extension
			if name := download.SuggestedFilename(); name != want {
				t.Fatalf("section download name %q, want %q", name, want)
			}
			must(t, expect(button).ToBeHidden())
		}
	}
}

// checkSummaryMarkdown confirms the same saved summary renders with semantic lists, emphasis and tables.
func checkSummaryMarkdown(t *testing.T, page pw.Page) {
	t.Helper()
	summary := page.Locator("#summary")
	must(t, expect(role(summary, "heading", "决策事项", true)).ToBeVisible())
	must(t, expect(summary.Locator("ol > li > strong").First()).ToHaveText("招聘岗位及数量"))
	must(t, expect(summary.Locator("ol > li > strong").Last()).ToHaveText("「李工」"))
	must(t, expect(summary.Locator("ol > li > strong").First()).ToHaveCSS("font-weight", "700"))
	table := summary.GetByRole("table")
	must(t, expect(role(table, "columnheader", "负责人", true)).ToBeVisible())
	must(t, expect(table.Locator("tbody tr")).ToHaveCount(2))
	must(t, expect(table.Locator("tbody strong")).ToHaveText("确认面试时间"))
	must(t, expect(summary).Not().ToContainText("**"))
}

// checkMeetingReflow resizes the open meeting and verifies wrapping at common desktop scaling levels.
func checkMeetingReflow(t *testing.T, page pw.Page) {
	t.Helper()
	debug, err := page.Context().NewCDPSession(page)
	must(t, err)
	defer func() {
		_, err := debug.Send("Emulation.clearDeviceMetricsOverride", nil)
		must(t, err)
		must(t, debug.Detach())
	}()
	root := page.Locator("body")
	var standardHeight int
	for _, viewport := range []struct {
		width, height int
		scale         float64
	}{{920, 610, 1}, {1920, 1000, 1}, {1280, 660, 1.5}, {2560, 1120, 1}} {
		metrics := map[string]any{
			"width": viewport.width, "height": viewport.height, "deviceScaleFactor": viewport.scale, "mobile": false,
		}
		_, err := debug.Send("Emulation.setDeviceMetricsOverride", metrics)
		must(t, err)
		_, err = page.WaitForFunction(`(metrics) => innerWidth === metrics.width && devicePixelRatio === metrics.deviceScaleFactor`, metrics)
		must(t, err)
		must(t, role(root, "tab", "转录", true).Click())
		checkWorkspaceWidth(t, page)
		if viewport.width == 1920 {
			context := page.Locator("#reading-context")
			must(t, expect(context).ToBeVisible())
			must(t, expect(context).ToContainText("查看完整纪要"))
			must(t, page.Locator("#context-toggle").Click())
			must(t, expect(context).ToBeHidden())
			checkPageCondition(t, page, `() => document.querySelector("#transcript").clientWidth === document.querySelector(".document").clientWidth`)
			must(t, page.Locator("#context-toggle").Click())
			must(t, context.Locator("#open-summary").Click())
			must(t, expect(page.Locator("#summary-panel")).ToBeVisible())
			must(t, expect(context).ToBeHidden())
			must(t, page.Locator("#transcript-tab").Click())
			must(t, expect(context).ToBeVisible())
			toggle := page.Locator("#sidebar-toggle")
			must(t, toggle.Click())
			must(t, expect(page.Locator(".library")).ToBeHidden())
			checkWorkspaceWidth(t, page)
			must(t, toggle.Click())
			must(t, expect(page.Locator(".library")).ToBeVisible())
			checkWorkspaceWidth(t, page)
		}
		checkPageCondition(t, page, `() => {
			const row = document.querySelectorAll(".segment")[1];
			const text = row.querySelector("p").getBoundingClientRect();
			const edit = row.querySelector(".segment-edit").getBoundingClientRect();
			return Math.abs(edit.left - text.right - parseFloat(getComputedStyle(row).columnGap)) < 2;
		}`)
		value, err := page.Evaluate(`() => document.querySelectorAll(".segment p")[1].clientHeight`)
		must(t, err)
		height, ok := value.(int)
		if !ok {
			t.Fatalf("unexpected transcript height: %v", value)
		}
		if viewport.width == 920 {
			standardHeight = height
		} else if height >= standardHeight {
			t.Fatalf("transcript did not reflow at width %d (scale %.2f): height %d vs %d", viewport.width, viewport.scale, height, standardHeight)
		}
		must(t, role(root, "tab", "AI 纪要", true).Click())
		checkPageCondition(t, page, `() => {
			const summary = document.querySelector("#summary");
			const heading = summary.querySelector("th");
			const range = document.createRange();
			range.selectNodeContents(heading);
			return range.getClientRects().length === 1 &&
				summary.querySelector("ol").clientWidth >= Math.min(summary.clientWidth - 1, 1000);
		}`)
	}
}

// checkWorkspaceWidth verifies that the header, player and transcript use the available space on both sides.
func checkWorkspaceWidth(t *testing.T, page pw.Page) {
	t.Helper()
	checkPageCondition(t, page, `() => {
		const workspace = document.querySelector("#workspace-content");
		const left = workspace.getBoundingClientRect().left;
		const right = left + workspace.clientWidth;
		const bar = getComputedStyle(document.querySelector(".topbar"));
		const gutter = parseFloat(bar.paddingLeft);
		return gutter <= 48 && gutter === parseFloat(bar.paddingRight) &&
			workspace.scrollWidth === workspace.clientWidth &&
			[".meeting-header", "#player", ".content-toolbar", ".document"].every(selector => {
				const bounds = document.querySelector(selector).getBoundingClientRect();
				return Math.abs(bounds.left - left - gutter) < 2 && Math.abs(right - bounds.right - gutter) < 2;
			});
	}`)
}

// checkPlaybackControls checks the keyboard, speed, volume and non-destructive re-transcription flow.
func checkPlaybackControls(t *testing.T, page pw.Page) {
	t.Helper()
	must(t, expect(page.Locator("#play-length")).ToHaveText("00:02"))
	selectValue(t, page.Locator("#play-rate"), "1.5")
	checkPageCondition(t, page, `() => document.querySelector("audio").playbackRate === 1.5`)
	must(t, page.Locator("#play-volume summary").Click())
	must(t, page.Locator("#play-mute").Click())
	checkPageCondition(t, page, `() => document.querySelector("audio").muted`)
	must(t, page.Locator("#play-mute").Click())
	must(t, page.Keyboard().Press("Escape"))
	must(t, page.Locator("#play-seek").Press("ArrowRight"))
	checkPageCondition(t, page, `() => document.querySelector("audio").currentTime > 0`)
	must(t, page.Locator("#play-seek").Press("Home"))
	selectValue(t, page.Locator("#play-rate"), "1")
	must(t, page.Locator("#play-toggle").Click())
	must(t, expect(page.Locator("#play-toggle")).ToHaveAttribute("aria-label", "暂停播放"))
	must(t, page.Locator("#play-toggle").Click())
	must(t, expect(page.Locator("#play-toggle")).ToHaveAttribute("aria-label", "播放"))
	must(t, expect(page.Locator("#language")).ToBeHidden())
	must(t, page.Locator("#transcribe-button").Click())
	must(t, expect(page.Locator("#confirm-dialog #language")).ToBeVisible())
	must(t, page.Keyboard().Press("Escape"))
	must(t, expect(page.Locator("#language-slot #language")).ToHaveCount(1))
	must(t, expect(page.Locator("#transcript .segment").First()).ToBeVisible())
}

// checkTimedTextLayout keeps adjacent glyphs in normal text flow and verifies seeking still works.
func checkTimedTextLayout(t *testing.T, page pw.Page) {
	t.Helper()
	paragraph := page.Locator("#transcript .segment p").First()
	must(t, expect(paragraph).ToHaveText("下周发布，AI 上线。"))
	checkPageCondition(t, page, `(() => {
		const tokens = document.querySelector('.segment p').querySelectorAll('.token');
		const bounds = (token) => {
			const text = document.createRange();
			text.selectNodeContents(token);
			return text.getBoundingClientRect();
		};
		return [[0, 1], [3, 4]].every(([left, right]) => {
			const a = bounds(tokens[left]);
			const b = bounds(tokens[right]);
			return a.top === b.top && Math.abs(a.right - b.left) < 1;
		});
	})()`)
	_, err := page.WaitForFunction(`() => document.querySelector('audio').readyState > 0`, nil)
	must(t, err)
	words := paragraph.Locator(".token")
	must(t, page.Locator(".stamp").First().Focus())
	must(t, page.Keyboard().Press("Tab"))
	must(t, expect(words.First()).ToBeFocused())
	must(t, page.Keyboard().Press("ArrowRight"))
	must(t, expect(words.Nth(1)).ToBeFocused())
	must(t, expect(paragraph.Locator(`.token[tabindex="0"]`)).ToHaveCount(1))
	must(t, page.Keyboard().Press("Tab"))
	must(t, expect(page.Locator(".segment-edit").First()).ToBeFocused())
	must(t, page.Keyboard().Press("Shift+Tab"))
	must(t, expect(words.Nth(1)).ToBeFocused())
	must(t, page.Keyboard().Press("ArrowLeft"))
	must(t, expect(words.First()).ToBeFocused())
	must(t, role(paragraph, "button", "发布", true).Click())
	_, err = page.WaitForFunction(`() => document.querySelector('audio').currentTime >= 0.5`, nil)
	must(t, err)
	_, err = page.Evaluate(`() => { const audio = document.querySelector('audio'); audio.pause(); audio.currentTime = 0; }`)
	must(t, err)
	checkLegacySubtitles(t, page)
}

// checkLegacySubtitles seeks in both directions across a pause recorded by an older local worker.
func checkLegacySubtitles(t *testing.T, page pw.Page) {
	t.Helper()
	checkPageCondition(t, page, `() => {
		const original = state.meeting;
		const audio = document.querySelector("#audio-player");
		const active = () => document.querySelector("#transcript .segment.active .token.active")?.textContent;
		try {
			state.meeting = {...original, transcription_source: {provider:"sherpa", model:"paraformer"},
				segments:[{text:"甲乙", start:0, end:25, words:[
					{word:"甲", start:0.1, end:1.5}, {word:"乙", start:1.5, end:25}
				]}]};
			renderSegments(state.meeting.segments);
			audio.currentTime = 1.6;
			highlight();
			if (active() !== "乙") return false;
			audio.currentTime = 1.2;
			highlight();
			if (document.querySelector("#transcript .active")) return false;
			audio.currentTime = 0.15;
			highlight();
			return active() === "甲";
		} finally {
			audio.currentTime = 0;
			state.meeting = original;
			renderSegments(original.segments);
		}
	}`)
}

// checkNotesDraft verifies that navigating between meetings retains unsaved text.
func checkNotesDraft(t *testing.T, page pw.Page, url string) {
	root, library := page.Locator("body"), page.Locator("#meeting-list")
	must(t, role(root, "tab", "笔记", true).Click())
	notes := root.GetByLabel("会议笔记")
	must(t, notes.Fill("切换会议时保留这条草稿"))
	save := role(root, "button", "保存笔记", true)
	must(t, expect(save).ToBeEnabled())
	response := request(t, http.MethodPost, url+"/api/meetings", map[string]string{"title": "另一场会议"}, http.StatusCreated)
	must(t, response.Body.Close())
	must(t, role(library, "button", "另一场会议").Click())
	must(t, role(library, "button", fixtureMeeting).Click())
	must(t, role(root, "tab", "笔记", true).Click())
	must(t, expect(notes).ToHaveValue("切换会议时保留这条草稿"))
	must(t, save.Click())
	must(t, expect(save).ToBeDisabled())
	must(t, role(root, "tab", "AI 纪要", true).Click())
	must(t, expect(page.Locator("#notice")).ToBeHidden())
	_, err := page.Locator("#search").Evaluate("(input) => input.blur()", nil)
	must(t, err)
}

// checkPinnedPlayback keeps audio playback and tabs accessible above long transcripts.
func checkPinnedPlayback(t *testing.T, page pw.Page) {
	t.Helper()
	must(t, page.SetViewportSize(920, 610))
	defer func() { must(t, page.SetViewportSize(1200, 810)) }()
	root := page.Locator("body")
	must(t, role(root, "tab", "转录", true).Click())
	must(t, expect(page.Locator(".segment").Nth(2)).ToBeInViewport(pw.LocatorAssertionsToBeInViewportOptions{Ratio: pw.Float(1)}))
	_, err := page.Locator("#workspace-content").Evaluate("(node) => { node.scrollTop = node.scrollHeight; }", nil)
	must(t, err)
	checkPageCondition(t, page, `() => {
		const content = document.querySelector('#workspace-content');
		const player = document.querySelector('#player').getBoundingClientRect();
		const tabs = document.querySelector('.tabs').getBoundingClientRect();
		return content.scrollTop > 300 && player.top >= content.getBoundingClientRect().top &&
			player.height > 0 && tabs.top >= player.bottom && tabs.bottom < innerHeight;
	}`)
	must(t, role(root, "tab", "笔记", true).Click())
	must(t, expect(root.GetByLabel("会议笔记")).ToBeVisible())
}

// checkMeetingTools covers manual bookmarks and editable templates without opening real devices.
func checkMeetingTools(t *testing.T, page pw.Page) {
	t.Helper()
	must(t, page.Locator("#mark-play").Click())
	must(t, expect(page.Locator(".mark-item")).ToHaveCount(1))
	must(t, page.Locator(".mark-item button").Last().Click())
	must(t, page.Locator("#mark-note").Fill("交付清单"))
	must(t, page.Locator("#mark-form .primary").Click())
	must(t, expect(page.Locator(".mark-item")).ToContainText("交付清单"))
	must(t, page.Locator(".mark-item button").Last().Click())
	must(t, page.Locator("#remove-mark").Click())
	must(t, page.Locator("#confirm-action").Click())
	must(t, expect(page.Locator("#markers")).ToBeHidden())
	must(t, page.Locator("#summary-tab").Click())
	selectValue(t, page.Locator("#summary-template"), "")
	selectValue(t, page.Locator("#template-list"), "new")
	must(t, page.Locator("#template-name").Fill("研发周会"))
	must(t, page.Locator("#template-prompt").Fill("只保留已确认的交付清单。"))
	must(t, page.Locator("#save-template").Click())
	must(t, expect(page.Locator("#template-dialog")).ToBeHidden())
	must(t, expect(page.Locator("#summary-template option:checked")).ToHaveText("研发周会"))
	selectValue(t, page.Locator("#summary-template"), "")
	must(t, expect(page.Locator("#template-prompt")).ToHaveValue("只保留已确认的交付清单。"))
	must(t, page.Locator("#remove-template").Click())
	must(t, page.Locator("#confirm-action").Click())
	must(t, expect(page.Locator("#summary-template option:checked")).ToHaveText("通用会议"))
	must(t, expect(page.Locator("#confirm-dialog")).ToBeHidden())
	must(t, page.Keyboard().Press("Escape"))
	must(t, page.Locator("#transcript-tab").Click())
}

// checkRecordingSources verifies that the scenario text selects the intended devices without recording.
func checkRecordingSources(t *testing.T, page pw.Page) {
	t.Helper()
	choices := role(page.Locator("body"), "radiogroup", "收音方式", true)
	dual := role(choices, "radio", "线上双路", true)
	mic, system := page.Locator("#mic-field"), page.Locator("#system-field")
	must(t, expect(dual).ToBeChecked())
	must(t, expect(choices.GetByText("腾讯会议、飞书、钉钉、Zoom")).ToBeVisible())
	must(t, choices.GetByText("线下会议、面对面访谈").Click())
	must(t, expect(role(choices, "radio", "仅麦克风", true)).ToBeChecked())
	must(t, expect(mic).ToBeVisible())
	must(t, expect(system).ToBeHidden())
	must(t, choices.GetByText("听网课、看直播").Click())
	must(t, expect(role(choices, "radio", "仅系统", true)).ToBeChecked())
	must(t, expect(mic).ToBeHidden())
	must(t, expect(system).ToBeVisible())
	must(t, page.Keyboard().Press("ArrowRight"))
	must(t, expect(dual).ToBeChecked())
	must(t, expect(mic).ToBeVisible())
	must(t, expect(system).ToBeVisible())
}

// checkRecordingShortcut exercises live recorder presentation without using the microphone.
func checkRecordingShortcut(t *testing.T, page pw.Page) {
	t.Helper()
	root, library := page.Locator("body"), page.Locator("#meeting-list")
	must(t, role(library, "button", "另一场会议").Click())
	heading := role(root, "heading", "另一场会议", true)
	must(t, expect(heading).ToBeVisible())
	must(t, expect(role(library, "button", "另一场会议")).ToBeFocused())
	checkRecordingSources(t, page)
	_, err := page.Evaluate(`() => {
		state.recording = {meeting_id: state.id, state: "recording", seconds: 128, mic_peak: .6};
		renderControls();
	}`)
	must(t, err)
	must(t, role(library, "button", fixtureMeeting).Click())
	badge := role(root, "button", "录音中，查看录音会议", true)
	must(t, expect(badge).ToContainText("02:08"))
	must(t, badge.Click())
	must(t, expect(heading).ToBeFocused())
	must(t, expect(role(root, "button", "停止并保存", true)).ToBeVisible())
	must(t, expect(page.Locator("#quick-live")).ToBeHidden())
	must(t, role(library, "button", fixtureMeeting).Click())
	must(t, expect(role(root, "heading", fixtureMeeting, true)).ToBeVisible())
	_, err = page.WaitForFunction("() => !state.busy", nil)
	must(t, err)
	must(t, page.Keyboard().Press("Control+Alt+r"))
	must(t, expect(heading).ToBeFocused())
	must(t, expect(badge).ToContainText("02:08"))
	_, err = page.Evaluate(`() => { state.recording = {state: "idle"}; renderControls(); }`)
	must(t, err)
	must(t, expect(badge).ToBeHidden())
	must(t, role(library, "button", fixtureMeeting).Click())
	must(t, role(root, "tab", "AI 纪要", true).Click())
}

// checkNarrowWorkspace verifies the collapsed library, tab keyboard controls, and narrow overflow.
func checkNarrowWorkspace(t *testing.T, browser pw.Browser, url string) {
	mobile, err := browser.NewContext(pw.BrowserNewContextOptions{
		Viewport: &pw.Size{Width: 390, Height: 844}, IsMobile: pw.Bool(true), HasTouch: pw.Bool(true),
	})
	must(t, err)
	defer mobile.Close()
	page, err := mobile.NewPage()
	must(t, err)
	_, err = page.Goto(url, pw.PageGotoOptions{WaitUntil: pw.WaitUntilStateDomcontentloaded})
	must(t, err)
	root := page.Locator("body")
	must(t, expect(role(root, "heading", "另一场会议")).ToBeVisible())
	must(t, expect(page.Locator(".source-choices")).ToBeVisible())
	checkPageCondition(t, page, `() => [...document.querySelectorAll(".source-choices label")]
		.every(label => label.scrollWidth <= label.clientWidth && label.getBoundingClientRect().right <= innerWidth)`)
	library := role(root, "button", "会议库", true)
	must(t, expect(library).ToHaveAttribute("aria-expanded", "false"))
	const compactHeader = "document.querySelector('#workspace-content').getBoundingClientRect().top < 60"
	checkPageCondition(t, page, compactHeader)
	must(t, expect(root.GetByRole("searchbox")).ToBeHidden())
	must(t, library.Tap())
	must(t, expect(library).ToHaveAttribute("aria-expanded", "true"))
	must(t, role(page.Locator("#meeting-list"), "button", fixtureMeeting).Tap())
	must(t, expect(library).ToHaveAttribute("aria-expanded", "false"))
	checkPageCondition(t, page, compactHeader)
	must(t, role(root, "tab", "转录", true).Focus())
	must(t, page.Keyboard().Press("ArrowRight"))
	must(t, expect(role(root, "tab", "AI 纪要", true)).ToHaveAttribute("aria-selected", "true"))
	must(t, expect(role(root, "tabpanel", "AI 纪要", true)).ToBeVisible())
	const noOverflow = "document.documentElement.scrollWidth <= window.innerWidth"
	checkPageCondition(t, page, noOverflow)
	checkPageCondition(t, page, `() => {
		const table = document.querySelector(".summary-table");
		const workspace = document.querySelector("#workspace-content");
		return table.scrollWidth > table.clientWidth && workspace.scrollWidth <= workspace.clientWidth;
	}`)
	saveScreenshot(t, page, *mobileShot)
	must(t, page.SetViewportSize(320, 720))
	checkPageCondition(t, page, noOverflow)
	hint := page.Locator(".table-hint").First()
	must(t, expect(hint).ToBeVisible())
	_, err = page.Locator(".summary-table").First().Evaluate("(table) => { table.scrollLeft = table.scrollWidth; }", nil)
	must(t, err)
	must(t, expect(hint).ToBeHidden())
	must(t, role(root, "tab", "转录", true).Click())
	checkReverseFocus(t, page)
	checkCompactRecording(t, page)
}

// checkReverseFocus makes sure the pinned player never covers focus during keyboard review.
func checkReverseFocus(t *testing.T, page pw.Page) {
	t.Helper()
	_, err := page.WaitForFunction(`() => {
		const scroller = document.querySelector('#workspace-content');
		const bar = document.querySelector('.meeting-toolbar');
		return parseFloat(getComputedStyle(scroller).scrollPaddingBlockStart) >= bar.offsetHeight;
	}`, nil)
	must(t, err)
	must(t, page.Locator(".segment-edit").Last().Focus())
	for i := 0; i < 12; i++ {
		must(t, page.Keyboard().Press("Shift+Tab"))
		checkPageCondition(t, page, `() => {
			const button = document.activeElement;
			const rect = button.getBoundingClientRect();
			return button.closest('.segment') && rect.top >= document.querySelector('.meeting-toolbar').getBoundingClientRect().bottom &&
				rect.bottom <= innerHeight;
		}`)
	}
}

// checkCompactRecording combines recording, connection loss and an available update at layout breakpoints.
func checkCompactRecording(t *testing.T, page pw.Page) {
	t.Helper()
	for _, width := range []int{320, 360, 421, 561, 721, 961} {
		must(t, page.SetViewportSize(width, 640))
		checkPageCondition(t, page, `() => {
			state.recording = {state:'error', meeting_id:'other', seconds:36100};
			state.online = false;
			setConnection('正在重新连接');
			appUpdate.release = {version:'9.9.9', release_url:'https://example.org/'};
			renderControls();
			renderAppUpdate();
			const library = document.querySelector('#library-toggle').getBoundingClientRect();
			const recording = document.querySelector('#recording-badge').getBoundingClientRect();
			const help = document.querySelector('#help-menu').getBoundingClientRect();
			const label = document.querySelector(innerWidth <= 560 ? '.connection-short' : '.connection-label');
			return label.offsetWidth > 1 && recording.width > 0 && library.right <= recording.left &&
				help.right <= innerWidth && document.documentElement.scrollWidth <= innerWidth;
		}`)
	}
}

// checkShortWorkspace covers the usable viewport of a small or highly scaled desktop window.
func checkShortWorkspace(t *testing.T, browser pw.Browser, url string) {
	page, err := browser.NewPage(pw.BrowserNewPageOptions{Viewport: &pw.Size{Width: 760, Height: 300}})
	must(t, err)
	defer page.Close()
	_, err = page.Goto(url, pw.PageGotoOptions{WaitUntil: pw.WaitUntilStateDomcontentloaded})
	must(t, err)
	root := page.Locator("body")
	must(t, expect(role(root, "heading", "另一场会议")).ToBeVisible())
	settings := role(root, "button", "设置", true)
	must(t, settings.ScrollIntoViewIfNeeded())
	must(t, expect(settings).ToBeInViewport(pw.LocatorAssertionsToBeInViewportOptions{Ratio: pw.Float(1)}))

	for _, width := range []int{760, 360} {
		must(t, page.SetViewportSize(width, 300))
		if width == 360 {
			must(t, role(root, "button", "会议库", true).Click())
		}
		dialog := openSettings(t, page)
		must(t, role(dialog, "button", "AI 纪要", true).Click())
		must(t, expect(dialog.Locator("#provider")).ToBeFocused())
		must(t, expect(dialog.Locator("#provider")).ToBeInViewport())
		must(t, role(dialog, "button", "转录模型", true).Click())
		must(t, expect(dialog.Locator("#asr-provider")).ToBeFocused())
		selectValue(t, dialog.GetByLabel("转录服务", pw.LocatorGetByLabelOptions{Exact: pw.Bool(true)}), "sherpa")
		checkPageCondition(t, page, `(() => {
			const dialog = document.querySelector('#settings-dialog');
			const bounds = dialog.getBoundingClientRect();
			const content = dialog.querySelector('.settings-content');
			return bounds.top >= 0 && bounds.bottom <= innerHeight && content.scrollHeight > content.clientHeight;
		})()`)
		save := role(dialog, "button", "保存", true)
		must(t, expect(save).ToBeInViewport(pw.LocatorAssertionsToBeInViewportOptions{Ratio: pw.Float(1)}))
		must(t, dialog.GetByLabel("模型保存位置").ScrollIntoViewIfNeeded())
		must(t, expect(save).ToBeInViewport(pw.LocatorAssertionsToBeInViewportOptions{Ratio: pw.Float(1)}))
		must(t, role(dialog, "button", "取消", true).Click())
		checkPageCondition(t, page, "document.documentElement.scrollWidth <= window.innerWidth")
	}
}

// checkPageCondition asserts a browser-computed layout relationship.
func checkPageCondition(t *testing.T, page pw.Page, condition string) {
	t.Helper()
	value, err := page.Evaluate(condition)
	must(t, err)
	if value != true {
		t.Fatalf("page condition failed: %s", condition)
	}
}

// checkPalette checks rendered colors, including in the native WebView2 client.
func checkPalette(t *testing.T, page pw.Page, theme string) {
	t.Helper()
	background, sidebar, accent := "rgb(255, 255, 255)", "rgb(247, 247, 251)", "rgb(101, 70, 206)"
	if theme == "dark" {
		background, sidebar, accent = "rgb(32, 32, 36)", "rgb(27, 27, 34)", "rgb(185, 170, 255)"
	}
	must(t, expect(page.Locator("html")).ToHaveAttribute("data-theme", theme))
	must(t, expect(page.Locator("body")).ToHaveCSS("background-color", background))
	must(t, expect(page.Locator(".library")).ToHaveCSS("background-color", sidebar))
	must(t, expect(page.Locator(".empty-actions #quick-live-start")).ToHaveCSS("background-color", accent))
}

// checkThemes verifies platform independence, saved choices, and the empty-state entries.
func checkThemes(t *testing.T, page pw.Page, url string) {
	// The old desktop client included the system accent in the workspace URL.
	_, err := page.Goto(url+"/?windows-accent=%230078d4", pw.PageGotoOptions{WaitUntil: pw.WaitUntilStateDomcontentloaded})
	must(t, err)
	title, err := page.Title()
	must(t, err)
	if title != "声记" {
		t.Fatalf("unexpected page title: %s", title)
	}
	root := page.Locator("body")
	must(t, expect(page.Locator(".brand")).ToHaveText("声记"))
	must(t, expect(role(root, "heading", "开始第一场会议", true)).ToBeVisible())
	checkPalette(t, page, "light")
	must(t, page.EmulateMedia(pw.PageEmulateMediaOptions{ColorScheme: pw.ColorSchemeLight}))
	checkPalette(t, page, "light")
	must(t, expect(role(root, "button", "新建记录", true)).ToHaveCount(1))
	must(t, expect(role(root, "button", "导入音视频", true)).ToHaveCount(1))
	must(t, role(root, "button", "新建记录", true).Click())
	must(t, expect(role(root, "dialog", "新建记录", true)).ToBeVisible())
	must(t, page.Keyboard().Press("Escape"))
	must(t, page.Locator("#sidebar-toggle").Click())
	must(t, expect(page.Locator(".library")).ToBeHidden())
	must(t, page.Locator("#sidebar-toggle").Click())
	must(t, expect(page.Locator(".library")).ToBeVisible())
	must(t, expect(page.Locator("#notes")).ToHaveCSS("font-size", "16px"))
	must(t, page.Locator("#display-menu summary").Click())
	must(t, page.Locator(`input[name="reading-size"][value="20"]`).Check())
	must(t, expect(page.Locator("#notes")).ToHaveCSS("font-size", "20px"))
	must(t, role(root, "button", "切换到深色主题", true).Click())
	checkPalette(t, page, "dark")
	_, err = page.Goto(url+"/?windows-accent=%23ff3300", pw.PageGotoOptions{WaitUntil: pw.WaitUntilStateDomcontentloaded})
	must(t, err)
	checkPalette(t, page, "dark")
	must(t, expect(page.Locator("#summary")).ToHaveCSS("font-size", "20px"))
	must(t, page.Locator("#display-menu summary").Click())
	must(t, page.Locator(`input[name="reading-size"][value="16"]`).Check())
	must(t, page.EmulateMedia(pw.PageEmulateMediaOptions{ColorScheme: pw.ColorSchemeDark}))
	must(t, role(root, "button", "切换到浅色主题", true).Click())
	checkPalette(t, page, "light")
}

// checkLibraryActions exercises cross-client groups, drag, menu moves and cancellation on a non-current row.
func checkLibraryActions(t *testing.T, page, peer pw.Page, url string) {
	t.Helper()
	const name = "分组操作样例"
	response := request(t, http.MethodPost, url+"/api/meetings", map[string]string{"title": name}, http.StatusCreated)
	must(t, response.Body.Close())
	row := page.Locator("#meeting-list .library-row").Filter(pw.LocatorFilterOptions{HasText: name})
	must(t, expect(row).ToBeVisible())
	must(t, page.Locator("#create-group").Click())
	must(t, page.Locator("#group-name").Fill("验收项目"))
	must(t, page.Locator("#save-group").Click())
	folder := page.Locator("#group-list .library-row").Filter(pw.LocatorFilterOptions{HasText: "验收项目"})
	must(t, expect(folder).ToBeVisible())
	must(t, expect(peer.Locator("#group-list")).ToContainText("验收项目"))
	must(t, page.Locator("#group-toggle").Click())
	must(t, expect(page.Locator("#group-list")).ToBeHidden())
	must(t, page.Locator("#group-toggle").Click())
	must(t, expect(folder).ToBeVisible())
	must(t, row.Locator(".meeting-item").DragTo(folder.Locator(".group-item")))
	must(t, expect(folder.Locator("small")).ToHaveText("1"))
	must(t, expect(peer.Locator("#meeting-list .record-group")).ToHaveText("验收项目"))
	must(t, folder.Locator(".library-more").Click())
	must(t, expect(page.Locator("#library-menu-name")).ToHaveText("验收项目"))
	must(t, page.Locator("#rename-group").Click())
	must(t, page.Locator("#group-name").Fill("修改后的项目"))
	must(t, page.Locator("#save-group").Click())
	folder = page.Locator("#group-list .library-row").Filter(pw.LocatorFilterOptions{HasText: "修改后的项目"})
	must(t, expect(peer.Locator("#meeting-list .record-group")).ToHaveText("修改后的项目"))
	must(t, folder.Locator(".group-item").Click())
	must(t, expect(page.Locator(".meeting-item")).ToHaveCount(1))
	must(t, expect(folder.Locator(".group-item")).ToBeFocused())
	must(t, row.Locator(".library-more").Click())
	must(t, page.Locator("#move-record").Click())
	must(t, page.Locator("#save-group").Click())
	must(t, expect(page.Locator(".meeting-item")).ToHaveCount(0))
	must(t, page.Locator(`[data-group=""]`).Click())
	must(t, folder.Locator(".library-more").Click())
	must(t, page.Locator("#library-delete").Click())
	confirm := page.Locator("#confirm-dialog")
	must(t, expect(confirm).ToContainText("未分组"))
	must(t, page.Locator("#confirm-action").Click())
	must(t, expect(page.Locator("#group-list")).ToBeHidden())
	title, err := page.Locator("#title").TextContent()
	must(t, err)
	must(t, row.Locator(".library-more").Click())
	must(t, page.Locator("#library-delete").Click())
	must(t, expect(confirm).ToContainText(name))
	must(t, expect(role(confirm, "button", "取消", true)).ToBeFocused())
	must(t, role(confirm, "button", "取消", true).Click())
	must(t, expect(row).ToBeVisible())
	must(t, row.Locator(".library-more").Click())
	must(t, page.Locator("#library-delete").Click())
	must(t, page.Locator("#confirm-action").Click())
	must(t, expect(row).ToHaveCount(0))
	must(t, expect(page.Locator("#title")).ToHaveText(title))
}

// checkSettingsDuringRefresh puts a click in the same event loop tick as a background update.
func checkSettingsDuringRefresh(t *testing.T, page pw.Page) {
	t.Helper()
	_, err := page.WaitForFunction("() => state.initialized && !state.busy && !state.refreshing", nil)
	must(t, err)
	checkPageCondition(t, page, `() => {
		requestRefresh();
		const button = document.querySelector("#settings-button");
		button.click();
		return !document.querySelector("#settings-dialog").open && !!state.refreshing && state.busy;
	}`)
	dialog := page.Locator("#settings-dialog")
	must(t, expect(dialog).ToBeVisible())
	must(t, role(dialog, "button", "取消", true).Click())
}
