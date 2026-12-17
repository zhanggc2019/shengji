# 声记

声记是一款 Windows 会议录音和转录工具。可以录制麦克风和系统声音，也可以导入已有音视频。转录后可按时间戳回听、修改文本、整理 AI 纪要和导出记录。

## 下载与升级

在 [GitHub Releases](https://github.com/zhanggc2019/shengji/releases/latest) 下载适合你电脑的安装包。

| 版本 | 安装包 | 适用场景 |
| --- | --- | --- |
| Windows x64 普通版 | `Shengji-amd64-installer.exe` | Intel 或 AMD x64 电脑。适合录音、回听和使用在线转录。 |
| Windows x64 离线版 | `Shengji-amd64-offline-installer.exe` | Intel 或 AMD x64 电脑。额外内置 Sherpa-ONNX，本机转录需要另行下载模型文件。 |
| Windows ARM64 版 | `Shengji-arm64-installer.exe` | Windows on ARM 电脑。适用范围与普通版相同。 |

两种 x64 安装包的界面和录音功能相同。想在本机使用 SenseVoice、Paraformer 或 Qwen3-ASR 0.6B，选择离线版。Windows 桌面端需要 WebView2，安装包带有运行时引导器，目前安装包未签名。

安装时可选择「创建桌面快捷方式」，首次安装默认勾选，升级时沿用上次的选择。卸载会移除安装程序创建的桌面快捷方式。

### 怎么升级

- **检查更新。** Windows 版启动后会检查更新，运行期间每 6 小时再查一次。有新版本时，点击工作台顶部的更新按钮，或进入「帮助 → 关于与更新」。托盘菜单里的「检查更新」也会打开同一个窗口。
- **直接更新。** 在通过安装包安装的桌面版里，点击「立即更新」。声记会在后台下载和校验大小及 SHA-256，随后原地安装并重新打开。如果正在录音或有未保存的笔记，更新会等你完成手头的工作，再点击「重启并更新」。浏览器工作台可从发布页下载安装包。
- **同类型升级。** 更新匹配本机 CPU 架构和当前的普通版或离线版。检查和下载需要连接 GitHub。后台任务会在重启后继续。
- **手动换装。** 从托盘退出声记，再用另一种安装包覆盖同一安装目录。例如用离线版覆盖普通版，之后就按离线版检查更新。

Windows 默认会议库位于 `%LOCALAPPDATA%\Shengji`，也可通过 `--data-dir` 指定其他目录。数据库文件名为 `shengji.sqlite3`。新版首次打开含 `oddminutes.sqlite3` 的会议库时会自动迁移文件名。升级、换装和卸载会保留会议库。安装前请先保存工作台里正在编辑的文字。

旧版声记使用的会议库仍在原处。在 `Shengji.exe` 所在目录打开 PowerShell，可以显式打开旧库：

```powershell
.\Shengji.exe --data-dir "$env:LOCALAPPDATA\OddMeta\OddMinutes Go"
```

如果新默认目录尚未创建，也可以先退出使用旧库的声记，再把旧会议库整个目录复制为 `%LOCALAPPDATA%\Shengji`。新版启动时会打开这份副本。

## 快速上手

1. **录音或导入。** 点「新建记录」后选择「线上双路」「仅麦克风」或「仅系统」，也可点「导入音视频」选择已有文件。只需要带时间戳的文字和回听时，创建时选「纯转录」。
2. **生成转录。** 在「模型设置 → 转录」配置本机模型或在线服务，回到会议点击「生成转录」。点击时间戳回听对应片段，滚动正文时播放器会留在顶部。支持逐词回听时，可点击字词，或按 Tab 进入该段的字词，用左右方向键选词，按回车播放。再按 Tab 即可跳到编辑按钮。
3. **整理与导出。** 会议模式支持修改转录和发言人、生成 AI 纪要或补写笔记。在「转录」或「AI 纪要」页可将当前内容单独导出为 Markdown、HTML 或 Word（DOCX）。会议顶部的导出菜单提供音频及整条记录的 Markdown、TXT 和 JSON。侧栏可搜索会议标题和转录内容。

录音意外中断时，声记会在下次启动时尝试恢复已保存的音频。

### 线上会议

1. **会前检查。** 在 Windows 电脑上选好输入和播放设备，点「检查声音」查看两路电平。试音不写文件，最长 30 秒。默认设备会跟随 Windows 的切换，指定设备断开时会尝试重连。系统声音会录到所选设备上播放的其他应用和通知，建议戴耳机并提前告知与会者。
2. **开会与散会提醒。** Windows 桌面端可在录音页或模型设置中开启，默认关闭。声记在本机读取腾讯会议、飞书、钉钉、Teams、Zoom 等客户端的麦克风使用状态。持续使用 5 秒后提示准备录音，全部释放 30 秒后提示停止并保存，重连会撤销提示。试麦可能触发提醒，网页会议和仅收听可能漏报。开始和停止均需手动确认。
3. **会中操作。** 「关闭本地收音」只关闭声记的麦克风，远端继续记录，会议软件的静音状态保持不变。暂停会停用两路设备。点「悬浮窗」可查看时长和电平、暂停和标重点。桌面端支持置顶拖动，浏览器会打开普通弹窗。
4. **实时字幕。** 安装离线组件并下载 SenseVoice 后，可在录制前勾选。字幕在本机按两路分别预览，识别较慢时可能跳过片段。停止录音会清除预览，请在会后生成正式转录。
5. **回听和校对。** 双路录音保留混音、本地和远端三份文件，约 330 MiB/小时，单路约 110 MiB/小时。可切换回听音轨，点击重点跳到对应时间和附近原文，点击标记旁的「···」添加说明。旧录音和导入的文件保留原有单轨。删除会议会一并清理音轨和重点。

双路会议选用本机模型时分别转录两路并按时间合并。对时间重叠、文字一致的长句，声记会折叠疑似外放回声。可点「查看疑似回声」逐条恢复。文字导出和 AI 纪要跳过已折叠内容，整条记录的 JSON 保留原始片段及标记。在线转录和纯转录使用混音。

### 整理会议库

在左侧「会议库」旁点击「新建分组」。把记录拖到分组名称上，或点击记录右侧的「… → 移动到分组」。一条记录只能属于一个分组，拖到「未分组」可移出当前分组。点击「全部记录」可查看整个会议库。搜索只查找当前分组内的记录。

记录和分组都可以通过右侧的「…」删除，操作前需要确认。删除分组会把记录移回「未分组」。删除记录会永久删除对应的音频、转录、纪要和笔记。

一次可以导入最多 20 个文件。勾选「导入后自动转录」后，导入成功的录音会依次加入队列。设备有至少 4 个可用逻辑处理器时最多同时转录两条，其余任务会在空闲后自动接上。侧栏显示队列状态，转录页显示已耗时、已处理的音频长度和可计算的预计剩余时间。切换会议时，任务会在后台继续运行。

### 导入格式

每次最多导入 20 个文件。单个音频文件上限为 2 GiB，单个视频文件上限为 4 GiB，视频提取后的 WAV 上限为 2 GiB。多文件导入默认以文件名命名，失败项可单独重试。

| 类型 | 支持格式 | 处理方式 |
| --- | --- | --- |
| 音频 | WAV、MP3、M4A、OGG、Opus、FLAC、WebM | 直接入库。转录格式取决于选用的模型。 |
| 视频 | MP4、MOV、M4V、MKV、AVI | 用 FFmpeg 提取第一条音轨，保存为 16 kHz 单声道 PCM WAV。 |

录音、回听和音频导入可直接使用。导入视频时，如提示缺少 FFmpeg，可按弹窗里的「FFmpeg 安装指引」配置，再点「重新检测」。Windows 可将 `ffmpeg.exe` 放在声记程序旁，也可加入用户 `Path` 或设置 `SHENGJI_FFMPEG`。改动 `Path` 或环境变量后需要重启声记。[FFmpeg 官方下载](https://ffmpeg.org/download.html)

## 配置转录和 AI 纪要

### 本机转录

新建会议库默认选择本机 SenseVoice。离线版装好后，按这三步配置模型：

1. 打开「模型设置 → 转录」，选择「本机转录（离线）」和所需模型。粤语、日语或韩语可选 SenseVoice，普通话及多种方言可选 Paraformer。Qwen3-ASR 0.6B 支持多语言和方言，INT8 模型包约 838 MiB。
2. 点击「下载模型」。声记会显示进度并自动安装，完成后显示「模型已就绪」。点击「保存」应用所选模型。Windows 默认保存在 `%LOCALAPPDATA%\Shengji\models` 下，使用 `--data-dir` 时保存在对应会议库的 `models` 目录。「模型保存位置」会显示具体路径，升级和卸载会保留模型文件。
3. 使用声记录下的音频，或导入 16 位单声道 PCM WAV，再点击「生成转录」。下载完成后即可断网使用。SenseVoice 和 Paraformer 支持按字词定位回听，Qwen3-ASR 0.6B 支持按片段定位回听。

需要区分发言人时，在「模型设置 → 转录」下载 CAM++ 和配套的 Silero VAD（共约 29 MiB），再勾选「离线区分发言人」。可搭配上面三种本机转录模型。双路会议只对远端区分多人，单轨会议对整个音频分人。只在本次任务内计算声音特征，短句和同时发言可能漏分或错分。编辑片段可单独纠正姓名，勾选同步重命名并输入已有姓名可合并发言人。支持撤销最近一次人工编辑。重新转录成功后会替换已校对的原文并清空纪要。

需要按语音段切分时，可把 Silero VAD 模型放进同一目录，用于 16 kHz 音频。[Silero VAD 模型](https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/silero_vad.onnx)

要释放磁盘空间，请在运行声记的电脑上打开「模型设置 → 转录」，选择已下载的本机模型，点击「卸载模型」并确认。卸载立即删除声记模型目录中该模型的权重和词表，保留额外的 VAD 文件、其他模型和会议数据。外部目录中的模型文件需自行管理。模型正在下载或有转录任务时，请等任务结束再卸载。

### 在线转录

在「模型设置 → 转录」选择服务并填写所需的地址、模型和「转录 API Key」。使用在线服务时，声记会将音频发送给你配置的服务。

| 服务 | 默认模型 | 时间戳与发言人 |
| --- | --- | --- |
| OpenAI 兼容 | `gpt-transcribe` | `whisper-1` 可返回字词时间戳，`gpt-4o-transcribe-diarize` 可返回带发言人的片段。 |
| Groq | `whisper-large-v3-turbo` | 请求片段和字词时间戳。 |

转录完成后，在「转录详情」可以查看模型、音频时长和转录耗时。Markdown、TXT 和 JSON 导出也会包含已记录的这些信息。重新转录失败时会保留原结果。

### AI 纪要

先生成会议转录，再到「模型设置 → AI 纪要」选择 Ollama、DeepSeek、智谱、硅基流动或 OpenAI 兼容。云端服务使用「摘要 API Key」，本机 Ollama 通常可留空。配置完成后，在会议的「AI 纪要」标签页选择模板并点击「生成纪要」。内置通用会议、项目周会、需求评审、技术评审和客户沟通五种模板。「管理模板」支持另存、新建、编辑和删除个人模板。模板要求和原文会发送至所选摘要服务，修改模板不会影响已提交的任务。

密钥按服务和接口地址加密保存，可在桌面端或服务主机的本机工作台管理。修改设置时留空可保留已保存的密钥。Windows 密钥绑定当前用户，迁移会议库后如遇到解密提示，可重新填写。

<details>
<summary>环境变量和旧配置</summary>

- 本机转录组件默认位于主程序旁的 `sherpa` 目录，也可用 `SHENGJI_SHERPA_EXE` 指向工作进程。
- 在线转录可使用 `SHENGJI_ASR_OPENAI_KEY` 或 `SHENGJI_ASR_GROQ_KEY`。摘要服务可使用 `SHENGJI_LLM_API_KEY`，DeepSeek、智谱和硅基流动分别使用 `SHENGJI_DEEPSEEK_API_KEY`、`SHENGJI_ZHIPU_API_KEY` 和 `SHENGJI_SILICONFLOW_API_KEY`。兼容旧的 `ODDMINUTES_` 前缀。
- 旧 OddASR 设置会回退到本机 SenseVoice，历史转录和模型来源仍可查看。排队任务保留提交当时的配置，引用旧服务的转录任务需要重新提交。

</details>

## 浏览器、Server 与 Agent 接入

桌面端和浏览器默认使用同一套紫色浅色主题。点右上角的月亮或太阳可切换深浅模式，点「Aa」可调整转录、纪要和笔记的字号。两端各自保存显示偏好，系统强调色和深浅模式不会改变工作台配色。

桌面版可通过托盘菜单「在浏览器中打开」。桌面窗口和连接到它的浏览器共用会议库、录音会话及任务队列。桌面版默认监听 `0.0.0.0:9011`，只供本机使用时可传入 `--listen 127.0.0.1:9011`。

需要独立浏览器服务、HTTP ASR 或 MCP 时，运行 `Shengji-server-amd64.exe` 或在源码目录执行以下命令：

```powershell
go run ./cmd/shengji-server
```

Server 默认监听 `127.0.0.1:9011`。需要局域网访问时可传入 `--listen 0.0.0.0:9011`，然后连接服务主机的局域网 IP。连接到同一工作台的客户端可以读写会议库和控制主机录音。默认端口被占用时，使用启动输出或托盘所显示的地址。

### HTTP ASR

先在浏览器工作台配置转录模型。用 `GET /api/asr/status` 查询模型、可接收格式、大小上限和 MCP 输入目录。用 `POST /api/asr/transcriptions` 上传音频，Multipart 文件字段为 `file`，语言可用 `language=zh` 指定，省略时自动识别。

```powershell
curl.exe http://127.0.0.1:9011/api/asr/status
curl.exe -F "file=@D:\Audio\meeting.wav" "http://127.0.0.1:9011/api/asr/transcriptions?language=zh"
```

接口同步返回 `text`、`segments`、`source` 和 `elapsed_ms`。可读取时长的 PCM WAV 还会返回 `audio_seconds`。片段时间以秒计，文件上限为 500 MiB。本机模型使用 16 位单声道 PCM WAV。长录音应按音频长度配置客户端超时。

### MCP

在 Agent 中添加 **Streamable HTTP** MCP 服务，地址填 `http://127.0.0.1:9011/mcp`。

1. 调用 `asr_info` 获取模型、格式和输入目录 `input_dir`。
2. 把音频放到服务主机的输入目录。默认是会议库下的 `asr-input`，可用 `--asr-input-dir "D:\Audio\inbox"` 自定义。
3. 调用 `asr_transcribe`，传入相对于输入目录的路径。例如 `{"path":"meeting.wav","language":"zh"}`。

HTTP ASR 和 MCP 使用同一套转录配置，结果直接返回给调用方。浏览器工作台的会议记录通过新建或导入创建。

## 开发、测试与发布

项目使用 Go 1.27.2、Gin、Wails、SQLite 和原生 HTML/CSS/JS。在 Windows 上用 `go run ./cmd/shengji` 启动桌面开发版。常规检查命令如下。

```powershell
go test ./...
go vet ./...
```

### 打包与发布

安装包构建需要 Wails CLI 和 NSIS。离线版还需要 MinGW-w64 GCC。

```powershell
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
.\packaging\build.ps1 -Installer
.\packaging\build.ps1 -Installer -Offline
.\packaging\build.ps1 -Installer -Architecture arm64
```

构建产物位于 `bin/`。本地可用 `-Version` 指定版本号，用 `-UpdateRepository` 指定公开的 GitHub 发布仓库。

GitHub Actions 在 PR 和推送到 `main` 时运行测试。发布时，在目标提交上创建并推送正式版本标签。工作流校验标签、构建三种安装包并发布到 GitHub Releases。

```powershell
git tag v0.0.3
git push origin v0.0.3
```

<details>
<summary>浏览器、录音和离线识别验收</summary>

浏览器验收位于 `tests/browser`，使用本机 Microsoft Edge 和模拟模型服务。首次运行会下载 Playwright 驱动。

```powershell
go build -o .\bin\Shengji-server-amd64.exe ./cmd/shengji-server
go -C tests/browser test -count=1 -args -binary ..\..\bin\Shengji-server-amd64.exe
go build -tags desktoptest -o .\bin\Shengji-desktop-test.exe ./cmd/shengji
go -C tests/browser test -count=1 -args -binary ..\..\bin\Shengji-desktop-test.exe -desktop
```

服务主机装有 FFmpeg 时，可在验收命令后添加 `-video ../../internal/minutes/testdata/video-with-audio.mp4` 验证视频导入。WASAPI 实机测试需要默认麦克风和播放设备，会播放短测试音。

```powershell
go test -race ./internal/minutes
go test -tags wasapi_integration -coverprofile coverage.out ./internal/minutes
go test -tags sherpa_integration ./internal/minutes
```

离线识别验收所需的环境变量和样本要求见 [Sherpa 集成测试](internal/minutes/sherpa_integration_test.go)。

</details>

<details>
<summary>代码结构</summary>

| 目录 | 职责 |
| --- | --- |
| `cmd/shengji`、`cmd/shengji-server` | Windows 桌面程序与独立 Server 入口 |
| `internal/launch`、`internal/minutes` | 服务启动、会议库、录音和模型任务 |
| `internal/agentapi`、`cmd/sherpa-asr` | HTTP ASR、MCP 和本机转录工作进程 |
| `internal/webui/static` | 桌面与浏览器共用的界面，样式规范见 [DESIGN.md](DESIGN.md) |

</details>
