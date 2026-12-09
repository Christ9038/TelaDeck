# TelaDeck

English | [简体中文](README.zh-CN.md)

A bilingual (English / Chinese) web UI and API server for [sfumato-ai/tela](https://github.com/sfumato-ai/tela). One static binary on the GPU machine; no Node or Python needed there.

## Features

- **Generate**: text to image/video, reference to video, first/last frame, character swap; tela's flags grouped into forms, plus free-form extra arguments
- **Prompt assistant**: your own LLM turns a short idea into a prompt in MiniMax H3's format
- **Inpaint** with an in-browser mask painter and FaceFix
- **Upscale and interpolate** finished videos (SeedVR2, RIFE)
- **Storyboard** (`--shots`) and **batch** (`--guides`)
- **RefMod** building and management, checkpoint **quantization**
- **Jobs**: single-GPU queue, live terminal preview, cancel, gallery, reuse settings
- **Models**: list installed weights, resumable downloads from Hugging Face or ModelScope, verified by SHA-256
- **System**: `tela doctor`, tela environment variables
- **API**: `tela serve` compatible routes plus `/api/*`; optional resident mode keeps models loaded

## Levels

The switch at the top of the sidebar sets how much is shown. It is remembered per browser and starts at Basic. It only changes the UI, not what the API accepts.

- **Basic**: seven features (text to video, image to video, first/last frame, reference to video, text to image, character swap, talking avatar). You give a prompt, pictures, shape, resolution, length and steps (a recommended count is preselected); the talking avatar takes a portrait and an audio file and lasts as long as the audio; missing models are downloaded with one button.
- **Advanced**: the generate form with model, LoRA, VAE, references, size and sampling, plus inpaint, storyboard, batch and RefMod.
- **Expert**: every option, quantization, environment variables, `tela doctor` and the API service.

## Deploy

Requires [tela](https://github.com/sfumato-ai/tela) on the GPU machine (with its NVIDIA driver, ffmpeg and ffprobe).

Build on a development machine (Go 1.25+, Node 20+):

```bash
make linux        # dist/teladeck-linux-amd64
```

Copy it to the GPU machine and run it. It listens on `0.0.0.0:8080` and asks for no login, so anyone who can reach the port controls the server. On a shared network add `--auth`: a token is generated, printed to the log and stored in `~/.teladeck/token`.

| Flag | Meaning |
|---|---|
| `--listen host:port` | Listen address, default `0.0.0.0:8080` |
| `--tela <path>` | tela binary, default PATH then `~/.local/bin/tela` |
| `--data <dir>` | Uploads, jobs and settings, default `~/.teladeck` |
| `--root <dir>` | Extra directory the UI may read (repeatable) |
| `--auth` | Require an access token (off by default) |
| `--open-v1` | `/v1`, `/health`, `/free`, `/render` without a token when `--auth` is on (needed by the ComfyUI nodes) |
| `--tls-cert` / `--tls-key` | Serve HTTPS. Without it traffic, including any token, is in clear text; use on trusted networks only |

## Upscaling and frame interpolation

Two post-processing cards work on a finished video (or an image, for upscaling): **Upscale** (SeedVR2 7B through stable-diffusion.cpp) and **Frame interpolation** (RIFE v4.26, ncnn-Vulkan). The beginner level offers a few tested combinations; the other levels expose size, model, passes, frame rate, CRF and, for experts, the temporal window, overlap, tiling and seed. Original audio is kept. Targets above 2x are upscaled in two passes, and 4K uses tiled VAE decoding.

- RIFE and the SeedVR2 weights download from the **Models** page (or the card itself).
- `sd-cli` has no Linux CUDA release: run `scripts/build-sdcpp.sh` (or set `TELADECK_SDCLI`). Other overrides: `TELADECK_RIFE`, `TELADECK_SEEDVR2`.
- ffmpeg and ffprobe must be installed. Intermediates are lossless PNGs in the job folder and are deleted afterwards; the disk need is shown before you start.
- Measured on an RTX 4080 SUPER (7B, window 1): about 2.5 s per frame to 1080p, 4.7 s to 1440p, 21 s to 4K; interpolation to 60 fps takes seconds. A 5 s 768p clip to 1440p at 60 fps took under five minutes. Temporal windows are about 3x slower and did not clearly reduce flicker.

## Notes

- With neither model nor preset set, tela uses its default preset, whose Singularity checkpoint is not in the official download list. Use a quick-start recipe or pick a checkpoint.
- By default each job starts tela afresh. Resident mode reuses loaded models for plain renders, without step preview; cancelling restarts the resident server.
- Flags follow tela 0.5.16. With tela 0.5.14 or newer, resident mode takes preset, quantization, VRAM/GPU limits, image VAE and DWD adapter only from its start arguments; jobs asking for other values run through the CLI. Newer ones can be passed as extra arguments.
- Not included: the ComfyUI nodes, tela's developer scripts, Windows support.
- tela is licensed under BSL 1.1; model weights have their own licenses.

## Prompt assistant

On the System page, download the skill and add an LLM (OpenAI-compatible `/chat/completions` or Anthropic Messages API), then use "Write prompt with AI" next to any video prompt.

- It follows MiniMax's [`h3-prompt-writing`](https://github.com/MiniMax-AI/MiniMax-H3/tree/main/skills/h3-prompt-writing) skill, pinned to one commit and checked by SHA-256. TelaDeck does not ship it: it is downloaded under the [MiniMax H3 Community License](https://huggingface.co/MiniMaxAI/MiniMax-H3/blob/main/LICENSE), which excludes the US, EU, UK and South Korea. If GitHub is unreachable, set `H3_SKILL_ENDPOINT` or import the three files by hand.
- Your description is sent to the LLM you configure, and with "model can read images" on, so are reference images, keyframes and four frames of each reference video. Audio is not sent.
- API keys are stored in `<data>/llm.json` and never returned. Without `--auth`, anyone who reaches the port can still use them through the assistant.
- Video only; the skill does not cover still images.

## Download sources

Not every file is on ModelScope: the INT4 text encoder, the INT4/NVFP4 image checkpoints, AnyFlow2 and the Viggle INT4/NVFP4 checkpoints are Hugging Face only. The INT4/NVFP4 ref2va and fl2va checkpoints come from a third-party mirror (`AntaresX/minimax-h3-tela-dit`). The INT8 set is complete on ModelScope.

## Develop

```bash
go build -o /tmp/faketela ./test/faketela     # stands in for tela without a GPU
go run ./cmd/teladeck --listen 127.0.0.1:8080 --tela /tmp/faketela
cd web && npm run dev                         # hot reload, proxies to :8080
make test
```

`internal/schema/schema.json` is the single source for every flag, used by both the forms and argv building.
