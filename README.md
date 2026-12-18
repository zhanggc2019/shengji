<p align="center">
  <img src="internal/webui/static/brand.svg" width="96" height="96" alt="声记标志">
</p>

<h1 align="center">声记 · Shengji</h1>

<p align="center">在 Windows 上录制会议、离线转录、区分发言人，并生成 AI 纪要。</p>

<p align="center">
  <a href="https://github.com/zhanggc2019/shengji/releases/latest"><img alt="最新版本" src="https://img.shields.io/github/v/release/zhanggc2019/shengji?label=release&amp;color=6949d8"></a>
  <a href="https://github.com/zhanggc2019/shengji/actions/workflows/windows-release.yml"><img alt="Windows 构建与测试" src="https://github.com/zhanggc2019/shengji/actions/workflows/windows-release.yml/badge.svg?branch=main"></a>
  <a href="LICENSE"><img alt="MIT 许可证" src="https://img.shields.io/badge/license-MIT-6949d8"></a>
</p>

<p align="center">
  <strong><a href="https://github.com/zhanggc2019/shengji/releases/latest/download/Shengji-amd64-offline-installer.exe">下载 Windows x64 离线版</a></strong> ·
  <a href="#快速上手">快速上手</a> ·
  <a href="docs/usage.md">使用指南</a> ·
  <a href="https://github.com/zhanggc2019/shengji/releases">版本历史</a>
</p>

**离线版是推荐版本，也是后续更新的重点。** 首次联网下载所需模型后，可以断网录制会议、查看实时字幕、区分发言人并回听原文。配合本机 Ollama，还能在电脑上直接生成纪要。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/transcript-dark.png">
  <img src="docs/images/transcript.png" alt="声记工作台，左侧按分组管理会议，右侧按发言人和时间戳回听转录原文">
</picture>

<details>
<summary>查看同一场会议的 AI 纪要</summary>

![声记的 AI 纪要界面](docs/images/minutes.png)

</details>

截图来自声记工作台，会议内容为虚构示例。

## 选择安装包

后续 Windows 版本只发布 x64 安装包。离线版和普通版都适用于运行 Windows 10 及以上系统的 Intel 或 AMD x64 电脑，共用同一套界面和会议库。

| 版本 | 适合谁 | 安装包 |
| --- | --- | --- |
| **离线版（推荐）** | 需要在本机识别语音、看实时字幕或区分多位发言人，也能使用在线服务 | [Shengji-amd64-offline-installer.exe](https://github.com/zhanggc2019/shengji/releases/latest/download/Shengji-amd64-offline-installer.exe) |
| 普通版 | 主要用来录音、回听、导入导出，使用在线服务转录 | [Shengji-amd64-installer.exe](https://github.com/zhanggc2019/shengji/releases/latest/download/Shengji-amd64-installer.exe) |

离线版内置 **Sherpa-ONNX 语音识别引擎**，模型按需下载。AI 纪要在两个版本中都需单独配置，可接入本机 Ollama 或云端服务。已安装普通版的用户可以从托盘退出声记，再将离线版安装到原目录，已有会议会保留。

## 快速上手

1. **准备离线模型**　安装离线版，打开「设置 → 转录模型」，选择「本机转录（离线）」和 SenseVoice，点击「下载模型」。看到「模型已就绪」后保存设置。
2. **录制或导入**　线上会议选「线上双路」，现场会议选「仅麦克风」。点击「实时转录」或使用[自定义快捷键](docs/usage.md#快捷键管理)（默认 **Ctrl+Alt+R**），即可自动新建记录并边录边看字幕。需要先试音时，点击「新建记录」后选择「检查声音」。已有录音可直接「导入音视频」，本机识别请用 16 位单声道 PCM WAV，其他格式见[转换方法](docs/usage.md#导入格式)。
3. **转录与校对**　需要区分多人时，在「设置 → 转录模型」中点击「下载 CAM++」，配套的 Silero VAD 会一起下载。回到会议，勾选「离线区分发言人」并点击「生成转录」。点击时间戳即可回听，核对人名和原文。
4. **整理纪要**　在「设置 → AI 纪要」连接已装好对话模型的本机 Ollama，或配置云端服务。回到「AI 纪要」，选择模板并点击「生成纪要」。
5. **分享结果**　转录原文和 AI 纪要都能单独导出为 Markdown、HTML 或 Word（DOCX）。整条记录可导出为 Markdown、TXT 或 JSON，也可下载音频。

## 离线模型怎么选

| 模型 | 适用场景 | 回听定位 |
| --- | --- | --- |
| **SenseVoice** | 默认推荐，支持普通话、粤语、英语、日语和韩语，录制时可实时生成并保存初稿 | 字词 |
| **Paraformer** | 普通话及多种中文方言 | 字词 |
| **Qwen3-ASR 0.6B** | 多语言及方言录音，INT8 模型包约 838 MiB | 片段 |

**三种模型都能搭配 CAM++ 区分发言人。** 线上双路录音默认标注本地和远端。启用 CAM++ 后，声记会进一步区分远端的多位发言人。对于单轨录音，声记会分析整段音频。多人同时讲话或简短应答时可能分错，可在原文中校正或合并人名。

**实时初稿自动保存在本机。** 停止录音后即可回听、校对和导出。异常退出后，重启声记会尝试恢复已写入的音频和字幕。实时识别较慢时可能缺句，点击「生成正式原文」可用完整录音重新识别，原始初稿仍可对照查看。

在「设置 → 录音与会后处理」中，可选择仅保存、自动生成正式原文，或转录完成后再生成纪要。默认仅保存。使用在线服务时，音频或文字会发给相应服务。[查看会后处理与恢复说明](docs/usage.md#会后处理与恢复)

## 从录音到归档

| 场景 | 声记能做什么 |
| --- | --- |
| 会议录音 | 支持「线上双路」「仅麦克风」「仅系统」。可开启开会和散会提醒，在 Windows 托盘查看时长、暂停或继续、标重点、打开悬浮窗和停止保存。 |
| 回听校对 | 切换混音、本地和远端音轨，点击重点跳回对应原文。双路本机转录会折叠疑似重复的回声片段，可逐条恢复。 |
| 批量整理 | 每次最多导入 20 个文件，单个音频上限 2 GiB，视频上限 4 GiB。支持后台排队转录，导入视频需安装 FFmpeg。 |
| 生成纪要 | 内置通用会议、项目周会、需求评审、技术评审和客户沟通五种模板，也可自定义模板或手写笔记。 |
| 管理会议 | 按标题或转录原文搜索，拖动记录到分组。删除前会再次确认。只需文字和回听时，可新建「纯转录」记录。 |

[查看录音、格式、模型与升级说明](docs/usage.md) · [接入浏览器、HTTP 转录接口和 MCP](docs/integrations.md)

## 数据与隐私

- 会议库默认保存在 `%LOCALAPPDATA%\Shengji`。备份前请退出声记，复制整个目录，保留数据库、音轨和模型。
- 本机转录在电脑上处理音频。选择在线转录会将音频发给所选服务，选择云端纪要会发送转录原文和模板要求。下载模型和检查更新需要联网。
- 桌面版默认监听 `0.0.0.0:9011`。能访问工作台的局域网设备可以读写会议和控制录音。只在本机使用时，请按[本机访问说明](docs/integrations.md#仅允许本机访问)启动。
- 录音前请告知与会者。录制系统声音时，其他应用的声音和通知也可能被录入。

## 开发与贡献

项目使用 Go、Wails、Gin 和 SQLite。桌面端和浏览器共用一套 HTML、CSS 和 JavaScript 界面。

在 Windows 上安装 [go.mod](go.mod) 指定版本的 Go 和 WebView2 后，可在仓库根目录启动桌面开发版。

```powershell
go run ./cmd/shengji --listen 127.0.0.1:9011 --data-dir .\data\dev
```

欢迎通过 [Issues](https://github.com/zhanggc2019/shengji/issues) 提交问题和建议，或参照[开发与构建指南](docs/development.md)运行测试、构建离线版并提交 Pull Request。反馈识别问题时请注明模型和录音模式，并隐去真实会议内容。

## 许可证

声记采用 [MIT 许可证](LICENSE)。Sherpa-ONNX、ONNX Runtime 等第三方组件及另行下载的模型遵循各自的许可条款。
