# TelaDeck

English | [简体中文](README.zh-CN.md)

A bilingual (English / Chinese) web UI and API server for [sfumato-ai/tela](https://github.com/sfumato-ai/tela), the MiniMax H3 video and image generator. It ships as **one static binary** on the GPU machine: no Node, no Python.

## Contents

- [Features](#features)
- [Quick start](#quick-start)
- [Using the UI](#using-the-ui)
- [Using the API](#using-the-api)
- [Configuration](#configuration)
- [Upscaling and frame interpolation](#upscaling-and-frame-interpolation)
- [Prompt assistant](#prompt-assistant)
- [Models and download sources](#models-and-download-sources)
- [Notes and limitations](#notes-and-limitations)
- [Development](#development)
- [License](#license)

## Features

- **Create**: text to image or video, image to video, first/last frame, reference to video (with optional voice reference), character swap, talking avatar. Every tela flag is available in grouped forms, plus free-form extra arguments.
- **Talking avatar**: a portrait and your audio; the video lasts as long as the speech, with a short lead-in so the lips start with the voice.
- **Batch**: several ideas, first frames or versions in one click, and an HTTP API driven by saved templates (see [Using the API](#using-the-api)).
- **Prompt assistant**: your own LLM turns a short idea into a prompt in MiniMax H3's format.
- **Inpaint** with an in-browser mask painter and FaceFix; **storyboard** (`--shots`); **RefMod** building; checkpoint **quantization**.
- **Ideogram 4.6** pictures with text, single-picture edits that keep the background, and multi-picture fusion (non-commercial license).
- **Video tools**: continue a clip (`--extend`), dub a video losslessly (`--dub`), ControlNet, composable guidance and skip-layer guidance, dials, and replaying a result with `--from`.
- **Stop and continue**: stop a render after step k (`--stop-after-step`), watch a preview of that step, then continue from it with one button; or keep the encoded request (`--save-request`) to replay it. A continued run follows the stopped one closely but is not identical to an uninterrupted run, because tela saves the step's predicted clean latent and adds the noise back.
- **Upscale and interpolate** finished videos (tela's native RelayVSR and SeedVR2, and RIFE), with a before/after view.
- **Remove the background** (BiRefNet): a green-screen MP4, a transparent WebM or ProRes 4444.
- **Jobs**: single-GPU queue, queue position and time estimates from your own history, live terminal preview, cancel, gallery with search, filters, stars and bulk delete, completion alerts. Every result records the full parameters (prompt, seed, LoRAs) in the job and inside the file, so any result can be reproduced.
- **Models**: installed weights, resumable downloads from Hugging Face or ModelScope (checked by SHA-256). Recipes of `tela pull` (a ready-made set of weights, picked for your GPU) download from the same page.
- **System**: `tela doctor`, tela environment variables.
- **Three levels** (Basic, Advanced, Expert) so newcomers see a few choices and experts see everything.

## Quick start

TelaDeck needs [tela](https://github.com/sfumato-ai/tela) on the GPU machine, with the NVIDIA driver, `ffmpeg` and `ffprobe`. Tested with tela 0.5.26.

Build on a development machine (Go as required by `go.mod`, Node 20+):

```bash
make linux        # produces dist/teladeck-linux-amd64
```

Copy the binary to the GPU machine and run it:

```bash
./teladeck --listen 0.0.0.0:8080 --data ~/teladeck/data --tela /path/to/tela
```

Open `http://<machine>:8080`. The first screen is the Basic level; missing models are downloaded with one button.

> **Security**: by default there is no login, so anyone who can reach the port controls the server. On a shared network add `--auth` (and preferably `--tls-cert`/`--tls-key`).

## Using the UI

The switch at the top of the sidebar sets how much is shown. It is remembered per browser and only changes the UI, not what the API accepts.

| Level | What you get |
|---|---|
| **Basic** | Seven features and post-processing cards. You give a prompt, pictures, shape, resolution and length; recommended steps are preselected. Extra LoRAs, steps and seed sit under "More settings"; a batch card queues several jobs at once. |
| **Advanced** | The full generate form (model, LoRA, VAE, references, size, sampling), inpaint, storyboard, batch (`--guides`), RefMod, upscale, interpolate, API and templates. |
| **Expert** | Every option, quantization, environment variables, `tela doctor` and the resident service. |

Form drafts survive a reload. Open any finished job to see its parameters under the result, make **another one** with a new seed, reuse the settings, or save them as a template.

## Using the API

Everything the UI does goes through `/api/*`, and `tela serve`-compatible routes (`/v1`, `/health`, `/free`, `/render`) are available too. When `--auth` is on, send the token as `Authorization: Bearer <token>`; it is stored in `<data>/token`.

**Templates** are the way to push many jobs from your own program: keep the settings once, then send only what changes, usually the prompt and the reference files.

1. Make a result you like, open it and press **Save as template** (or `PUT /api/templates/{name}` with `{"job": "<id>"}` or full `{"type", "params"}`). The seed is left open.
2. Upload references once and refer to them by file name:

   ```bash
   curl http://host:8080/api/files -H "Authorization: Bearer $TOKEN" -F file=@person.png
   ```

3. Run the template:

   ```bash
   curl http://host:8080/api/templates/avatar/run -H "Authorization: Bearer $TOKEN" -d '{
     "audio": "speech.wav",
     "runs": [
       {"prompt": "First idea",  "first_frame": "a.png"},
       {"prompt": "Second idea", "first_frame": "b.png"}
     ],
     "count": 2
   }'
   ```

| Field | Meaning |
|---|---|
| `runs` | A list of objects, one job each. Fields outside `runs` apply to every run. |
| `count` | Versions of every run, each with its own seed (a fixed `seed` increases by one). |
| any template parameter | `prompt`, `ref`, `first_frame`, `last_frame`, `audio`, `seed`, `frames`, `size`, … replaces the saved value. `null` removes it. Bare file names point to uploads. |

Everything is validated before the first job is queued, so one mistake queues nothing. At most 200 jobs per call. The reply lists job ids (`202`); `GET /api/jobs/{id}` shows progress and outputs. The **API & templates** page lists your templates with ready-to-copy calls.

**For AI agents**, `skills/` holds six ready-made skills: `teladeck` (connection, rules, the complete API and parameter reference, and `teladeck.py`, a dependency-free helper that uploads, queues, waits and downloads in one call), plus `teladeck-image`, `teladeck-video`, `teladeck-edit`, `teladeck-enhance` and `teladeck-admin`. Together they cover every page and feature of the UI. `go test ./skills` fails when a new parameter, route, page or feature is not covered, and regenerates the parameter reference with `UPDATE_SKILLS=1`.

Other routes: `GET/POST /api/jobs`, `POST /api/jobs/{id}/cancel`, `GET /api/events` (server-sent events), `GET /api/models`, `POST /api/models/download`, `GET /api/templates`, `DELETE /api/templates/{name}`.

For a talking avatar through the API, pass `frames` yourself (the speech length times 24 fps). The UI adds a 0.6 s silent lead-in before the speech; do the same in your audio if the first words matter.

## Configuration

| Flag | Meaning |
|---|---|
| `--listen host:port` | Listen address, default `0.0.0.0:8080` |
| `--tela <path>` | tela binary, default PATH then `~/.local/bin/tela` |
| `--data <dir>` | Uploads, jobs, templates and settings, default `~/.teladeck` |
| `--root <dir>` | Extra directory the UI may read (repeatable) |
| `--auth` | Require an access token (generated, printed to the log, stored in `<data>/token`) |
| `--open-v1` | `/v1`, `/health`, `/free`, `/render` without a token when `--auth` is on (needed by the ComfyUI nodes) |
| `--tls-cert` / `--tls-key` | Serve HTTPS. Without it traffic, including any token, is in clear text; use on trusted networks only |
| `--version` | Print the version |

Environment: `TELADECK_RIFE`, `TELADECK_UPSCALERS` override the post-processing tools; `H3_SKILL_ENDPOINT` the prompt skill source.

## Upscaling and frame interpolation

Two cards work on a finished video (or an image, for upscaling): **Upscale** (tela's native `--upscaler`: RelayVSR, or SeedVR2 3B / 7B / 7B Sharp) and **Frame interpolation** (RIFE v4.26, ncnn-Vulkan). Basic offers a few tested combinations; the other levels expose size, model, frame rate and CRF and, for experts, RelayVSR detail, SeedVR2 color fix, chunking, tiling, the VRAM budget and the seed. Original audio is kept. The models scale by exactly 2x, so a target above 2x takes two runs (4x at most), and a target that is not a multiple of 2 is resized to afterwards.

- RIFE and the upscaler weights (RelayVSR, SeedVR2) download from the **Models** page (or the card itself). Upscaling needs tela 0.5.19 or later.
- ffmpeg and ffprobe must be installed. Intermediates are lossless PNGs in the job folder, deleted afterwards; the disk need is shown before you start.
- **Remove the background** is a checkbox on either card. It runs last, with BiRefNet on ONNX Runtime, and needs no Python: download both from the **Models** page (set `matte`). The GPU needs the CUDA 13 and cuDNN 9 (CUDA 13 build) libraries installed. `TELADECK_ORT` points at another `libonnxruntime.so`.
- Measured on an RTX 4080 SUPER (7B, window 1): about 2.5 s per frame to 1080p, 4.7 s to 1440p, 21 s to 4K; interpolation to 60 fps takes seconds. A 5 s 768p clip to 1440p at 60 fps took under five minutes.

## Prompt assistant

On the System page, download the skill and add an LLM (OpenAI-compatible `/chat/completions` or Anthropic Messages API), then use "Write prompt with AI" next to any video prompt.

- It follows MiniMax's [`h3-prompt-writing`](https://github.com/MiniMax-AI/MiniMax-H3/tree/main/skills/h3-prompt-writing) skill, pinned to one commit and checked by SHA-256. TelaDeck does not ship it: it is downloaded under the [MiniMax H3 Community License](https://huggingface.co/MiniMaxAI/MiniMax-H3/blob/main/LICENSE), which excludes the US, EU, UK and South Korea. If GitHub is unreachable, set `H3_SKILL_ENDPOINT` or import the three files by hand.
- Your description is sent to the LLM you configure, and with "model can read images" on, so are reference images, keyframes and four frames of each reference video. Audio is not sent.
- API keys are stored in `<data>/llm.json` and never returned. Without `--auth`, anyone who reaches the port can still use them through the assistant.
- Video only; the skill does not cover still images.

## Models and download sources

The Models page lists what is installed and what can be downloaded, from Hugging Face and, where an identical file exists, ModelScope. Not every file is on ModelScope: the INT4 text encoder, the INT4/NVFP4 image checkpoints, AnyFlow2 and the Viggle INT4/NVFP4 checkpoints are Hugging Face only. The INT4/NVFP4 ref2va and fl2va checkpoints come from a third-party mirror (`AntaresX/minimax-h3-tela-dit`). The INT8 set is complete on ModelScope.

## Notes and limitations

- With neither model nor preset set, tela uses its default preset, whose Singularity checkpoint is not in the official download list. Use a quick-start recipe or pick a checkpoint.
- Each job starts tela afresh. Resident mode reuses loaded models for plain renders, without step preview; cancelling restarts the resident server. Resident mode takes preset, quantization, VRAM/GPU limits, image VAE and DWD adapter only from its start arguments; jobs asking for other values run through the CLI.
- `--spectral` schedules are written `on:<schedule>` since tela 0.5.26 (older `fixed:<schedule>` in saved templates is rewritten). `--step-cache liteca` needs 10 or more steps and a deterministic sampler, or tela switches it off quietly; TelaDeck refuses those combinations. The resident server can start without weights (`--start-free`) and unload after idle seconds, both on the Service page.
- Not included: the ComfyUI nodes, tela's developer scripts, Windows support.
- Notifications on job completion need HTTPS to show desktop alerts; over plain HTTP only the tab title changes.

## Development

```bash
go build -o /tmp/faketela ./test/faketela     # stands in for tela without a GPU
go run ./cmd/teladeck --listen 127.0.0.1:8080 --tela /tmp/faketela
cd web && npm run dev                         # hot reload, proxies to :8080
make test
```

Layout: `cmd/teladeck` (entry), `internal/api` (HTTP), `internal/jobs` (queue, command building, recipes), `internal/schema` (flag definitions), `internal/models` (catalog and downloads), `web/` (React + Vite, embedded into the binary). `internal/schema/schema.json` is the single source for every flag, used by both the forms and argv building.

Issues and pull requests are welcome. Run `make test` first, and keep both languages in `web/src/i18n.ts` in step.

## License

TelaDeck is licensed under the [Apache License 2.0](LICENSE). This covers TelaDeck only: [tela](https://github.com/sfumato-ai/tela) is licensed under BSL 1.1, and model weights and the prompt skill have their own licenses.
