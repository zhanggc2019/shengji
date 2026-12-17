# 开发与构建

[返回首页](../README.md) · [浏览器与接口](integrations.md) · [界面设计规范](../DESIGN.md)

## 启动开发版

在 Windows x64 上准备 Go 1.27.2 和 WebView2。在仓库根目录运行以下命令，为开发版指定独立的会议库。

```powershell
go run ./cmd/shengji --listen 127.0.0.1:9011 --data-dir .\data\dev
```

只需浏览器和接口时，可改用 `go run ./cmd/shengji-server --data-dir .\data\dev`。两个进程不能同时打开同一会议库。

| 目录 | 职责 |
| --- | --- |
| `cmd/shengji`、`cmd/shengji-server` | Windows 桌面程序与独立 Server 入口 |
| `internal/launch`、`internal/minutes` | 服务启动、会议库、录音和模型任务 |
| `internal/agentapi`、`cmd/sherpa-asr` | HTTP ASR、MCP 和本机转录工作进程 |
| `internal/webui/static` | 桌面与浏览器共用的界面，样式规范见 [DESIGN.md](../DESIGN.md) |

## 构建 Windows x64 安装包

构建需要 Wails CLI 和 NSIS，离线版另需 x64 MinGW-w64 GCC。确保 `wails3.exe`、`makensis.exe` 和 `gcc.exe` 在 `Path` 内，或使用脚本的 `-Wails`、`-Makensis` 参数和 `CC` 环境变量指定路径。

```powershell
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
.\packaging\build.ps1 -Installer -Offline
```

离线安装包输出到 `bin\Shengji-amd64-offline-installer.exe`。普通版使用 `.\packaging\build.ps1 -Installer` 构建，输出到 `bin\Shengji-amd64-installer.exe`。构建同时会生成桌面程序和独立服务程序，位于 `bin` 目录。只需可执行文件时可以省略 `-Installer`。

## 离线工作进程

离线构建会生成 `bin\sherpa\Shengji-sherpa.exe`，以及所需的 Sherpa-ONNX 和 ONNX Runtime 动态库。发布版默认从主程序旁的 `sherpa` 目录加载它们。用 `go run` 调试时，先执行离线构建，在当前 PowerShell 会话指定工作进程，再启动应用。

```powershell
.\packaging\build.ps1 -Offline
$env:SHENGJI_SHERPA_EXE = (Resolve-Path .\bin\sherpa\Shengji-sherpa.exe).Path
go run ./cmd/shengji --listen 127.0.0.1:9011 --data-dir .\data\dev
```

引擎与模型分开管理。启动后在「模型设置 → 转录」下载模型，详见[使用指南](usage.md)。

### 可选环境变量

| 用途 | 变量 |
| --- | --- |
| 本机转录工作进程 | `SHENGJI_SHERPA_EXE` |
| 视频提取音轨 | `SHENGJI_FFMPEG` |
| 在线转录 | `SHENGJI_ASR_OPENAI_KEY`、`SHENGJI_ASR_GROQ_KEY` |
| 纪要服务 | `SHENGJI_LLM_API_KEY`、`SHENGJI_DEEPSEEK_API_KEY`、`SHENGJI_ZHIPU_API_KEY`、`SHENGJI_SILICONFLOW_API_KEY`、`SHENGJI_BAILIAN_API_KEY`、`SHENGJI_ARK_API_KEY`、`SHENGJI_TOKENPLUS_API_KEY` |

## 测试

提交前先运行常规检查。

```powershell
go test ./...
go vet ./...
```

### 浏览器、录音和离线识别验收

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

离线识别验收所需的环境变量和样本要求见 [Sherpa 集成测试](../internal/minutes/sherpa_integration_test.go)。

## 发布

发布前可在 `internal/update/notes/vX.Y.Z.md` 写一至三条面向用户的更新说明，文件名需与标签一致。每条以 `- ` 开头，尽量写在一行内，示例见 [v0.2.1](../internal/update/notes/v0.2.1.md)。缺少对应文件时，发布工作流会从上个正式版本之后的提交标题中提取最多三条。

这些要点会同时写入安装包和 GitHub 发布正文。软件只展示前三项，每项最多 42 个字符，完整说明仍可在发布页查看。

[Windows CI 工作流](../.github/workflows/windows-release.yml) 在 Pull Request 和推送到 `main` 时运行测试。推送符合 `vMAJOR.MINOR.PATCH` 格式的正式版本标签后，工作流会校验版本、构建并发布 Windows x64 离线版和普通版两个安装包。

本地构建可用 `-Version` 指定版本号，用 `-UpdateRepository` 指定 GitHub 发布仓库。
