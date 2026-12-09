# TelaDeck

[English](README.md) | 简体中文

[sfumato-ai/tela](https://github.com/sfumato-ai/tela) 的中英双语 WebUI 和 API 服务。单个静态二进制，部署在 GPU 机器上，不需要 Node 或 Python。

## 功能

- **生成**：文生图/视频、参考生视频、首尾帧、角色替换，tela 的参数按分组开放，另有"额外参数"透传
- **提示词助手**：用你自己配置的大模型，把几句描述写成 MiniMax H3 格式的提示词
- **局部重绘**：浏览器里涂遮罩，支持 FaceFix
- **超分辨率与补帧**：放大、补帧已生成的视频（SeedVR2、RIFE）
- **分镜**与**批量**：`--shots`、`--guides`
- **RefMod** 制作与管理、**模型量化**
- **任务**：单 GPU 队列、实时终端预览、取消、作品库、参数复用
- **模型**：查看已安装模型，从 Hugging Face 或 ModelScope 断点续传下载，按 SHA-256 校验
- **系统**：`tela doctor`、tela 环境变量
- **API**：兼容 `tela serve` 的接口，另有 `/api/*`；可选常驻模式让模型保持加载

## 界面层级

侧栏顶部的开关决定显示多少内容，按浏览器记住，默认"入门"。它只改变界面，不限制 API。

- **入门**：七个功能（文生视频、图生视频、首尾帧、参考生视频、文生图、角色替换、数字人口播）。只需填提示词、素材、画面比例、清晰度、时长和步数（默认用推荐值）；数字人口播上传人物图片和音频即可，时长跟随音频；缺模型可一键下载。
- **进阶**：生成表单开放模型、LoRA、VAE、参考素材、尺寸和采样，另有局部重绘、分镜、批量、RefMod。
- **专家**：全部选项、模型量化、环境变量、`tela doctor` 和 API 服务。

## 部署

前提：GPU 机器上已安装 [tela](https://github.com/sfumato-ai/tela)（及其要求的 NVIDIA 驱动、ffmpeg、ffprobe）。

在开发机构建（需要 Go 1.25+ 和 Node 20+）：

```bash
make linux        # 生成 dist/teladeck-linux-amd64
```

复制到 GPU 机器后运行：

```bash
./teladeck-linux-amd64
```

默认监听 `0.0.0.0:8080`。默认不需要登录，能访问端口的人即可完全控制服务。在多人共用的网络里请加 `--auth`：会生成访问令牌并打印在日志里（保存于 `~/.teladeck/token`）。

| 启动参数 | 说明 |
|---|---|
| `--listen host:port` | 监听地址，默认 `0.0.0.0:8080` |
| `--tela <路径>` | tela 位置，默认查 PATH 和 `~/.local/bin/tela` |
| `--data <目录>` | 上传、任务和设置，默认 `~/.teladeck` |
| `--root <目录>` | 允许界面访问的额外目录，可重复 |
| `--auth` | 要求访问令牌（默认关闭） |
| `--open-v1` | `/v1`、`/health`、`/free`、`/render` 在开启 `--auth` 时仍免令牌（ComfyUI 节点需要） |
| `--tls-cert` / `--tls-key` | 启用 HTTPS。不启用时数据（包括令牌）以明文传输，只应在可信内网使用 |

systemd 用户服务示例（`~/.config/systemd/user/teladeck.service`）：

```ini
[Unit]
Description=TelaDeck

[Service]
ExecStart=%h/.local/bin/teladeck
Restart=on-failure

[Install]
WantedBy=default.target
```

## 超分辨率与补帧

两张后期处理卡片作用于已生成的视频（超分也支持图片）：**超分辨率**（SeedVR2 7B，经 stable-diffusion.cpp）与 **补帧**（RIFE v4.26，ncnn-Vulkan）。入门级给出几种实测搭配；其他层级可自行配置目标分辨率、模型、遍数、帧率、CRF，专家级还能调时间窗口、重叠、分块和种子。原音频会保留。超过 2 倍的目标分两遍放大，4K 使用分块 VAE 解码。

- RIFE 与 SeedVR2 权重可在“模型”页（或卡片内）下载。
- `sd-cli` 没有 Linux CUDA 预编译包：运行 `scripts/build-sdcpp.sh`（或设置 `TELADECK_SDCLI`）。其他覆盖项：`TELADECK_RIFE`、`TELADECK_SEEDVR2`。
- 需要安装 ffmpeg 与 ffprobe。中间帧为无损 PNG，存放在任务目录并在结束后删除，开始前会显示所需磁盘空间。
- RTX 4080 SUPER 实测（7B，窗口 1）：每帧放大到 1080p 约 2.5 秒，1440p 约 4.7 秒，4K 约 21 秒；补帧到 60 fps 只需数秒。5 秒 768p 片段放大到 1440p 并补到 60 fps 不到 5 分钟。时间窗口约慢 3 倍，且没有明显减少闪烁。

## 说明

- 不指定模型和预设时，tela 使用它的默认预设，其中的 Singularity 模型不在官方下载清单里。没有该文件时请用"快速配方"或自行选择模型。
- 默认每个任务单独启动一次 tela（重新加载模型）。常驻模式下普通生成复用已加载的模型，但没有逐步预览，取消需要重启常驻服务。
- 参数依据 tela 0.5.16。tela 0.5.14 起，常驻模式的预设、量化、显存/GPU 上限、图像 VAE、DWD 适配器只能写在启动参数里；任务要求其他值时改走命令行。tela 新增的参数可先用"额外参数"传入。
- 不包含：ComfyUI 节点、tela 仓库里的开发脚本、Windows 版。
- tela 使用 BSL 1.1 许可，模型权重另有各自的许可。

## 提示词助手

在系统页下载 skill 并添加大模型（OpenAI 兼容的 `/chat/completions` 或 Anthropic Messages 接口），之后在视频提示词旁点"AI 写提示词"。

- 依据 MiniMax 官方的 [`h3-prompt-writing`](https://github.com/MiniMax-AI/MiniMax-H3/tree/main/skills/h3-prompt-writing) skill，固定版本并校验 SHA-256。TelaDeck 不附带原文，由你按 [MiniMax H3 社区许可](https://huggingface.co/MiniMaxAI/MiniMax-H3/blob/main/LICENSE)下载；该许可的授权地区不含美国、欧盟、英国和韩国。访问不了 GitHub 时可设置 `H3_SKILL_ENDPOINT`，或手动导入三个文件。
- 你的描述会发送给所配置的大模型；开启"模型支持看图"时，参考图、首尾帧和每个参考视频的 4 帧画面也会发送。音频不发送。
- API Key 保存在 `<数据目录>/llm.json`，任何接口都不返回。但没开 `--auth` 时，能访问端口的人可以通过助手使用它。
- 只支持视频；官方 skill 不涉及静态图。

## 下载渠道

ModelScope 上缺少部分文件：INT4 文本编码器、INT4/NVFP4 图像模型、AnyFlow2、Viggle 的 INT4/NVFP4 模型只能从 Hugging Face 下载。INT4/NVFP4 的 ref2va 和 fl2va 模型来自第三方转存（`AntaresX/minimax-h3-tela-dit`）。INT8 组合在 ModelScope 上是齐全的。

## 开发

没有 GPU 时可用模拟版 tela：

```bash
go build -o /tmp/faketela ./test/faketela
go run ./cmd/teladeck --listen 127.0.0.1:8080 --tela /tmp/faketela
cd web && npm run dev     # 前端热更新，API 代理到 8080
make test
```

参数定义集中在 `internal/schema/schema.json`，前端表单和后端命令行拼装都以它为准。
