# TelaDeck

[English](README.md) | 简体中文

[sfumato-ai/tela](https://github.com/sfumato-ai/tela)（MiniMax H3 视频与图片生成工具）的中英双语 WebUI 和 API 服务。部署在 GPU 机器上的只有**一个静态二进制**，不需要 Node 或 Python。

## 目录

- [功能](#功能)
- [快速开始](#快速开始)
- [使用界面](#使用界面)
- [使用 API](#使用-api)
- [配置](#配置)
- [超分辨率与补帧](#超分辨率与补帧)
- [提示词助手](#提示词助手)
- [模型与下载渠道](#模型与下载渠道)
- [说明与限制](#说明与限制)
- [开发](#开发)
- [许可证](#许可证)

## 功能

- **创作**：文生图/视频、图生视频、首尾帧、参考生视频（可选声音参考）、角色替换、数字人口播。tela 的全部参数按分组开放，另有"额外参数"透传。
- **数字人口播**：上传人物图片和音频，视频时长跟随语音；语音前会补一小段静音，让嘴和声音同时开始。
- **批量**：一键生成多个想法、多张首帧或多个版本；也可通过 HTTP API，用保存好的模板推送任务（见[使用 API](#使用-api)）。
- **提示词助手**：用你自己配置的大模型，把几句描述写成 MiniMax H3 格式的提示词。
- **局部重绘**（浏览器里涂遮罩，支持 FaceFix）、**分镜**（`--shots`）、**RefMod** 制作、模型**量化**。
- **Ideogram 4.6**：带文字的图片、保留背景的局部改图、多图融合（仅限非商业用途）。
- **视频工具**：续写视频（`--extend`）、无损视频配音（`--dub`）、ControlNet、组合引导与跳层引导、引导向量（dial），以及用 `--from` 按成片重放。
- **中途停止并继续**：渲染到第 k 步先停（`--stop-after-step`），看这一步的预览，满意再一键从该步继续；也可以保存编码后的请求（`--save-request`）以便重放。继续生成的结果与一次跑完的非常接近但不完全相同：tela 保存的是该步预测出的干净潜变量，继续时要重新加噪。
- **超分辨率与补帧**：放大、补帧已生成的视频（tela 原生的 RelayVSR、SeedVR2，以及 RIFE），并可前后对比。
- **抠像**（BiRefNet）：输出绿幕 MP4、透明 WebM 或 ProRes 4444。
- **任务**：单 GPU 队列；显示队列位置，并按你自己的历史估算耗时；终端实时预览、取消；作品库支持搜索、筛选、收藏和批量删除；完成提醒。每个结果都会把完整参数（提示词、种子、LoRA）记录在任务里和文件内，随时可以复刻。
- **模型**：已安装权重列表，Hugging Face 或魔搭断点续传下载，SHA-256 校验。 同一页面还能下载 `tela pull` 的配方（一组现成的权重，按你的显卡挑选）。
- **系统**：`tela doctor`、tela 环境变量。
- **三个层级**（入门、进阶、专家）：新手只看到少量选项，专家可见全部。

## 快速开始

GPU 机器上需要先装好 [tela](https://github.com/sfumato-ai/tela)，以及 NVIDIA 驱动、`ffmpeg` 和 `ffprobe`。已在 tela 0.5.26 上验证。

在开发机上构建（Go 版本见 `go.mod`，Node 20+）：

```bash
make linux        # 生成 dist/teladeck-linux-amd64
```

把二进制复制到 GPU 机器并运行：

```bash
./teladeck --listen 0.0.0.0:8080 --data ~/teladeck/data --tela /path/to/tela
```

浏览器打开 `http://<机器地址>:8080`。首页是入门层级，缺少的模型可以一键下载。

> **安全提示**：默认不需要登录，任何能访问该端口的人都能控制服务。在共享网络里请加 `--auth`（最好同时用 `--tls-cert`/`--tls-key`）。

## 使用界面

侧边栏顶部的开关决定显示多少内容。它按浏览器记忆，只改变界面，不影响 API 接受什么。

| 层级 | 内容 |
|---|---|
| **入门** | 七个功能和后期处理卡片。只需填提示词、素材、画面比例、清晰度和时长，步数默认用推荐值。附加 LoRA、步数、种子收在"更多设置"里；批量卡片可一次排队多个任务。 |
| **进阶** | 完整的生成表单（模型、LoRA、VAE、参考、尺寸、采样），以及局部重绘、分镜、批量（`--guides`）、RefMod、超分、补帧、API 与模板。 |
| **专家** | 全部选项、量化、环境变量、`tela doctor` 和常驻服务。 |

表单草稿刷新后仍会保留。打开任何一个已完成的任务，可以在结果下方查看参数，用新种子**再来一个**，复用参数，或存为模板。

## 使用 API

界面的所有操作都走 `/api/*`，同时提供与 `tela serve` 兼容的路由（`/v1`、`/health`、`/free`、`/render`）。开启 `--auth` 后，用 `Authorization: Bearer <令牌>` 传令牌，令牌保存在 `<data>/token`。

用自己的程序推送大量任务，用**模板**：参数只存一次，之后每次只传变化的部分，通常是提示词和引用文件。

1. 先生成一个满意的结果，打开它，点**存为模板**（或 `PUT /api/templates/{name}`，body 为 `{"job": "<id>"}` 或完整的 `{"type", "params"}`）。种子会留空，每次随机。
2. 提前上传一次引用文件，之后只写文件名：

   ```bash
   curl http://host:8080/api/files -H "Authorization: Bearer $TOKEN" -F file=@person.png
   ```

3. 调用模板：

   ```bash
   curl http://host:8080/api/templates/avatar/run -H "Authorization: Bearer $TOKEN" -d '{
     "audio": "speech.wav",
     "runs": [
       {"prompt": "第一句", "first_frame": "a.png"},
       {"prompt": "第二句", "first_frame": "b.png"}
     ],
     "count": 2
   }'
   ```

| 字段 | 含义 |
|---|---|
| `runs` | 对象列表，每个对象一个任务；`runs` 之外的字段对所有任务生效。 |
| `count` | 每个任务生成几个版本，种子各不相同（固定 `seed` 时依次加一）。 |
| 任何模板参数 | `prompt`、`ref`、`first_frame`、`last_frame`、`audio`、`seed`、`frames`、`size` 等会替换已保存的值；`null` 表示删除；只写文件名即指向已上传的文件。 |

所有任务会先整体校验再排队，有一处错误就一个都不排。每次调用最多 200 个任务。返回（`202`）任务 id 列表，用 `GET /api/jobs/{id}` 查看进度和输出。**API 与模板**页会列出你的模板，并附可直接复制的调用示例。

**给 AI agent 用**：`skills/` 里有六个现成的 skill：`teladeck`（连接方式、使用规则、完整的接口和参数参考，以及无依赖的小工具 `teladeck.py`，一次调用完成上传、排队、等待和下载），另有 `teladeck-image`、`teladeck-video`、`teladeck-edit`、`teladeck-enhance`、`teladeck-admin`。它们合起来覆盖界面上的每个页面和功能。新增参数、接口、页面或功能而没写进 skill 时，`go test ./skills` 会报错；参数参考用 `UPDATE_SKILLS=1 go test ./skills` 重新生成。

其他路由：`GET/POST /api/jobs`、`POST /api/jobs/{id}/cancel`、`GET /api/events`（服务端推送）、`GET /api/models`、`POST /api/models/download`、`GET /api/templates`、`DELETE /api/templates/{name}`。

通过 API 做数字人口播时，请自己传 `frames`（语音秒数乘 24 帧）。界面会在语音前补 0.6 秒静音；如果开头的字很重要，请在自己的音频前也补上。

## 配置

| 参数 | 含义 |
|---|---|
| `--listen host:port` | 监听地址，默认 `0.0.0.0:8080` |
| `--tela <路径>` | tela 程序，默认依次找 PATH 和 `~/.local/bin/tela` |
| `--data <目录>` | 上传文件、任务、模板和设置，默认 `~/.teladeck` |
| `--root <目录>` | 额外允许界面读取的目录（可重复） |
| `--auth` | 要求访问令牌（自动生成，写入日志，保存在 `<data>/token`） |
| `--open-v1` | 开启 `--auth` 时，`/v1`、`/health`、`/free`、`/render` 仍免令牌（ComfyUI 节点需要） |
| `--tls-cert` / `--tls-key` | 启用 HTTPS。不启用则包括令牌在内的流量都是明文，仅限可信网络 |
| `--version` | 打印版本 |

环境变量：`TELADECK_RIFE`、`TELADECK_UPSCALERS` 覆盖后期处理工具；`H3_SKILL_ENDPOINT` 指定提示词技能的下载源。

## 超分辨率与补帧

两张卡片处理已生成的视频（超分也可处理图片）：**超分辨率**（tela 原生的 `--upscaler`：RelayVSR，或 SeedVR2 3B / 7B / 7B Sharp）和**补帧**（RIFE v4.26，ncnn-Vulkan）。入门层级提供几种测试过的组合；其他层级开放尺寸、模型、帧率、CRF，专家还可调 RelayVSR 细节强度、SeedVR2 颜色校正、分段、分块、显存预算和种子。会保留原音轨。模型每遍精确放大 2 倍，所以目标超过 2 倍时分两遍（最多 4 倍），不是 2 的整数倍的目标尺寸会在最后缩放到位。

- RIFE 和放大模型权重（RelayVSR、SeedVR2）可在**模型**页（或卡片里）下载。放大需要 tela 0.5.19 或更新版本。
- 需要安装 ffmpeg 和 ffprobe。中间帧是任务目录里的无损 PNG，处理完自动删除；开始前会显示所需磁盘空间。
- 两张卡片上都可勾选**抠像**。它放在最后执行，用 ONNX Runtime 跑 BiRefNet，不需要 Python：两个文件在**模型**页下载（`matte` 分组）。显卡需装有 CUDA 13 和 cuDNN 9（CUDA 13 版）运行库。`TELADECK_ORT` 可指向别处的 `libonnxruntime.so`。
- 在 RTX 4080 SUPER 上实测（7B，窗口 1）：放大到 1080p 约 2.5 秒/帧，1440p 约 4.7 秒/帧，4K 约 21 秒/帧；补帧到 60 fps 只需几秒。一段 5 秒 768p 视频放大到 1440p 并补到 60 fps，用时不到五分钟。

## 提示词助手

在"系统"页下载技能并添加一个大模型（OpenAI 兼容的 `/chat/completions` 或 Anthropic Messages API），然后在任意视频提示词旁点"用 AI 写提示词"。

- 它遵循 MiniMax 的 [`h3-prompt-writing`](https://github.com/MiniMax-AI/MiniMax-H3/tree/main/skills/h3-prompt-writing) 技能，固定在某个提交并用 SHA-256 校验。TelaDeck 不内置该技能，而是按 [MiniMax H3 Community License](https://huggingface.co/MiniMaxAI/MiniMax-H3/blob/main/LICENSE) 下载，该许可证不适用于美国、欧盟、英国和韩国。GitHub 不可达时，设置 `H3_SKILL_ENDPOINT` 或手动导入三个文件。
- 你的描述会发给你配置的大模型；开启"模型可读图片"后，参考图、关键帧和每个参考视频的四帧也会发送。音频不会发送。
- API Key 保存在 `<data>/llm.json`，不会回传。没开 `--auth` 时，能访问该端口的人仍可通过助手使用这些 Key。
- 仅支持视频，该技能不覆盖静态图片。

## 模型与下载渠道

"模型"页列出已安装和可下载的模型，来源为 Hugging Face，以及魔搭上存在的同一文件。并非所有文件都在魔搭：INT4 文本编码器、INT4/NVFP4 图像检查点、AnyFlow2、Viggle INT4/NVFP4 检查点仅在 Hugging Face。INT4/NVFP4 的 ref2va 与 fl2va 检查点来自第三方镜像（`AntaresX/minimax-h3-tela-dit`）。INT8 整套在魔搭上齐全。

## 说明与限制

- 不指定模型也不指定预设时，tela 使用默认预设，其 Singularity 检查点不在官方下载列表里。请使用快速开始配方或自行选择检查点。
- 每个任务默认重新启动 tela。常驻模式对普通渲染复用已加载的模型，但没有步骤预览；取消会重启常驻服务。常驻模式的预设、量化、显存/GPU 限制、图像 VAE 和 DWD 适配器只取自它的启动参数，请求其他取值的任务会改走命令行。
- 自 tela 0.5.26 起，`--spectral` 的分辨率表写成 `on:<schedule>`（模板里旧的 `fixed:<schedule>` 会自动改写）。`--step-cache liteca` 需要 10 步以上和确定性采样器，否则 tela 会悄悄关掉它，TelaDeck 会直接拒绝这类组合。常驻服务可以不加载权重就启动（`--start-free`），也可以空闲若干秒后卸载，都在 API 服务页设置。
- 不包含：ComfyUI 节点、tela 的开发者脚本、Windows 支持。
- 任务完成的桌面通知需要 HTTPS；用普通 HTTP 访问时只能改标签页标题。

## 开发

```bash
go build -o /tmp/faketela ./test/faketela     # 没有 GPU 时用它代替 tela
go run ./cmd/teladeck --listen 127.0.0.1:8080 --tela /tmp/faketela
cd web && npm run dev                         # 热更新，代理到 :8080
make test
```

目录：`cmd/teladeck`（入口）、`internal/api`（HTTP）、`internal/jobs`（队列、命令拼装、配方）、`internal/schema`（参数定义）、`internal/models`（目录与下载）、`web/`（React + Vite，嵌入二进制）。`internal/schema/schema.json` 是所有参数的唯一来源，表单和命令行拼装都用它。

欢迎提交 Issue 和 Pull Request。提交前请先运行 `make test`，并保持 `web/src/i18n.ts` 里中英文同步。

## 许可证

TelaDeck 采用 [Apache License 2.0](LICENSE) 许可。该许可只涵盖 TelaDeck 本身：[tela](https://github.com/sfumato-ai/tela) 采用 BSL 1.1 许可，模型权重和提示词技能各有自己的许可证。
