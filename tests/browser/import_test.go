package browser

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sync/atomic"
	"testing"

	pw "github.com/mxschmitt/playwright-go"
)

// checkBatchImport exercises the batch limit, mixed media import, and retry of a failed file.
func checkBatchImport(t *testing.T, page pw.Page, audio pw.InputFile, video []byte) {
	root, dialog := page.Locator("body"), page.Locator("#import-dialog")
	importAudio := role(root, "button", "导入音视频", true)
	must(t, importAudio.Click())
	auto := dialog.GetByLabel("导入后自动转录")
	must(t, expect(auto).ToBeChecked())
	must(t, auto.Uncheck())
	picker := dialog.GetByLabel("音频或视频文件")
	submit := role(dialog, "button", "导入", true)
	files := make([]pw.InputFile, 21)
	for i := range files {
		files[i] = audio
		files[i].Name = fmt.Sprintf("test-%d.wav", i)
	}
	must(t, picker.SetInputFiles(files[:20]))
	must(t, expect(submit).ToBeEnabled())
	must(t, picker.SetInputFiles(files))
	must(t, expect(dialog.GetByRole("alert")).ToContainText("一次最多选择 20 个文件"))
	must(t, expect(submit).ToBeDisabled())

	// Override file metadata so the UI can reject large files before sending any data.
	_, err := picker.Evaluate(`input => {
		const selection = new DataTransfer();
		for (const [name, size] of [["音频上限.wav", 2 * 1024 ** 3], ["视频上限.mp4", 4 * 1024 ** 3],
			["超限.wav", 2 * 1024 ** 3 + 1], ["超限.mp4", 4 * 1024 ** 3 + 1]]) {
			const file = new File([], name);
			Object.defineProperty(file, "size", {value: size});
			selection.items.add(file);
		}
		input.files = selection.files;
		input.dispatchEvent(new Event("change", {bubbles: true}));
	}`, nil)
	must(t, err)
	must(t, expect(dialog.Locator("#import-files")).ToContainText("2,147,483,649 字节，超过 2 GiB 上限。请拆分音频后重新导入。"))
	must(t, expect(dialog.Locator("#import-files")).ToContainText("4,294,967,297 字节，超过 4 GiB 上限。请剪短视频后重新导入。"))
	must(t, expect(dialog.Locator("#import-files .import-failure")).ToHaveCount(2))
	must(t, expect(dialog.Locator("#import-submit")).ToBeEnabled())

	batch := []pw.InputFile{
		{Name: "批量音频.wav", MimeType: audio.MimeType, Buffer: audio.Buffer},
		{Name: "无效文件.wav", MimeType: audio.MimeType, Buffer: []byte("not a WAV")},
	}
	if video != nil {
		must(t, expect(dialog.Locator("#ffmpeg-status")).ToContainText("可以导入视频"))
		batch = append(batch, pw.InputFile{Name: "批量视频.mp4", MimeType: "video/mp4", Buffer: video})
	}
	must(t, picker.SetInputFiles(batch))
	must(t, expect(dialog.GetByLabel("记录名称")).ToBeHidden())
	must(t, submit.Click())
	must(t, expect(dialog.GetByRole("alert")).ToContainText("1 个文件导入失败"))
	must(t, expect(dialog.Locator("#import-files")).ToContainText("无效文件.wav"))
	must(t, expect(dialog.Locator("#import-files")).ToContainText("无法识别此文件的音视频格式"))
	must(t, expect(dialog.Locator("#import-files li")).ToHaveCount(1))
	must(t, page.Route("**/api/import", func(route pw.Route) {
		if err := route.Abort("connectionreset"); err != nil {
			t.Errorf("abort upload: %v", err)
		}
	}, 1))
	must(t, role(dialog, "button", "重试失败文件", true).Click())
	must(t, expect(dialog.Locator("#import-progress")).ToHaveText("已导入 0 个文件"))
	must(t, expect(dialog.Locator("#import-files")).ToContainText("导入时连接中断，未收到导入结果"))
	must(t, role(dialog, "button", "取消", true).Click())
	library := page.Locator("#meeting-list")
	must(t, expect(role(library, "button", "批量音频")).ToHaveCount(1))
	if video != nil {
		entry := role(library, "button", "批量视频")
		must(t, expect(entry).ToHaveCount(1))
		must(t, entry.Click())
		must(t, expect(page.Locator("#player")).ToBeVisible())
		must(t, role(root, "button", "生成转录", true).Click())
		must(t, expect(role(root, "button", "发布", true)).ToBeVisible())
	}

	must(t, importAudio.Click())
	must(t, expect(auto).ToBeChecked())
	must(t, auto.Uncheck())
	must(t, picker.SetInputFiles(files[:20]))
	must(t, submit.Click())
	must(t, expect(dialog).ToBeHidden())
	must(t, expect(page.Locator("#notice")).ToContainText("已导入 20 个文件"))
	must(t, expect(role(library, "button", "test-19")).ToBeVisible())
}

// checkAutomaticTranscription verifies batch submission, progress details and automatic queue promotion.
func checkAutomaticTranscription(t *testing.T, page pw.Page, audio pw.InputFile, release func()) {
	t.Helper()
	root, dialog := page.Locator("body"), page.Locator("#import-dialog")
	must(t, role(root, "button", "导入音视频", true).Click())
	files := make([]pw.InputFile, 3)
	for i := range files {
		files[i] = audio
		files[i].Name = fmt.Sprintf("并行录音 %d.wav", i+1)
	}
	must(t, dialog.GetByLabel("音频或视频文件").SetInputFiles(files))
	must(t, expect(dialog.GetByLabel("导入后自动转录")).ToBeChecked())
	must(t, role(dialog, "button", "导入", true).Click())
	must(t, expect(dialog).ToBeHidden())
	must(t, expect(page.Locator("#notice")).ToContainText("已提交 3 条转录"))
	must(t, expect(page.Locator("#transcription-queue-status")).ToContainText("条排队"))
	must(t, expect(page.Locator("#transcription-task-title")).ToHaveText("正在转录"))
	// Read both fixture values in the same browser turn before the next live status packet.
	checkPageCondition(t, page, `() => {
		renderTranscriptionQueue({limit: 2, tasks: [...state.transcriptionTasks.values()].map(task =>
			task.meeting_id === state.id ? {...task, audio_seconds: 1800, processed_seconds: 450, elapsed_seconds: 120, remaining_seconds: 360} : task)});
		return document.querySelector("#transcription-task-progress").getAttribute("value") === "25" &&
			document.querySelector("#transcription-task-detail").textContent.includes("预计剩余约 6 分钟");
	}`)
	_, err := page.WaitForFunction("() => !state.busy", nil)
	must(t, err)
	must(t, role(page.Locator("#meeting-list"), "button", "并行录音 3").Click())
	must(t, expect(page.Locator("#transcription-task-title")).ToHaveText("等待转录"))
	must(t, expect(page.Locator("#transcription-task-detail")).ToContainText("队列第"))
	release()
	must(t, expect(role(root, "button", "发布", true)).ToBeVisible())
	must(t, expect(page.Locator("#transcription-queue-status")).ToBeHidden())
}

// checkFFmpegGuide verifies that setup and recheck preserve the selected video.
func checkFFmpegGuide(t *testing.T, page pw.Page, audio pw.InputFile, video []byte) {
	const capabilityRoute = "**/api/import/capabilities"
	var ready atomic.Bool
	must(t, page.Route(capabilityRoute, func(route pw.Route) {
		status := "missing"
		if ready.Load() {
			status = "ready"
		}
		if err := route.Fulfill(pw.RouteFulfillOptions{ContentType: pw.String("application/json"), Body: fmt.Sprintf(`{"ffmpeg":%q,"platform":"windows"}`, status)}); err != nil {
			t.Errorf("FFmpeg capability fixture: %v", err)
		}
	}))
	defer page.Unroute(capabilityRoute)
	root, dialog := page.Locator("body"), page.Locator("#import-dialog")
	must(t, role(root, "button", "导入音视频", true).Click())
	must(t, expect(dialog.Locator("#ffmpeg-status")).ToContainText("尚未安装"))
	must(t, dialog.GetByLabel("导入后自动转录").Uncheck())
	picker := dialog.GetByLabel("音频或视频文件")
	videoFile := pw.InputFile{Name: "等待配置.mp4", MimeType: "video/mp4", Buffer: video}
	if video == nil {
		videoFile.Buffer = []byte("video")
	}
	audio.Name = "先导入.wav"
	must(t, picker.SetInputFiles(videoFile))
	submit := dialog.Locator("#import-submit")
	must(t, expect(submit).ToBeDisabled())
	must(t, expect(dialog.GetByText("ffmpeg.exe", pw.LocatorGetByTextOptions{Exact: pw.Bool(true)})).ToBeVisible())
	must(t, expect(role(dialog, "link", "打开 FFmpeg 下载页", true)).ToHaveAttribute("href", "https://ffmpeg.org/download.html#build-windows"))
	must(t, picker.SetInputFiles([]pw.InputFile{videoFile, audio}))
	must(t, role(dialog, "button", "先导入音频", true).Click())
	must(t, expect(dialog.Locator("#import-progress")).ToHaveText("已导入 1 个文件"))
	must(t, expect(dialog.Locator("#import-files li")).ToHaveCount(1))
	must(t, expect(dialog.Locator("#import-files li span")).ToHaveText("等待配置.mp4"))
	must(t, expect(dialog.Locator("#import-files li small")).ToContainText("尚未安装 FFmpeg"))
	must(t, expect(submit).ToBeDisabled())

	ready.Store(true)
	must(t, role(dialog, "button", "重新检测", true).Click())
	must(t, expect(dialog.Locator("#ffmpeg-status")).ToContainText("可以导入视频"))
	must(t, expect(dialog.Locator("#import-files li")).ToHaveText("等待配置.mp4"))
	must(t, expect(submit).ToBeEnabled())
	if video != nil {
		must(t, submit.Click())
		must(t, expect(dialog).ToBeHidden())
		must(t, expect(role(root, "heading", "等待配置", true)).ToBeVisible())
	} else {
		must(t, role(dialog, "button", "取消", true).Click())
	}
}

// checkPureTranscript verifies timed results without meeting-specific controls.
func checkPureTranscript(t *testing.T, page pw.Page, audio pw.InputFile) {
	root, dialog := page.Locator("body"), page.Locator("#import-dialog")
	must(t, role(root, "button", "导入音视频", true).Click())
	selectValue(t, dialog.GetByLabel("记录模式"), "transcript")
	must(t, expect(dialog.GetByLabel("导入后自动转录")).ToBeChecked())
	must(t, dialog.GetByLabel("记录名称").Fill("纯转录验收"))
	must(t, dialog.GetByLabel("音频或视频文件").SetInputFiles(audio))
	must(t, role(dialog, "button", "导入", true).Click())
	must(t, expect(role(root, "heading", "纯转录验收", true)).ToBeVisible())
	must(t, expect(page.Locator("#date")).ToContainText("纯转录"))
	must(t, expect(role(root, "tab", "AI 纪要", true)).ToBeHidden())
	must(t, expect(page.Locator("#transcription-metrics")).ToContainText("音频时长 00:02"))
	must(t, expect(role(root, "button", "发布", true)).ToBeVisible())
	must(t, role(root, "button", "编辑转录片段 1", true).Click())
	must(t, expect(root.GetByLabel("发言人", pw.LocatorGetByLabelOptions{Exact: pw.Bool(true)})).ToBeHidden())
	must(t, role(page.Locator("#segment-dialog"), "button", "取消", true).Click())
}

// checkModelChoices verifies the fixed path, download status and saved model selection.
func checkModelChoices(t *testing.T, page pw.Page) {
	dialog := openSettings(t, page)
	must(t, role(dialog, "button", "转录模型", true).Click())
	provider := dialog.GetByLabel("转录服务", pw.LocatorGetByLabelOptions{Exact: pw.Bool(true)})
	selectValue(t, provider, "sherpa")
	model := dialog.GetByLabel("转录模型", pw.LocatorGetByLabelOptions{Exact: pw.Bool(true)})
	must(t, expect(model).ToHaveValue("sensevoice"))
	location := dialog.GetByLabel("模型保存位置")
	must(t, expect(location).ToHaveValue(regexp.MustCompile(`[/\\]models[/\\]sensevoice$`)))
	must(t, expect(location).Not().ToBeEditable())
	must(t, expect(role(dialog, "button", "下载 SenseVoice 模型", true)).ToBeEnabled())
	hint, capabilities := dialog.Locator("#asr-model-use"), dialog.Locator("#asr-model-capabilities")
	must(t, expect(hint).ToContainText("粤语、日语或韩语"))
	must(t, expect(capabilities).ToContainText("按字词定位回听"))
	must(t, expect(capabilities).ToContainText("发言人需手动标注"))

	selectValue(t, model, "paraformer")
	must(t, expect(location).ToHaveValue(regexp.MustCompile(`[/\\]models[/\\]paraformer$`)))
	must(t, expect(hint).ToContainText("普通话、河南话、天津话或四川话"))
	must(t, expect(capabilities).ToContainText("发言人需手动标注"))
	must(t, expect(role(dialog, "button", "下载 Paraformer 模型", true)).ToBeEnabled())
	selectValue(t, model, "qwen3-asr")
	download := role(dialog, "button", "下载 Qwen3-ASR 0.6B 模型", true)
	must(t, expect(location).ToHaveValue(regexp.MustCompile(`[/\\]models[/\\]qwen3-asr$`)))
	must(t, expect(hint).ToContainText("838 MiB"))
	must(t, expect(capabilities).ToContainText("按片段定位回听"))
	must(t, expect(capabilities).ToContainText("发言人需手动标注"))
	directory, err := location.InputValue()
	must(t, err)
	const modelsRoute = "**/api/asr/models/qwen3-asr"
	var installed atomic.Bool
	var removed atomic.Bool
	must(t, page.Route(modelsRoute, func(route pw.Route) {
		status := "downloading"
		if route.Request().Method() == http.MethodDelete {
			removed.Store(true)
			if err := route.Fulfill(pw.RouteFulfillOptions{Status: pw.Int(http.StatusNoContent)}); err != nil {
				t.Errorf("remove model fixture: %v", err)
			}
			return
		}
		if removed.Load() {
			status = "missing"
		} else if route.Request().Method() == http.MethodGet && installed.Load() {
			status = "ready"
		}
		body, err := json.Marshal(map[string]any{"state": status, "can_uninstall": status == "ready", "directory": directory, "stage": "archive", "received": 50 << 20, "total": 200 << 20})
		if err != nil {
			t.Errorf("model status fixture: %v", err)
		}
		if err := route.Fulfill(pw.RouteFulfillOptions{ContentType: pw.String("application/json"), Body: string(body)}); err != nil {
			t.Errorf("model status fixture: %v", err)
		}
	}))
	defer page.Unroute(modelsRoute)
	must(t, download.Click())
	must(t, expect(dialog.Locator("#asr-download-status")).ToContainText("正在下载模型"))
	must(t, expect(dialog.Locator("#asr-download-progress")).ToHaveAttribute("value", "25"))
	must(t, expect(dialog.Locator("#asr-download-progress-label")).ToHaveText("25% · 50.0 MiB / 200.0 MiB"))
	must(t, expect(download).ToBeDisabled())
	installed.Store(true)
	must(t, expect(dialog.Locator("#asr-download-status")).ToHaveText("模型已就绪。"))
	must(t, expect(dialog.Locator("#asr-download-progress-wrap")).ToBeHidden())
	must(t, expect(download).ToBeHidden())
	must(t, role(dialog, "button", "保存", true).Click())
	must(t, expect(dialog).ToBeHidden())
	must(t, expect(page.Locator("#notice")).ToContainText("模型设置已保存"))
	must(t, expect(page.Locator("#active-asr")).ToContainText("离线 · Qwen3-ASR 0.6B"))
	must(t, expect(page.Locator("#transcribe-speaker-hint")).ToBeHidden())
	openSettings(t, page)
	must(t, role(dialog, "button", "转录模型", true).Click())
	must(t, expect(model).ToHaveValue("qwen3-asr"))
	remove := role(dialog, "button", "卸载模型", true)
	confirm := page.Locator("#confirm-dialog")
	must(t, remove.Click())
	must(t, expect(confirm).ToContainText("Qwen3-ASR 0.6B"))
	must(t, role(confirm, "button", "取消", true).Click())
	if removed.Load() {
		t.Fatal("cancel uninstalled the model")
	}
	must(t, remove.Click())
	must(t, role(confirm, "button", "确认卸载", true).Click())
	must(t, expect(confirm).ToBeHidden())
	must(t, expect(download).ToBeEnabled())
	must(t, expect(download).ToBeVisible())
	if !removed.Load() {
		t.Fatal("missing uninstall request")
	}
	selectValue(t, provider, "openai")
	must(t, expect(location).ToBeHidden())
	must(t, role(dialog, "button", "取消", true).Click())
}

// checkSummaryChoices verifies discovery, manual entry and write-only cloud credentials.
func checkSummaryChoices(t *testing.T, page pw.Page, url string) {
	must(t, expect(page.Locator("#provider option")).ToHaveText([]string{"Ollama", "DeepSeek", "智谱", "硅基流动", "阿里云百炼", "火山方舟", "TokenPlus", "OpenAI 兼容"}))
	const modelsRoute = "**/api/summary/models"
	var failed atomic.Bool
	must(t, page.Route(modelsRoute, func(route pw.Route) {
		payload, err := route.Request().PostData()
		var config struct {
			Provider string `json:"provider"`
			Key      string `json:"llm_api_key"`
		}
		if err != nil || json.Unmarshal([]byte(payload), &config) != nil || config.Key != "fixture-"+config.Provider {
			t.Error("model discovery did not use the draft provider credentials")
		}
		status, body := http.StatusOK, `["catalog/new-model"]`
		if config.Provider == "siliconflow" && !failed.Swap(true) {
			status, body = http.StatusBadGateway, `{"error":"暂时无法连接模型服务"}`
		}
		if err := route.Fulfill(pw.RouteFulfillOptions{Status: pw.Int(status), ContentType: pw.String("application/json"), Body: body}); err != nil {
			t.Errorf("summary model fixture: %v", err)
		}
	}))
	defer page.Unroute(modelsRoute)
	for _, entry := range []struct{ provider, base, model string }{
		{"deepseek", "", "deepseek-v4-pro"},
		{"zhipu", "", "glm-5.4"},
		{"siliconflow", "", "publisher/custom-model"},
		{"bailian", "https://workspace.cn-beijing.maas.aliyuncs.com/compatible-mode/v1", "qwen3.8-max"},
		{"tokenplus", "", "publisher/custom-model"},
		{"ark", "", "ep-fixture"},
	} {
		dialog := openSettings(t, page)
		must(t, role(dialog, "button", "AI 纪要", true).Click())
		selectValue(t, dialog.GetByLabel("摘要服务", pw.LocatorGetByLabelOptions{Exact: pw.Bool(true)}), entry.provider)
		address := dialog.GetByLabel("摘要服务地址")
		if entry.base == "" {
			must(t, expect(address).ToBeHidden())
		} else {
			must(t, address.Fill(entry.base))
		}
		key := dialog.GetByLabel("摘要 API Key")
		must(t, expect(key).ToHaveAttribute("type", "password"))
		must(t, key.Fill("fixture-"+entry.provider))
		model := dialog.GetByLabel("摘要模型", pw.LocatorGetByLabelOptions{Exact: pw.Bool(true)})
		must(t, model.Fill(entry.model))
		refresh := role(dialog, "button", "刷新模型列表", true)
		must(t, refresh.Click())
		if entry.provider == "siliconflow" {
			must(t, expect(dialog.Locator("#llm-model-status")).ToContainText("可手动填写模型 ID"))
			must(t, expect(model).ToHaveValue(entry.model))
			must(t, refresh.Click())
		}
		must(t, expect(dialog.Locator("#llm-model-status")).ToContainText("已获取 1 个模型"))
		must(t, expect(model).ToHaveValue(entry.model))
		selectValue(t, dialog.GetByLabel("可用模型"), "catalog/new-model")
		must(t, expect(model).ToHaveValue("catalog/new-model"))
		must(t, model.Fill(entry.model))
		must(t, role(dialog, "button", "保存", true).Click())
		must(t, expect(dialog).ToBeHidden())
		response := request(t, http.MethodGet, url+"/api/settings?credentials=1", nil, http.StatusOK)
		var saved struct {
			Provider    string `json:"provider"`
			Model       string `json:"llm_model"`
			URL         string `json:"llm_url"`
			Credentials struct {
				LLMSaved bool `json:"llm_saved"`
			} `json:"credentials"`
		}
		err := json.NewDecoder(response.Body).Decode(&saved)
		_ = response.Body.Close()
		must(t, err)
		if saved.Provider != entry.provider || saved.Model != entry.model || saved.URL != entry.base || !saved.Credentials.LLMSaved {
			t.Fatalf("unexpected saved provider: %+v", saved)
		}
	}
	dialog := openSettings(t, page)
	must(t, role(dialog, "button", "AI 纪要", true).Click())
	must(t, expect(dialog.GetByLabel("摘要模型", pw.LocatorGetByLabelOptions{Exact: pw.Bool(true)})).ToHaveValue("ep-fixture"))
	must(t, expect(dialog.GetByLabel("摘要 API Key")).ToHaveValue(""))
	must(t, expect(dialog.Locator("#llm-key-help")).ToContainText("已保存"))
	must(t, dialog.GetByLabel("清除已保存的摘要密钥").Check())
	must(t, role(dialog, "button", "保存", true).Click())
	must(t, expect(dialog).ToBeHidden())
	dialog = openSettings(t, page)
	must(t, role(dialog, "button", "AI 纪要", true).Click())
	must(t, expect(dialog.GetByLabel("清除已保存的摘要密钥")).ToBeHidden())
	// The shortened label must still round-trip the original OpenAI-compatible settings.
	selectValue(t, dialog.Locator("#provider"), "openai")
	must(t, dialog.GetByLabel("摘要服务地址").Fill(url))
	must(t, dialog.Locator("#llm-model").Fill("custom-summary"))
	must(t, role(dialog, "button", "保存", true).Click())
	must(t, expect(dialog).ToBeHidden())
	dialog = openSettings(t, page)
	must(t, role(dialog, "button", "AI 纪要", true).Click())
	must(t, expect(dialog.Locator("#provider")).ToHaveValue("openai"))
	must(t, expect(dialog.Locator("#summary-legacy")).ToBeHidden())
	must(t, expect(dialog.GetByLabel("摘要服务地址")).ToHaveValue(url))
	must(t, expect(dialog.Locator("#llm-model")).ToHaveValue("custom-summary"))
	must(t, role(dialog, "button", "取消", true).Click())
}
