# 浏览器、HTTP 转录与 MCP

[返回首页](../README.md) · [使用指南](usage.md) · [开发与构建](development.md)

## 在浏览器中使用声记

从桌面托盘菜单选择「在浏览器中打开」。桌面端和浏览器共用会议库、录音会话及任务队列，录制的是运行声记的电脑上的声音。

两端默认使用同一套紫色浅色主题。右上角的月亮和太阳用于切换深浅模式，「Aa」可调整转录、纪要和笔记字号。各端独立保存显示偏好。

## 仅允许本机访问

桌面版默认监听 `0.0.0.0:9011`，允许本机和局域网访问。工作台没有登录验证，能连接的设备可以读写会议库和控制主机录音。只在自己电脑上使用时，从托盘退出声记，在 `Shengji.exe` 所在目录执行以下命令。

```powershell
.\Shengji.exe --listen 127.0.0.1:9011
```

如需每次都只在本机使用，可以在 Windows 快捷方式的「目标」中把 ` --listen 127.0.0.1:9011` 附加到可执行文件路径的引号之后。

## 运行独立服务

HTTP 转录接口和 MCP 由 `shengji-server` 提供。独立服务需要从源码运行或[自行构建](development.md)，桌面安装包只提供桌面程序及其浏览器工作台。

```powershell
go run ./cmd/shengji-server
```

独立服务默认监听 `127.0.0.1:9011`。从启动输出中确认实际地址。默认端口被占用时会尝试使用可用端口。桌面端与独立服务使用同一会议库时，先退出其中一个。要同时运行，可指定不同的会议库和端口。

```powershell
go run ./cmd/shengji-server --data-dir "D:\ShengjiServer" --listen 127.0.0.1:9012
```

需要局域网访问时，只在可信网络中使用 `--listen 0.0.0.0:9011`。要在源码运行的服务中使用本机转录，请先配置[离线工作进程](development.md#离线工作进程)。

## HTTP 转录接口

先在浏览器工作台配置转录模型。用 `GET /api/asr/status` 查询模型、可接收格式、大小上限和 MCP 输入目录。用 `POST /api/asr/transcriptions` 上传音频，Multipart 文件字段为 `file`，语言可用 `language=zh` 指定，省略时自动识别。

```powershell
curl.exe http://127.0.0.1:9011/api/asr/status
curl.exe -F "file=@D:\Audio\meeting.wav" "http://127.0.0.1:9011/api/asr/transcriptions?language=zh"
```

接口同步返回 `text`、`segments`、`source` 和 `elapsed_ms`。可读取时长的 PCM WAV 还会返回 `audio_seconds`。片段时间以秒计，接口上传单个文件的上限为 500 MiB，独立于工作台音频导入的 2 GiB 上限。本机模型使用 16 位单声道 PCM WAV。长录音应按音频长度配置客户端超时。

## MCP

在 Agent 中添加 **Streamable HTTP** MCP 服务，地址填 `http://127.0.0.1:9011/mcp`。

1. 调用 `asr_info` 获取模型、格式和输入目录 `input_dir`。
2. 把音频放到服务主机的输入目录。默认是会议库下的 `asr-input`，可用 `--asr-input-dir "D:\Audio\inbox"` 自定义。
3. 调用 `asr_transcribe`，传入相对于输入目录的路径。例如 `{"path":"meeting.wav","language":"zh"}`。

HTTP ASR 和 MCP 使用同一套转录配置，结果直接返回给调用方。浏览器工作台的会议记录通过新建或导入创建。
